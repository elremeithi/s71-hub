// Command gate is the only thing in the S71-Thunderbird container that listens on the network:
// the sign-in page, and behind it Xpra, which listens on a private socket. See xpra/gate.
package main

import (
	"cmp"
	"net/http"
	"net/http/httputil"
	"os"

	"s71gate"
)

var app = gate.App{ID: "thunderbird", Name: "Thunderbird", Env: "TB", Listen: ":8191",
	Hint: "Sign in to open your mail.", NoPass: "Thunderbird holds your mail, so it doesn't start without one."}

func main() {
	gate.Main(app, func(g *gate.Gate) error {
		behind(g, cmp.Or(os.Getenv("TB_XPRA_SOCKET"), "/run/s71/web.sock"))
		return nil
	})
}

// behind puts Xpra behind the gate.
func behind(g *gate.Gate, socket string) {
	g.Healthy = func() error { return gate.XpraAnswers(socket) }
	g.Signed = page{gate.Xpra(app.Name, socket)}
}

type page struct{ xpra *httputil.ReverseProxy }

func (p page) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Not allowed.", http.StatusMethodNotAllowed)
		return
	}
	if r.Header.Get("Upgrade") != "" && !gate.SameOrigin(r) {
		http.Error(w, "Wrong origin.", http.StatusForbidden)
		return
	}
	if r.URL.Path == "/" && r.URL.RawQuery != "" {
		// Xpra's page takes settings from the address (other servers, a password): none here.
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	p.xpra.ServeHTTP(w, r)
}
