package core

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"time"
)

// Signin is a new browser asking to be let in to the hub. The app shows it and can turn it
// down. It can't approve: this PC's own sign-in was made without the authenticator code, so the
// hub takes an approval from a signed-in browser or the phone only.
type Signin struct {
	ID      string `json:"id"`
	Device  string `json:"device"`
	IP      string `json:"ip"`
	Where   string `json:"where"`
	Site    string `json:"site"` // the site it's to open, if it isn't the hub itself
	At      int64  `json:"at"`   // the hub's clock, in milliseconds
	Expires int64  `json:"expires"`

	until time.Time // when it runs out, on this PC's clock (which may be set differently)
}

const signinMax = 20

// Signins lists the requests that are waiting.
func (c *Client) Signins(ctx context.Context) ([]Signin, error) {
	var out struct {
		Pending []Signin `json:"pending"`
	}
	err := c.do(ctx, "GET", "/api/login/requests", nil, &out)
	return out.Pending, err
}

// Decline turns a request down. The result is the hub's word for what happened.
func (c *Client) Decline(ctx context.Context, id string) (string, error) {
	var out struct{ Result string }
	err := c.do(ctx, "POST", "/api/login/requests/"+url.PathEscape(id), map[string]string{"answer": "decline"}, &out)
	return out.Result, err
}

// addSignin puts a request in the list, and opens the pop-up for one it hasn't shown yet.
func (a *App) addSignin(q Signin) {
	if q.ID == "" {
		return
	}
	left := time.Duration(q.Expires-q.At) * time.Millisecond
	if left <= 0 || left > 10*time.Minute {
		left = 2 * time.Minute
	}
	q.until = a.now().Add(left)
	a.mu.Lock()
	known := slices.Contains(a.signDone, q.ID) || slices.ContainsFunc(a.signins, func(x Signin) bool { return x.ID == q.ID })
	if !known {
		a.signins = append(a.signins, q)
		if n := len(a.signins); n > signinMax {
			a.signins = a.signins[n-signinMax:]
		}
	}
	a.mu.Unlock()
	if _, _, _, s := a.Cfg.Get(); known || s.NoSigninPopup || a.P.Notify == nil {
		return
	}
	// Not kept as the last note: the list itself says what is waiting.
	a.P.Notify(Note{Signin: q.ID, At: a.now()})
}

// endSignin takes a request off the list: it was answered somewhere, or it ran out.
func (a *App) endSignin(id string) {
	a.mu.Lock()
	a.signins = slices.DeleteFunc(a.signins, func(q Signin) bool { return q.ID == id })
	a.signDone = append(a.signDone, id) // a list asked for a moment ago may still have it
	if n := len(a.signDone); n > signinMax {
		a.signDone = a.signDone[n-signinMax:]
	}
	a.mu.Unlock()
}

// loadSignins asks for the requests made while this PC wasn't connected. They normally come
// over the live connection, which is closed while clipboard sync is off on the hub.
func (a *App) loadSignins(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	list, err := a.client().Signins(ctx)
	if err != nil {
		return // an older hub, or no connection: the next connection asks again
	}
	a.mu.Lock()
	a.signins = slices.DeleteFunc(a.signins, func(q Signin) bool {
		return !slices.ContainsFunc(list, func(x Signin) bool { return x.ID == q.ID })
	})
	a.mu.Unlock()
	for _, q := range list {
		a.addSignin(q)
	}
}

// waitingSignins is the list without what has run out. a.mu is held.
func (a *App) waitingSignins() []Signin {
	now := a.now()
	a.signins = slices.DeleteFunc(a.signins, func(q Signin) bool { return now.After(q.until) })
	return append([]Signin{}, a.signins...)
}

// DeclineSignin turns a request down.
func (a *App) DeclineSignin(id string) (string, error) {
	a.mu.Lock()
	known := slices.ContainsFunc(a.signins, func(q Signin) bool { return q.ID == id })
	a.mu.Unlock()
	if !known {
		return "", errors.New("that request is over")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	res, err := a.client().Decline(ctx, id)
	if err == nil {
		a.endSignin(id)
		return res, nil
	}
	a.loadSignins(ctx) // someone else may have answered it: show what the hub has now
	return "", err
}
