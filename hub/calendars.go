package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Calendars and contacts: a CalDAV and CardDAV server for phones (DAVx5 on Android, the iPhone's
// own accounts), Thunderbird and S71 Mail. It is Radicale, run by the hub like its other apps and
// reached only through it, under /cal/. Everything is kept as plain .ics and .vcf files.
//
// Radicale trusts the name the hub gives it (X-Remote-User). Devices sign in with a password of
// their own, which opens calendars and contacts and nothing else of the hub. A password can also be
// for someone else: they get only the calendars picked for them, to look at or to change.
//
// It is off until it's switched on under Settings → Services.

const (
	calendarsApp  = "calendars"
	calPort       = 47808
	calPrefix     = "/cal"
	calOwner      = "s71" // the hub's owner in Radicale, whatever their name in the hub is
	calMaxUpload  = 100 << 20
	calMaxItem    = 20 << 20 // one event or contact, with its picture
	calKeepDelete = 30 * 24 * time.Hour
)

type CalendarsState struct {
	On           bool                   `json:"on,omitempty"`
	Passwords    []CalPassword          `json:"passwords,omitempty"`
	Holidays     map[string]HolidayPick `json:"holidays,omitempty"` // a place (AE, GB-SCT) -> how it's shown
	Hijri        HijriPick              `json:"hijri,omitzero"`
	HolidayCheck HolidayCheck           `json:"holidayCheck,omitzero"`
}

// CalPassword lets in one device. Guest is set when it's someone else's: their name in Radicale.
type CalPassword struct {
	DeviceToken
	Guest string `json:"guest,omitempty"`

	owner string // whose device it is, when it isn't the hub's owner's (people.go)
}

func (p CalPassword) user() string { return cmp.Or(p.Guest, p.owner, calOwner) }

func calendarsDef(dir string) *AppDef {
	args := []string{env("RADICALE_PYTHON", "/opt/s71/radicale/bin/python3"), "-I", "-m", "radicale", "--config", ""}
	for _, kv := range [][2]string{
		{"server-type", "cheroot"},
		{"server-hosts", "127.0.0.1:" + strconv.Itoa(calPort)},
		{"server-max-content-length", strconv.Itoa(calMaxUpload)},
		{"server-max-resource-size", strconv.Itoa(calMaxItem)},
		{"server-timeout", "120"},
		{"auth-type", "http_x_remote_user"},
		{"rights-type", "owner_only"},
		{"web-type", "none"},
		{"storage-filesystem-folder", filepath.Join(dir, "data")},
		// what it can work out again stays out of the backups
		{"storage-filesystem-cache-folder", filepath.Join(dir, "cache")},
		{"storage-use-cache-subfolder-for-item", "True"},
		{"storage-use-cache-subfolder-for-history", "True"},
		{"storage-use-cache-subfolder-for-synctoken", "True"},
		{"sharing-type", "files"},
		{"sharing-collection-by-map", "True"},
		{"sharing-permit-create-map", "true"},
		{"sharing-permit-properties-overlay", "True"},
		{"sharing-conversion-bday-summary-template", "[{fn}|{n:g} {n:f}|{nickname}]"},
		{"sharing-conversion-bday-description-template", ""},
		{"logging-level", "warning"},
	} {
		args = append(args, "--"+kv[0], kv[1])
	}
	return &AppDef{
		ID: calendarsApp, Name: "Calendars & contacts", Desc: "Your calendars, tasks and contacts, for your phone and other apps.",
		Port: calPort, OptIn: true, NoPage: true, Config: dir, Cmd: args, LogLine: calLogLine,
	}
}

// calLogLine reads Radicale's log lines: "[2026-12-24 21:27:31 +0000] [73/Thread-1] [WARNING] text".
var (
	reCalLog     = regexp.MustCompile(`^\[[^\]]*\] \[[^\]]*\] \[([A-Z]+)\] (.*)$`)
	reCalChatter = regexp.MustCompile(`^(Logging level set to|Storage .*creating now$|[A-Z]+ response status for .*: 4\d\d )`)
)

func calLogLine(s string) (string, string) {
	m := reCalLog.FindStringSubmatch(s)
	if m == nil {
		return guessLevel(s), trimTo(strings.TrimSpace(s), 400)
	}
	lvl := map[string]string{"WARNING": "warn", "ERROR": "error", "CRITICAL": "error"}[m[1]]
	switch {
	case reCalChatter.MatchString(m[2]): // its start, and refusals, which it also gives the reason of
		return "info", ""
	case strings.HasPrefix(m[2], "Precondition failed"): // two devices changed the same event
		lvl = "info"
	}
	return cmp.Or(lvl, "info"), trimTo(m[2], 400)
}

type Calendars struct {
	h     *Hub
	owner string // in Radicale: calOwner, or a person's (people.go)
	base  string // Radicale's address
	dir   string
	http  *http.Client
	proxy *httputil.ReverseProxy
	books sync.Map   // an address book's id -> calBook, for the page
	mu    sync.Mutex // one change of the shares at a time
	sw    sync.Mutex // one switch at a time
	hol   *Holidays
}

func newCalendars(h *Hub) *Calendars {
	c := &Calendars{h: h, owner: calOwner, base: "http://127.0.0.1:" + strconv.Itoa(calPort)}
	if h.main != nil {
		c.owner, c.base = "u-"+h.person, h.main.calendars.base
	}
	c.hol = newHolidays(c)
	tr := &http.Transport{MaxConnsPerHost: 8, MaxIdleConnsPerHost: 4, IdleConnTimeout: 5 * time.Second}
	c.http = &http.Client{Transport: tr}
	if p := c.app(); p != nil {
		c.dir = p.def.Config
		if h.main == nil && h.store.Get().Calendars.On && !p.def.Locked {
			p.def.on.Store(true)
			p.state = "stopped"
		}
	}
	c.proxy = &httputil.ReverseProxy{
		Transport: tr,
		Rewrite: func(pr *httputil.ProxyRequest) {
			u, _ := url.Parse(c.base)
			pr.SetURL(u)
			pr.Out.URL.Path, pr.Out.URL.RawPath = strings.TrimPrefix(pr.In.URL.Path, calPrefix), ""
			pr.Out.Host = pr.In.Host
			for k := range pr.Out.Header { // nobody names themselves
				if l := strings.ToLower(k); strings.HasPrefix(l, "x-") || strings.Contains(l, "remote") || l == "forwarded" || l == "cookie" || l == "authorization" {
					pr.Out.Header.Del(k)
				}
			}
			pr.Out.Header.Set("X-Remote-User", calUser(pr.In.Context()))
			pr.Out.Header.Set("X-Script-Name", calPrefix)
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			var big *http.MaxBytesError
			if errors.As(err, &big) {
				http.Error(w, "too big", http.StatusRequestEntityTooLarge)
				return
			}
			L.Once("proxy:"+calendarsApp, time.Minute, calendarsApp, "error", "not answering through the hub (%s): %v", r.Method, err)
			w.Header().Set("Retry-After", "60")
			http.Error(w, "The calendar server isn't answering. It may still be starting.", http.StatusServiceUnavailable)
		},
	}
	return c
}

// app is the calendar server, which is one for everybody.
func (c *Calendars) app() *Proc { return cmp.Or(c.h.main, c.h).apps.Get(calendarsApp) }

func (c *Calendars) Enabled() bool {
	p := c.app()
	return p != nil && p.def.On() && (c.h.main == nil || c.h.may(calendarsApp))
}

// Switch turns it on or off. The files stay.
func (c *Calendars) Switch(on bool) error {
	if err := c.h.store.Update(func(st *State) error { st.Calendars.On = on; return nil }); err != nil {
		return err
	}
	go c.Apply()
	return nil
}

// Apply starts or stops it, as the settings say now (they also come from a restored backup).
func (c *Calendars) Apply() {
	c.sw.Lock()
	defer c.sw.Unlock()
	c.h.apps.SetOn(calendarsApp, c.h.store.Get().Calendars.On)
}

// ---------- what devices reach ----------

type calUserKey struct{}

func calUser(ctx context.Context) string { u, _ := ctx.Value(calUserKey{}).(string); return u }

// calPlain is a password without the dashes it's shown with, as people type it.
func calPlain(s string) string {
	return strings.ToLower(strings.NewReplacer("-", "", " ", "").Replace(s))
}

// newCalPassword makes a password that's easy to type on a phone: 100 random bits, without
// letters and digits that look alike.
func newCalPassword() string {
	const abc = "abcdefghijkmnpqrstuvwxyz23456789"
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	var s strings.Builder
	for i, x := range b {
		if i > 0 && i%5 == 0 {
			s.WriteByte('-')
		}
		s.WriteByte(abc[x&31])
	}
	return s.String()
}

// device finds whose password it is. The name that comes with it doesn't matter: the password is
// random, and says who it is on its own.
func (c *Calendars) device(r *http.Request) (CalPassword, bool) {
	_, pw, ok := r.BasicAuth()
	if !ok || pw == "" {
		return CalPassword{}, false
	}
	hash := []byte(hashToken(calPlain(pw)))
	for _, p := range c.h.store.Get().Calendars.Passwords {
		if subtle.ConstantTimeCompare(hash, []byte(p.Hash)) == 1 {
			if time.Since(p.LastUsed) > 10*time.Minute {
				_ = c.h.store.Update(func(st *State) error {
					for i := range st.Calendars.Passwords {
						if st.Calendars.Passwords[i].ID == p.ID {
							st.Calendars.Passwords[i].LastUsed = time.Now()
						}
					}
					return nil
				})
			}
			p.owner = c.owner
			return p, true
		}
	}
	return CalPassword{}, false
}

// calMay says whether a device may ask this. Radicale checks the rest: whose calendar it is, and
// whether it may be changed. This keeps out Radicale's own pages (they start with a dot) and keeps
// someone else from making calendars of their own on this server.
func calMay(p CalPassword, method, path string) bool {
	rest, ok := strings.CutPrefix(path, calPrefix+"/")
	if !ok {
		return false
	}
	rest = strings.TrimSuffix(rest, "/")
	parts := strings.Split(rest, "/")
	for _, s := range parts {
		if strings.HasPrefix(s, ".") || s == "" && rest != "" {
			return false
		}
	}
	reads := slices.Contains([]string{"GET", "HEAD", "OPTIONS", "PROPFIND", "REPORT"}, method)
	if rest == "" {
		return reads
	}
	if parts[0] != p.user() || len(parts) > 3 {
		return false
	}
	switch {
	case reads:
		return true
	case len(parts) == 3:
		return method == "PUT" || method == "DELETE" || method == "MOVE"
	case len(parts) == 2 && p.Guest == "":
		return slices.Contains([]string{"PUT", "DELETE", "MKCOL", "MKCALENDAR", "PROPPATCH"}, method)
	}
	return false
}

func (c *Calendars) dav(w http.ResponseWriter, r *http.Request) {
	if !c.Enabled() {
		http.NotFound(w, r)
		return
	}
	p, ok := c.device(r)
	if !ok {
		if _, _, tried := r.BasicAuth(); tried {
			L.Once("calendars-refused:"+clientIP(r), time.Hour, calendarsApp, "warn", "wrong or removed password from %s (%s)", clientIP(r), deviceName(r))
		}
		w.Header().Set("WWW-Authenticate", `Basic realm="S71 Hub calendars and contacts", charset="UTF-8"`)
		http.Error(w, "This needs a password made in the hub, under Settings, Calendars & contacts.", http.StatusUnauthorized)
		return
	}
	if !calMay(p, r.Method, r.URL.Path) {
		http.Error(w, "not allowed", http.StatusForbidden)
		return
	}
	if d := r.Header.Get("Destination"); d != "" {
		// Radicale would compare the address with its own, which it doesn't know behind https.
		u, err := url.Parse(d)
		if err != nil || u.Host != "" && !strings.EqualFold(hostOnly(u.Host), hostOnly(r.Host)) || !calMay(p, r.Method, u.Path) {
			http.Error(w, "not allowed", http.StatusForbidden)
			return
		}
		r.Header.Set("Destination", (&url.URL{Path: u.Path}).EscapedPath())
	}
	if parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/"); r.Method == "DELETE" && len(parts) == 3 {
		// A whole calendar, deleted on the phone: as on the page, a copy is kept.
		if err := c.remove(r.Context(), parts[2]); err != nil {
			L.Warnf(calendarsApp, "%s couldn't delete a calendar: %v", p.Name, err)
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, calMaxUpload)
	c.proxy.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), calUserKey{}, p.user())))
}

// ---------- asking Radicale ----------

var errCalAway = errors.New("the calendar server isn't answering: it may still be starting. See its log")

// do asks Radicale something as user. The answer's body is at most calMaxUpload.
// head is more headers, as name, value, name, value.
func (c *Calendars) do(ctx context.Context, user, method, path, contentType string, body []byte, head ...string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+(&url.URL{Path: path}).EscapedPath(), bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("X-Remote-User", user)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for i := 0; i+1 < len(head); i += 2 {
		req.Header.Set(head[i], head[i+1])
	}
	if method == "PROPFIND" {
		req.Header.Set("Depth", "1")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return 0, nil, errCalAway
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 4*calMaxUpload))
	return res.StatusCode, b, err
}

// must is do for what should work.
func (c *Calendars) must(ctx context.Context, user, method, path, contentType string, body []byte, head ...string) ([]byte, error) {
	code, b, err := c.do(ctx, user, method, path, contentType, body, head...)
	if err == nil && code >= 300 {
		err = fmt.Errorf("the calendar server refused it (%d %s)", code, trimTo(strings.TrimSpace(string(b)), 200))
	}
	return b, err
}

// CalItem is a calendar or an address book.
type CalItem struct {
	ID        string            `json:"id"`
	Kind      string            `json:"kind"` // calendar | contacts
	Name      string            `json:"name"`
	Color     string            `json:"color"` // #rrggbb or ""
	Count     int               `json:"count"`
	Shares    map[string]string `json:"shares"`    // someone else's password -> r or rw
	Birthdays bool              `json:"birthdays"` // contacts: shown as a calendar too

	owner string // whose it is, in Radicale
}

func (i CalItem) ext() string {
	return map[string]string{"calendar": ".ics", "contacts": ".vcf"}[i.Kind]
}
func (i CalItem) path() string {
	return "/" + i.owner + "/" + i.ID + "/"
}

type calMultistatus struct {
	Responses []struct {
		Href  string `xml:"DAV: href"`
		Stats []struct {
			Status string `xml:"DAV: status"`
			Prop   struct {
				Type struct {
					Cal  *struct{} `xml:"urn:ietf:params:xml:ns:caldav calendar"`
					Book *struct{} `xml:"urn:ietf:params:xml:ns:carddav addressbook"`
				} `xml:"DAV: resourcetype"`
				Name      string `xml:"DAV: displayname"`
				CalColor  string `xml:"http://apple.com/ns/ical/ calendar-color"`
				BookColor string `xml:"http://inf-it.com/ns/ab/ addressbook-color"`
			} `xml:"DAV: prop"`
		} `xml:"DAV: propstat"`
	} `xml:"DAV: response"`
}

// calShare is one row of Radicale's own list of what's shared.
type calShare struct {
	PathOrToken, PathMapped, User, Permissions, Conversion string
}

func (c *Calendars) shares(ctx context.Context) ([]calShare, error) {
	b, err := c.must(ctx, c.owner, "POST", "/.sharing/v1/map/list", "application/json", []byte("{}"))
	if err != nil {
		return nil, err
	}
	var out struct{ Content []calShare }
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("the calendar server's list of shares can't be read: %w", err)
	}
	return out.Content, nil
}

var reColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}`)

// items lists the owner's calendars and address books.
func (c *Calendars) items(ctx context.Context) ([]CalItem, error) {
	b, err := c.must(ctx, c.owner, "PROPFIND", "/"+c.owner+"/", "application/xml", []byte(`<propfind xmlns="DAV:" xmlns:I="http://apple.com/ns/ical/" xmlns:B="http://inf-it.com/ns/ab/"><prop><resourcetype/><displayname/><I:calendar-color/><B:addressbook-color/></prop></propfind>`))
	if err != nil {
		return nil, err
	}
	var ms calMultistatus
	if err := xml.Unmarshal(b, &ms); err != nil {
		return nil, fmt.Errorf("the calendar server's list can't be read: %w", err)
	}
	shares, err := c.shares(ctx)
	if err != nil {
		return nil, err
	}
	guests := map[string]string{} // their name in Radicale -> the password's id
	for _, p := range c.h.store.Get().Calendars.Passwords {
		if p.Guest != "" {
			guests[p.Guest] = p.ID
		}
	}
	out := []CalItem{}
	for _, r := range ms.Responses {
		href, _ := url.PathUnescape(r.Href)
		id := strings.Trim(strings.TrimPrefix(href, "/"+c.owner+"/"), "/")
		if id == "" || strings.Contains(id, "/") || strings.HasPrefix(id, calHolidays) || slices.ContainsFunc(shares, func(s calShare) bool { return s.PathOrToken == "/"+c.owner+"/"+id+"/" }) {
			continue // the list itself, holidays, or birthdays, which belong to their address book
		}
		it := CalItem{ID: id, Shares: map[string]string{}, owner: c.owner}
		for _, st := range r.Stats {
			if !strings.Contains(st.Status, " 200") {
				continue
			}
			if st.Prop.Type.Cal != nil {
				it.Kind = "calendar"
			} else if st.Prop.Type.Book != nil {
				it.Kind = "contacts"
			}
			it.Name = cmp.Or(it.Name, strings.TrimSpace(st.Prop.Name))
			it.Color = cmp.Or(it.Color, reColor.FindString(st.Prop.CalColor), reColor.FindString(st.Prop.BookColor))
		}
		if it.Kind == "" {
			continue
		}
		if it.Name == c.owner+"/"+id { // what Radicale calls one without a name
			it.Name = map[string]string{"calendar": "Calendar", "contacts": "Contacts"}[it.Kind]
		}
		for _, s := range shares {
			if s.PathMapped != it.path() {
				continue
			}
			if s.Conversion == "bday" {
				it.Birthdays = true
			} else if g := guests[s.User]; g != "" {
				it.Shares[g] = s.Permissions
			}
		}
		it.Count = c.count(id)
		out = append(out, it)
	}
	slices.SortFunc(out, func(a, b CalItem) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

// count is the number of events, tasks or contacts. Each is a file.
func (c *Calendars) count(id string) int {
	n := 0
	list, _ := os.ReadDir(filepath.Join(c.dir, "data", "collection-root", c.owner, id))
	for _, f := range list {
		if !strings.HasPrefix(f.Name(), ".") {
			n++
		}
	}
	return n
}

var errNoCalendar = errors.New("no such calendar or address book")

func (c *Calendars) item(ctx context.Context, id string) (CalItem, error) {
	list, err := c.items(ctx)
	if err != nil {
		return CalItem{}, err
	}
	i := slices.IndexFunc(list, func(x CalItem) bool { return x.ID == id })
	if i < 0 {
		return CalItem{}, errNoCalendar
	}
	return list[i], nil
}

// calProps is the name and colour as XML.
func calProps(kind, name, color string) string {
	s := "<displayname>" + xmlText(name) + "</displayname>"
	if color = reColor.FindString(color); color != "" && kind == "calendar" {
		s += `<calendar-color xmlns="http://apple.com/ns/ical/">` + color + "ff</calendar-color>"
	} else if color != "" {
		s += `<addressbook-color xmlns="http://inf-it.com/ns/ab/">` + color + "ff</addressbook-color>"
	}
	return s
}

func calName(s string) (string, error) {
	s = strings.Join(strings.Fields(s), " ")
	if s == "" || len([]rune(s)) > 80 {
		return "", errors.New("give it a name of 1 to 80 characters")
	}
	return s, nil
}

func (c *Calendars) create(ctx context.Context, kind, name, color string) (CalItem, error) {
	it := CalItem{ID: randHex(8), Kind: kind, Name: name, Color: reColor.FindString(color), owner: c.owner}
	typ := map[string]string{"calendar": `<calendar xmlns="urn:ietf:params:xml:ns:caldav"/>`, "contacts": `<addressbook xmlns="urn:ietf:params:xml:ns:carddav"/>`}[kind]
	if typ == "" {
		return it, errors.New("choose a calendar or an address book")
	}
	_, err := c.must(ctx, c.owner, "MKCOL", it.path(), "application/xml", []byte(`<mkcol xmlns="DAV:"><set><prop><resourcetype><collection/>`+typ+`</resourcetype>`+calProps(kind, name, color)+`</prop></set></mkcol>`))
	return it, err
}

func (c *Calendars) rename(ctx context.Context, it CalItem, name, color string) error {
	_, err := c.must(ctx, c.owner, "PROPPATCH", it.path(), "application/xml", []byte(`<propertyupdate xmlns="DAV:"><set><prop>`+calProps(it.Kind, name, color)+`</prop></set></propertyupdate>`))
	return err
}

// remove deletes a calendar or address book, after putting a copy aside.
func (c *Calendars) remove(ctx context.Context, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	it, err := c.item(ctx, id)
	if err != nil {
		return err
	}
	b, err := c.must(ctx, c.owner, "GET", it.path(), "", nil)
	if err != nil {
		return err
	}
	if it.Count > 0 {
		if err := c.keep(it, b); err != nil {
			return fmt.Errorf("not deleted, as no copy could be kept: %w", err)
		}
	}
	shares, err := c.shares(ctx)
	if err != nil {
		return err
	}
	for _, s := range shares { // Radicale doesn't delete one that's still shared
		if s.PathMapped == it.path() {
			if err := c.unshare(ctx, s); err != nil {
				return err
			}
		}
	}
	_, err = c.must(ctx, c.owner, "DELETE", it.path(), "", nil)
	return err
}

// ---------- sharing ----------

func (c *Calendars) unshare(ctx context.Context, s calShare) error {
	b, _ := json.Marshal(map[string]any{"PathOrToken": s.PathOrToken})
	_, err := c.must(ctx, c.owner, "POST", "/.sharing/v1/map/delete", "application/json", b)
	return err
}

// share shows it to user at path. rights: r or rw.
func (c *Calendars) share(ctx context.Context, it CalItem, user, path, rights, conversion, name string) error {
	in := map[string]any{"PathOrToken": path, "PathMapped": it.path(), "User": user, "Permissions": rights, "Enabled": true, "Hidden": false}
	if conversion != "" {
		in["Conversion"], in["Properties"] = conversion, map[string]string{"D:displayname": name}
	}
	b, _ := json.Marshal(in)
	if _, err := c.must(ctx, c.owner, "POST", "/.sharing/v1/map/create", "application/json", b); err != nil {
		return err
	}
	// the one it's for has to say yes too
	b, _ = json.Marshal(map[string]any{"PathOrToken": path, "Enabled": true, "Hidden": false})
	_, err := c.must(ctx, user, "POST", "/.sharing/v1/map/update", "application/json", b)
	return err
}

// setShares makes what someone else sees exactly want: a calendar's id -> r or rw.
func (c *Calendars) setShares(ctx context.Context, guest string, want map[string]string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	list, err := c.items(ctx)
	if err != nil {
		return err
	}
	for id, rights := range want {
		if !slices.ContainsFunc(list, func(x CalItem) bool { return x.ID == id }) {
			return errNoCalendar
		}
		if rights != "r" && rights != "rw" {
			return errors.New("choose looking or changing")
		}
	}
	have, err := c.shares(ctx)
	if err != nil {
		return err
	}
	for _, it := range list {
		i := slices.IndexFunc(have, func(s calShare) bool { return s.User == guest && s.PathMapped == it.path() })
		if i >= 0 && have[i].Permissions == want[it.ID] {
			continue
		}
		if i >= 0 {
			if err := c.unshare(ctx, have[i]); err != nil {
				return err
			}
		}
		if want[it.ID] != "" {
			if err := c.share(ctx, it, guest, "/"+guest+"/"+it.ID+"/", want[it.ID], "", ""); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *Calendars) setBirthdays(ctx context.Context, id string, on bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	it, err := c.item(ctx, id)
	if err != nil || it.Birthdays == on {
		return err
	}
	if it.Kind != "contacts" {
		return errors.New("only contacts have birthdays")
	}
	path := "/" + c.owner + "/birthdays-" + it.ID + "/"
	if !on {
		return c.unshare(ctx, calShare{PathOrToken: path})
	}
	return c.share(ctx, it, c.owner, path, "r", "bday", "Birthdays: "+it.Name)
}

// ---------- deleted ones ----------

type calDeleted struct {
	File string    `json:"file"`
	Kind string    `json:"kind"`
	Name string    `json:"name"`
	At   time.Time `json:"at"`
}

func (c *Calendars) keptDir() string {
	if c.h.main != nil {
		return filepath.Join(c.dir, "people", c.owner, "deleted")
	}
	return filepath.Join(c.dir, "deleted")
}

var reNotInFile = regexp.MustCompile(`[/\\:*?"<>|\x00-\x1f]+`)

const calKeptStamp = "20060102-150405"

func (c *Calendars) keep(it CalItem, b []byte) error {
	if err := os.MkdirAll(c.keptDir(), 0o755); err != nil {
		return err
	}
	name := time.Now().Format(calKeptStamp) + " " + reNotInFile.ReplaceAllString(it.Name, " ") + it.ext()
	return os.WriteFile(filepath.Join(c.keptDir(), name), b, 0o600)
}

// kept lists the deleted ones, newest first, and throws away what's older than 30 days.
func (c *Calendars) kept() []calDeleted {
	out := []calDeleted{}
	list, _ := os.ReadDir(c.keptDir())
	for _, f := range list {
		ext := filepath.Ext(f.Name())
		stamp, name, ok := strings.Cut(strings.TrimSuffix(f.Name(), ext), " ")
		at, err := time.ParseInLocation(calKeptStamp, stamp, time.Local)
		if !ok || err != nil || ext != ".ics" && ext != ".vcf" {
			continue // not one of ours
		}
		if time.Since(at) > calKeepDelete {
			_ = os.Remove(filepath.Join(c.keptDir(), f.Name()))
			continue
		}
		out = append(out, calDeleted{File: f.Name(), Kind: map[string]string{".ics": "calendar", ".vcf": "contacts"}[ext], Name: name, At: at})
	}
	slices.Reverse(out)
	return out
}

// ---------- the page ----------

func (c *Calendars) view(r *http.Request) map[string]any {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	p := c.app()
	p.mu.Lock()
	state := p.state
	p.mu.Unlock()
	origin := c.h.dialdeck.origin(r)
	out := map[string]any{"on": c.Enabled(), "locked": p.def.Locked, "state": state, "url": origin + calPrefix + "/", "open": !strings.HasPrefix(origin, "https://"),
		"user": c.h.cfg.User, "items": []CalItem{}, "deleted": c.kept(), "devices": c.passwords()}
	if c.Enabled() && state == "running" {
		items, err := c.items(ctx)
		if err != nil {
			out["error"] = err.Error()
		} else {
			out["items"] = items
		}
	}
	return out
}

func (c *Calendars) passwords() []map[string]any {
	out := []map[string]any{}
	for _, p := range c.h.store.Get().Calendars.Passwords {
		m := map[string]any{"id": p.ID, "name": p.Name, "guest": p.Guest != "", "created": p.Created}
		if !p.LastUsed.IsZero() {
			m["lastUsed"] = p.LastUsed
		}
		out = append(out, m)
	}
	return out
}

// setupLink opens DAVx5 on the phone with everything filled in. It understands davx5:// (https) and
// caldav:// (http): LoginActivity in github.com/bitfireAT/davx5-ose.
func setupLink(origin, user, password string) string {
	u, err := url.Parse(origin)
	if err != nil {
		return ""
	}
	u.Scheme = map[string]string{"https": "davx5"}[u.Scheme]
	u.Scheme = cmp.Or(u.Scheme, "caldav")
	u.User = url.UserPassword(user, password)
	u.Path = calPrefix + "/"
	return u.String()
}

// browser wraps the calls of the hub's own pages: only for a signed-in browser, and only while the
// calendars are on. Without an answer of its own a call gives the settings page's view.
func (c *Calendars) browser(limit time.Duration, fn func(ctx context.Context, r *http.Request, s *Session) (any, error)) http.HandlerFunc {
	return c.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		if s.App {
			jsonErr(w, http.StatusForbidden, errAppCalendars)
			return
		}
		if !c.Enabled() {
			jsonErr(w, http.StatusConflict, errors.New("calendars and contacts are off: switch them on first"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), limit)
		defer cancel()
		out, err := fn(ctx, r, s)
		switch {
		case errors.Is(err, errNoCalendar), errors.Is(err, errNoDevice), errors.Is(err, errCalGone):
			jsonErr(w, http.StatusNotFound, err)
		case errors.Is(err, errCalChanged):
			jsonErr(w, http.StatusPreconditionFailed, err)
		case errors.Is(err, errCalAway):
			jsonErr(w, http.StatusBadGateway, err)
		case err != nil:
			jsonErr(w, http.StatusBadRequest, err)
		default:
			if out == nil {
				out = c.view(r)
			}
			writeJSON(w, http.StatusOK, out)
		}
	})
}

func (c *Calendars) routes(mux *http.ServeMux) {
	mux.HandleFunc(calPrefix+"/", c.dav)
	for _, k := range []string{"caldav", "carddav"} { // where clients look when they only know the name (RFC 6764)
		mux.HandleFunc("/.well-known/"+k, func(w http.ResponseWriter, r *http.Request) {
			if !c.Enabled() {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Location", calPrefix+"/")
			w.WriteHeader(http.StatusMovedPermanently)
		})
	}

	browser := c.browser
	c.pageRoutes(mux)
	c.hol.routes(mux)
	const quick = 30 * time.Second

	mux.HandleFunc("GET /api/calendars", c.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		if s.App {
			jsonErr(w, http.StatusForbidden, errAppCalendars)
			return
		}
		writeJSON(w, http.StatusOK, c.view(r))
	}))
	type itemIn struct{ Kind, Name, Color string }
	mux.HandleFunc("POST /api/calendars/items", browser(quick, func(ctx context.Context, r *http.Request, s *Session) (any, error) {
		var in itemIn
		if err := readJSON(r, &in); err != nil {
			return nil, err
		}
		name, err := calName(in.Name)
		if err != nil {
			return nil, err
		}
		_, err = c.create(ctx, in.Kind, name, in.Color)
		return nil, err
	}))
	mux.HandleFunc("PUT /api/calendars/items/{id}", browser(quick, func(ctx context.Context, r *http.Request, s *Session) (any, error) {
		var in itemIn
		if err := readJSON(r, &in); err != nil {
			return nil, err
		}
		name, err := calName(in.Name)
		if err != nil {
			return nil, err
		}
		it, err := c.item(ctx, r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return nil, c.rename(ctx, it, name, in.Color)
	}))
	mux.HandleFunc("PUT /api/calendars/items/{id}/birthdays", browser(quick, func(ctx context.Context, r *http.Request, s *Session) (any, error) {
		var in struct{ On bool }
		if err := readJSON(r, &in); err != nil {
			return nil, err
		}
		return nil, c.setBirthdays(ctx, r.PathValue("id"), in.On)
	}))
	mux.HandleFunc("DELETE /api/calendars/items/{id}", browser(2*time.Minute, func(ctx context.Context, r *http.Request, s *Session) (any, error) {
		err := c.remove(ctx, r.PathValue("id"))
		if err == nil {
			L.Infof(calendarsApp, "%s deleted a calendar or address book: a copy is kept for 30 days", who(s))
		}
		return nil, err
	}))
	mux.HandleFunc("GET /api/calendars/items/{id}/file", c.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		if s.App {
			jsonErr(w, http.StatusForbidden, errAppCalendars)
			return
		}
		it, err := c.item(r.Context(), r.PathValue("id"))
		var b []byte
		if err == nil {
			b, err = c.must(r.Context(), c.owner, "GET", it.path(), "", nil)
		}
		if err != nil {
			jsonErr(w, http.StatusBadGateway, err)
			return
		}
		w.Header().Set("Content-Type", map[string]string{"calendar": "text/calendar; charset=utf-8", "contacts": "text/vcard; charset=utf-8"}[it.Kind])
		w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(reNotInFile.ReplaceAllString(it.Name, " ")+it.ext()))
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(b)
	}))
	mux.HandleFunc("POST /api/calendars/import", browser(10*time.Minute, func(ctx context.Context, r *http.Request, s *Session) (any, error) {
		b, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, calMaxUpload))
		if err != nil {
			return nil, errors.New("the file didn't arrive whole, or it's over 100 MB")
		}
		res, err := c.bringIn(ctx, b, r.URL.Query().Get("name"))
		if err == nil {
			c.firstRead(res.ID)
			L.Infof(calendarsApp, "%s brought in a file: %d of %d entries", who(s), res.Done, res.Total)
		}
		return res, err
	}))
	mux.HandleFunc("POST /api/calendars/deleted/{file}/restore", browser(10*time.Minute, func(ctx context.Context, r *http.Request, s *Session) (any, error) {
		for _, d := range c.kept() { // only a name from the list, so never a path
			if d.File != r.PathValue("file") {
				continue
			}
			b, err := os.ReadFile(filepath.Join(c.keptDir(), d.File))
			if err != nil {
				return nil, err
			}
			res, err := c.bringIn(ctx, b, d.Name)
			if err == nil {
				c.firstRead(res.ID)
			}
			if err == nil && res.Done == res.Total {
				_ = os.Remove(filepath.Join(c.keptDir(), d.File))
			}
			return res, err
		}
		return nil, errNoCalendar
	}))

	mux.HandleFunc("POST /api/calendars/devices", browser(quick, func(ctx context.Context, r *http.Request, s *Session) (any, error) {
		var in struct {
			Name   string
			Guest  bool
			Shares map[string]string
		}
		if err := readJSON(r, &in); err != nil {
			return nil, err
		}
		name, err := calName(in.Name)
		if err != nil {
			return nil, err
		}
		if in.Guest && len(in.Shares) == 0 {
			return nil, errors.New("pick at least one calendar for them")
		}
		if len(c.h.store.Get().Calendars.Passwords) >= 50 {
			return nil, errors.New("that's 50 passwords: remove one first")
		}
		pw := newCalPassword()
		p := CalPassword{DeviceToken: DeviceToken{ID: randHex(6), Name: name, Hash: hashToken(calPlain(pw)), Created: time.Now()}}
		if in.Guest {
			p.Guest = "guest-" + p.ID
			if err := c.setShares(ctx, p.Guest, in.Shares); err != nil {
				return nil, err
			}
		}
		if err := c.h.store.Update(func(st *State) error {
			st.Calendars.Passwords = append(st.Calendars.Passwords, p)
			return nil
		}); err != nil {
			return nil, err
		}
		L.Infof(calendarsApp, "%s made a password for %s", who(s), name)
		user := c.h.cfg.User
		if in.Guest {
			user = "guest" // the hub's own name is nobody else's business
		}
		origin := c.h.dialdeck.origin(r)
		out := map[string]any{"id": p.ID, "url": origin + calPrefix + "/", "user": user, "password": pw, "link": setupLink(origin, user, pw)}
		if q, err := qrMake(out["link"].(string)); err == nil {
			out["qr"] = string(qrSVG(q))
		}
		return out, nil
	}))
	mux.HandleFunc("PUT /api/calendars/devices/{id}", browser(quick, func(ctx context.Context, r *http.Request, s *Session) (any, error) {
		var in struct{ Shares map[string]string }
		if err := readJSON(r, &in); err != nil {
			return nil, err
		}
		p, err := c.password(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		if p.Guest == "" {
			return nil, errors.New("your own devices see everything")
		}
		return nil, c.setShares(ctx, p.Guest, in.Shares)
	}))
	mux.HandleFunc("DELETE /api/calendars/devices/{id}", browser(quick, func(ctx context.Context, r *http.Request, s *Session) (any, error) {
		p, err := c.password(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		// First the password: whatever happens next, it no longer opens anything.
		if err := c.h.store.Update(func(st *State) error {
			st.Calendars.Passwords = slices.DeleteFunc(st.Calendars.Passwords, func(x CalPassword) bool { return x.ID == p.ID })
			return nil
		}); err != nil {
			return nil, err
		}
		L.Infof(calendarsApp, "%s removed the password of %s", who(s), p.Name)
		if p.Guest != "" {
			if err := c.setShares(ctx, p.Guest, nil); err != nil {
				L.Warnf(calendarsApp, "what was shared with %s is still listed: %v", p.Name, err)
			}
			_, _, _ = c.do(ctx, p.Guest, "DELETE", "/"+p.Guest+"/", "", nil) // their empty folder
		}
		return nil, nil
	}))
}

var (
	errNoDevice     = errors.New("no such device")
	errAppCalendars = errors.New("the calendars' settings only work in a browser signed in to the hub, not for apps")
)

func (c *Calendars) password(id string) (CalPassword, error) {
	for _, p := range c.h.store.Get().Calendars.Passwords {
		if p.ID == id {
			return p, nil
		}
	}
	return CalPassword{}, errNoDevice
}
