package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func TestCollect(t *testing.T) {
	box, keep, home := t.TempDir(), t.TempDir(), t.TempDir()
	k := &keeper{dir: keep, uid: os.Getuid(), gid: os.Getgid(), max: 1000}
	b := &dropBox{dir: box, uid: os.Getuid()}
	put := func(n, s string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(box, n), []byte(s), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	secret := filepath.Join(home, "secret")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	put("report.pdf", "one")
	put("x1.movie.mp4.part", "half") // still coming in
	put("movie.mp4", "")
	_ = os.Symlink(secret, filepath.Join(box, "link.txt"))
	_ = os.Symlink("../"+filepath.Base(home)+"/secret", filepath.Join(box, "link2.txt"))
	_ = os.Mkdir(filepath.Join(box, "folder"), 0o755)
	_ = syscall.Mkfifo(filepath.Join(box, "pipe"), 0o600) // would keep a reader waiting for ever

	if n, p := k.collect(b, false); len(n) != 0 || p != "" { // it may still be growing
		t.Error("too early:", n, p)
	}
	if n, p := k.collect(b, false); !slices.Equal(n, []string{"report.pdf"}) || p != "" {
		t.Error(n, p)
	}
	if n, _ := k.collect(b, false); len(n) != 0 {
		t.Error("twice:", n)
	}
	fi, err := os.Stat(filepath.Join(keep, "report.pdf"))
	if err != nil || fi.Mode().Perm() != 0o664 {
		t.Error("a download is no program:", fi.Mode(), err)
	}
	// Another one of the same name goes next to it, and a link waiting in its place is left alone.
	put("report.pdf", "changed")
	_ = os.Symlink(secret, filepath.Join(keep, "report (2).pdf"))
	if n, _ := k.collect(b, true); !slices.Equal(n, []string{"report (3).pdf"}) {
		t.Error(n)
	}
	if b, _ := os.ReadFile(secret); string(b) != "secret" {
		t.Error("wrote through a link")
	}
	put("big.iso", strings.Repeat("x", 1001))
	if n, p := k.collect(b, true); len(n) != 0 || !strings.Contains(p, "larger") {
		t.Error(n, p)
	}
	b.uid++ // somebody else's file
	put("other.txt", "x")
	if n, p := k.collect(b, true); len(n) != 0 || p == "" {
		t.Error(n, p)
	}
	es, _ := os.ReadDir(keep)
	if len(es) != 3 {
		t.Error(es)
	}
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{
		"report.pdf":             "report.pdf",
		"../../etc/passwd":       "_.._etc_passwd",
		`a\b:c*?"<>|.txt`:        "a_b_c______.txt",
		"invoice\u202efdp.exe":   "invoicefdp.exe",
		"a\u200b\nb.txt":         "ab.txt",
		".bashrc":                "bashrc",
		"...":                    "download",
		"":                       "download",
		"CON.txt":                "download CON.txt",
		"nul":                    "download nul",
		"offer.lnk":              "offer.lnk.download",
		"Look here.URL":          "Look here.URL.download",
		"desktop.ini":            "desktop.ini.download",
		"autorun.inf":            "autorun.inf.download",
		"files.library-ms":       "files.library-ms.download",
		"setup.exe":              "setup.exe",
		"offer.lnk . ":           "offer.lnk.download",
		"bad\xff.txt":            "bad.txt",
		strings.Repeat("é", 200): strings.Repeat("é", 75),
	} {
		if got := safeName(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
