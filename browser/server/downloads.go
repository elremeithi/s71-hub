package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// A session saves its downloads in memory, in a folder of its own. Finished ones are copied to
// the downloads folder on the server, which the browser itself can't reach: it can't read what is
// there, change it, or fill the disk. Nothing opens them.
type keeper struct {
	dir      string
	uid, gid int
	max      int64 // bytes per file
}

const maxFiles = 200 // per session

// dropBox is a session's own downloads folder.
type dropBox struct {
	dir  string
	uid  int
	seen map[string]seenFile
	kept int
}

type seenFile struct {
	size int64
	at   time.Time
	done bool
}

// collect copies the files that are finished: whole, and unchanged since the last look (or, for
// the last look, since the browser has ended). It returns the new names in the downloads folder,
// and a problem for the person to know about.
func (k *keeper) collect(b *dropBox, last bool) (names []string, problem string) {
	if b.seen == nil {
		b.seen = map[string]seenFile{}
	}
	root, err := os.OpenRoot(b.dir) // nothing in it can point outside it
	if err != nil {
		return nil, ""
	}
	defer root.Close()
	d, err := root.Open(".")
	if err != nil {
		return nil, ""
	}
	entries, _ := d.Readdirnames(5000)
	d.Close()
	parts := map[string]bool{}
	for _, n := range entries {
		if strings.HasSuffix(n, ".part") {
			parts[n] = true
		}
	}
	for _, n := range entries {
		// While a file downloads, Firefox keeps it as <random>.<name>.part, with an empty file
		// under the final name.
		if parts[n] || b.kept >= maxFiles {
			continue
		}
		fi, err := root.Lstat(n)
		if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
			continue
		}
		was, known := b.seen[n]
		if known && was.done && was.size == fi.Size() && was.at.Equal(fi.ModTime()) {
			continue
		}
		b.seen[n] = seenFile{size: fi.Size(), at: fi.ModTime()}
		if !last && (!known || was.size != fi.Size() || !was.at.Equal(fi.ModTime())) {
			continue // look again next time
		}
		b.seen[n] = seenFile{size: fi.Size(), at: fi.ModTime(), done: true}
		b.kept++
		name, err := k.save(root, n, b.uid)
		if err != nil {
			log.Printf("a download wasn't kept: %v", err)
			problem = "A download couldn't be saved in the downloads folder: " + err.Error()
			continue
		}
		names = append(names, name)
	}
	return names, problem
}

func (k *keeper) save(root *os.Root, n string, uid int) (string, error) {
	// Not a link, and not waiting for ever on something that only looks like a file.
	in, err := root.OpenFile(n, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return "", err
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); !ok || !fi.Mode().IsRegular() || int(st.Uid) != uid {
		return "", errors.New("it isn't a file of this session")
	}
	if fi.Size() > k.max {
		return "", fmt.Errorf("it's larger than %d MB", k.max>>20)
	}
	out, name, err := k.create(safeName(n))
	if err != nil {
		return "", errors.New("the folder can't be written to")
	}
	size, err := io.Copy(out, io.LimitReader(in, k.max))
	if err == nil && size < fi.Size() {
		err = errors.New("it changed while it was being copied")
	}
	if err2 := out.Close(); err == nil {
		err = err2
	}
	if err != nil {
		os.Remove(filepath.Join(k.dir, name))
		return "", err
	}
	return name, nil
}

// create makes a new file, never over another one: report.pdf, then report (2).pdf.
func (k *keeper) create(name string) (*os.File, string, error) {
	ext := filepath.Ext(name)
	for i := 1; ; i++ {
		n := name
		if i > 1 {
			n = strings.TrimSuffix(name, ext) + " (" + strconv.Itoa(i) + ")" + ext
		}
		f, err := os.OpenFile(filepath.Join(k.dir, n), os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
		if errors.Is(err, os.ErrExist) && i < 1000 {
			continue
		}
		if err != nil {
			return nil, "", err
		}
		// Yours to read and change, and not a program.
		_ = f.Chown(k.uid, k.gid)
		_ = f.Chmod(0o664)
		return f, n, nil
	}
}

// safeName keeps a name that shows what the file is, on this server and on a PC: no path, no
// characters that are invisible or turn the text around (which can make "exe" look like "pdf"),
// and none that Windows refuses.
func safeName(n string) string {
	n = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == unicode.ReplacementChar:
			return -1
		case unicode.IsSpace(r):
			return ' '
		case strings.ContainsRune(`/\:*?"<>|`, r):
			return '_'
		}
		return r
	}, strings.ToValidUTF8(n, ""))
	n = strings.Trim(n, ". ")
	base, ext := strings.TrimSuffix(n, filepath.Ext(n)), filepath.Ext(n)
	if len(ext) > 20 {
		base, ext = n, ""
	}
	for len(base) > 150 { // whole characters
		r := []rune(base)
		base = string(r[:len(r)-1])
	}
	// Windows acts on these as soon as their folder is looked at (a shortcut's picture can come from
	// a stranger's server, which is then sent a sign-in), so they get a name it knows nothing of.
	switch strings.ToLower(ext) {
	case ".lnk", ".url", ".scf", ".pif", ".library-ms", ".search-ms", ".searchconnector-ms", ".theme", ".themepack", ".deskthemepack", ".ini", ".inf", ".website":
		ext += ".download"
	}
	switch stem, _, _ := strings.Cut(strings.ToUpper(base), "."); stem {
	case "", "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "LPT1", "LPT2", "LPT3":
		base = "download " + base
	}
	return strings.TrimSpace(base) + ext
}
