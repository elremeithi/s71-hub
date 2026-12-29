package core

import (
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// A single RaidPilot sign-in, with separate DPAPI-protected clipboard and file grants.
func (a *App) signWithFolders(server, user, password, code string) error {
	server, err := NormalizeServer(server)
	if err != nil {
		return err
	}
	u, err := url.Parse(server)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("use the HTTPS address of RaidPilot, without an app path")
	}
	_, _, device, _ := a.Cfg.Get()
	if device == "" {
		device = DefaultDeviceName()
	}
	auth, err := appLogin(server, user, password, code, device, true)
	if err != nil {
		return err
	}
	if len(auth.Token) != 64 || !strings.HasPrefix(auth.Folders, "rpf.") || len(auth.Folders) != 68 || !strings.EqualFold(auth.User, user) {
		return errors.New("RaidPilot did not grant folder access for this user")
	}
	folder, err := Protect([]byte(auth.Folders))
	if err != nil {
		return err
	}
	token, err := Protect([]byte(auth.Token))
	if err != nil {
		return err
	}
	if err = a.Cfg.Update(func(c *Config) {
		c.Server, c.User, c.Device = server, auth.User, device
		c.TokenEnc = base64.StdEncoding.EncodeToString(token)
		c.FolderSecret = base64.StdEncoding.EncodeToString(folder)
		c.Pairs = nil
	}); err != nil {
		return err
	}
	a.Start()
	return nil
}

func noFolderRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
