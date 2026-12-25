package main

// Unraid's own pages (the webGui) behind the gateway (gateway.go). They have full control of the
// server, so this kind of site starts strict: a short sign-in, asked for again each time, and only
// the phone's prompt or a passkey will do, not the password. Unraid's own login stays as well.
//
// What Unraid's pages need from nginx, and why (its own nginx setup is etc/rc.d/rc.nginx in
// github.com/unraid/webgui):
//
//   - Its nginx sends people on with "$scheme://$http_host/...", so to http:// when https ends at
//     the nginx in front. proxy_redirect puts that right.
//   - It refuses a terminal or log window when the browser's Origin isn't "$scheme://$http_host" as
//     it sees them itself, which behind https it never is. It takes one without an Origin, so the
//     nginx in front checks the Origin and then leaves it out.
//   - Live pages, terminals and VNC are WebSockets that stay open, often silent for a long time.
//   - Installing a plugin or an update shows its output as it's made: no buffering.
//   - Uploads can be big.
//   - Its session cookie is named after the host name, and its CSRF token isn't tied to one: both
//     work as long as every request gets there with the same Host.
//   - "frame-ancestors 'self'": it can't be shown inside the hub, so it opens in a tab of its own.
//   - With Use SSL/TLS on Yes it sends http on to https, and on Strict it answers only to its own
//     myunraid.net name. unraidSays looks for both.

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const gateUnraid = "unraid" // GateSite.Kind

var reUnraidDirect = regexp.MustCompile(`^https?://[A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?(:[0-9]{1,5})?$`)

// unraidHome is Unraid's address at home, going by the container settings.
func unraidHome() string {
	u, err := url.Parse(strings.TrimSpace(env("UNRAID_URL", "")))
	if err != nil || u.Host == "" {
		return ""
	}
	if home := u.Scheme + "://" + u.Host; reUnraidDirect.MatchString(home) {
		return home
	}
	return ""
}

// checkUnraidSite checks what's only on an Unraid site.
func checkUnraidSite(s *GateSite) error {
	s.Direct = strings.TrimSuffix(strings.TrimSpace(s.Direct), "/")
	name := hostOnly(s.Host)
	if !reUnraidDirect.MatchString(s.Direct) {
		return errors.New("enter Unraid's own address at home, like http://192.168.1.10")
	}
	if u, err := url.Parse(s.Direct); err != nil || hostOnly(u.Host) == name {
		return errors.New("Unraid's address at home can't be the name it gets here: enter the one on your network, like http://192.168.1.10")
	}
	for _, p := range s.Open {
		if p != "/graphql" {
			return fmt.Errorf("%s can't be left open: only /graphql, Unraid's API, checks a key of its own", p)
		}
	}
	// Dashboard and the hub would have to sign in at the gateway themselves, and can't.
	if u, err := url.Parse(unraidHome()); err == nil && hostOnly(u.Host) == name && len(s.Open) == 0 {
		return errors.New("UNRAID_URL in the hub's container settings is this same name, so the hub would lock itself out of Unraid. Change it to the address at home, like http://192.168.1.10, first")
	}
	return nil
}

// unraidNginx is what Unraid's pages need on top of the gateway's text. In Nginx Proxy Manager
// (npm) the terminals go where the host itself goes; a plain nginx is given the address.
func unraidNginx(s GateSite, npm bool) string {
	name := hostOnly(s.Host)
	from := []string{"http://" + name + "/", s.Direct + "/"}
	if name != s.Host { // a port of its own, which Unraid isn't told
		from = append(from, "https://"+name+"/")
	}
	back := ""
	for _, f := range from {
		back += "proxy_redirect " + f + " " + s.url() + "/;\n"
	}
	pass := "    include conf.d/include/proxy.conf;"
	if !npm {
		pass = `    proxy_pass ` + s.Direct + `;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;`
	}
	return strings.NewReplacer("{back}", back, "{origin}", regexp.QuoteMeta(s.url()), "{pass}", pass).Replace(unraidText)
}

const unraidText = `# Unraid's own pages: big uploads, output shown as it's made, and pages that stay open
client_max_body_size 0;
proxy_request_buffering off;
proxy_buffering off;
proxy_read_timeout 1d;
proxy_send_timeout 1d;

# Unraid sends people to http, or to its own address: keep them here
{back}
# live pages, terminals and VNC (WebSockets) are only for this site's own pages
set $s71_ws "$http_upgrade|$http_origin";
if ($s71_ws ~* "^websocket\|(?!{origin}$).") {
    return 403;
}

# Unraid refuses a terminal when the address in the browser isn't the one it sees itself, and
# takes one that doesn't say. The line above has checked it.
location ~ ^/(webterminal|logterminal)/ {
{pass}
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection $http_connection;
    proxy_set_header Origin "";
}
`

// unraidSays asks Unraid for its login page the way nginx does, by the site's name, and says what
// to change when its SSL setting would keep the pages from opening. "" is all well.
func (g *Gateway) unraidSays(s GateSite) string {
	if s.Kind != gateUnraid || s.Direct == "" {
		return ""
	}
	req, err := http.NewRequest(http.MethodGet, s.Direct+"/login", nil)
	if err != nil {
		return ""
	}
	req.Host = hostOnly(s.Host)
	req.Header.Set("User-Agent", "S71-Hub/"+version)
	// Unraid's certificate is its own, for another name. Nothing secret is sent or kept here.
	c := &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	res, err := c.Do(req)
	if err != nil {
		return "The hub couldn't open Unraid at " + s.Direct + " to check its SSL setting. Is that its address at home?"
	}
	_ = res.Body.Close()
	const where = "In Unraid, under Settings → Management Access → Use SSL/TLS, "
	to, _ := url.Parse(res.Header.Get("Location"))
	switch {
	case to != nil && strings.HasSuffix(hostOnly(to.Host), ".myunraid.net"), res.StatusCode == http.StatusNotFound:
		return "Unraid answers only to its own myunraid.net name (Use SSL/TLS is on Strict), so it won't open at " + s.Host + ". " + where + "choose No, or Yes with https and port 443 in nginx."
	case to != nil && to.Scheme == "https" && strings.HasPrefix(s.Direct, "http:"):
		port := to.Port()
		if port == "" {
			port = "443"
		}
		return "Unraid sends http on to https (Use SSL/TLS is on Yes), so the page would go round in circles. In nginx, set this site to go to https and port " + port + ", and change Unraid's address here to match. Or: " + strings.ToLower(where[:1]) + where[1:] + "choose No."
	}
	return ""
}

// unraidPages is where Unraid's own pages open: at home, and from anywhere else.
func (h *Hub) unraidPages(r *http.Request) map[string]any {
	list := []map[string]string{}
	if h.gateway.enabled() {
		h.gateway.mu.Lock()
		sites := h.gateway.st.Sites
		h.gateway.mu.Unlock()
		for _, s := range sites {
			if s.Kind == gateUnraid {
				list = append(list, map[string]string{"name": s.Label, "home": s.Direct, "outside": s.url()})
			}
		}
	}
	if home := unraidHome(); len(list) == 0 && home != "" {
		list = append(list, map[string]string{"name": env("UNRAID_NAME", "Unraid"), "home": home})
	}
	return map[string]any{"pages": list, "local": h.where(r) == "local network"}
}
