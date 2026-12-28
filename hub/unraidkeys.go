package main

// Unraid API keys. One key (UNRAID_API_KEY) can do everything, or the work is split over two, so a
// leaked one does less harm:
//
//   - UNRAID_API_KEY reads: Dashboard, the public page, logs, the assistant's questions.
//   - UNRAID_ACTION_API_KEY, if set, makes the changes: starting and stopping, alerts, plugins.
//
// The keys stay on the server. The card in Settings says what each may do, asking Unraid with the
// key itself, and names what's missing and what's more than the hub uses.

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
)

// unraidKeyFor picks the key for a query: anything that isn't a plain read takes the one for changes.
func (g *Guard) unraidKeyFor(query string) string {
	q := strings.TrimSpace(query)
	if g.actKey != "" && !strings.HasPrefix(q, "query") && !strings.HasPrefix(q, "{") {
		return g.actKey
	}
	return g.key
}

// unraidArea is a part of Unraid as its keys see it, and what the hub does there.
type unraidArea struct {
	Res, Name string
	Read      bool   // the hub and Dashboard show it
	Change    string // the changes they make ("" = none), as the letters of unraidRights
	What      string // what those are for
	Optional  bool   // only for a part you may not use
}

var unraidAreas = []unraidArea{
	{Res: "DOCKER", Name: "Containers", Read: true, Change: "ud", What: "start, stop, update and remove containers"},
	{Res: "VMS", Name: "Virtual machines", Read: true, Change: "u", What: "start and stop VMs"},
	{Res: "ARRAY", Name: "Array and parity", Read: true, Change: "u", What: "start and stop the array, and parity checks"},
	{Res: "NOTIFICATIONS", Name: "Notifications", Read: true, Change: "cud", What: "send alerts, and archive or delete notifications"},
	{Res: "INFO", Name: "System and load", Read: true},
	{Res: "DISK", Name: "Disks", Read: true},
	{Res: "SHARE", Name: "Shares", Read: true},
	{Res: "LOGS", Name: "Logs", Read: true},
	{Res: "SERVERS", Name: "Server name and address", Read: true},
	{Res: "VARS", Name: "Server settings and SSH", Read: true, Change: "u", What: "change the SSH settings", Optional: true},
	{Res: "CONFIG", Name: "Plugins and UPS", Read: true, Change: "u", What: "install plugins and change the UPS settings", Optional: true},
	{Res: "API_KEY", Name: "API keys", Change: "r", What: "list the API keys", Optional: true},
}

// unraidRights is what a key may do: resource -> letters out of "crud". "*" is every resource.
type unraidRights map[string]string

func (r unraidRights) may(res string, c rune) bool {
	return strings.ContainsRune(r[res], c) || strings.ContainsRune(r["*"], c)
}

func (r unraidRights) add(res, letters string) {
	for _, c := range letters {
		if !strings.ContainsRune(r[res], c) {
			r[res] += string(c)
		}
	}
}

type unraidPerm struct {
	Resource string   `json:"resource"`
	Actions  []string `json:"actions"`
}

// unraidRightsOf works out a key's rights from its roles and permissions, as Unraid does
// (api/src/unraid-api/auth/casbin/policy.ts in github.com/unraid/api): the role Viewer reads
// everything but the API keys, and Admin may do everything.
func unraidRightsOf(roles []string, perms []unraidPerm) unraidRights {
	r := unraidRights{}
	for _, role := range roles {
		switch strings.ToUpper(role) {
		case "ADMIN":
			r.add("*", "crud")
		case "VIEWER", "CONNECT":
			for _, a := range unraidAreas {
				if a.Res != "API_KEY" {
					r.add(a.Res, "r")
				}
			}
			if strings.EqualFold(role, "CONNECT") {
				r.add("CONNECT__REMOTE_ACCESS", "u")
			}
		}
	}
	for _, p := range perms {
		for _, a := range p.Actions {
			verb, whose, _ := strings.Cut(strings.ReplaceAll(strings.ToUpper(a), ":", "_"), "_")
			if whose != "" && whose != "ANY" {
				continue // Unraid asks for "any" everywhere, so "own" opens nothing
			}
			if verb == "*" {
				r.add(p.Resource, "crud")
			} else if verb == "CREATE" || verb == "READ" || verb == "UPDATE" || verb == "DELETE" {
				r.add(p.Resource, strings.ToLower(verb[:1]))
			}
		}
	}
	return r
}

type unraidKeyArea struct {
	Name   string `json:"name"`
	Read   bool   `json:"read"`
	Change bool   `json:"change"`
}

// unraidKeyView is one key as the Settings card shows it. The key itself is never in it.
type unraidKeyView struct {
	Setting string          `json:"setting"`
	Use     string          `json:"use"` // all | read | change
	Name    string          `json:"name,omitempty"`
	Level   string          `json:"level,omitempty"` // read | change | admin
	Areas   []unraidKeyArea `json:"areas,omitempty"`
	More    []string        `json:"more"`    // rights the hub doesn't use
	Missing []string        `json:"missing"` // what won't work with this key
	Extra   []string        `json:"extra"`   // optional things this key can't do
	Root    bool            `json:"root"`    // it may install plugins, which run as root
	Error   string          `json:"error,omitempty"`
}

// judge says how a key's rights compare with what it's used for.
func (v *unraidKeyView) judge(r unraidRights) {
	v.Areas, v.More, v.Missing, v.Extra = nil, []string{}, []string{}, []string{}
	reads, changes := v.Use != "change", v.Use != "read"
	v.Level = "read"
	for _, a := range unraidAreas {
		x := unraidKeyArea{Name: a.Name, Read: r.may(a.Res, 'r'), Change: r.may(a.Res, 'c') || r.may(a.Res, 'u') || r.may(a.Res, 'd')}
		v.Areas = append(v.Areas, x)
		if x.Change {
			v.Level = "change"
		}
		if reads && a.Read && !x.Read {
			v.Missing = append(v.Missing, "show "+midSentence(a.Name))
		}
		if changes && a.Change != "" && strings.ContainsFunc(a.Change, func(c rune) bool { return !r.may(a.Res, c) }) {
			if a.Optional {
				v.Extra = append(v.Extra, a.What)
			} else {
				v.Missing = append(v.Missing, a.What)
			}
		}
		if x.Change && (!changes || a.Change == "" || a.Change == "r") {
			v.More = append(v.More, "change "+midSentence(a.Name))
		}
	}
	for res, letters := range r {
		known := slices.ContainsFunc(unraidAreas, func(a unraidArea) bool { return a.Res == res })
		if !known && strings.ContainsAny(letters, "cud") {
			v.Level = "change"
			if res != "*" {
				v.More = append(v.More, "change "+strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(res, "__", " "), "_", " ")))
			}
		}
	}
	slices.Sort(v.More)
	v.Root = r.may("CONFIG", 'u')
	if r.may("*", 'u') {
		v.Level, v.More = "admin", []string{"do everything on the server, even make new keys with every right"}
	}
}

// midSentence is a name as it reads inside a sentence: "Containers" -> "containers", "API keys" as it is.
func midSentence(s string) string {
	if len(s) > 1 && s[1] >= 'A' && s[1] <= 'Z' {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// unraidKey asks Unraid what a key may do.
func (h *Hub) unraidKey(ctx context.Context, setting, use, key string) unraidKeyView {
	v := unraidKeyView{Setting: setting, Use: use, More: []string{}, Missing: []string{}, Extra: []string{}}
	var out struct {
		Me *struct {
			Name        string
			Roles       []string
			Permissions []unraidPerm
		}
	}
	err := h.unraidWith(ctx, key, `query { me { name roles permissions { resource actions } } }`, nil, &out)
	if err != nil || out.Me == nil {
		v.Error = "Unraid gave no answer about this key"
		if err != nil {
			v.Error = err.Error()
		}
		if strings.Contains(strings.ToLower(v.Error), "forbidden") {
			v.Error = "This key may not read its own rights. Give it the permission Me: read in Unraid to see them here."
		}
		return v
	}
	v.Name = out.Me.Name
	v.judge(unraidRightsOf(out.Me.Roles, out.Me.Permissions))
	return v
}

func (h *Hub) unraidRoutes(mux *http.ServeMux) {
	browser := func(fn http.HandlerFunc) http.HandlerFunc {
		return h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
			if s.App {
				jsonErr(w, http.StatusForbidden, errors.New("apps can't see the Unraid settings: use the hub in a browser"))
				return
			}
			fn(w, r)
		})
	}
	mux.HandleFunc("GET /api/unraid/hub-updates", browser(h.imageUpdateSetting))
	mux.HandleFunc("PUT /api/unraid/hub-updates", browser(h.imageUpdateSetting))
	mux.HandleFunc("GET /api/unraid/web", browser(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, h.unraidPages(r)) // unraidweb.go
	}))
	mux.HandleFunc("GET /api/unraid/keys", browser(func(w http.ResponseWriter, r *http.Request) {
		g := h.guard
		keys := []unraidKeyView{}
		if g.url != "" && g.key != "" {
			ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
			defer cancel()
			if g.actKey == "" {
				keys = append(keys, h.unraidKey(ctx, "UNRAID_API_KEY", "all", g.key))
			} else {
				keys = append(keys, h.unraidKey(ctx, "UNRAID_API_KEY", "read", g.key), h.unraidKey(ctx, "UNRAID_ACTION_API_KEY", "change", g.actKey))
			}
		}
		writeJSON(w, 200, map[string]any{"set": g.url != "" && g.key != "", "split": g.actKey != "", "same": g.actKey != "" && g.actKey == g.key, "keys": keys})
	}))
}
