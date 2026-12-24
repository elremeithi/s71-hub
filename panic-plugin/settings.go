package main

// The plugin's settings, on the flash drive, and what it reads from the hub's own settings.

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Settings struct {
	Port      int            // 0: nothing listens; the web page and the commands still work
	Ranges    []netip.Prefix // more addresses that stay open: VPNs, other home networks
	VPNPorts  []int          // UDP ports a VPN on this server or in a container listens on, open to the internet
	Tailscale bool           // let Tailscale on this server keep its own connections
	Relay     bool           // while locked, answer phones through the hub's relay
}

const defaultPort = 5371

func defaults() Settings { return Settings{Port: defaultPort, Relay: true} }

var settingNames = []string{"PORT", "RANGES", "VPN_PORTS", "TAILSCALE", "RELAY"}

func (s *Settings) set(name, v string) error {
	v = strings.TrimSpace(v)
	words := strings.FieldsFunc(v, func(r rune) bool { return r == ' ' || r == ',' || r == '\n' || r == '\r' || r == '\t' })
	onOff := func(to *bool) error {
		if v != "yes" && v != "no" {
			return fmt.Errorf("%s is yes or no", name)
		}
		*to = v == "yes"
		return nil
	}
	switch name {
	case "PORT":
		if v == "off" {
			s.Port = 0
			return nil
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 1024 || n > 65535 {
			return errors.New("the port is a number from 1024 to 65535, or off")
		}
		s.Port = n
	case "RANGES":
		if len(words) > 30 {
			return errors.New("thirty ranges at most")
		}
		var out []netip.Prefix
		for _, w := range words {
			p, err := netip.ParsePrefix(w)
			if a, err2 := netip.ParseAddr(w); err2 == nil {
				p, err = netip.PrefixFrom(a, a.BitLen()), nil
			}
			if err != nil {
				return fmt.Errorf("%q isn't a range such as 100.64.0.0/10", w)
			}
			// a range that wide would be most of the internet, and a lock that cuts nothing
			if least := map[bool]int{true: 8, false: 32}[p.Addr().Is4()]; p.Bits() < least && !isPrivate(p) {
				return fmt.Errorf("%s is too wide: it would leave much of the internet open", p)
			}
			if p = p.Masked(); !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
		s.Ranges = out
	case "VPN_PORTS":
		if len(words) > 5 {
			return errors.New("five VPN ports at most")
		}
		var out []int
		for _, w := range words {
			n, err := strconv.Atoi(strings.TrimSuffix(w, "/udp"))
			if err != nil || n < 1 || n > 65535 {
				return fmt.Errorf("%q isn't a UDP port such as 51820", w)
			}
			if !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
		s.VPNPorts = out
	case "TAILSCALE":
		return onOff(&s.Tailscale)
	case "RELAY":
		return onOff(&s.Relay)
	default:
		return fmt.Errorf("there is no setting %s (there are %s)", name, strings.Join(settingNames, ", "))
	}
	return nil
}

func (s Settings) get(name string) string {
	yn := map[bool]string{true: "yes", false: "no"}
	var ws []string
	switch name {
	case "PORT":
		if s.Port == 0 {
			return "off"
		}
		return strconv.Itoa(s.Port)
	case "RANGES":
		for _, p := range s.Ranges {
			ws = append(ws, p.String())
		}
	case "VPN_PORTS":
		for _, p := range s.VPNPorts {
			ws = append(ws, strconv.Itoa(p))
		}
	case "TAILSCALE":
		return yn[s.Tailscale]
	case "RELAY":
		return yn[s.Relay]
	}
	return strings.Join(ws, " ")
}

// settings reads the file; a line that makes no sense keeps its default, so a damaged file
// never stops a lock.
func (a *App) settings() Settings {
	s := defaults()
	b, _ := os.ReadFile(filepath.Join(a.boot, "s71-panic.cfg"))
	for _, l := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		if ok && !strings.HasPrefix(k, "#") {
			_ = s.set(k, strings.Trim(strings.TrimSpace(v), `"`))
		}
	}
	return s
}

func (a *App) saveSettings(s Settings) error {
	var b strings.Builder
	for _, k := range settingNames {
		fmt.Fprintf(&b, "%s=\"%s\"\n", k, s.get(k))
	}
	return writeFile(filepath.Join(a.boot, "s71-panic.cfg"), []byte(b.String()))
}

// writeFile replaces a file whole, and waits until it's on the drive: the flash drive may be
// pulled or lose power at any time.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".new"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err2 := f.Sync(); err == nil {
		err = err2
	}
	if err2 := f.Close(); err == nil {
		err = err2
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ---------- the key shared with the hub ----------

func (a *App) hubKeyFile() string { return filepath.Join(a.boot, "hub.key") }

// hubKey is the text you put in the hub's container settings. It's made the first time.
func (a *App) hubKey() (string, error) {
	b, err := os.ReadFile(a.hubKeyFile())
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err // a flash drive that can't be read now: a new key would cut the hub off
	}
	if k := strings.TrimSpace(string(b)); len(k) >= 32 {
		return k, nil
	}
	return a.newHubKey()
}

func (a *App) newHubKey() (string, error) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	k := hex.EncodeToString(b)
	return k, writeFile(a.hubKeyFile(), []byte(k+"\n"))
}

// ---------- the hub's settings ----------

// hubConf is what the plugin needs from the hub's container settings. They're in the hub's
// Unraid template on the flash drive, so they're there with Docker and the array down.
type hubConf struct {
	hostDir              string // where the hub leaves files for the server, as s71-unlock knows it
	totp, password       string
	relayURL, relayToken string
}

func (a *App) hubConfs() (out []hubConf) {
	files, _ := filepath.Glob(filepath.Join(a.templates, "my-*.xml"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		var x struct {
			Repository string
			Config     []struct {
				Target string `xml:"Target,attr"`
				Value  string `xml:",chardata"`
			}
		}
		if err != nil || xml.Unmarshal(b, &x) != nil || !strings.Contains(strings.ToLower(x.Repository), "s71-hub") {
			continue
		}
		c := hubConf{hostDir: "/mnt/user/appdata/s71-hub/hub/host"}
		for _, v := range x.Config {
			t := strings.TrimSpace(v.Value)
			switch v.Target {
			case "/config":
				if strings.HasPrefix(t, "/") {
					c.hostDir = filepath.Join(t, "hub", "host")
				}
			case "HUB_TOTP_SECRET":
				c.totp = t
			case "HUB_PASSWORD":
				c.password = t
			case "RELAY_URL":
				c.relayURL = strings.TrimRight(t, "/")
			case "RELAY_TOKEN":
				c.relayToken = t
			}
		}
		out = append(out, c)
	}
	return out
}

func (c hubConf) kind() string {
	if c.totp != "" {
		return "totp"
	}
	return "password"
}

func (c hubConf) secret() string {
	if c.totp != "" {
		return c.totp
	}
	return c.password
}

// codeProof lets the hub say which code it checks without sending it: the hub makes the same
// from its own settings (hub/panicplugin.go).
func codeProof(hubKey, kind, secret string) string {
	m := hmac.New(sha256.New, []byte(hubKey))
	m.Write([]byte("s71-panic code\n" + kind + "\n" + secret))
	return hex.EncodeToString(m.Sum(nil))
}

// hubConf is the settings of the hub this plugin is paired with. With an error, the code can't
// be checked here, and then no phone can unlock here: it's never left out.
func (a *App) hubConf() (hubConf, error) {
	cs := a.hubConfs()
	if len(cs) == 0 {
		return hubConf{}, errors.New("the hub's Unraid template isn't on the flash drive, so your hub code can't be checked here")
	}
	proof := a.phones().Proof
	if proof == "" {
		return cs[0], errors.New("the hub hasn't connected to this plugin yet")
	}
	key, err := a.hubKey()
	if err != nil {
		return cs[0], err
	}
	for _, c := range cs {
		if c.secret() != "" && subtle.ConstantTimeCompare([]byte(codeProof(key, c.kind(), c.secret())), []byte(proof)) == 1 {
			return c, nil
		}
	}
	return cs[0], errors.New("the password or code in the hub's Unraid template isn't the one the hub uses, so your hub code can't be checked here")
}

// codeOK checks a hub code the way the hub does (totpOK in hub/auth.go): the authenticator
// code, one step of clock drift allowed, or the hub password when two-step sign-in is off.
func (c hubConf) codeOK(code string, now time.Time) bool {
	if c.totp == "" {
		return code != "" && c.password != "" && subtle.ConstantTimeCompare([]byte(code), []byte(c.password)) == 1
	}
	code = strings.TrimSpace(code)
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(strings.NewReplacer(" ", "", "-", "", "=", "").Replace(c.totp)))
	if err != nil || len(key) < 10 || len(code) != 6 {
		return false
	}
	ok := 0
	for d := int64(-1); d <= 1; d++ {
		var msg [8]byte
		binary.BigEndian.PutUint64(msg[:], uint64(now.Unix()/30+d))
		m := hmac.New(sha1.New, key)
		m.Write(msg[:])
		h := m.Sum(nil)
		o := h[len(h)-1] & 0x0f
		ok |= subtle.ConstantTimeCompare(fmt.Appendf(nil, "%06d", (binary.BigEndian.Uint32(h[o:o+4])&0x7fffffff)%1000000), []byte(code))
	}
	return ok == 1
}
