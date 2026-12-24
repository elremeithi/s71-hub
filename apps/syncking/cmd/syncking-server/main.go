// Command syncking-server runs Syncking infrastructure: the tracker (peer
// discovery over the internet) and the relay (connectivity through NAT/firewalls).
//
//	syncking-server run [-tracker :38380] [-relay :38390]     for anyone who knows its address
//	syncking-server private [-listen :38401]                  for the devices that know its key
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
	case "private":
		private(os.Args[2:])
	case "key":
		fmt.Println(relay.NewKey())
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage:
  syncking-server run [-tracker :38380] [-relay :38390] [-trust-proxy]
      anyone who knows the address can use it
  syncking-server private [-listen :38401] [-status 127.0.0.1:38402] [-mbps 80] [-old-apps=false]
      lookup and relay on one port, only for devices that know its key (SYNCKING_SERVER_KEY)
  syncking-server key
      makes a key`)
	os.Exit(2)
}

// ---------- tracker ----------

type tracker struct {
	*relay.Tracker
	trustProxy bool
}

func (t *tracker) announce(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", 405)
		return
	}
	var a relay.Announce
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&a); err != nil || !a.Valid() {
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
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(t.Announce(a, addrs))
}

func run(args []string) {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	trackerAddr := fs.String("tracker", ":38380", "tracker HTTP listen address (empty to disable)")
	relayAddr := fs.String("relay", ":38390", "relay TCP listen address (empty to disable)")
	trustProxy := fs.Bool("trust-proxy", os.Getenv("SYNCKING_TRUST_PROXY") == "1", "use CF-Connecting-IP / X-Forwarded-For (only behind a reverse proxy or Cloudflare tunnel)")
	_ = fs.Parse(args)

	log.Print("anyone who knows this server's address can use it; \"syncking-server private\" takes only your own devices")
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
		t := &tracker{Tracker: relay.NewTracker(), trustProxy: *trustProxy}
		go t.GC()
		mux := http.NewServeMux()
		mux.HandleFunc("/announce", t.announce)
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			swarms, ann := t.Stats()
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

// ---------- private ----------

// private runs the server that only takes devices that know its key. The key comes from the
// environment, not the command line, where every program on the machine could read it.
func private(args []string) {
	fs := flag.NewFlagSet("private", flag.ExitOnError)
	listen := fs.String("listen", ":38401", "the one port: tracker and relay")
	status := fs.String("status", "", "address of the status page, for this machine only, e.g. 127.0.0.1:38402 (empty for none)")
	mbps := fs.Float64("mbps", envFloat("SYNCKING_SERVER_MBPS"), "speed limit for everything relayed, in Mbit/s (0 = none)")
	oldApps := fs.Bool("old-apps", os.Getenv("SYNCKING_SERVER_OLD_APPS") != "0", "let in Syncking 1.0.10 and older, which send the key unencrypted")
	_ = fs.Parse(args)

	p, err := relay.NewPrivate(relay.PrivateOptions{Key: os.Getenv("SYNCKING_SERVER_KEY"), Rate: int64(*mbps * 1e6 / 8), OldApps: *oldApps, Version: node.Version})
	if err != nil {
		log.Fatalf("SYNCKING_SERVER_KEY: %v (make one with: syncking-server key)", err)
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("private server listening on %s", ln.Addr())
	if *status != "" {
		srv := &http.Server{Addr: *status, ReadHeaderTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(p.Status())
		})}
		go func() { log.Fatal(srv.ListenAndServe()) }()
	}
	log.Fatal(p.Serve(ln))
}

func envFloat(k string) float64 {
	f, _ := strconv.ParseFloat(os.Getenv(k), 64)
	return max(f, 0)
}
