package main

// What the nightly check (nightcheck.go) tries, in the order it tries it. Every check only reads.

import (
	"archive/zip"
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// nightTest is one check: what it's called, where to look when it finds something, and what it does.
type nightTest struct {
	part int // 0 the main parts, 1 services, 2 smaller things
	id   string
	name string
	page string // the part after #/; empty: there's no page for it
	run  func(ctx context.Context, s *checkSheet)
}

// checkClock is asked for the time, and so says whether the internet can be reached. The hub gets the
// holiday lists from there too.
var checkClock = "https://github.com/"

// A client that follows nothing and trusts what's usual: for the hub's own addresses.
var checkHTTP = &http.Client{Timeout: 15 * time.Second,
	Transport:     &http.Transport{Proxy: nil, DisableKeepAlives: true, DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext, TLSHandshakeTimeout: 8 * time.Second},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (n *NightCheck) checks() []nightTest {
	h := n.h
	list := []nightTest{
		{0, "storage", "Settings and storage", "", n.storage},
		{0, "pages", "RaidPilot's own pages", "", n.ownPages},
		{0, "doors", "Closed to strangers", "", n.doors},
		{0, "address", "The https address", "settings/gateway", n.address},
		{0, "clock", "Internet and clock", "", n.clock},
		{0, "unraid", "Unraid", "app/raidpilot", n.unraid},
		{0, "containers", "Containers", "app/raidpilot", n.containers},
		{0, "ups", "UPS", "app/raidpilot", n.ups},
		{0, "backup", "Backups", "backup", n.backup},
		{0, "offsite", "Copy outside your home", "backup", n.offsite},
	}
	for _, a := range h.apps.Status() {
		page := "app/" + a.ID
		switch {
		case a.ID == syncServer:
			page = "settings/syncserver"
		case a.ID == calendarsApp:
			page = "calendars"
		case a.ID == vaultApp:
			page = "vaultwarden/settings"
		case a.NoPage:
			page = "settings"
		}
		list = append(list, nightTest{0, "app-" + a.ID, a.Name, page, func(ctx context.Context, s *checkSheet) { n.app(ctx, s, a) }})
	}
	list = append(list,
		nightTest{1, "pihole", "Pi-hole", "pihole", n.pihole},
		nightTest{1, "nginx", "Nginx", "nginx", n.nginx},
		nightTest{1, "gateway", "Gateway", "settings/gateway", n.gateway},
		nightTest{1, "phones", "Phones' tunnel", "pihole", n.phones},
		nightTest{1, "phonedns", "Phones' Private DNS", "pihole", n.phoneDNS},
		nightTest{1, "firewall", "Firewall", "firewall", n.firewall},
		nightTest{1, "panic", "Panic button", "server", n.panicReady},
		nightTest{1, "relay", "Relay", "server", n.relay},
		nightTest{1, "movies", "Movies, shows and manga", "app/arrdeck", n.arr},
		nightTest{1, "torrents", "Torrents", "torrents", n.torrents},
		nightTest{1, "mail", "Mail", "mail/settings", n.mail},
		nightTest{1, "assistant", "Assistant", "settings/assistant", n.assistant},
		nightTest{1, "drop", "Drop", "drop", n.drop},
		nightTest{1, "immich", "Photo folder", "immich", n.photos},
		nightTest{1, "vault", "Passwords (Vaultwarden)", "vaultwarden/settings", n.vault},
	)
	for _, p := range n.pageCalls() {
		list = append(list, nightTest{p.part, "page-" + p.id, "Page: " + p.name, p.page, func(ctx context.Context, s *checkSheet) { n.page(ctx, s, p) }})
	}
	return append(list,
		nightTest{2, "feeds", "Reader feeds", "links", n.feeds},
		nightTest{2, "podcasts", "Podcasts", "podcasts", n.podcastFeeds},
		nightTest{2, "holidays", "Holiday lists", "settings/calendars", n.holidays},
		nightTest{2, "timeline", "Timeline", "timeline", n.timeline},
		nightTest{2, "log", "Errors in the log", "logs", n.log},
	)
}

// ---------- the main parts ----------

func (n *NightCheck) storage(ctx context.Context, s *checkSheet) {
	cfg := n.h.cfg
	p := filepath.Join(cfg.ConfigDir, "hub", ".nightcheck")
	word := []byte(randHex(16))
	err := os.WriteFile(p, word, 0o600)
	if err == nil {
		var b []byte
		if b, err = os.ReadFile(p); err == nil && string(b) != string(word) {
			err = errors.New("what was read back isn't what was written")
		}
	}
	_ = os.Remove(p)
	if err != nil {
		s.bad("RaidPilot can't save its settings: its config folder can't be written.", err.Error())
	}
	var st State
	if b, err := os.ReadFile(n.h.store.path); err != nil {
		s.of("state", "Settings file").put("bad", "The file with RaidPilot's settings can't be read.", err.Error())
	} else if err := json.Unmarshal(b, &st); err != nil {
		s.of("state", "Settings file").put("bad", "The file with RaidPilot's settings is damaged. Bring back the last backup.", err.Error())
	}
	free := []string{}
	for _, d := range []struct{ id, name, dir string }{{"config", "Config folder", cfg.ConfigDir}, {"backups", "Backup folder", cfg.BackupDir}} {
		var fs syscall.Statfs_t
		if d.dir == "" || syscall.Statfs(d.dir, &fs) != nil {
			continue
		}
		left, all := int64(fs.Bavail)*int64(fs.Bsize), int64(fs.Blocks)*int64(fs.Bsize)
		text := fmt.Sprintf("%s: %s of %s left.", d.name, sizeText(left), sizeText(all))
		switch {
		case left < 1<<30:
			s.of(d.id, d.name).put("bad", "Almost full. "+text, d.dir)
		case left < 5<<30:
			s.of(d.id, d.name).put("warn", "Getting full. "+text, d.dir)
		}
		free = append(free, sizeText(left)+" free for "+strings.ToLower(d.name[:1])+d.name[1:])
	}
	s.fine("Settings can be read and saved; " + strings.Join(free, ", ") + ".")
}

// own is an address of the hub itself, as a visitor on this machine reaches it.
func (n *NightCheck) own(path string) string {
	host, port, err := net.SplitHostPort(n.h.cfg.Listen)
	if err != nil {
		port = "8080"
	}
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + path
}

func (n *NightCheck) fetch(ctx context.Context, u string) (int, []byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header.Set("User-Agent", "RaidPilot-check")
	res, err := checkHTTP.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	return res.StatusCode, b, res.Header, err
}

var rePagePart = regexp.MustCompile(`(?:src|href)="(/?assets/[^"]+)"`)

func (n *NightCheck) ownPages(ctx context.Context, s *checkSheet) {
	if code, b, _, err := n.fetch(ctx, n.own("/healthz")); err != nil || code != 200 {
		s.bad("RaidPilot's own web server doesn't answer inside its container.", errText(err, code, b))
		return
	}
	parts := []string{"/login", "/manifest.webmanifest", "/sw.js"}
	static, _ := fs.Sub(webFS, "web")
	for _, f := range []string{"index.html", "login.html"} {
		b, _ := fs.ReadFile(static, f)
		for _, m := range rePagePart.FindAllStringSubmatch(string(b), -1) {
			parts = append(parts, "/"+strings.TrimPrefix(m[1], "/"))
		}
	}
	slices.Sort(parts)
	parts = slices.Compact(parts)
	var broken []string
	for _, p := range parts {
		if code, b, _, err := n.fetch(ctx, n.own(p)); err != nil || code != 200 || len(b) == 0 {
			broken = append(broken, p+": "+errText(err, code, nil))
		}
	}
	if len(broken) > 0 {
		s.bad(fmt.Sprintf("%d of %d parts of RaidPilot's pages don't load, so buttons or whole pages may do nothing.", len(broken), len(parts)), strings.Join(broken, "\n"))
		return
	}
	s.ok(fmt.Sprintf("All %d parts of the pages load.", len(parts)))
}

func errText(err error, code int, body []byte) string {
	if err != nil {
		return err.Error()
	}
	return strings.TrimSpace(fmt.Sprintf("HTTP %d %s", code, clipLine(string(body), 200)))
}

// doors tries what only you may see, without a sign-in. Everything has to refuse.
func (n *NightCheck) doors(ctx context.Context, s *checkSheet) {
	paths := []string{"/api/me", "/api/sessions", "/api/people", "/api/backups", "/api/logs", "/api/panic", "/api/unraid/keys", "/api/nginx", "/api/checkup", "/api/oidc", "/api/activity", "/api/server"}
	for _, p := range n.pageCalls() {
		path, _, _ := strings.Cut(p.path, "?")
		paths = append(paths, path)
	}
	for _, a := range n.h.apps.Status() {
		if a.Enabled && a.State == "running" && !a.NoPage {
			paths = append(paths, "/app/"+a.ID+"/")
		}
	}
	slices.Sort(paths)
	paths = slices.Compact(paths)
	var open, odd []string
	for _, p := range paths {
		code, b, hd, err := n.fetch(ctx, n.own(p))
		switch {
		case err != nil:
			odd = append(odd, p+": "+err.Error())
		case code == 401 || code == 403 || code == 404:
		case code >= 300 && code < 400 && strings.Contains(hd.Get("Location"), "/login"):
		case code == 200:
			// Shelf's own phone app signs in by itself, so without a sign-in its page is only its sign-in form
			if a := n.h.apps.Get(strings.Trim(strings.TrimPrefix(p, "/app/"), "/")); a != nil && a.def.AppLogin != nil {
				continue
			}
			open = append(open, fmt.Sprintf("%s (%d bytes)", p, len(b)))
		default:
			odd = append(odd, fmt.Sprintf("%s: HTTP %d", p, code))
		}
	}
	if len(open) > 0 {
		s.bad(fmt.Sprintf("%d addresses of RaidPilot answer without a sign-in. That mustn't happen: take RaidPilot off the internet until it's fixed.", len(open)), strings.Join(open, "\n"))
	}
	if len(odd) > 0 {
		s.of("odd", "Closed to strangers").put("warn", fmt.Sprintf("%d addresses neither opened nor refused properly.", len(odd)), strings.Join(odd, "\n"))
	}
	s.fine(fmt.Sprintf("%d addresses were tried without a sign-in, and all refused.", len(paths)))
}

// address opens RaidPilot at its https address.
func (n *NightCheck) address(ctx context.Context, s *checkSheet) {
	hub := ""
	if n.h.gateway != nil {
		hub, _ = n.h.gateway.addresses()
	}
	hub = strings.TrimRight(cmp.Or(env("HUB_PUBLIC_URL", ""), hub, n.h.store.Get().OIDC.Issuer), "/")
	u, err := url.Parse(hub)
	if hub == "" || err != nil || u.Hostname() == "" {
		s.skip("RaidPilot doesn't know its https address yet. Set it under Settings, Gateway, or HUB_PUBLIC_URL in the container settings.")
		return
	}
	if u.Scheme != "https" {
		s.warn("The address set for RaidPilot is http, so passkeys, the clipboard and the phone app's checks don't work there.", hub)
		return
	}
	code, b, _, err := n.fetch(ctx, hub+"/healthz")
	var cert *tls.CertificateVerificationError
	switch {
	case errors.As(err, &cert):
		s.bad("The certificate of RaidPilot's https address isn't accepted.", hub+"\n"+err.Error())
		return
	case err != nil:
		s.warn("RaidPilot couldn't open its own https address. From the server itself that can fail while it works elsewhere: try it on a phone without Wi-Fi.", hub+"\n"+err.Error())
		return
	case code != 200 || strings.TrimSpace(string(b)) != "ok":
		s.warn("Something else than RaidPilot answers at its https address, or a check in front of it stops RaidPilot itself.", hub+"\n"+errText(nil, code, b))
		return
	}
	until, err := certEnd(ctx, u)
	if err != nil {
		s.ok("RaidPilot answers at " + hub + ".")
		return
	}
	days := int(time.Until(until).Hours() / 24)
	text := fmt.Sprintf("RaidPilot answers at %s; its certificate is good for %d more days.", hub, days)
	switch {
	case days < 7:
		s.bad(fmt.Sprintf("The certificate of %s runs out in %d days, and hasn't renewed itself.", hub, days), until.Format(time.RFC3339))
	case days < 14:
		s.warn(fmt.Sprintf("The certificate of %s runs out in %d days. It should have renewed itself by now.", hub, days), until.Format(time.RFC3339))
	default:
		s.ok(text)
	}
}

// certEnd is when the certificate of an address runs out.
func certEnd(ctx context.Context, u *url.URL) (time.Time, error) {
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: 5 * time.Second}, Config: checkTLS()}
	c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), cmp.Or(u.Port(), "443")))
	if err != nil {
		return time.Time{}, err
	}
	defer c.Close()
	l := c.(*tls.Conn).ConnectionState().PeerCertificates
	if len(l) == 0 {
		return time.Time{}, errors.New("no certificate")
	}
	return l[0].NotAfter, nil
}

func checkTLS() *tls.Config {
	if t, ok := checkHTTP.Transport.(*http.Transport); ok && t.TLSClientConfig != nil {
		return t.TLSClientConfig.Clone()
	}
	return &tls.Config{}
}

// clock compares the server's clock with the internet's. Codes, sign-ins and certificates need it right.
func (n *NightCheck) clock(ctx context.Context, s *checkSheet) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodHead, checkClock, nil)
	req.Header.Set("User-Agent", "RaidPilot-check")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		s.warn("The internet can't be reached from RaidPilot, so lists, feeds and notifications outside your home don't work.", err.Error())
		return
	}
	res.Body.Close()
	at, err := http.ParseTime(res.Header.Get("Date"))
	if err != nil {
		s.ok("The internet can be reached.")
		return
	}
	off := time.Since(at).Round(time.Second)
	if off.Abs() > 20*time.Second {
		dir := "ahead"
		if off < 0 {
			dir = "behind"
		}
		s.bad(fmt.Sprintf("The server's clock is %s %s, so one-time codes and sign-ins can be refused. Set a time server in Unraid: Settings, Date and Time.", off.Abs(), dir), "")
		return
	}
	s.ok("The internet can be reached, and the server's clock is right.")
}

func (n *NightCheck) unraidSet() bool {
	return n.h.guard != nil && n.h.guard.url != "" && n.h.guard.key != ""
}

const noUnraid = "RaidPilot isn't connected to Unraid (UNRAID_URL and UNRAID_API_KEY)."

func (n *NightCheck) unraid(ctx context.Context, s *checkSheet) {
	if !n.unraidSet() {
		s.skip(noUnraid)
		return
	}
	var ar uArray
	if err := n.h.unraidGQL(ctx, qArray, nil, &ar); err != nil {
		s.bad("Unraid doesn't answer RaidPilot. Dashboard, the server page and notifications need it.", err.Error())
		return
	}
	a := ar.Array
	if a.State != "" && a.State != "STARTED" {
		s.of("array", "Array").put("bad", "The array isn't started ("+strings.ToLower(a.State)+").", "")
	}
	for _, d := range slices.Concat(a.Parities, a.Disks, a.Caches) {
		o := s.of("disk-"+d.Name, "Disk "+d.Name)
		switch {
		case strings.Contains(d.Status, "DSBL") || strings.Contains(d.Status, "INVALID") || strings.Contains(d.Status, "WRONG"):
			o.put("bad", "Unraid has disabled or rejected this disk.", "status "+d.Status)
		case d.NumErrors > 0:
			o.put("bad", fmt.Sprintf("%.0f read or write errors since the last start.", d.NumErrors), "")
		case d.Temp != nil && d.Critical != nil && *d.Critical > 0 && *d.Temp >= *d.Critical:
			o.put("bad", fmt.Sprintf("Too hot: %.0f °C.", *d.Temp), "")
		case d.Temp != nil && d.Warning != nil && *d.Warning > 0 && *d.Temp >= *d.Warning:
			o.put("warn", fmt.Sprintf("Warm: %.0f °C.", *d.Temp), "")
		}
	}
	for _, d := range a.Caches { // the array fills up disk by disk, but a full cache stops containers
		if d.FsSize != nil && d.FsUsed != nil {
			if p := pctOf(*d.FsUsed, *d.FsSize); p >= 90 {
				s.of("space-"+d.Name, "Space on "+d.Name).put(map[bool]string{true: "bad", false: "warn"}[p >= 97], fmt.Sprintf("%.0f%% full. Containers and downloads stop when it's full.", p), "")
			}
		}
	}
	used, all := num(a.Capacity.Kilobytes.Used)*1024, num(a.Capacity.Kilobytes.Total)*1024
	if p := pctOf(used, all); p >= 95 {
		s.of("space", "Space on the array").put("warn", fmt.Sprintf("%.0f%% full: %s left.", p, sizeText(int64(all-used))), "")
	}
	n.parity(ctx, s, len(a.Parities) > 0)
	text := "The array is started and its disks are fine"
	if all > 0 {
		text += fmt.Sprintf("; %s of %s left", sizeText(int64(all-used)), sizeText(int64(all)))
	}
	s.fine(text + ".")
}

func (n *NightCheck) parity(ctx context.Context, s *checkSheet, has bool) {
	if !has {
		return
	}
	var h struct {
		ParityHistory []struct {
			Date   any
			Status string
			Errors *float64
		}
	}
	if n.h.unraidGQL(ctx, qHistory, nil, &h) != nil || len(h.ParityHistory) == 0 {
		return
	}
	var last time.Time
	var errs float64
	for _, x := range h.ParityHistory {
		if t := parseWhen(x.Date); t.After(last) {
			last, errs = t, 0
			if x.Errors != nil {
				errs = *x.Errors
			}
		}
	}
	o := s.of("parity", "Parity check")
	switch days := int(time.Since(last).Hours() / 24); {
	case last.IsZero():
	case errs > 0:
		o.put("bad", fmt.Sprintf("The last parity check, %d days ago, found %.0f errors.", days, errs), "")
	case days > 100:
		o.put("warn", fmt.Sprintf("The last parity check was %d days ago. Unraid can do one by itself every month or quarter.", days), "")
	}
}

type nightContainer struct {
	aiContainer
	AutoStart *bool
}

func (n *NightCheck) containers(ctx context.Context, s *checkSheet) {
	if !n.unraidSet() {
		s.skip(noUnraid)
		return
	}
	var res struct {
		Docker struct{ Containers []nightContainer }
	}
	err := n.h.unraidGQL(ctx, `query { docker { containers { id names state status autoStart } } }`, nil, &res)
	if err != nil { // a version without autoStart
		err = n.h.unraidGQL(ctx, `query { docker { containers { id names state status } } }`, nil, &res)
	}
	if err != nil {
		s.bad("Unraid doesn't say how the containers are doing.", err.Error())
		return
	}
	run := 0
	for _, c := range res.Docker.Containers {
		o := s.of(c.name(), "Container "+c.name())
		state, status := strings.ToUpper(c.State), strings.ToLower(c.Status)
		switch {
		case strings.Contains(status, "(unhealthy)"):
			o.put("bad", "It runs, but its own health check fails.", c.Status)
		case state == "RESTARTING" || strings.HasPrefix(status, "restarting"):
			o.put("bad", "It keeps stopping and starting again.", c.Status)
		case state == "DEAD":
			o.put("bad", "It's broken: Docker can't start or remove it.", c.Status)
		case state != "RUNNING" && state != "PAUSED" && c.AutoStart != nil && *c.AutoStart:
			o.put("warn", "It's set to start by itself, but it's stopped.", c.Status)
		}
		if state == "RUNNING" {
			run++
		}
	}
	s.fine(fmt.Sprintf("%d of %d containers run, and none reports trouble.", run, len(res.Docker.Containers)))
}

func (n *NightCheck) ups(ctx context.Context, s *checkSheet) {
	var res struct {
		UpsDevices []struct {
			Status  string
			Battery struct{ ChargeLevel, EstimatedRuntime any }
		}
	}
	if !n.unraidSet() || n.h.unraidGQL(ctx, qUPS, nil, &res) != nil || len(res.UpsDevices) == 0 {
		s.skip("No UPS is connected to Unraid.")
		return
	}
	replaceNotice := n.h.homenet != nil && n.h.homenet.settings().UPSReplaceNotice
	for _, u := range res.UpsDevices {
		st, left := strings.ToUpper(u.Status), num(u.Battery.ChargeLevel)
		switch {
		case strings.Contains(st, "ONBATT") || strings.Contains(st, "ON BATTERY"):
			s.bad("The server runs on the UPS's battery.", u.Status)
		case strings.Contains(st, "COMMLOST"):
			s.warn("Unraid has lost the connection to the UPS.", u.Status)
		case left > 0 && left < 50:
			s.warn(fmt.Sprintf("The UPS's battery is at %.0f%%.", left), u.Status)
		case replaceNotice && (strings.Contains(st, "REPLACE") || slices.Contains(strings.Fields(st), "RB")):
			s.warn("The UPS reported a replace-battery flag; this alone does not confirm wear.", u.Status)
		}
	}
	s.fine("The UPS is online.")
}

// backupEvery is how long after a backup the next one is made, at most.
func backupEvery(st BackupState) time.Duration {
	switch st.Every {
	case "1h", "3h", "6h", "12h":
		d, _ := time.ParseDuration(st.Every)
		return d
	case "weekly":
		return 7 * 24 * time.Hour
	case "monthly":
		return 31 * 24 * time.Hour
	}
	return 24 * time.Hour
}

func (n *NightCheck) backup(ctx context.Context, s *checkSheet) {
	b := n.h.backups
	if b == nil {
		s.skip("Not available here.")
		return
	}
	st := n.h.store.Get().Backup
	if j := b.lastJob(); j != nil && !j.Finished.IsZero() && j.Error != "" && j.Kind == "backup" {
		s.of("failed", "The last backup").put("bad", "The last backup failed: "+j.Error, j.What)
	}
	var newest *listed
	for _, l := range b.list() {
		// one whose own description can't be read any more still has its name
		if l.Info != nil && l.Info.Kind == "full" || l.Info == nil && strings.HasPrefix(l.Name, "s71-hub-full-") {
			newest = &l
			break
		}
	}
	if newest == nil {
		s.bad("There's no full backup of RaidPilot yet.", n.h.cfg.BackupDir)
		return
	}
	age := time.Since(newest.Modified)
	if !st.Nightly {
		s.of("off", "Automatic backups").put("warn", fmt.Sprintf("Automatic backups are off. The last full one is %s old.", ageText(age)), "")
	} else if age > backupEvery(st)+6*time.Hour {
		s.of("late", "Automatic backups").put("bad", fmt.Sprintf("The last full backup is %s old, though one is due every %s.", ageText(age), ageText(backupEvery(st))), newest.Name)
	}
	if err := openBackup(filepath.Join(n.h.cfg.BackupDir, newest.Name)); err != nil {
		s.of("damaged", "The newest backup").put("bad", "The newest backup is damaged, so it can't be brought back.", newest.Name+": "+err.Error())
	}
	s.fine(fmt.Sprintf("The last full backup is %s old (%s) and opens.", ageText(age), sizeText(newest.Size)))
}

// openBackup sees whether a backup is whole: its list of files at the very end, and a file from the
// start, the middle and the end of it. Reading all of it is done when it's made.
func openBackup(file string) error {
	zr, err := zip.OpenReader(file)
	if err != nil {
		return err
	}
	defer zr.Close()
	if len(zr.File) == 0 {
		return errors.New("it's empty")
	}
	for _, i := range []int{0, len(zr.File) / 2, len(zr.File) - 1} {
		f := zr.File[i]
		if f.UncompressedSize64 > 64<<20 {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
		_, err = io.Copy(io.Discard, rc) // checks what's read against its checksum
		rc.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
	}
	return nil
}

func ageText(d time.Duration) string {
	switch {
	case d < 2*time.Hour:
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	}
	return fmt.Sprintf("%d days", int(d.Hours()/24))
}

func (n *NightCheck) offsite(ctx context.Context, s *checkSheet) {
	o := n.h.offsite
	if o == nil || !o.Enabled() {
		s.skip("The copy outside your home is switched off.")
		return
	}
	if !n.h.store.Get().Offsite.ready() {
		s.warn("It's switched on, but Backrest isn't connected yet.", "")
		return
	}
	plans, err := o.status(ctx)
	if err != nil {
		s.bad("Backrest, which makes the copy, doesn't answer.", err.Error())
		return
	}
	if len(plans) == 0 {
		s.warn("Backrest has no plan yet, so nothing is copied.", "")
		return
	}
	for _, p := range plans {
		x := s.of(p.ID, "Copy "+p.ID)
		switch {
		case p.State == "failed":
			x.put("bad", "The last copy failed.", p.Problem)
		case p.State == "never":
			x.put("warn", "No copy has been made yet.", "")
		case p.Late:
			x.put("bad", "No good copy for longer than its schedule allows. The last good one: "+p.Good.Local().Format("2 Jan 15:04")+".", p.Problem)
		case p.State == "partly":
			x.put("warn", "Some files couldn't be read for the copy.", p.Problem)
		}
	}
	s.fine(fmt.Sprintf("%d plans, all with a recent good copy.", len(plans)))
}

// ---------- the apps ----------

func (n *NightCheck) app(ctx context.Context, s *checkSheet, a AppStatus) {
	if !a.Enabled {
		s.skip("Switched off.")
		return
	}
	st := n.h.store.Get().Check
	if a.State != "running" {
		s.bad(fmt.Sprintf("%s isn't running: %s since %s.", a.Name, a.State, a.Since.Local().Format("2 Jan 15:04")), n.lastWords(a.ID))
		return
	}
	before := 0
	if st.Boot.Equal(hubStarted) {
		before = st.Restarts[a.ID]
	}
	if more := a.Restarts - before; more >= 3 {
		s.of("restarts", a.Name).put("warn", fmt.Sprintf("It stopped by itself and was started again %d times since the last check.", more), n.lastWords(a.ID))
	}
	if a.Port == 0 {
		s.fine("It runs.")
		return
	}
	if a.NoPage {
		c, err := (&net.Dialer{Timeout: 8 * time.Second}).DialContext(ctx, "tcp", "127.0.0.1:"+strconv.Itoa(a.Port))
		if err != nil {
			s.bad(a.Name+" runs, but doesn't answer.", err.Error())
			return
		}
		c.Close()
		s.fine("It runs and answers.")
		return
	}
	page, took, err := n.get(ctx, "/app/"+a.ID+"/"+a.Entry)
	switch {
	case err != nil:
		s.bad(a.Name+" runs, but its page doesn't load.", err.Error())
		return
	case page.code >= 400:
		s.bad(a.Name+" runs, but its page gives an error.", errText(nil, page.code, page.body.Bytes())+"\n"+n.lastWords(a.ID))
	case page.code == 200 && page.body.Len() == 0:
		s.bad(a.Name+" runs, but its page is empty.", "")
	case took > checkSlow:
		s.warn(fmt.Sprintf("%s took %.0f seconds to show its page.", a.Name, took.Seconds()), "")
	}
	s.fine(fmt.Sprintf("It runs, and its page loads in %d ms.", took.Milliseconds()))
}

// lastWords are an app's latest errors, for whoever looks into it.
func (n *NightCheck) lastWords(id string) string {
	l := L.Find(LogQuery{Srcs: []string{id}, Min: "error", Limit: 4})
	out := []string{}
	for _, e := range l {
		out = append(out, e.T.Local().Format("15:04:05 ")+clipLine(e.Msg, 300))
	}
	return strings.Join(out, "\n")
}

// ---------- pages ----------

type pageCall struct {
	part           int
	id, name, page string
	path           string // the call the page starts with
	on             func(h *Hub) bool
}

// pageCalls is what the hub's own pages ask first when they're opened, the bigger ones first.
func (n *NightCheck) pageCalls() []pageCall {
	svc := func(id string) func(*Hub) bool { return func(h *Hub) bool { return h.serviceOn(id) } }
	app := func(id string) func(*Hub) bool { return func(h *Hub) bool { return h.appOn(id) } }
	return []pageCall{
		{1, "home", "Menu and settings", "settings", "/api/me", nil},
		{1, "guides", "Setup guides", "guides", "/api/guides", nil},
		{1, "server", "Server", "server", "/api/server", nil},
		{1, "backups", "Backups", "backup", "/api/backups", nil},
		{1, "logs", "Logs", "logs", "/api/logs?limit=50", nil},
		{1, "people", "People", "settings/people", "/api/people", nil},
		{1, "signin", "Sign-in for apps", "settings/signin-apps", "/api/oidc", nil},
		{1, "gateway", "Gateway", "settings/gateway", "/api/gateway", func(h *Hub) bool { return h.gateway.enabled() }},
		{1, "firewall", "Firewall", "firewall", "/api/firewall", nil},
		{1, "phones", "Phones", "pihole", "/api/phones", nil},
		{1, "assistant", "Assistant", "settings/assistant", "/api/ai", func(h *Hub) bool { return h.store.Get().AI.On }},
		{1, "nginx", "Nginx", "nginx", "/api/nginx", svc(nginxService)},
		{1, "pihole", "Pi-hole", "pihole", "/api/pihole", svc("pihole")},
		{1, "arrdeck", "ArrDeck", "app/arrdeck", "/app/arrdeck/api/arrdeck/servers", app("arrdeck")},
		{1, "calendars", "Calendar", "calendars", "/api/calendars", func(h *Hub) bool { return h.calendars.Enabled() }},
		{1, "vaultwarden", "Vaultwarden", "vaultwarden/settings", "/api/vaultwarden", func(h *Hub) bool { return h.vault.Enabled() }},
		{2, "office", "Office", "office", "/api/office", svc("office")},
		{2, "pdfcraft", "PdfCraft", "pdfcraft", "/api/pdfcraft", svc("pdfcraft")},
		{2, "timeline", "Timeline", "timeline", "/api/timeline", svc("timeline")},
		{2, notesApp, "Notes", "app/" + notesApp, "/app/flowchat/api/notefiles", (*Hub).notesOn},
		{2, documentsApp, "Documents", documentsApp, "/api/documents", svc(documentsApp)},
		{2, homenetApp, "Home network", homenetApp, "/api/homenet", svc(homenetApp)},
		{2, placesApp, "Places", placesApp, "/api/places", svc(placesApp)},
		{2, "links", "Reader & Links", "links", "/api/links", svc("links")},
		{2, "reader", "Reader", "links", "/api/reader", svc("links")},
		{2, "podcasts", "Podcasts", "podcasts", "/api/podcasts", svc("podcasts")},
		{2, "dialdeck", "DialDeck", "dialdeck", "/api/dialdeck", svc("dialdeck")},
		{2, "clipboard", "Clipboard", "clipboard", "/api/clip", nil},
		{2, "syncserver", "Syncking server", "settings/syncserver", "/api/syncserver", app(syncServer)},
		{2, "drop", "Drop", "drop", "/api/drop", func(h *Hub) bool { return h.drop.Enabled() }},
		{2, "immich", "Immich", "immich", "/api/immich", svc(photosService)},
		{2, "pctools", "Tools for PCs", "pctools", "/api/pctools", svc("pctools")},
		{2, "phoneapps", "Tools for phones", "pctools", "/api/phoneapps", svc("pctools")},
		{2, phonePrivacy, "Phone privacy", phonePrivacy, "/api/phoneprivacy", svc(phonePrivacy)},
		{2, apkCleaner, "App cleaner", apkCleaner, "/api/apkclean", func(h *Hub) bool { return h.apk.Enabled() }},
		{2, "public", "Public status page", "public", "/api/public", nil},
	}
}

func (n *NightCheck) page(ctx context.Context, s *checkSheet, p pageCall) {
	if p.on != nil && !p.on(n.h) {
		s.skip("Switched off.")
		return
	}
	_, took, err := n.ask(ctx, p.path)
	if err == nil && took > checkSlow { // disks may have been asleep
		_, took, err = n.ask(ctx, p.path)
	}
	switch {
	case err != nil:
		s.bad("This page doesn't load.", p.path+"\n"+err.Error())
	case took > checkSlow:
		s.warn(fmt.Sprintf("This page takes %.0f seconds to load.", took.Seconds()), p.path)
	default:
		s.ok(fmt.Sprintf("Loads in %d ms.", took.Milliseconds()))
	}
}

// ---------- services ----------

func strOf(m map[string]any, k string) string { s, _ := m[k].(string); return s }

func (n *NightCheck) pihole(ctx context.Context, s *checkSheet) {
	h := n.h
	if h.pihole == nil || !h.pihole.Enabled() {
		s.skip("Switched off.")
		return
	}
	if h.store.Get().Pihole.URL == "" {
		s.skip("Not set up yet.")
		return
	}
	var block struct {
		Blocking string `json:"blocking"`
	}
	if err := h.pihole.call(ctx, "GET", "/dns/blocking", nil, &block); err != nil {
		s.bad("Pi-hole doesn't answer. Every device that uses it for lookups may be without internet.", err.Error())
		return
	}
	if block.Blocking == "disabled" {
		s.of("off", "Pi-hole's blocking").put("warn", "Pi-hole's blocking is switched off.", "")
	}
	if dns := h.piholeDNS(); dns != "" { // a real lookup, which is what it's there for
		r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, "udp", dns)
		}}
		c, stop := context.WithTimeout(ctx, 10*time.Second)
		_, err := r.LookupHost(c, "example.com")
		stop()
		if err != nil {
			s.of("lookup", "Lookups by Pi-hole").put("bad", "Pi-hole's page answers, but it doesn't look up names.", dns+": "+err.Error())
		}
	}
	var msgs struct {
		Messages []struct {
			Type  string `json:"type"`
			Plain string `json:"plain"`
		} `json:"messages"`
	}
	if h.pihole.call(ctx, "GET", "/info/messages", nil, &msgs) == nil && len(msgs.Messages) > 0 {
		l := []string{}
		for _, m := range msgs.Messages[:min(5, len(msgs.Messages))] {
			l = append(l, m.Type+": "+clipLine(m.Plain, 200))
		}
		s.of("messages", "Pi-hole's own warnings").put("warn", fmt.Sprintf("Pi-hole itself has %d warnings: %s", len(msgs.Messages), clipLine(cmp.Or(msgs.Messages[0].Plain, msgs.Messages[0].Type), 160)), strings.Join(l, "\n"))
	}
	s.fine("Pi-hole answers, blocks and looks names up.")
}

func (n *NightCheck) photos(ctx context.Context, s *checkSheet) {
	p := n.h.photos
	if !p.Enabled() || p.state().Folder == "" {
		s.skip("Not set up.")
		return
	}
	if _, err := os.Stat(p.base()); err != nil {
		s.bad("The photo folder isn't there any more.", "Look on the Immich page, or whether the disk is there.")
		return
	}
	p.mu.Lock()
	wrong, scan, dump, pending := p.err, p.mem.ScanErr, p.mem.DumpErr, p.mem.LastAdd.After(p.mem.Scanned) && time.Since(p.mem.LastAdd) > time.Hour
	p.mu.Unlock()
	if wrong != "" {
		s.bad("Photos couldn't be sorted.", wrong)
	}
	st := p.state()
	if st.URL == "" {
		s.ok("The folder is there. Immich isn't connected.")
		return
	}
	p.forget()
	im := p.immich(ctx)
	switch {
	case im.Err != "":
		s.bad("Immich doesn't answer RaidPilot.", im.Err)
		return
	case st.Library != "" && p.library(im) == nil:
		s.bad("Immich doesn't have the photo folder any more.", "Add it again on the Immich page.")
	case st.Library != "" && im.Mount == nil && im.Unraid:
		s.warn("Immich's container doesn't have the folder.", "Its settings on Unraid need the path that the Immich page shows.")
	case im.Mount != nil && im.Mount.Writable && !st.Deletes:
		s.warn("Immich may delete photos in the folder, though you chose that it may not.", "Its container has the folder as Read/Write. Read Only is under Access Mode.")
	}
	if scan != "" && pending {
		s.warn("Immich wasn't told about new photos.", scan)
	}
	if dump != "" && !st.NoDump {
		s.warn("There's no fresh copy of Immich's database.", dump)
	}
	s.ok("Immich " + im.Version + " answers.")
}

func (n *NightCheck) nginx(ctx context.Context, s *checkSheet) {
	x := n.h.nginx
	if !x.Enabled() {
		s.skip("Switched off.")
		return
	}
	if !x.Connected() {
		s.skip("Nginx Proxy Manager isn't connected yet.")
		return
	}
	names := 0
	used := map[int]bool{}
	for _, k := range ngxKinds {
		rows, err := x.rows(ctx, k)
		if err != nil {
			s.bad("Nginx Proxy Manager doesn't answer RaidPilot.", err.Error())
			return
		}
		for _, r := range rows {
			if !r.yes("enabled") {
				continue
			}
			names++
			used[r.num("certificate_id")] = true
			o := s.of(k.id+"-"+strconv.Itoa(r.num("id")), strings.ToUpper(k.what[:1])+k.what[1:]+" "+r.title(k))
			if why, off := r.offline(); off {
				o.put("bad", "Nginx refused these settings, so it isn't open.", why)
				continue
			}
			if k.id == "sites" {
				if g, _ := x.shown(k, r, nil)["guard"].(map[string]any); g["lost"] == true {
					o.put("bad", "It's closed to everybody: it asks RaidPilot for a sign-in, but RaidPilot doesn't know this site.", "")
				} else if g["old"] == true {
					o.put("warn", "The text that asks for RaidPilot's sign-in is from an earlier version. Save the site once to renew it.", "")
				}
			}
		}
	}
	certs, err := x.certs(ctx)
	if err != nil {
		s.warn("The certificates can't be read.", err.Error())
	}
	for _, c := range certs {
		end := c.until()
		if end.IsZero() || !used[c.ID] {
			continue
		}
		o := s.of("cert-"+strconv.Itoa(c.ID), "Certificate "+cmp.Or(c.Name, strings.Join(c.Names, ", ")))
		switch days := int(time.Until(end).Hours() / 24); {
		case days < 0:
			o.put("bad", "It has run out, so browsers refuse its sites.", end.Format("2006-01-02"))
		case days < 14:
			o.put(map[bool]string{true: "bad", false: "warn"}[days < 5], fmt.Sprintf("It runs out in %d days. It should have renewed itself by now.", days), c.Provider+" "+end.Format("2006-01-02"))
		}
	}
	s.fine(fmt.Sprintf("All %d entries are open, and no certificate runs out soon.", names))
}

func (n *NightCheck) gateway(ctx context.Context, s *checkSheet) {
	g := n.h.gateway
	if !g.enabled() {
		s.skip("Switched off.")
		return
	}
	g.mu.Lock()
	sites := slices.Clone(g.st.Sites)
	g.mu.Unlock()
	if len(sites) == 0 {
		s.skip("No sites are behind RaidPilot's sign-in.")
		return
	}
	for _, x := range sites {
		if ctx.Err() != nil {
			return
		}
		o := s.of(x.ID, x.Label+" ("+x.Host+")")
		switch state, text := g.probe(x); state {
		case "ok":
		case "unknown":
			o.put("warn", "RaidPilot couldn't see whether this site asks for a sign-in.", text)
		case "open":
			o.put("bad", "This site opens without RaidPilot's sign-in.", text)
		default:
			o.put("bad", "This site is closed to everybody, you too.", text)
		}
	}
	s.fine(fmt.Sprintf("All %d sites ask for RaidPilot's sign-in.", len(sites)))
}

func (n *NightCheck) phones(ctx context.Context, s *checkSheet) {
	p := n.h.phones
	if p == nil || len(n.h.store.Get().WG.Peers) == 0 {
		s.skip("No phone uses the tunnel.")
		return
	}
	p.mu.Lock()
	up, perr, lk := p.dev != nil, p.err, p.lookups
	p.mu.Unlock()
	switch {
	case !up:
		s.bad("The tunnel for phones isn't running.", perr)
	case perr != "":
		s.warn("The tunnel for phones reports a problem.", perr)
	case lk.LastErr != "" && time.Since(lk.LastErrAt) < 24*time.Hour && lk.Failed > 20 && lk.Failed*10 > lk.OK:
		s.warn(fmt.Sprintf("%d of the phones' %d lookups failed.", lk.Failed, lk.OK+lk.Failed), lk.LastErr)
	}
	s.fine("The tunnel for phones is running.")
}

func (n *NightCheck) phoneDNS(ctx context.Context, s *checkSheet) {
	d := n.h.dns
	if d == nil || !d.On() || len(n.h.store.Get().DNS.Phones) == 0 {
		s.skip("No phone uses Private DNS.")
		return
	}
	d.mu.Lock()
	up, problem, certErr, c := d.l != nil, d.problem, d.certErr, d.cert
	d.mu.Unlock()
	switch {
	case !up:
		s.bad("Private DNS isn't listening, so phones that use it find nothing.", problem)
	case !d.certFits():
		s.bad("Private DNS has no valid certificate, so phones that use it find nothing.", certErr)
	case time.Until(c.Leaf.NotAfter) < 14*24*time.Hour:
		s.warn("The certificate for Private DNS runs out on "+c.Leaf.NotAfter.Format("2 January")+", and no newer one has come.", certErr)
	}
	s.fine("Private DNS for phones is running, with a valid certificate.")
}

func (n *NightCheck) firewall(ctx context.Context, s *checkSheet) {
	f := n.h.firewall
	if f == nil {
		s.skip("Not available here.")
		return
	}
	f.mu.RLock()
	mode, info := f.rule.mode, f.info
	f.mu.RUnlock()
	f.edgeMu.Lock()
	edge := f.edge
	f.edgeMu.Unlock()
	switch {
	case f.disabled:
		s.warn("The firewall is switched off in the container settings.", "")
		return
	case mode == "off" || mode == "":
		s.skip("No countries are set.")
		return
	case info.Ranges == 0:
		s.bad("The firewall is on, but it has no list of which address is in which country.", info.Error)
	case time.Since(info.Updated) > 75*24*time.Hour:
		s.warn("The list of which address is in which country is "+ageText(time.Since(info.Updated))+" old.", info.Error)
	}
	if edge.State == "error" {
		s.of("cloudflare", "Cloudflare's rule").put("warn", "RaidPilot's rule at Cloudflare couldn't be set.", edge.Info)
	}
	s.fine("The firewall is on, and its list of countries is up to date.")
}

// panicReady looks at what unlocking and locking need, without touching either.
func (n *NightCheck) panicReady(ctx context.Context, s *checkSheet) {
	st, on := n.h.helper()
	if st.At == 0 {
		s.skip("The helper script isn't installed on Unraid.")
		return
	}
	if !on {
		s.warn("The helper on Unraid hasn't answered since "+time.Unix(st.At, 0).Local().Format("2 Jan 15:04")+", so restarting the server and closing file sharing from RaidPilot don't work.", "")
		return
	}
	s.ok("The helper on Unraid answers.")
}

func (n *NightCheck) relay(ctx context.Context, s *checkSheet) {
	if n.h.relay == nil || !n.h.relay.On() {
		s.skip("No relay is set.")
		return
	}
	st := n.h.relay.Status()
	if st["connected"] != true {
		why := fmt.Sprint(st["error"])
		s.bad("The relay isn't connected, so the server can't be unlocked through it.", why)
		return
	}
	s.ok("The relay is connected.")
}

func (n *NightCheck) arr(ctx context.Context, s *checkSheet) {
	h := n.h
	if !h.appOn("arrdeck") {
		s.skip("Switched off.")
		return
	}
	h.arrdeck.fresh()
	h.arrdeck.mu.Lock()
	srv := slices.Clone(h.arrdeck.srv)
	h.arrdeck.mu.Unlock()
	names := map[string]string{"radarr": "Radarr", "sonarr": "Sonarr", "prowlarr": "Prowlarr", "mangarr": "Mangarr", "mangaharbor": "MangaHarbor"}
	seen := 0
	for _, x := range srv {
		for _, svc := range arrServices {
			c := x.get(svc)
			if c == nil || c.URL == "" || ctx.Err() != nil {
				continue
			}
			seen++
			name := names[svc]
			if len(srv) > 1 {
				name += " on " + x.Name
			}
			o := s.of(x.ID+"-"+svc, name)
			if svc == "mangaharbor" {
				if r := testMangaHarbor(*c); r["ok"] != true {
					o.put("bad", "It doesn't answer.", strOf(r, "error"))
				}
				continue
			}
			one, stop := context.WithTimeout(ctx, 12*time.Second)
			err := arrCheck(one, svc, c, "/system/status", nil)
			var says []struct{ Type, Message, Source string }
			if err == nil && svc != "mangarr" {
				_ = arrCheck(one, svc, c, "/health", &says)
			}
			stop()
			if err != nil {
				o.put("bad", "It doesn't answer RaidPilot.", err.Error())
				continue
			}
			for _, m := range says { // what it says about itself, such as an indexer that fails
				if m.Type == "warning" || m.Type == "error" {
					s.of(x.ID+"-"+svc+"-"+cmp.Or(m.Source, "health"), name).put("warn", "It says: "+m.Message, m.Source)
				}
			}
		}
	}
	if seen == 0 {
		s.skip("No servers are set in ArrDeck.")
		return
	}
	s.fine(fmt.Sprintf("%d connected, and none reports trouble.", seen))
}

func arrCheck(ctx context.Context, svc string, c *ArrConn, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL+"/api/"+apiVersion(svc)+path, nil)
	if err != nil {
		return errors.New("bad address")
	}
	req.Header.Set("X-Api-Key", c.Key)
	if c.User != "" {
		req.SetBasicAuth(c.User, c.Pass)
	}
	res, err := arrHTTP(c.SelfSigned).Do(req)
	if err != nil {
		return errors.New(cleanNetErr(err))
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized {
		return errors.New("it refuses the API key set in ArrDeck")
	}
	if res.StatusCode != 200 {
		return errors.New(res.Status)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(out)
}

func (n *NightCheck) torrents(ctx context.Context, s *checkSheet) {
	t := n.h.torrents
	if t == nil || !t.Enabled() {
		s.skip("Switched off.")
		return
	}
	st := n.h.store.Get().Torrents
	if st.ProwlarrURL == "" && st.QbitURL == "" {
		s.skip("Not set up yet.")
		return
	}
	if st.ProwlarrURL != "" {
		if l, err := t.indexers(ctx); err != nil {
			s.of("prowlarr", "Search with Prowlarr").put("bad", "Searching doesn't work.", err.Error())
		} else if len(l) == 0 {
			s.of("prowlarr", "Search with Prowlarr").put("warn", "Prowlarr has no indexers, so nothing is found.", "")
		}
	}
	if st.QbitURL != "" {
		l, err := t.list(ctx)
		if err != nil {
			s.of("qbittorrent", "qBittorrent").put("bad", "Downloads can't be seen or added.", err.Error())
		}
		var stuck []string
		for _, d := range l {
			if d.State == "error" || d.State == "missingFiles" {
				stuck = append(stuck, d.Name)
			}
		}
		if len(stuck) > 0 {
			s.of("stuck", "Downloads").put("warn", fmt.Sprintf("%d downloads stopped with an error, or their files are gone.", len(stuck)), clipText(strings.Join(stuck, "\n"), 1000))
		}
	}
	s.fine("Search and downloads answer.")
}

func (n *NightCheck) mail(ctx context.Context, s *checkSheet) {
	m := n.h.mail
	if m == nil || !m.Enabled() {
		s.skip("Switched off.")
		return
	}
	st := n.h.store.Get().Mail
	base := st.addr()
	if base == "" {
		s.skip("No address is set for the mail app.")
		return
	}
	if up, ver, problem := m.check(ctx, mailApps[st.app()], base); !up {
		s.bad(mailApps[st.app()].name+" doesn't answer.", problem)
	} else {
		s.ok(strings.TrimSpace(mailApps[st.app()].name + " " + ver + " answers."))
	}
}

func (n *NightCheck) assistant(ctx context.Context, s *checkSheet) {
	h := n.h
	if !h.store.Get().AI.On || h.ai == nil {
		s.skip("Switched off.")
		return
	}
	switch st := h.ai.eng.Status(ctx); st.State {
	case "error":
		s.bad("The assistant can't answer.", st.Detail)
	case "setup":
		s.warn("The assistant is on, but no model is chosen or downloaded.", st.Detail)
	default:
		s.ok("The assistant is ready.")
	}
}

func (n *NightCheck) drop(ctx context.Context, s *checkSheet) {
	d := n.h.drop
	if d == nil || !d.Enabled() {
		s.skip("Switched off.")
		return
	}
	d.mu.Lock()
	up, problem := d.srv != nil, d.problem
	d.mu.Unlock()
	if !up || problem != "" {
		s.bad("Drop's page for guests isn't open.", problem)
		return
	}
	v, _, err := n.ask(ctx, "/api/drop")
	if err != nil {
		s.bad("Drop's own page doesn't load.", err.Error())
		return
	}
	links, _ := v["links"].([]any)
	open := 0
	for _, x := range links {
		l, _ := x.(map[string]any)
		if l["open"] == true {
			open++
		}
		if p := strOf(l, "problem"); p != "" {
			s.of(strOf(l, "id"), "Link "+strOf(l, "name")).put("warn", "Guests can't use this link: "+p, strOf(l, "folder"))
		}
	}
	s.fine(fmt.Sprintf("Drop is open, with %d links in use.", open))
}

// ---------- smaller things ----------

func (n *NightCheck) feeds(ctx context.Context, s *checkSheet) {
	l := n.h.links
	if l == nil || !l.Enabled() {
		s.skip("Switched off.")
		return
	}
	l.mu.Lock()
	feeds := make([]rssFeed, 0, len(l.d.Feeds))
	for _, f := range l.d.Feeds {
		feeds = append(feeds, *f)
	}
	l.mu.Unlock()
	if len(feeds) == 0 {
		s.skip("No feeds yet.")
		return
	}
	for _, f := range feeds {
		if last := cmpTime(f.Fetched, f.Added); f.Error != "" && time.Since(last) > 3*24*time.Hour {
			s.of(f.URL, "Feed "+cmp.Or(f.Title, f.URL)).put("warn", "Nothing new could be fetched for "+ageText(time.Since(last))+".", f.URL+"\n"+f.Error)
		}
	}
	s.fine(fmt.Sprintf("%d feeds, all fetched lately.", len(feeds)))
}

func cmpTime(a, b time.Time) time.Time {
	if a.IsZero() {
		return b
	}
	return a
}

func (n *NightCheck) podcastFeeds(ctx context.Context, s *checkSheet) {
	p := n.h.podcasts
	if p == nil || !p.Enabled() {
		s.skip("Switched off.")
		return
	}
	subs := p.subscribed()
	if len(subs) == 0 {
		s.skip("No podcasts yet.")
		return
	}
	for _, u := range subs {
		if f := p.feeds.cached(u); f != nil && f.Error != "" {
			s.of(u, "Podcast "+cmp.Or(f.Title, u)).put("warn", "Its episodes couldn't be fetched the last time.", u+"\n"+f.Error)
		}
	}
	s.fine(fmt.Sprintf("%d podcasts, all fetched.", len(subs)))
}

func (n *NightCheck) holidays(ctx context.Context, s *checkSheet) {
	c := n.h.calendars
	if c == nil || !c.Enabled() || len(n.h.store.Get().Calendars.Holidays) == 0 {
		s.skip("No holiday calendars.")
		return
	}
	k := c.hol.checked()
	switch late := time.Since(k.Last) - k.every(); {
	case k.Error != "":
		s.warn("The last look for changes in the holiday lists failed.", k.Error)
	case !k.Last.IsZero() && late > 24*time.Hour:
		s.warn("RaidPilot last looked for changes "+ageText(time.Since(k.Last))+" ago.", "")
	default:
		s.ok("The holiday lists are up to date.")
	}
}

func (n *NightCheck) timeline(ctx context.Context, s *checkSheet) {
	t := n.h.timeline
	if t == nil || !t.Enabled() {
		s.skip("Switched off.")
		return
	}
	t.mu.Lock()
	st := t.status
	t.mu.Unlock()
	if st.LastUpload.IsZero() {
		s.skip("No phone has sent anything yet.")
		return
	}
	if d := time.Since(st.LastUpload); d > 3*24*time.Hour {
		s.warn(fmt.Sprintf("%s last sent your places %s ago. Recording may have stopped on the phone.", cmp.Or(st.LastDevice, "Your phone"), ageText(d)), "")
		return
	}
	s.ok("The phone sent its places in the last days.")
}

var reLogVaries = regexp.MustCompile(`[0-9a-f]{8,}|\d+`)

// log groups the errors of the last day, so that one that comes back a hundred times is one line.
func (n *NightCheck) log(ctx context.Context, s *checkSheet) {
	since := time.Now().Add(-24 * time.Hour)
	if last := n.last(); last != nil && last.Start.After(since) {
		since = last.End
	}
	begin := time.Now()
	told := map[string]bool{}
	n.mu.Lock()
	if n.live != nil {
		begin = n.live.Start // what the check itself stirred up isn't news
		for _, i := range n.live.Items {
			if id, app := strings.CutPrefix(i.ID, "app-"); app && i.found() {
				told[id] = true // its errors are in that finding
			}
		}
	}
	n.mu.Unlock()
	type group struct {
		src, msg string
		n        int
		last     time.Time
	}
	groups := map[string]*group{}
	all := 0
	for _, e := range L.Find(LogQuery{Min: "error", Limit: logRingSize}) {
		if e.T.Before(since) || e.T.Before(n.from) || e.T.After(begin) || e.Src == "check" || told[e.Src] {
			continue
		}
		all++
		k := e.Src + "|" + reLogVaries.ReplaceAllString(clipLine(e.Msg, 120), "#")
		g := groups[k]
		if g == nil {
			g = &group{src: e.Src, msg: e.Msg}
			groups[k] = g
		}
		g.n++
		g.last = e.T
	}
	list := []*group{}
	for _, g := range groups {
		list = append(list, g)
	}
	slices.SortFunc(list, func(a, b *group) int {
		return cmp.Or(cmp.Compare(b.n, a.n), strings.Compare(a.src+a.msg, b.src+b.msg))
	})
	by := map[string][]*group{}
	order := []string{}
	for _, g := range list {
		if by[g.src] == nil {
			order = append(order, g.src)
		}
		by[g.src] = append(by[g.src], g)
	}
	for _, src := range order {
		sum, lines := 0, []string{}
		for i, g := range by[src] {
			sum += g.n
			if i < 5 {
				lines = append(lines, fmt.Sprintf("%d× %s (last %s)", g.n, clipLine(g.msg, 300), g.last.Local().Format("15:04")))
			}
		}
		s.of(src, "Errors from "+n.sourceName(src)).put("warn", fmt.Sprintf("%d since the last check. The most common: %s", sum, clipLine(by[src][0].msg, 160)), strings.Join(lines, "\n"))
	}
	s.fine("No errors since the last check.")
}

func (n *NightCheck) sourceName(src string) string {
	if a := n.h.apps.Get(src); a != nil {
		return a.def.Name
	}
	return map[string]string{"hub": "RaidPilot", "http": "RaidPilot's web server", "auth": "the sign-in", "backup": "backups", "unraid-api": "the Unraid API", "dialdeck": "DialDeck"}[src] + map[bool]string{true: "", false: src}[slices.Contains([]string{"hub", "http", "auth", "backup", "unraid-api", "dialdeck"}, src)]
}
