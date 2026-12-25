// Command gate is the only thing in the S71-Thunderbird container that listens on the network:
// the sign-in page, and behind it Xpra, which listens on a private socket. See xpra/gate.
package main

import (
	"cmp"
	"os"

	"s71gate"
)

var app = gate.App{ID: "thunderbird", Name: "Thunderbird", Env: "TB", Listen: ":8191",
	Hint: "Sign in to open your mail.", NoPass: "Thunderbird holds your mail, so it doesn't start without one."}

func main() {
	gate.Main(app, func(g *gate.Gate) error {
		g.ShowXpra(cmp.Or(os.Getenv("TB_XPRA_SOCKET"), "/run/s71/web.sock"))
		return nil
	})
}
