// Command gate is the Go part of the S71-Fastmail container. It is started as:
//
//	gate                  the sign-in page, the only thing that listens on the network, and behind
//	                      it Xpra on a private socket (xpra/gate); and the browser's way out (out.go)
//	gate check, validate  the container's health check, and a look at the settings before it starts
//	gate jail program…    becomes a program that has no network of its own (xpra/gate/jail)
//	gate jail-test        says what still gets out of there
//	gate link             started by Firefox: passes links on to the browser that shows the page (link.go)
package main

import (
	"cmp"
	"fmt"
	"log"
	"net"
	"os"

	"s71gate"
	"s71gate/jail"
	"s71gate/socks"
)

const runDir = "/run/s71"

var app = gate.App{ID: "fastmail", Name: "Fastmail", Env: "FM", Listen: ":8193",
	Hint: "Sign in to this page first. It isn't your Fastmail password.", NoPass: "Your mail is behind it, so it doesn't start without one."}

func main() {
	var err error
	switch arg := append(os.Args, "")[1]; arg {
	case "jail":
		err = jail.Run(os.Args[2:])
	case "jail-test":
		err = jail.Test()
	case "link":
		err = passLinks(os.Stdin, os.Stdout)
	default:
		gate.Main(app, func(g *gate.Gate) error {
			if err := wayOut(cmp.Or(os.Getenv("FM_NET_SOCKET"), runDir+"/net/out.sock")); err != nil {
				return err
			}
			g.ShowXpra(cmp.Or(os.Getenv("FM_XPRA_SOCKET"), runDir+"/screen/web.sock"))
			return nil
		})
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "s71-fastmail:", err)
		os.Exit(1)
	}
}

// wayOut opens the browser's way out, for as long as this program runs.
func wayOut(socket string) error {
	_ = os.Remove(socket)
	l, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	if err := os.Chmod(socket, 0o666); err != nil { // the browser runs as another user
		return err
	}
	o := &out{lookup: socks.Lookup, dial: socks.Dial, own: socks.OwnNetworks}
	go func() {
		log.Fatal("the way out stopped: ", socks.Serve(l, o.connect, o.refused))
	}()
	return nil
}
