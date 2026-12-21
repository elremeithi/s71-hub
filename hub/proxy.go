package main

import (
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var frameAncestors = regexp.MustCompile(`frame-ancestors[^;]*`)

// appProxy serves /app/<id>/... from the app's internal port, with the prefix removed.
func (h *Hub) appProxy(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p := h.apps.Get(id)
	if p == nil {
		http.NotFound(w, r)
		return
	}
	sess := h.auth.Session(r)
	if sess == nil {
		if r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/html") {
			http.Redirect(w, r, "/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
			return
		}
		http.Error(w, `{"error":"Not signed in to S71 Hub"}`, http.StatusUnauthorized)
		return
	}
	if !p.def.Enabled {
		http.Error(w, p.def.Name+" is turned off in the container settings.", http.StatusServiceUnavailable)
		return
	}
	prefix := "/app/" + id
	rest := strings.TrimPrefix(r.URL.Path, prefix)
	if rest == "" {
		http.Redirect(w, r, prefix+"/"+p.def.Entry, http.StatusSeeOther)
		return
	}
	if len(p.def.Allow) > 0 {
		ok := false
		for _, a := range p.def.Allow {
			if strings.HasPrefix(rest, a) {
				ok = true
			}
		}
		if !ok {
			http.NotFound(w, r)
			return
		}
	}
	target := &url.URL{Scheme: "http", Host: "127.0.0.1:" + strconv.Itoa(p.def.Port)}
	rp := &httputil.ReverseProxy{
		FlushInterval: -1, // live updates (server-sent events) and video streaming
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.URL.Path = rest
			pr.Out.URL.RawPath = ""
			if raw := pr.In.URL.RawPath; raw != "" {
				pr.Out.URL.RawPath = strings.TrimPrefix(raw, prefix)
			}
			pr.Out.Host = pr.In.Host // apps build links and check origins against the address in the browser
			pr.SetXForwarded()
			if isHTTPS(pr.In) {
				pr.Out.Header.Set("X-Forwarded-Proto", "https")
			}
			for k := range pr.Out.Header {
				if strings.HasPrefix(strings.ToLower(k), "x-s71-") {
					pr.Out.Header.Del(k)
				}
			}
			pr.Out.Header.Set("X-S71-Hub", h.cfg.Secret)
			pr.Out.Header.Set("X-S71-User", h.cfg.User)
			pr.Out.Header.Set("X-S71-Session", sess.ID)
			pr.Out.Header.Set("X-S71-Device", sess.Device)
			pr.Out.Header.Set("X-S71-Prefix", prefix)
			stripHubCookie(pr.Out)
		},
		ModifyResponse: func(res *http.Response) error {
			hd := res.Header
			if hd.Get("X-Frame-Options") != "" {
				hd.Set("X-Frame-Options", "SAMEORIGIN")
			}
			for _, k := range []string{"Content-Security-Policy", "Content-Security-Policy-Report-Only"} {
				if v := hd.Get(k); v != "" {
					hd.Set(k, frameAncestors.ReplaceAllString(v, "frame-ancestors 'self'"))
				}
			}
			if loc := hd.Get("Location"); strings.HasPrefix(loc, "/") && !strings.HasPrefix(loc, "//") {
				hd.Set("Location", prefix+loc)
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(p.def.Name + " is not answering (it may still be starting). Open Settings > Apps in the hub to see its log."))
		},
	}
	rp.ServeHTTP(w, r)
}

func stripHubCookie(r *http.Request) {
	cs := r.Cookies()
	if len(cs) == 0 {
		return
	}
	var keep []string
	for _, c := range cs {
		if c.Name != cookieName {
			keep = append(keep, c.Name+"="+c.Value)
		}
	}
	r.Header.Del("Cookie")
	if len(keep) > 0 {
		r.Header.Set("Cookie", strings.Join(keep, "; "))
	}
}
