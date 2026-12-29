package core

import (
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"strings"
)

//go:embed ui
var uiFS embed.FS

// UI is the app's own window page, on 127.0.0.1 with a random port. Only requests carrying the
// secret key are answered, so web pages in a browser cannot drive it.
type UI struct {
	App  *App
	Key  string
	Addr string
	// Show brings the window to the front (a second start of the app asks for it).
	Show func()
	// Hide closes the pop-up (Esc on the page).
	Hide func()
	// Protocol handles an s71hub: link from a notification's button.
	Protocol func(link string)
}

func StartUI(a *App) (*UI, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	k := make([]byte, 24)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	u := &UI{App: a, Key: hex.EncodeToString(k), Addr: ln.Addr().String()}
	go http.Serve(ln, u.handler())
	return u, nil
}

// URL opens the page; the key travels in the fragment, which is never sent over the network.
func (u *UI) URL() string { return "http://" + u.Addr + "/#k=" + u.Key }

// ok checks a request comes from the app's own page: the right key, on the right address.
func (u *UI) ok(r *http.Request, key string) bool {
	return subtle.ConstantTimeCompare([]byte(key), []byte(u.Key)) == 1 &&
		(r.Host == u.Addr || r.Host == strings.Replace(u.Addr, "127.0.0.1", "localhost", 1))
}

func (u *UI) handler() http.Handler {
	mux := http.NewServeMux()
	static, _ := fs.Sub(uiFS, "ui")
	files := http.FileServer(http.FS(static))
	mux.Handle("GET /", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
		files.ServeHTTP(w, r)
	}))
	api := func(pattern string, h func(r *http.Request) (any, error)) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !u.ok(r, r.Header.Get("X-Key")) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			out, err := h(r)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			if err != nil {
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]any{"error": err.Error(), "needCode": errors.Is(err, ErrNeedCode)})
				return
			}
			if out == nil {
				out = map[string]bool{"ok": true}
			}
			json.NewEncoder(w).Encode(out)
		})
	}
	read := func(r *http.Request, v any) error {
		return json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxBytes*2)).Decode(v)
	}
	api("GET /api/state", func(r *http.Request) (any, error) { return u.App.State(), nil })
	api("POST /api/signin", func(r *http.Request) (any, error) {
		var in struct {
			Server, User, Password, Code, Device string
			Folders                              bool
		}
		if err := read(r, &in); err != nil {
			return nil, err
		}
		if strings.TrimSpace(in.Device) != "" {
			u.App.Cfg.Update(func(c *Config) { c.Device = strings.TrimSpace(in.Device) })
		}
		if in.Folders {
			return nil, u.App.signWithFolders(in.Server, strings.TrimSpace(in.User), in.Password, strings.TrimSpace(in.Code))
		}
		return nil, u.App.SignIn(in.Server, strings.TrimSpace(in.User), in.Password, strings.TrimSpace(in.Code))
	})
	api("POST /api/folders", func(r *http.Request) (any, error) {
		var in struct {
			Action, Local, Remote string
			Index                 int
		}
		if err := read(r, &in); err != nil {
			return nil, err
		}
		return nil, u.App.changeFolders(in.Action, in.Local, in.Remote, in.Index)
	})
	api("POST /api/signout", func(r *http.Request) (any, error) { u.App.SignOut(); return nil, nil })
	api("PUT /api/settings", func(r *http.Request) (any, error) {
		var in Settings
		if err := read(r, &in); err != nil {
			return nil, err
		}
		_, _, _, old := u.App.Cfg.Get()
		if in.Autostart != old.Autostart && u.App.P.SetAutostart != nil {
			if err := u.App.P.SetAutostart(in.Autostart); err != nil {
				return nil, err
			}
		}
		return u.App.State(), u.App.Cfg.Update(func(c *Config) { c.Settings = in })
	})
	mux.HandleFunc("GET /api/image/{id}", func(w http.ResponseWriter, r *http.Request) {
		// <img> can't send the key header: it comes in the query instead.
		if !u.ok(r, r.URL.Query().Get("k")) {
			http.Error(w, "forbidden", 403)
			return
		}
		b, typ, err := u.App.Image(r.PathValue("id"))
		if err != nil {
			http.Error(w, err.Error(), 404)
			return
		}
		w.Header().Set("Content-Type", typ)
		w.Header().Set("Cache-Control", "private, max-age=3600")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		if r.URL.Query().Get("download") == "1" {
			ext := map[string]string{"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp", "image/bmp": ".bmp"}[typ]
			w.Header().Set("Content-Disposition", `attachment; filename="clipboard-`+r.PathValue("id")+ext+`"`)
		}
		w.Write(b)
	})
	api("POST /api/history/clear", func(r *http.Request) (any, error) {
		u.App.ClearHistory()
		return u.App.State(), nil
	})
	api("POST /api/send", func(r *http.Request) (any, error) {
		var in struct{ Text string }
		if err := read(r, &in); err != nil {
			return nil, err
		}
		skipped, err := u.App.SendText(in.Text)
		return map[string]string{"skipped": skipped}, err
	})
	api("POST /api/copy", func(r *http.Request) (any, error) {
		var in struct{ ID string }
		if err := read(r, &in); err != nil {
			return nil, err
		}
		return nil, u.App.CopyItem(in.ID)
	})
	api("POST /api/open-hub", func(r *http.Request) (any, error) {
		server, _, _, _ := u.App.Cfg.Get()
		if server != "" && u.App.P.OpenURL != nil {
			u.App.P.OpenURL(server + "/#/clipboard")
		}
		return nil, nil
	})
	// A new browser asking to sign in to the hub: turn it down here, or go to the hub's page,
	// which asks for the number on the new screen.
	api("POST /api/signin-decline", func(r *http.Request) (any, error) {
		var in struct{ ID string }
		if err := read(r, &in); err != nil {
			return nil, err
		}
		res, err := u.App.DeclineSignin(in.ID)
		return map[string]string{"result": res}, err
	})
	api("POST /api/signin-open", func(r *http.Request) (any, error) {
		server, _, _, _ := u.App.Cfg.Get()
		if server != "" && u.App.P.OpenURL != nil {
			u.App.P.OpenURL(server + "/")
		}
		return nil, nil
	})
	api("POST /api/show", func(r *http.Request) (any, error) {
		if u.Show != nil {
			go u.Show()
		}
		return nil, nil
	})
	api("POST /api/hide", func(r *http.Request) (any, error) {
		if u.Hide != nil {
			go u.Hide()
		}
		return nil, nil
	})
	api("POST /api/protocol", func(r *http.Request) (any, error) {
		var in struct{ Link string }
		if err := read(r, &in); err != nil {
			return nil, err
		}
		if u.Protocol != nil {
			go u.Protocol(in.Link)
		}
		return nil, nil
	})
	return mux
}

// HandleLink runs an s71hub: link: "s71hub:copy?id=…" copies an item, anything else opens the window.
func (u *UI) HandleLink(link string) {
	rest, ok := strings.CutPrefix(link, "s71hub:")
	if !ok {
		return
	}
	rest = strings.TrimPrefix(rest, "//")
	if id, ok := strings.CutPrefix(rest, "copy?id="); ok {
		if err := u.App.CopyItem(strings.TrimRight(id, "/")); err != nil {
			u.App.notify(Note{Title: "Not copied", Body: err.Error()})
		}
		return
	}
	if u.Show != nil {
		u.Show()
	}
}
