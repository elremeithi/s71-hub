package main

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Where this server's containers answer, as Unraid knows it: for the Nginx page's "goes to" box, and
// so that nobody has to type the address of the hub's own companions (Fastmail, Thunderbird, the
// isolated browser).

type containerAt struct {
	Name    string `json:"name"`
	Running bool   `json:"running"`
	At      string `json:"at,omitempty"` // 192.168.1.10:8193, or with http:// in front when Unraid says so
}

// containersAt asks Unraid for all containers and where each answers. home is the server's address, for
// containers of which Unraid only says the port; empty: the one in UNRAID_URL.
func (h *Hub) containersAt(ctx context.Context, home string) ([]containerAt, error) {
	var d struct {
		Docker struct {
			Containers []struct {
				Names      []string
				State      string
				WebUIURL   string `json:"webUiUrl"`
				LanIPPorts []string
				Ports      []struct {
					PrivatePort, PublicPort int
					Type                    string
				}
			}
		}
	}
	ctx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	if err := h.unraidGQL(ctx, `query { docker { containers { names state webUiUrl lanIpPorts ports { privatePort publicPort type } } } }`, nil, &d); err != nil {
		return nil, err
	}
	home = cmp.Or(home, hostOnly(strings.TrimPrefix(strings.TrimPrefix(unraidHome(), "http://"), "https://")))
	out := []containerAt{}
	for _, c := range d.Docker.Containers {
		if len(c.Names) == 0 {
			continue
		}
		t := ""
		if u, err := url.Parse(c.WebUIURL); err == nil && u.Port() != "" && reNgxIP.MatchString(u.Hostname()) {
			t = u.Scheme + "://" + u.Host // the page Unraid's own menu opens
		}
		for _, p := range c.LanIPPorts {
			if t == "" && strings.Contains(p, ":") {
				t = strings.TrimSuffix(p, "/tcp")
			}
		}
		for _, p := range c.Ports {
			if t == "" && p.PublicPort > 0 && strings.EqualFold(p.Type, "tcp") && home != "" {
				t = fmt.Sprintf("%s:%d", home, p.PublicPort)
			}
		}
		out = append(out, containerAt{Name: strings.TrimPrefix(c.Names[0], "/"), Running: strings.EqualFold(c.State, "running"), At: t})
	}
	slices.SortFunc(out, func(a, b containerAt) int { return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return out, nil
}

// findContainer looks for one of the hub's companions. nil: Unraid has no container with its name.
func (h *Hub) findContainer(ctx context.Context, app mailApp) (*containerAt, error) {
	list, err := h.containersAt(ctx, "")
	if err != nil {
		return nil, err
	}
	for _, c := range list {
		if strings.EqualFold(c.Name, app.container) {
			if c.At != "" {
				if c.At, err = mailAddr(c.At); err != nil {
					c.At = ""
				}
			}
			return &c, nil
		}
	}
	return nil, nil
}

// found is what a page says about a companion that has no address yet.
func (h *Hub) found(ctx context.Context, app mailApp) map[string]any {
	c, err := h.findContainer(ctx, app)
	if err != nil {
		return map[string]any{"problem": err.Error()} // no Unraid API: the address has to be typed
	}
	return map[string]any{"container": c}
}
