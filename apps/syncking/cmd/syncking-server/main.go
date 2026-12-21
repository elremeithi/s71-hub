// Command syncking-server runs Syncking infrastructure: the tracker (peer
// discovery over the internet) and the relay (connectivity through NAT/firewalls).
//
//	syncking-server run [-tracker :38380] [-relay :38390]
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"syncking/internal/node"
	"syncking/internal/relay"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	switch os.Args[1] {
	case "run":
		run(os.Args[2:])
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage:
  syncking-server run [-tracker :38380] [-relay :38390] [-trust-proxy]`)
	os.Exit(2)
}

// ---------- tracker ----------

type entry struct {
	addrs   []string
	expires time.Time
}

type tracker struct {
	mu         sync.Mutex
	swarms     map[string]map[string]*entry // lookup -> device -> entry
	trustProxy bool
	announces  int64
}

func (t *tracker) announce(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", 405)
		return
	}
	var a node.TrackerAnnounce
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&a); err != nil || len(a.Lookup) != 32 || a.Device == "" || len(a.Device) > 64 {
		http.Error(w, "bad request", 400)
		return
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if t.trustProxy {
		if cf := r.Header.Get("CF-Connecting-IP"); cf != "" { // Cloudflare (proxy or tunnel)
			host = strings.TrimSpace(cf)
		} else if xf := r.Header.Get("X-Forwarded-For"); xf != "" {
			host = strings.TrimSpace(strings.Split(xf, ",")[0])
		}
	}
	addrs := []string{}
	if a.Port > 0 && a.Port < 65536 && net.ParseIP(host) != nil {
		addrs = append(addrs, net.JoinHostPort(host, strconv.Itoa(a.Port)))
	}
	for i, x := range a.Addrs {
		if i >= 16 {
			break
		}
		addrs = append(addrs, x)
	}
	t.mu.Lock()
	t.announces++
	sw := t.swarms[a.Lookup]
	if sw == nil {
		sw = map[string]*entry{}
		t.swarms[a.Lookup] = sw
	}
	sw[a.Device] = &entry{addrs: addrs, expires: time.Now().Add(15 * time.Minute)}
	resp := node.TrackerResponse{Interval: 240, Peers: []node.TrackerPeer{}}
	for dev, e := range sw {
		if dev != a.Device && time.Now().Before(e.expires) {
			resp.Peers = append(resp.Peers, node.TrackerPeer{Device: dev, Addrs: e.addrs})
		}
		if len(resp.Peers) >= 100 {
			break
		}
	}
	t.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (t *tracker) gc() {
	for range time.Tick(time.Minute) {
		t.mu.Lock()
		for k, sw := range t.swarms {
			for d, e := range sw {
				if time.Now().After(e.expires) {
					delete(sw, d)
				}
			}
			if len(sw) == 0 {
				delete(t.swarms, k)
			}
		}
		t.mu.Unlock()
	}
}

func run(args []string) {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	trackerAddr := fs.String("tracker", ":38380", "tracker HTTP listen address (empty to disable)")
	relayAddr := fs.String("relay", ":38390", "relay TCP listen address (empty to disable)")
	trustProxy := fs.Bool("trust-proxy", os.Getenv("SYNCKING_TRUST_PROXY") == "1", "use CF-Connecting-IP / X-Forwarded-For (only behind a reverse proxy or Cloudflare tunnel)")
	_ = fs.Parse(args)

	rs := relay.NewServer()
	if *relayAddr != "" {
		ln, err := net.Listen("tcp", *relayAddr)
		if err != nil {
			log.Fatal(err)
		}
		log.Printf("relay listening on %s", ln.Addr())
		go func() { log.Fatal(rs.Serve(ln)) }()
	}
	if *trackerAddr != "" {
		t := &tracker{swarms: map[string]map[string]*entry{}, trustProxy: *trustProxy}
		go t.gc()
		mux := http.NewServeMux()
		mux.HandleFunc("/announce", t.announce)
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			t.mu.Lock()
			swarms, ann := len(t.swarms), t.announces
			t.mu.Unlock()
			devs, sess, bytes := rs.Stats()
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"service": "syncking-server", "version": node.Version,
				"swarms": swarms, "announces": ann, "relayDevices": devs, "relaySessions": sess, "relayBytes": bytes})
		})
		log.Printf("tracker listening on %s", *trackerAddr)
		srv := &http.Server{Addr: *trackerAddr, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
		log.Fatal(srv.ListenAndServe())
	}
	select {}
}
