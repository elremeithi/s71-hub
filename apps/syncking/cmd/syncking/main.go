// Command syncking is the Syncking agent: the desktop app (opens the UI in the
// default browser), the headless server/NAS daemon, and the engine embedded
// in the Android app — all one small static binary.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"syncking/internal/api"
	"syncking/internal/node"

	"golang.org/x/crypto/bcrypt"
)

func envInt(k string) int {
	v, _ := strconv.Atoi(os.Getenv(k))
	return v
}

func defaultHome() string {
	if h := os.Getenv("SYNCKING_HOME"); h != "" {
		return h
	}
	d, err := os.UserConfigDir()
	if err != nil {
		d, _ = os.UserHomeDir()
	}
	return filepath.Join(d, "Syncking")
}

func main() {
	home := flag.String("home", defaultHome(), "configuration and database directory")
	gui := flag.String("gui", "", "web UI listen address (overrides config), e.g. 0.0.0.0:8888")
	apiKey := flag.String("api-key", "", "set the API key (used by the Android app)")
	headless := flag.Bool("headless", false, "server mode: never open a browser")
	noBrowser := flag.Bool("no-browser", false, "don't open the web UI on start")
	autostart := flag.String("autostart", "", "\"on\" or \"off\": start Syncking when you log in")
	version := flag.Bool("version", false, "print version and exit")
	dns := flag.String("dns", "", "comma-separated DNS servers (Android has no /etc/resolv.conf)")
	port := flag.Int("port", envInt("SYNCKING_PORT"), "fixed sync port (default: random, remembered)")
	guiUser := flag.String("gui-user", os.Getenv("SYNCKING_GUI_USER"), "web UI username (with -gui-password)")
	guiPass := flag.String("gui-password", os.Getenv("SYNCKING_GUI_PASSWORD"), "web UI password")
	flag.Parse()
	if *dns != "" {
		useDNS(strings.Split(*dns, ","))
	}

	link := ""
	if flag.NArg() > 0 && strings.HasPrefix(flag.Arg(0), "syncking://") {
		link = "#link=" + url.QueryEscape(flag.Arg(0))
	}
	if *version {
		fmt.Println("Syncking", node.Version, runtime.GOOS+"/"+runtime.GOARCH)
		return
	}
	if *autostart != "" {
		if err := setAutostart(*autostart == "on"); err != nil {
			log.Fatal(err)
		}
		fmt.Println("autostart", *autostart)
		return
	}

	dropPrivileges(*home)
	setupLog(*home)
	n, err := node.Open(*home)
	if err != nil {
		// Another instance holds the database: just show its UI (single instance).
		if strings.Contains(err.Error(), "timeout") && !*headless {
			_ = api.OpenPath("http://" + guiAddrFromConfig(*home) + "/" + link)
			return
		}
		log.Fatal(err)
	}
	cfg := n.Config()
	if *apiKey != "" {
		cfg.Lock()
		cfg.APIKey = *apiKey
		cfg.Unlock()
		_ = cfg.Save()
	}
	if *guiUser != "" && *guiPass != "" {
		cfg.Lock()
		if cfg.GUIUser != *guiUser || bcrypt.CompareHashAndPassword([]byte(cfg.GUIPassHash), []byte(*guiPass)) != nil {
			if h, err := bcrypt.GenerateFromPassword([]byte(*guiPass), bcrypt.DefaultCost); err == nil {
				cfg.GUIUser, cfg.GUIPassHash = *guiUser, string(h)
			}
		}
		cfg.Unlock()
		_ = cfg.Save()
	}
	if *port > 0 {
		cfg.Lock()
		cfg.ListenPort = *port
		cfg.Unlock()
		_ = cfg.Save()
	}
	if d := os.Getenv("SYNCKING_DATA"); d != "" {
		// 1.0.3–1.0.6 defaulted to <share>/Syncking; move that untouched default to the share itself.
		cfg.Lock()
		if cfg.DefaultFolderPath == filepath.Join(d, "Syncking") {
			cfg.DefaultFolderPath = filepath.Clean(d)
		}
		cfg.Unlock()
		_ = cfg.Save()
	}
	addr := cfg.GUIAddr
	if *gui != "" {
		addr = *gui
	}

	ctx, cancel := context.WithCancel(context.Background())
	if err := n.Start(ctx); err != nil {
		log.Fatal(err)
	}
	srv := api.New(n)
	stop := make(chan struct{})
	srv.Shutdown = func() { close(stop) }

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("web UI: %v", err)
	}
	httpSrv := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = httpSrv.Serve(ln) }()

	uiURL := "http://" + displayAddr(ln.Addr().String())
	log.Printf("Syncking %s — device %s", node.Version, n.DeviceID)
	log.Printf("Web UI: %s", uiURL)
	if !*headless && (!*noBrowser || link != "") {
		_ = api.OpenPath(uiURL + "/?token=" + cfg.APIKey + link)
	}

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	select {
	case <-sig:
	case <-stop:
	}
	log.Print("shutting down")
	sctx, c2 := context.WithTimeout(context.Background(), 3*time.Second)
	_ = httpSrv.Shutdown(sctx)
	c2()
	cancel()
	n.Stop()
}

func displayAddr(a string) string {
	host, port, _ := net.SplitHostPort(a)
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

func guiAddrFromConfig(home string) string {
	b, err := os.ReadFile(filepath.Join(home, "config.json"))
	if err == nil {
		if i := strings.Index(string(b), `"guiAddr": "`); i >= 0 {
			rest := string(b)[i+12:]
			if j := strings.Index(rest, `"`); j > 0 {
				return displayAddr(rest[:j])
			}
		}
	}
	return "127.0.0.1:8888"
}

// useDNS makes the pure-Go resolver query the given servers.
func useDNS(servers []string) {
	var list []string
	for _, s := range servers {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		if _, _, err := net.SplitHostPort(s); err != nil {
			s = net.JoinHostPort(strings.Trim(s, "[]"), "53")
		}
		list = append(list, s)
	}
	if len(list) == 0 {
		return
	}
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		var err error
		for _, s := range list {
			var c net.Conn
			if c, err = d.DialContext(ctx, network, s); err == nil {
				return c, nil
			}
		}
		return nil, err
	}}
}

// setupLog mirrors logs to <home>/syncking.log (the desktop build has no console).
func setupLog(home string) {
	_ = os.MkdirAll(home, 0o700)
	p := filepath.Join(home, "syncking.log")
	if st, err := os.Stat(p); err == nil && st.Size() > 5<<20 {
		_ = os.Rename(p, p+".old")
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	log.SetOutput(io.MultiWriter(os.Stderr, f))
}
