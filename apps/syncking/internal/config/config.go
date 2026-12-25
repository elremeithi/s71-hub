// Package config holds persistent agent configuration (config.json in the home dir).
package config

import (
	crand "crypto/rand"
	"encoding/json"
	"math/rand"
	"os"
	"path/filepath"
	"sync"
)

type ScheduleRule struct {
	Days     []int `json:"days"`     // 0=Sunday .. 6=Saturday
	FromHour int   `json:"fromHour"` // inclusive
	ToHour   int   `json:"toHour"`   // exclusive
	Up       int64 `json:"up"`       // KB/s, 0 = unlimited, -1 = paused
	Down     int64 `json:"down"`
}

type PendingJoin struct {
	Token  string   `json:"token"`
	Issuer string   `json:"issuer,omitempty"`
	Hosts  []string `json:"hosts,omitempty"`
	Status string   `json:"status,omitempty"` // waiting | pending-approval | denied
}

type FolderConfig struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Path         string       `json:"path"`
	Key          string       `json:"key,omitempty"`
	Paused       bool         `json:"paused,omitempty"`
	Selective    bool         `json:"selective,omitempty"`   // placeholders, download on demand
	SendOnly     bool         `json:"sendOnly,omitempty"`    // ignore incoming changes (backup source)
	KeepDeletes  bool         `json:"keepDeletes,omitempty"` // don't propagate local deletions
	Archive      bool         `json:"archive"`
	ArchiveDays  int          `json:"archiveDays"`
	RescanSecs   int          `json:"rescanSecs"`
	UseLAN       bool         `json:"useLan"`
	UseTracker   bool         `json:"useTracker"`
	UseRelay     bool         `json:"useRelay"`
	Hosts        []string     `json:"hosts,omitempty"` // predefined host:port
	Pending      *PendingJoin `json:"pending,omitempty"`
	Identity     bool         `json:"identity,omitempty"`
	Banned       []string     `json:"banned,omitempty"`     // device IDs refused for this folder
	Downgraded   []string     `json:"downgraded,omitempty"` // device IDs whose changes are not accepted
	CameraBackup bool         `json:"cameraBackup,omitempty"`
	Private      bool         `json:"private,omitempty"` // not shared with my other linked devices
	Evicted      []string     `json:"evicted,omitempty"` // bans set by My devices (private, removed from a device), lifted by undo
}

type Config struct {
	DeviceName        string         `json:"deviceName"`
	ListenPort        int            `json:"listenPort"`
	GUIAddr           string         `json:"guiAddr"`
	GUIUser           string         `json:"guiUser,omitempty"`
	GUIPassHash       string         `json:"guiPassHash,omitempty"`
	APIKey            string         `json:"apiKey"`
	LAN               bool           `json:"lan"`
	UseTracker        bool           `json:"useTracker"`
	UseRelay          bool           `json:"useRelay"`
	Trackers          []string       `json:"trackers"`
	Relays            []string       `json:"relays"`
	UploadLimit       int64          `json:"uploadLimit"`   // KB/s
	DownloadLimit     int64          `json:"downloadLimit"` // KB/s
	LimitLAN          bool           `json:"limitLan"`
	ScheduleEnabled   bool           `json:"scheduleEnabled"`
	Schedule          []ScheduleRule `json:"schedule,omitempty"`
	DefaultFolderPath string         `json:"defaultFolderPath"`
	ArchiveDays       int            `json:"archiveDays"`
	Suspended         bool           `json:"suspended,omitempty"`
	NotifyOnNewFiles  bool           `json:"notify"`
	AutoAdd           string         `json:"autoAdd,omitempty"`      // folders from linked devices: all | ondemand | off ("" = platform default)
	IdentitySkip      []string       `json:"identitySkip,omitempty"` // folders removed here that must not be auto-added again
	EvictedHere       []string       `json:"evictedHere,omitempty"`  // folders another of my devices removed from this one
	NetworkTime       int64          `json:"networkTime,omitempty"`  // version of the servers shared by my devices that this device uses
	HubServers        []string       `json:"hubServers,omitempty"`   // addresses of the server RaidPilot runs next to this Syncking
	Folders           []FolderConfig `json:"folders"`

	path string
	mu   sync.Mutex
}

const (
	DefaultTracker = "" // set to your syncking-server, e.g. https://tracker.example.com
	DefaultRelay   = "" // e.g. relay.example.com:38390
)

func Load(home string) (*Config, error) {
	p := filepath.Join(home, "config.json")
	c := &Config{path: p}
	b, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		host, _ := os.Hostname()
		if host == "" {
			host = "Syncking device"
		}
		c.DeviceName = host
		c.ListenPort = 20000 + rand.Intn(40000)
		c.GUIAddr = "127.0.0.1:8888"
		c.APIKey = randString(32)
		c.LAN, c.UseTracker, c.UseRelay = true, true, true
		if DefaultTracker != "" {
			c.Trackers = []string{DefaultTracker}
		}
		if DefaultRelay != "" {
			c.Relays = []string{DefaultRelay}
		}
		c.ArchiveDays = 30
		c.NotifyOnNewFiles = true
		uh, _ := os.UserHomeDir()
		c.DefaultFolderPath = filepath.Join(uh, "Syncking")
		if d := os.Getenv("SYNCKING_DATA"); d != "" { // containers: new folders go straight into the share
			c.DefaultFolderPath = filepath.Clean(d)
		}
		return c, c.Save()
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, c); err != nil {
		return nil, err
	}
	c.path = p
	return c, nil
}

func (c *Config) Lock()   { c.mu.Lock() }
func (c *Config) Unlock() { c.mu.Unlock() }

// Save writes atomically. Callers should not hold the lock.
func (c *Config) Save() error {
	c.mu.Lock()
	b, err := json.MarshalIndent(c, "", "  ")
	c.mu.Unlock()
	if err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}

func (c *Config) Folder(id string) *FolderConfig {
	for i := range c.Folders {
		if c.Folders[i].ID == id {
			return &c.Folders[i]
		}
	}
	return nil
}

func NewFolderConfig(id, name, path, key string, archiveDays int) FolderConfig {
	return FolderConfig{ID: id, Name: name, Path: path, Key: key, Archive: true, ArchiveDays: archiveDays,
		RescanSecs: 600, UseLAN: true, UseTracker: true, UseRelay: true}
}

func randString(n int) string {
	const a = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, n)
	_, _ = crand.Read(b)
	for i := range b {
		b[i] = a[int(b[i])%len(a)]
	}
	return string(b)
}

func Contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
