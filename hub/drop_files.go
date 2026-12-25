package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

// Drop's files: the one place where a name from a guest becomes a file on the server. Everything
// goes through a dropDir, which can't leave its folder:
//
//   - it holds the folder open (os.Root), and the system resolves every name inside that;
//   - each part of a path is looked at first: symbolic links aren't followed, wherever they lead,
//     and hidden names (Shelf's trash, unfinished uploads) don't exist;
//   - it works with the rights of PUID:PGID, not the hub's own (asFileUser), so even a mistake here
//     can't read the hub's settings, and what guests add belongs to PUID:PGID from the start.

var errDropGone = errors.New("not found")

const (
	dropDepth    = 32 // folders in folders
	dropMaxList  = 5000
	dropPartPre  = ".s71-drop-" // an unfinished upload: hidden, and left out of the hub's backups
	dropPartPost = ".part"
)

// asFileUser runs fn with the file rights of uid:gid. The system keeps these per thread (setfsuid),
// and takes root's power over other people's files away with them. The thread ends with fn, so the
// rest of the hub never runs on it. A hub that doesn't run as root has no other rights to give up.
func asFileUser(uid, gid int, fn func() error) error {
	if os.Geteuid() != 0 || uid <= 0 {
		return fn()
	}
	done := make(chan error, 1)
	go func() {
		defer func() {
			if p := recover(); p != nil { // the web server only catches what happens on its own goroutine
				done <- fmt.Errorf("file work failed: %v", p)
			}
		}()
		runtime.LockOSThread()                                                     // never unlocked: that ends the thread
		if _, _, e := syscall.RawSyscall(syscall.SYS_SETGROUPS, 0, 0, 0); e != 0 { // root's other groups
			done <- e
			return
		}
		_ = syscall.Setfsgid(gid)
		_ = syscall.Setfsuid(uid)
		// neither says whether it worked; asked for -1, they say what holds now
		now := func(call uintptr) int { v, _, _ := syscall.RawSyscall(call, ^uintptr(0), 0, 0); return int(int32(v)) }
		if now(syscall.SYS_SETFSUID) != uid || now(syscall.SYS_SETFSGID) != gid {
			done <- errors.New("couldn't take the file rights of PUID and PGID")
			return
		}
		done <- fn()
	}()
	return <-done
}

// dropVisible says whether guests may see and open a name that's there already.
func dropVisible(name string) bool {
	return name != "" && name[0] != '.' && len(name) <= 255 && utf8.ValidString(name) &&
		!strings.ContainsFunc(name, func(r rune) bool { return r == '/' || unicode.IsControl(r) })
}

// dropPath splits a path as the page sends it ("Day 1/beach.jpg"). "" is the folder itself.
func dropPath(p string) ([]string, error) {
	if p == "" {
		return nil, nil
	}
	parts := strings.Split(p, "/")
	if len(parts) > dropDepth {
		return nil, errDropGone
	}
	for _, s := range parts {
		if !dropVisible(s) {
			return nil, errDropGone
		}
	}
	return parts, nil
}

type dropDir struct{ root *os.Root }

func (d dropDir) Close() { _ = d.root.Close() }

// openDrop opens the folder at rel under base. A symbolic link on the way is refused.
func openDrop(base, rel string) (dropDir, error) {
	parts, err := dropPath(rel)
	if err != nil {
		return dropDir{}, err
	}
	r, err := os.OpenRoot(base)
	if err != nil {
		return dropDir{}, err
	}
	top := dropDir{r}
	defer top.Close()
	return top.sub(parts)
}

// sub opens a folder inside this one. The caller closes both.
func (d dropDir) sub(parts []string) (dropDir, error) {
	cur, err := d.root.OpenRoot(".")
	if err != nil {
		return dropDir{}, err
	}
	for _, name := range parts {
		next, err := dropStep(cur, name)
		_ = cur.Close()
		if err != nil {
			return dropDir{}, err
		}
		cur = next
	}
	return dropDir{cur}, nil
}

func dropStep(cur *os.Root, name string) (*os.Root, error) {
	was, err := cur.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !was.IsDir() { // a symbolic link isn't a folder here, whatever it points at
		return nil, errDropGone
	}
	next, err := cur.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	if is, err := next.Stat("."); err != nil || !os.SameFile(was, is) { // swapped in between
		_ = next.Close()
		return nil, errDropGone
	}
	return next, nil
}

// openFile opens one ordinary file in this folder: no folder, link, pipe or device.
func (d dropDir) openFile(name string, flag int) (*os.File, fs.FileInfo, error) {
	was, err := d.root.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !was.Mode().IsRegular() {
		return nil, nil, errDropGone
	}
	f, err := d.root.OpenFile(name, flag, 0)
	if err != nil {
		return nil, nil, err
	}
	is, err := f.Stat()
	if err != nil || !os.SameFile(was, is) {
		_ = f.Close()
		return nil, nil, errDropGone
	}
	return f, is, nil
}

// open opens the file at parts for reading.
func (d dropDir) open(parts []string) (*os.File, fs.FileInfo, error) {
	if len(parts) == 0 {
		return nil, nil, errDropGone
	}
	in, err := d.sub(parts[:len(parts)-1])
	if err != nil {
		return nil, nil, err
	}
	defer in.Close()
	return in.openFile(parts[len(parts)-1], os.O_RDONLY)
}

type dropFile struct {
	Name string `json:"n"`
	Dir  bool   `json:"d,omitempty"`
	Size int64  `json:"s,omitempty"`
	Time int64  `json:"t"`           // changed, in milliseconds
	Kind string `json:"k,omitempty"` // image | video | audio
}

// list gives the files and folders guests may see here, newest first. more: there are others.
func (d dropDir) list() (out []dropFile, more bool, err error) {
	f, err := d.root.Open(".")
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	names, err := f.Readdirnames(-1)
	if err != nil {
		return nil, false, err
	}
	out = []dropFile{}
	for _, n := range names {
		if !dropVisible(n) {
			continue
		}
		fi, err := d.root.Lstat(n)
		if err != nil || !fi.IsDir() && !fi.Mode().IsRegular() {
			continue
		}
		if len(out) == dropMaxList {
			more = true
			break
		}
		x := dropFile{Name: n, Dir: fi.IsDir(), Time: fi.ModTime().UnixMilli()}
		if !x.Dir {
			x.Size, x.Kind = fi.Size(), dropKind(n)
		}
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b dropFile) int {
		switch {
		case a.Dir != b.Dir:
			return map[bool]int{true: -1, false: 1}[a.Dir]
		case a.Dir:
			return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
		case a.Time != b.Time:
			return map[bool]int{true: -1, false: 1}[a.Time > b.Time]
		}
		return strings.Compare(a.Name, b.Name)
	})
	return out, more, nil
}

// folders lists the folders here, for the owner's picker.
func (d dropDir) folders() ([]string, error) {
	list, _, err := d.list()
	out := []string{}
	for _, x := range list {
		if x.Dir {
			out = append(out, x.Name)
		}
	}
	return out, err
}

// free is what the disk of this folder has left, and its size.
func (d dropDir) free() (free, size int64) {
	f, err := d.root.Open(".")
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	var st syscall.Statfs_t
	if syscall.Fstatfs(int(f.Fd()), &st) != nil {
		return 0, 0
	}
	return int64(st.Bavail) * int64(st.Bsize), int64(st.Blocks) * int64(st.Bsize)
}

// ---------- adding ----------

var reDropPart = regexp.MustCompile(`^` + regexp.QuoteMeta(dropPartPre) + `[0-9a-f]{32}` + regexp.QuoteMeta(dropPartPost) + `$`)

func dropPart(id string) string { return dropPartPre + id + dropPartPost }

// startPart makes the hidden file an upload grows in. Its mode is Shelf's: 0666 less the UMASK.
func (d dropDir) startPart(id string) error {
	f, err := d.root.OpenFile(dropPart(id), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return err
	}
	return f.Close()
}

func (d dropDir) openPart(id string) (*os.File, fs.FileInfo, error) {
	return d.openFile(dropPart(id), os.O_WRONLY)
}

func (d dropDir) removePart(id string) error { return d.root.Remove(dropPart(id)) }

// oldParts removes unfinished uploads nobody knows of any more, untouched for a day.
func (d dropDir) oldParts(known func(id string) bool) (n int) {
	f, err := d.root.Open(".")
	if err != nil {
		return 0
	}
	defer f.Close()
	names, _ := f.Readdirnames(-1)
	for _, name := range names {
		if !reDropPart.MatchString(name) || known(strings.TrimSuffix(strings.TrimPrefix(name, dropPartPre), dropPartPost)) {
			continue
		}
		if fi, err := d.root.Lstat(name); err == nil && fi.Mode().IsRegular() && time.Since(fi.ModTime()) > dropIdle && d.root.Remove(name) == nil {
			n++
		}
	}
	return n
}

// place gives a finished upload its name, or "name (2)" and so on when that's taken. It never
// replaces a file: the system refuses a name that exists, also one made at the same moment.
func (d dropDir) place(id, name string) (string, error) { return d.placeWith(d.root.Link, id, name) }

func (d dropDir) placeWith(link func(from, to string) error, id, name string) (string, error) {
	part := dropPart(id)
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 2; i < 10000; i++ {
		err := link(part, name)
		if err != nil && !errors.Is(err, fs.ErrExist) {
			// Not every disk has hard links. Then an empty file takes the name first.
			var f *os.File
			if f, err = d.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666); err == nil {
				_ = f.Close()
				if err = d.root.Rename(part, name); err != nil {
					_ = d.root.Remove(name)
				}
				return name, err
			}
		}
		if err == nil {
			_ = d.root.Remove(part) // if it stays, tidy removes it: it's only a second name of the file
			return name, nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return "", err
		}
		name = stem + " (" + strconv.Itoa(i) + ")" + ext
	}
	return "", fs.ErrExist
}

// ---------- names ----------

// dropSame are characters that look like a separator, a dot or one Windows doesn't take in names.
var dropSame = strings.NewReplacer(
	"/", "_", "\\", "_", "\u2044", "_", "\u2215", "_", "\u2216", "_", "\u29f5", "_", "\u29f8", "_", "\u29f9", "_", "\uff0f", "_", "\uff3c", "_", "\ufe68", "_",
	"\u1735", "_", "\u2571", "_", "\u2572", "_", "\u27cb", "_", "\u27cd", "_",
	"\u2024", ".", "\u2025", "..", "\uff0e", ".", "\ufe52", ".",
	":", "_", "*", "_", "?", "_", `"`, "_", "<", "_", ">", "_", "|", "_",
	"\u2236", "_", "\uff1a", "_", "\ua789", "_", "\ufe55", "_", "\ufe13", "_")

var (
	reDropReserved = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[0-9¹²³]|lpt[0-9¹²³]|conin\$|conout\$)( *\.|$)`)
	// Windows Explorer acts on these as soon as the folder is opened over the network, which can
	// give away the owner's Windows password (its hash) to a server the guest names in the file.
	reDropWindows = regexp.MustCompile(`(?i)(^desktop\.ini|^autorun\.inf|\.(lnk|scf|url|website|library-ms|searchconnector-ms|theme|themepack|deskthemepack))$`)
)

const dropNameMax = 200 // bytes; the disk takes 255, and " (2)" has to fit

// dropName makes the name a guest's file gets, from what their browser says. Hidden names, and the
// few that Windows acts on by itself, are refused.
func dropName(s string) (string, error) {
	s = dropSame.Replace(strings.ToValidUTF8(s, "_"))
	s = strings.Map(func(r rune) rune {
		switch {
		case strings.ContainsRune("\u115f\u1160\u3164\uffa0\u2800", r): // letters that show nothing
			return -1
		case unicode.IsPrint(r): // letters, digits, signs and the ordinary space
			return r
		case unicode.Is(unicode.Zs, r):
			return ' '
		}
		return -1 // control characters, and invisible ones that turn a name around
	}, s)
	s = strings.Trim(strings.Join(strings.Fields(s), " "), " ")
	s = strings.TrimRight(s, ". ")
	if s == "" {
		return "", errors.New("this file has no name that can be kept")
	}
	if s[0] == '.' {
		return "", errors.New("names that start with a dot can't be added: rename it first")
	}
	if reDropReserved.MatchString(s) {
		s = "_" + s
	}
	if len(s) > dropNameMax {
		ext := filepath.Ext(s)
		if len(ext) > 20 {
			ext = ""
		}
		s = strings.TrimRight(cutBytes(strings.TrimSuffix(s, ext), dropNameMax-len(ext)), ". ") + ext
	}
	if reDropWindows.MatchString(s) {
		return "", errors.New("this kind of file can't be added, because Windows opens it by itself")
	}
	return s, nil
}

// cutBytes cuts s to at most n bytes, between characters.
func cutBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// dropTypes are the files a browser may show on the page, with the type the hub gives them. The
// guest's browser has no say in it, and anything else is only ever downloaded.
var dropTypes = map[string][2]string{
	"jpg": {"image", "image/jpeg"}, "jpeg": {"image", "image/jpeg"}, "png": {"image", "image/png"}, "gif": {"image", "image/gif"},
	"webp": {"image", "image/webp"}, "avif": {"image", "image/avif"}, "bmp": {"image", "image/bmp"}, "heic": {"image", "image/heic"}, "heif": {"image", "image/heif"},
	"mp4": {"video", "video/mp4"}, "m4v": {"video", "video/mp4"}, "mov": {"video", "video/quicktime"}, "webm": {"video", "video/webm"}, "3gp": {"video", "video/3gpp"}, "mkv": {"video", "video/x-matroska"},
	"mp3": {"audio", "audio/mpeg"}, "m4a": {"audio", "audio/mp4"}, "aac": {"audio", "audio/aac"}, "ogg": {"audio", "audio/ogg"}, "oga": {"audio", "audio/ogg"}, "opus": {"audio", "audio/ogg"}, "wav": {"audio", "audio/wav"}, "flac": {"audio", "audio/flac"},
}

func dropType(name string) [2]string {
	return dropTypes[strings.ToLower(strings.TrimPrefix(filepath.Ext(name), "."))]
}
func dropKind(name string) string { return dropType(name)[0] }
