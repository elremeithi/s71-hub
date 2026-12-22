package main

import (
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// An app's own port: the hub also serves an app (Shelf) on a port of its own, set in the container
// settings (SHELF_PORT). Every path there is the app's, and the app checks its own sign-in, as at
// an old address (see appAtHost). A reverse proxy or tunnel can then point straight at that port,
// as it did at the app's old container.

// ownPortErr reports why an app's own port can't be used, or nil.
func ownPortErr(port string, taken map[string]string) error {
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("%q is not a port number (1-65535)", port)
	}
	if n >= 47801 && n <= 47899 {
		return fmt.Errorf("port %d is kept for the apps inside the hub", n)
	}
	if other, ok := taken[strconv.Itoa(n)]; ok {
		return fmt.Errorf("port %d is already used by %s", n, other)
	}
	return nil
}

// portOf returns the port of a listen address like ":8080" or "0.0.0.0:8080".
func portOf(addr string) string {
	if _, p, err := net.SplitHostPort(addr); err == nil {
		return p
	}
	return strings.TrimPrefix(addr, ":")
}

// ownPortHandler serves one app on its own port.
func (h *Hub) ownPortHandler(id string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			_, _ = w.Write([]byte("ok"))
			return
		}
		h.appAtHost(w, r, id)
	})
}

// appPortServers makes the servers for the apps' own ports. A port that can't be used is logged
// and left out; the hub and the other apps carry on.
func (h *Hub) appPortServers() []*http.Server {
	// the container ports already listening (the host side of a port mapping can differ)
	taken := map[string]string{
		"8443":                        "FastDAV",
		env("SYNCKING_PORT", "38400"): "Syncking",
	}
	taken[portOf(h.cfg.Listen)] = "the hub"
	var out []*http.Server
	for _, d := range h.apps.Defs() {
		if d.OwnPort == "" || !d.Enabled {
			continue
		}
		if err := ownPortErr(d.OwnPort, taken); err != nil {
			L.Errorf(d.ID, "own port not opened: %v. Change it in the container settings.", err)
			continue
		}
		taken[d.OwnPort] = d.Name
		out = append(out, &http.Server{
			Addr:              ":" + d.OwnPort,
			Handler:           requestLog(h.panic.Wrap(h.firewall.Wrap(h.ownPortHandler(d.ID)))),
			ReadHeaderTimeout: 20 * time.Second,
			ConnState:         h.panic.ConnState,
			ErrorLog:          log.New(L, "[http "+d.ID+"] ", 0),
		})
		L.Infof(d.ID, "also served on its own port %s, with its own sign-in", d.OwnPort)
	}
	return out
}

// serveAppPorts starts the apps' own ports.
func serveAppPorts(srvs []*http.Server) {
	for _, s := range srvs {
		go func(s *http.Server) {
			if err := s.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				L.Errorf("hub", "own port %s: %v", portOf(s.Addr), err)
			}
		}(s)
	}
}
