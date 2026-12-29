// Package core is the part of the RaidPilot app that doesn't depend on Windows: settings, the
// connection to the hub, clipboard sync and the local settings page. The Windows shell
// (tray, clipboard watcher, notifications) plugs in through Platform.
package core

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Protect and Unprotect seal the sign-in token for this Windows user (DPAPI). Other builds
// keep it as is.
var (
	Protect   = func(b []byte) ([]byte, error) { return b, nil }
	Unprotect = func(b []byte) ([]byte, error) { return b, nil }
)

// Settings are this PC's own choices. The never-sync rules come from the hub.
type Settings struct {
	NoSend        bool `json:"noSend"`        // don't send what is copied on this PC
	NoReceive     bool `json:"noReceive"`     // don't put text from other devices on this PC's clipboard
	AutoCopyCodes bool `json:"autoCopyCodes"` // no longer used: codes are always copied at once
	Autostart     bool `json:"autostart"`
	NoHistory     bool `json:"noHistory"`     // don't keep a history of synced items on this PC
	NoCodePopup   bool `json:"noCodePopup"`   // don't open the pop-up for one-time codes (still copied, and in the history)
	PopText       bool `json:"popText"`       // pop up text from other devices too
	PopImages     bool `json:"popImages"`     // pop up pictures from other devices too
	NoSigninPopup bool `json:"noSigninPopup"` // don't open the pop-up when a new browser asks to sign in
}

type Config struct {
	saveMu       sync.Mutex
	FolderSecret string       `json:"folderSecret,omitempty"`
	Pairs        []FolderPair `json:"pairs,omitempty"`
	mu           sync.Mutex
	path         string
	Server       string   `json:"server"`
	User         string   `json:"user"`
	Device       string   `json:"device"`
	TokenEnc     string   `json:"token,omitempty"` // sealed with Protect
	Settings     Settings `json:"settings"`
}

func LoadConfig(dir string) (*Config, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	c := &Config{path: filepath.Join(dir, "config.json")}
	b, err := os.ReadFile(c.path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, c); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Config) Save() error {
	c.saveMu.Lock()
	defer c.saveMu.Unlock()
	c.mu.Lock()
	b, _ := json.MarshalIndent(c, "", "  ")
	c.mu.Unlock()
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}

func (c *Config) Token() string {
	c.mu.Lock()
	enc := c.TokenEnc
	c.mu.Unlock()
	if enc == "" {
		return ""
	}
	raw, err := base64.StdEncoding.DecodeString(enc)
	if err != nil {
		return ""
	}
	t, err := Unprotect(raw)
	if err != nil {
		return ""
	}
	return string(t)
}

func (c *Config) SetToken(t string) error {
	enc := ""
	if t != "" {
		b, err := Protect([]byte(t))
		if err != nil {
			return err
		}
		enc = base64.StdEncoding.EncodeToString(b)
	}
	c.mu.Lock()
	c.TokenEnc = enc
	c.FolderSecret = ""
	c.Pairs = nil
	c.mu.Unlock()
	return c.Save()
}

func (c *Config) Get() (server, user, device string, s Settings) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.Server, c.User, c.Device, c.Settings
}

func (c *Config) Update(fn func(c *Config)) error {
	c.mu.Lock()
	fn(c)
	c.mu.Unlock()
	return c.Save()
}

// NormalizeServer turns "hub.example.com" into "https://hub.example.com".
func NormalizeServer(s string) (string, error) {
	s = strings.TrimRight(strings.TrimSpace(s), "/")
	if s == "" {
		return "", errors.New("enter the hub's address")
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	if !strings.HasPrefix(s, "https://") && !strings.HasPrefix(s, "http://") {
		return "", errors.New("the address must start with https://")
	}
	return s, nil
}

// DefaultDeviceName is how this PC is listed on the hub, e.g. "DESKTOP-7Q2 (Windows)".
func DefaultDeviceName() string {
	h, _ := os.Hostname()
	if h == "" {
		h = "PC"
	}
	return h + " (" + osLabel + ")"
}
