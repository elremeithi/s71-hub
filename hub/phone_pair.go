package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"
	"sync"
	"time"
)

// A QR is a one-time invitation to request access. It never authenticates the scanner.
type phonePairs struct {
	sync.Mutex
	pending map[string]*phonePair
}
type phonePair struct {
	account                                          *Hub
	session, host, invite, ticket, device, ip, match string
	grants                                           []string
	until                                            time.Time
	approved                                         bool
}

var phoneOptions = []string{"clipboard", "settings", "sms", "timeline", "places", "apps", "privacy", "share", "folders"}

func (h *Hub) phoneServices() []string {
	return slices.DeleteFunc(slices.Clone(phoneOptions), func(g string) bool {
		switch g {
		case "folders":
			return !h.appOn("shelf")
		case "apps":
			return h.main != nil
		case "privacy":
			return !h.serviceOn(phonePrivacy)
		case "places":
			return !h.serviceOn(placesApp)
		case "timeline", "sms":
			return !h.serviceOn(g)
		case "clipboard":
			return h.main != nil && !h.may(clipApp)
		case "share":
			return h.main != nil && !h.appOn("shelf") && !h.appOn("flowchat") && !h.serviceOn(documentsApp)
		}
		return false
	})
}

func validPhoneGrants(grants, options []string) bool {
	if len(grants) == 0 || len(grants) > len(options) {
		return false
	}
	for i, g := range grants {
		if !slices.Contains(options, g) || slices.Contains(grants[:i], g) {
			return false
		}
	}
	return true
}

func (s *Session) phoneAllows(p string) bool {
	if len(s.PhoneGrants) == 0 {
		return true // existing app sessions
	}
	switch {
	case p == "/api/app/logout":
		return true
	case p == "/api/phone-sync":
		return slices.Contains(s.PhoneGrants, "settings")
	case p == "/api/sms/sync":
		return slices.Contains(s.PhoneGrants, "sms")
	case strings.HasPrefix(p, "/api/timeline/"):
		return slices.Contains(s.PhoneGrants, "timeline")
	case strings.HasPrefix(p, "/api/places"):
		return slices.Contains(s.PhoneGrants, "places")
	case strings.HasPrefix(p, "/api/phoneapps"):
		return slices.Contains(s.PhoneGrants, "apps")
	case p == "/api/phoneprivacy":
		return slices.Contains(s.PhoneGrants, "privacy")
	case strings.HasPrefix(p, "/api/share/"), p == "/api/documents":
		return slices.Contains(s.PhoneGrants, "share")
	case strings.HasPrefix(p, "/api/pieces/"):
		return slices.Contains(s.PhoneGrants, "apps") || slices.Contains(s.PhoneGrants, "share") || slices.Contains(s.PhoneGrants, "places") || slices.Contains(s.PhoneGrants, "clipboard")
	case strings.HasPrefix(p, "/api/clip"), strings.HasPrefix(p, "/api/approvals"), p == "/api/app/unlock-key", strings.HasPrefix(p, "/api/login/requests"), p == "/api/notices", strings.HasPrefix(p, "/api/wake"):
		return slices.Contains(s.PhoneGrants, "clipboard")
	}
	return false
}

// A separate revocable credential only for the phone's folder protocol.
func folderCall(r *http.Request) bool {
	p := r.URL.Path
	if !strings.HasPrefix(p, "/app/shelf/") || path.Clean(p) != p || strings.Contains(p, "\\") || r.URL.RawPath != "" && strings.Contains(strings.ToLower(r.URL.RawPath), "%2f") {
		return false
	}
	p = strings.TrimPrefix(p, "/app/shelf")
	if strings.HasPrefix(p, "/api/pieces/") {
		return isHTTPS(r) && appMay(&http.Request{Method: r.Method, URL: &url.URL{Path: p}})
	}
	switch r.Method {
	case "GET":
		return p == "/api/me" || p == "/api/ls" || p == "/api/sync/tree" || p == "/api/sync/hash" || p == "/api/sync/upload" || strings.HasPrefix(p, "/files/")
	case "PUT":
		return p == "/api/sync/upload"
	case "POST":
		return p == "/api/sync/mkdir" || p == "/api/sync/delete"
	}
	return false
}

func (p *phonePair) live() bool {
	h := p.account
	if h.main != nil {
		o := h.main.people.byID(h.person)
		if o == nil || o.Hub != h {
			return false
		}
	}
	return slices.ContainsFunc(h.auth.List(), func(s Session) bool { return !s.App && s.ID == p.session && time.Since(s.Seen) <= s.ttl() })
}

func (h *Hub) issuePhone(w http.ResponseWriter, r *http.Request, p *phonePair, web bool) {
	if !p.live() || !validPhoneGrants(p.grants, h.phoneServices()) {
		jsonErr(w, 403, errors.New("the approving session ended"))
		return
	}
	held, ask, away := h.approvals.SignIn(r, p.device, true)
	if held != nil {
		jsonErr(w, 403, errors.New("approve the security prompt on your enrolled phone, then pair again"))
		return
	}
	// Only the QR flow needs a fresh web cookie. Never let a caller replace another session.
	if web {
		r.Header.Del("Cookie")
		h.auth.NewSessionVia(w, r, "device")
	}
	tok, s := h.auth.newPhoneToken(r, p.device, "android", p.grants, false)
	out := map[string]any{"token": tok, "user": h.cfg.User, "grants": p.grants, "device": s.Device}
	if slices.Contains(p.grants, "folders") && h.appOn("shelf") {
		folder, _ := h.auth.newPhoneToken(r, "Folders · "+p.device, "android", nil, true)
		out["folders"] = "rpf." + folder
	}
	if ask {
		h.approvals.Signed(s.ID, s.Device, s.IP, away)
	}
	h.record(SignInRecord{Method: "app", OK: true, Device: s.Device, IP: s.IP, Where: h.where(r), Note: "Paired Android phone"})
	writeJSON(w, 200, out)
}

func (h *Hub) phonePairRoutes(mux *http.ServeMux) {
	pairs := &h.top().pairing
	// The approving browser may be an owner or a family member. Access is confined
	// to the session that opened the wizard and that person's service permissions.
	mux.HandleFunc("POST /api/phone-pair", h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
		var in struct {
			Action, ID, Device, Code string
			Grants                   []string
		}
		w.Header().Set("Cache-Control", "no-store")
		if s.App || !isHTTPS(r) {
			jsonErr(w, 403, errors.New("pair phones from a signed-in HTTPS page"))
			return
		}
		if readJSON(r, &in) != nil {
			jsonErr(w, 400, errors.New("invalid pairing request"))
			return
		}
		if in.Action == "options" {
			writeJSON(w, 200, map[string]any{"grants": h.phoneServices(), "user": h.cfg.User})
			return
		}
		if in.Action == "start" || in.Action == "local" {
			if !s.Trusted && (s.Verified.IsZero() || time.Since(s.Verified) > 10*time.Minute) {
				if in.Code == "" {
					writeJSON(w, 200, map[string]any{"verify": h.codeKind()})
					return
				}
				if err := h.checkCode(r, in.Code); err != nil {
					jsonErr(w, 403, err)
					return
				}
			}
			if !validPhoneGrants(in.Grants, h.phoneServices()) {
				jsonErr(w, 400, errors.New("choose phone services"))
				return
			}
			p := &phonePair{account: h, session: s.ID, host: r.Host, grants: in.Grants, until: time.Now().Add(loginReqTTL)}
			if in.Action == "local" {
				p.device = apkLine(in.Device, 60)
				if p.device == "" {
					jsonErr(w, 400, errors.New("name the phone"))
					return
				}
				h.issuePhone(w, r, p, false)
				return
			}
			id := randHex(16)
			p.invite = randHex(32)
			// Compact JSON keeps the individual modules large enough on a narrow display.
			payload, err := json.Marshal(map[string]any{"raidpilot": 1, "origin": "https://" + r.Host, "id": id, "invite": p.invite, "services": p.grants})
			if err != nil {
				jsonErr(w, 400, err)
				return
			}
			q, err := qrMake(string(payload))
			if err != nil {
				jsonErr(w, 400, err)
				return
			}
			pairs.Lock()
			if pairs.pending == nil {
				pairs.pending = make(map[string]*phonePair)
			}
			for k, old := range pairs.pending {
				if old.session == s.ID || time.Now().After(old.until) {
					delete(pairs.pending, k)
				}
			}
			if len(pairs.pending) >= 64 {
				pairs.Unlock()
				jsonErr(w, 429, errors.New("too many pairing requests"))
				return
			}
			pairs.pending[id] = p
			pairs.Unlock()
			time.AfterFunc(loginReqTTL, func() {
				pairs.Lock()
				delete(pairs.pending, id)
				pairs.Unlock()
			})
			writeJSON(w, 200, map[string]any{"id": id, "qr": string(qrSVG(q)), "until": p.until.UnixMilli()})
			return
		}
		pairs.Lock()
		defer pairs.Unlock()
		p := pairs.pending[in.ID]
		if p == nil || p.account != h || p.session != s.ID || p.host != r.Host || !time.Now().Before(p.until) {
			jsonErr(w, 410, errors.New("pairing ended"))
			return
		}
		switch in.Action {
		case "status":
		case "cancel":
			delete(pairs.pending, in.ID)
		case "approve":
			if p.ticket == "" || p.approved {
				jsonErr(w, 409, errors.New("no phone waiting"))
				return
			}
			p.approved = true
		default:
			jsonErr(w, 400, errors.New("unknown pairing action"))
			return
		}
		writeJSON(w, 200, map[string]any{"device": p.device, "ip": p.ip, "match": p.match, "approved": p.approved})
	}))
	if h.main != nil {
		return
	}
	mux.HandleFunc("POST /api/phone-claim", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var in struct{ ID, Invite, Ticket, Device string }
		if !isHTTPS(r) || r.Header.Get("X-S71") != "1" || readJSON(r, &in) != nil {
			jsonErr(w, 400, errors.New("open an HTTPS pairing request"))
			return
		}
		pairs.Lock()
		p := pairs.pending[in.ID]
		if p == nil || !strings.EqualFold(p.host, r.Host) || !time.Now().Before(p.until) {
			pairs.Unlock()
			jsonErr(w, 410, errors.New("expired pairing code"))
			return
		}
		if p.invite != "" && in.Invite == p.invite && in.Ticket == "" && apkLine(in.Device, 60) != "" {
			p.invite = ""
			p.device, p.ip, p.match, p.ticket = apkLine(in.Device, 60), clientIP(r), randHex(3), randHex(32)
			result := map[string]any{"ticket": p.ticket, "match": p.match, "grants": p.grants}
			pairs.Unlock()
			writeJSON(w, 200, result)
			return
		}
		if p.ticket == "" || p.ticket != in.Ticket {
			pairs.Unlock()
			jsonErr(w, 403, errors.New("invalid or already scanned code"))
			return
		}
		if !p.approved {
			pairs.Unlock()
			writeJSON(w, 200, map[string]bool{"waiting": true})
			return
		}
		delete(pairs.pending, in.ID)
		pairs.Unlock()
		p.account.issuePhone(w, r, p, true)
	})
}
