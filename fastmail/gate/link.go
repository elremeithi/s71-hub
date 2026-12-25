package main

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/url"
	"os"
	"os/exec"
	"strings"
)

// openURL asks the page that shows this browser to open a link, in the person's own browser.
// It's the way Xpra passes on a link that a program on the server opens.
var openURL = func(link string) error {
	out, err := exec.Command("/opt/xpra/bin/xpra", "control", "socket://"+os.Getenv("XPRA_SERVER_SOCKET"), "open-url", link).CombinedOutput()
	if err != nil {
		return errors.New(strings.TrimSpace(string(out)))
	}
	return nil
}

const maxLink = 16 << 10

// webLink takes http and https links only: never javascript:, file:, data: or another program's.
func webLink(s string) (string, error) {
	u, err := url.Parse(s)
	if err != nil || len(s) > maxLink || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" ||
		strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r == 0x7f }) {
		return "", errors.New("not a link to a web page")
	}
	return s, nil
}

// passLinks speaks to the extension (extension/background.js) in Firefox's "native messaging":
// each message is its length, in the machine's byte order, and then JSON.
func passLinks(in io.Reader, out io.Writer) error {
	log.SetPrefix("link: ")
	for {
		var n uint32
		if err := binary.Read(in, binary.NativeEndian, &n); err == io.EOF {
			return nil // Firefox closed
		} else if err != nil {
			return err
		}
		if n > 8*maxLink {
			return errors.New("too long a message")
		}
		b := make([]byte, n)
		if _, err := io.ReadFull(in, b); err != nil {
			return err
		}
		var q struct {
			Open string `json:"open"`
		}
		var a struct {
			Error string `json:"error,omitempty"`
		}
		link, err := "", json.Unmarshal(b, &q)
		if err == nil {
			link, err = webLink(q.Open)
		}
		if err == nil {
			err = openURL(link)
		}
		if err != nil {
			a.Error = err.Error()
			log.Printf("a link wasn't passed on: %v", err) // without the link: it's from someone's mail
		}
		b, _ = json.Marshal(a)
		if err := errors.Join(binary.Write(out, binary.NativeEndian, uint32(len(b))), func() error { _, err := out.Write(b); return err }()); err != nil {
			return err
		}
	}
}
