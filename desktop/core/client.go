package core

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"raidpilot/transfer"
)

// ErrSignedOut means the hub no longer accepts this PC's sign-in (signed out under Settings).
var ErrSignedOut = errors.New("signed out by the hub")

// Item is a clipboard item, as the hub sends it.
type Item struct {
	ID      string    `json:"id"`
	Text    string    `json:"text"`
	Kind    string    `json:"kind"` // text | otp | link
	Code    string    `json:"code"`
	From    string    `json:"from"`
	FromID  string    `json:"fromId"`
	Source  string    `json:"source"`
	At      time.Time `json:"at"`
	Expires time.Time `json:"expires"`
	Image   *Image    `json:"image,omitempty"` // kind image
}

type Image struct {
	Type string `json:"type"`
	Size int64  `json:"size"`
	W    int    `json:"w"`
	H    int    `json:"h"`
}

// Rules are the hub's clipboard rules.
type Rules struct {
	Off      bool     `json:"off"`
	Keep     int      `json:"keep"`
	OTPOff   bool     `json:"otpOff"`
	Keywords []string `json:"keywords"`
	Block    []string `json:"block"`

	ImagesOff bool `json:"imagesOff"`
	ImageKeep int  `json:"imageKeep"` // hours
}

type Device struct {
	ID     string `json:"id"`
	Device string `json:"device"`
	App    bool   `json:"app"`
}

type Hello struct {
	Items   []Item   `json:"items"`
	Rules   Rules    `json:"rules"`
	Devices []Device `json:"devices"`
	You     string   `json:"you"`
}

type Client struct {
	Server string
	Token  string
	HTTP   *http.Client
}

func NewClient(server, token string) *Client {
	return &Client{Server: server, Token: token, HTTP: &http.Client{Timeout: 20 * time.Second}}
}

type hubError struct {
	Error    string `json:"error"`
	NeedCode bool   `json:"needCode"`
}

// ErrNeedCode means two-step sign-in is on and the authenticator code is needed.
var ErrNeedCode = errors.New("enter the code from your authenticator app")

// SignIn asks the hub for this PC's own sign-in token.
func SignIn(server, user, password, code, device string) (string, error) {
	login, err := appLogin(server, user, password, code, device, false)
	return login.Token, err
}

type loginResult struct{ Token, Folders, User string }

func appLogin(server, user, password, code, device string, folders bool) (loginResult, error) {
	var out loginResult
	body, _ := json.Marshal(map[string]any{"user": user, "password": password, "code": code, "device": device, "kind": "windows", "folders": folders})
	c := &http.Client{Timeout: 20 * time.Second, CheckRedirect: noFolderRedirect}
	res, err := c.Post(server+"/api/app/login", "application/json", bytes.NewReader(body))
	if err != nil {
		return loginResult{}, fmt.Errorf("cannot reach the hub at %s", server)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<16))
	if res.StatusCode != 200 {
		var e hubError
		if json.Unmarshal(b, &e) == nil && e.Error != "" {
			if e.NeedCode {
				return loginResult{}, ErrNeedCode
			}
			return loginResult{}, errors.New(e.Error)
		}
		if res.StatusCode == 404 {
			return loginResult{}, errors.New("this address is not a RaidPilot, or the hub is too old for the app")
		}
		return loginResult{}, fmt.Errorf("the hub answered HTTP %d", res.StatusCode)
	}

	if err := json.Unmarshal(b, &out); err != nil || len(out.Token) != 64 {
		return loginResult{}, errors.New("this address is not a RaidPilot")
	}
	return out, nil
}

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, _ := json.Marshal(in)
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Server+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("X-S71", "1")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach the hub")
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode == 401 {
		return ErrSignedOut
	}
	if res.StatusCode != 200 {
		var e hubError
		if json.Unmarshal(b, &e) == nil && e.Error != "" {
			return errors.New(e.Error)
		}
		return fmt.Errorf("the hub answered HTTP %d", res.StatusCode)
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

// Send sends text to the other devices. skipped says why the hub didn't send it, if it didn't.
func (c *Client) Send(ctx context.Context, text, source string) (item *Item, skipped string, err error) {
	var out struct {
		Item    *Item  `json:"item"`
		Skipped string `json:"skipped"`
	}
	err = c.do(ctx, "POST", "/api/clip", map[string]string{"text": text, "source": source}, &out)
	return out.Item, out.Skipped, err
}

// MaxImage is the largest image the hub takes.
const MaxImage = 25 << 20

// SendImage sends a copied image (PNG) to the other devices.
func (c *Client) SendImage(ctx context.Context, data []byte, source string) (item *Item, skipped string, err error) {
	code, b, err := c.sendPieces(ctx, "/api/clip/image?source="+source, data)
	if err != nil {
		return nil, "", err
	}
	if code == 401 {
		return nil, "", ErrSignedOut
	}
	if code != 200 {
		var e hubError
		if json.Unmarshal(b, &e) == nil && e.Error != "" {
			return nil, "", errors.New(e.Error)
		}
		return nil, "", fmt.Errorf("the hub answered HTTP %d", code)
	}
	var out struct {
		Item    *Item  `json:"item"`
		Skipped string `json:"skipped"`
	}
	err = json.Unmarshal(b, &out)
	return out.Item, out.Skipped, err
}

// sendPieces sends data to an address of the hub in small checked pieces, which come through a line that breaks
// off (apps/shelf/transfer). A hub from before it knew them gets it in one request.
func (c *Client) sendPieces(ctx context.Context, to string, data []byte) (int, []byte, error) {
	ctx, stop := context.WithTimeout(ctx, 5*time.Minute)
	defer stop()
	hc := *c.HTTP
	hc.Timeout = 0                                                 // each request has its own
	sum, kind := sha256.Sum256(data), http.DetectContentType(data) // the hub checks the bytes itself
	t := &transfer.Client{HTTP: &hc, Base: c.Server + "/api/pieces", Header: map[string]string{"Authorization": "Bearer " + c.Token, "X-S71": "1"}}
	a, err := t.Send(ctx, transfer.Start{Key: hex.EncodeToString(sum[:]), To: to, Method: "POST", Type: kind, Size: int64(len(data))}, bytes.NewReader(data), nil)
	var no *transfer.Refused
	switch {
	case err == nil:
		return a.Code, a.Body, nil
	case !errors.As(err, &no):
		return 0, nil, fmt.Errorf("cannot reach the hub")
	case no.Code != 403 && no.Code != 404 && no.Code != 405:
		if no.Code == 401 {
			return 401, nil, nil
		}
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.Server+to, bytes.NewReader(data))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("X-S71", "1")
	req.Header.Set("Content-Type", kind)
	res, err := hc.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("cannot reach the hub")
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	return res.StatusCode, b, nil
}

// FetchImage downloads an image item from the hub.
func (c *Client) FetchImage(ctx context.Context, id string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", c.Server+"/api/clip/image/"+url.PathEscape(id), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	hc := *c.HTTP
	hc.Timeout = 2 * time.Minute
	res, err := hc.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("cannot reach the hub")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 200:
	case 401:
		return nil, "", ErrSignedOut
	case 404:
		return nil, "", errors.New("that image has expired")
	default:
		return nil, "", fmt.Errorf("the hub answered HTTP %d", res.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, MaxImage+1))
	if err != nil {
		return nil, "", fmt.Errorf("downloading the image: %w", err)
	}
	return b, res.Header.Get("Content-Type"), nil
}

func (c *Client) SignOut(ctx context.Context) error {
	return c.do(ctx, "POST", "/api/app/logout", nil, nil)
}

// Event is one message from the hub's live stream.
type Event struct {
	Name string
	Data []byte
}

// Stream listens to the hub until ctx ends or the connection drops, calling fn for each event.
func (c *Client) Stream(ctx context.Context, fn func(Event)) error {
	req, err := http.NewRequestWithContext(ctx, "GET", c.Server+"/api/clip/stream", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "text/event-stream")
	hc := &http.Client{Transport: c.HTTP.Transport} // no overall timeout: the stream stays open
	res, err := hc.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach the hub")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 200:
	case 401:
		return ErrSignedOut
	default:
		var e hubError
		b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<16))
		if json.Unmarshal(b, &e) == nil && e.Error != "" {
			return errors.New(e.Error)
		}
		return fmt.Errorf("the hub answered HTTP %d", res.StatusCode)
	}
	// The hub pings every 25 seconds; no data for 70 seconds means the connection is dead
	// (e.g. the PC woke from sleep on another network).
	alive := make(chan struct{}, 1)
	done := make(chan struct{})
	defer close(done)
	go func() {
		t := time.NewTimer(70 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-alive:
				t.Reset(70 * time.Second)
			case <-t.C:
				res.Body.Close()
				return
			}
		}
	}()
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	var name string
	var data []byte
	for sc.Scan() {
		select {
		case alive <- struct{}{}:
		default:
		}
		line := sc.Text()
		switch {
		case line == "":
			if name != "" {
				fn(Event{name, data})
			}
			name, data = "", nil
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "event: "):
			name = line[7:]
		case strings.HasPrefix(line, "data: "):
			data = append(data, line[6:]...)
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return errors.New("the connection to the hub dropped")
}
