package main

// How a paper's words are read. A PDF that has text gives it (pdftotext); pages that are only a picture,
// and photos, are read with Tesseract, in English and Arabic. Office files are opened here.
//
// The files can come from anywhere, so the programs never see the files themselves, only a copy in a
// folder of its own. They run as the user in PUID, behind the server's other work, with limits on time,
// memory and what they may write.

import (
	"archive/zip"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

const (
	dcMostFile  = 200 << 20 // the biggest file that's read
	dcMostText  = 4 << 20   // kept of one paper
	dcMostPages = 2000      // whose text is taken from a PDF
	dcMostScans = 150       // pages of one paper that are read as pictures
	dcFewWords  = 25        // letters on a page: with less than that it's a picture
)

// dcTypes are the files that count as documents, and how they're read.
var dcTypes = map[string]string{
	".pdf": "pdf", ".jpg": "image", ".jpeg": "image", ".png": "image", ".webp": "image", ".heic": "image", ".heif": "image", ".avif": "image", ".bmp": "image", ".tif": "tiff", ".tiff": "tiff",
	".docx": "office", ".xlsx": "office", ".pptx": "office", ".odt": "office", ".ods": "office", ".odp": "office", ".txt": "text", ".md": "text", ".csv": "text",
}

func dcType(name string) string { return dcTypes[strings.ToLower(path.Ext(name))] }

var (
	errDcLocked = errors.New("it has a password, so its words can't be read. The file is here all the same")
	errDcTools  = errors.New("this image of RaidPilot can't read documents: update the container")
	errDcBroken = errors.New("the file is damaged or isn't what its name says")
	errDcSlow   = errors.New("reading it took too long")
	errDcBig    = errors.New("it's too big to read")
)

// dcTurn: one paper at a time, whoever's it is.
var dcTurn = make(chan struct{}, 1)

// dcTools are the programs. In tests they're others.
type dcTools struct {
	tesseract, pdftotext, pdftoppm, pdfinfo, ffmpeg, heif string

	once  sync.Once
	langs string
	osd   bool
}

func newDcTools() *dcTools {
	heif := "heif-dec"
	if _, err := exec.LookPath(heif); err != nil {
		heif = "heif-convert" // its name until 2024
	}
	return &dcTools{tesseract: "tesseract", pdftotext: "pdftotext", pdftoppm: "pdftoppm", pdfinfo: "pdfinfo", ffmpeg: "ffmpeg", heif: heif}
}

func (t *dcTools) ready() bool {
	for _, x := range []string{t.tesseract, t.pdftotext, t.pdftoppm, t.pdfinfo, t.ffmpeg} {
		if _, err := exec.LookPath(x); err != nil {
			return false
		}
	}
	return true
}

// languages asks Tesseract once what it can read here.
func (t *dcTools) languages() (string, bool) {
	t.once.Do(func() {
		out, _ := exec.Command(t.tesseract, "--list-langs").CombinedOutput()
		have := strings.Fields(string(out))
		var langs []string
		for _, l := range []string{"ara", "eng"} {
			if slices.Contains(have, l) {
				langs = append(langs, l)
			}
		}
		t.langs, t.osd = strings.Join(langs, "+"), slices.Contains(have, "osd")
	})
	return t.langs, t.osd
}

// dcJob is one paper being read, in a folder of its own.
type dcJob struct {
	t        *dcTools
	uid, gid int
	dir      string
	in       string // the copy's name
}

// job makes the folder and puts a copy of the file in it. It says what the file's fingerprint is.
func (d *Documents) job(from io.Reader, ext string) (*dcJob, string, error) {
	work := filepath.Join(d.dir, "work")
	if err := os.MkdirAll(work, 0o711); err != nil {
		return nil, "", err
	}
	_ = os.Chmod(d.dir, 0o711) // the programs go through these two, and can't list them
	_ = os.Chmod(work, 0o711)
	j := &dcJob{t: d.tools, uid: d.h.cfg.PUID, gid: d.h.cfg.PGID, dir: filepath.Join(work, randHex(12)), in: "in" + strings.ToLower(ext)}
	if err := os.Mkdir(j.dir, 0o700); err != nil {
		return nil, "", err
	}
	sum, err := func() (string, error) {
		f, err := os.OpenFile(filepath.Join(j.dir, j.in), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return "", err
		}
		h := sha256.New()
		n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(from, dcMostFile+1))
		if e := f.Close(); err == nil {
			err = e
		}
		if err == nil && n > dcMostFile {
			err = errDcBig
		}
		return hex.EncodeToString(h.Sum(nil)), err
	}()
	if err == nil && os.Geteuid() == 0 {
		err = errors.Join(os.Chown(filepath.Join(j.dir, j.in), j.uid, j.gid), os.Chown(j.dir, j.uid, j.gid))
	}
	if err != nil {
		j.close()
		return nil, "", err
	}
	return j, sum, nil
}

func (j *dcJob) close() { _ = os.RemoveAll(j.dir) }

type dcCapped struct {
	bytes.Buffer
	most int
}

func (b *dcCapped) Write(p []byte) (int, error) {
	if left := b.most - b.Len(); left > 0 {
		b.Buffer.Write(p[:min(left, len(p))])
	}
	return len(p), nil
}

// run starts one of the programs and gives what it wrote.
func (j *dcJob) run(ctx context.Context, limit time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	full := args
	if n, err := exec.LookPath("nice"); err == nil {
		full = slices.Concat([]string{n, "-n", "19"}, full)
	}
	// 512 MB for a file it writes, 3 GB of memory
	full = slices.Concat([]string{"/bin/sh", "-c", `ulimit -f 1048576; ulimit -v 3145728; ulimit -c 0; exec "$@"`, "document"}, full)
	cmd := exec.Command(full[0], full[1:]...)
	cmd.Dir = j.dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + j.dir, "TMPDIR=" + j.dir, "LANG=C.UTF-8", "LC_ALL=C.UTF-8", "OMP_THREAD_LIMIT=1", "TESSDATA_PREFIX=" + os.Getenv("TESSDATA_PREFIX")}
	if os.Getenv("TESSDATA_PREFIX") == "" {
		cmd.Env = cmd.Env[:len(cmd.Env)-1]
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if os.Geteuid() == 0 && j.uid > 0 {
		cmd.SysProcAttr.Credential = &syscall.Credential{Uid: uint32(j.uid), Gid: uint32(j.gid)}
	}
	out, said := &dcCapped{most: 2 * dcMostText}, &tailBuffer{max: 2000}
	cmd.Stdout, cmd.Stderr = out, said
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return "", errDcTools
		}
		return "", err
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		case <-done:
		}
	}()
	err := cmd.Wait()
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // anything it left running
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return "", errDcSlow
	case ctx.Err() != nil:
		return "", ctx.Err()
	case err != nil:
		var gone *exec.ExitError
		if errors.As(err, &gone) && gone.ExitCode() == 127 {
			return "", errDcTools
		}
		if strings.Contains(strings.ToLower(said.String()), "password") {
			return "", errDcLocked
		}
		return "", fmt.Errorf("%w (%s)", errDcBroken, apkLine(said.String(), 160))
	}
	return out.String(), nil
}

// take reads a file that a program made. A link to somewhere else isn't followed.
func (j *dcJob) take(name string, most int64) ([]byte, error) {
	f, err := os.OpenFile(filepath.Join(j.dir, name), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errDcBroken
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() || fi.Size() > most {
		return nil, errDcBroken
	}
	return io.ReadAll(io.LimitReader(f, most))
}

// ---------- the pages ----------

// read gives the paper's text, page by page, and how many pages it has.
func (j *dcJob) read(ctx context.Context) (pages []string, count int, err error) {
	switch dcType(j.in) {
	case "pdf":
		return j.pdf(ctx)
	case "image":
		if err := j.picture(ctx); err != nil {
			return nil, 0, err
		}
		s, err := j.look(ctx, "page.pgm")
		return []string{s}, 1, err
	case "tiff": // it can have several pages, which Tesseract goes through by itself
		s, err := j.look(ctx, j.in)
		pages = strings.Split(strings.TrimSuffix(s, "\f"), "\f")
		return pages, len(pages), err
	case "office":
		b, err := j.take(j.in, dcMostFile)
		if err != nil {
			return nil, 0, err
		}
		s, err := officeText(b, path.Ext(j.in))
		return []string{s}, 0, err
	case "text":
		b, err := j.take(j.in, dcMostText)
		if err != nil {
			return nil, 0, errDcBig
		}
		return []string{dcPlainText(b)}, 0, nil
	}
	return nil, 0, errDcBroken
}

// dcSafe: ffmpeg goes by what's in a file, not by its name, and some kinds of file point to others. So
// only pictures, and nothing over the network.
var dcSafe = []string{"-v", "error", "-nostdin", "-y", "-threads", "1", "-protocol_whitelist", "file", "-format_whitelist", "image2,jpeg_pipe,png_pipe,webp_pipe,bmp_pipe,tiff_pipe,mov", "-i"}

// photo gives the name of a picture that ffmpeg can open. HEIC, what iPhones and some others make, isn't
// one: libheif's own program puts its pieces together, and turns it upright.
func (j *dcJob) photo(ctx context.Context) (string, error) {
	if e := path.Ext(j.in); e != ".heic" && e != ".heif" {
		return j.in, nil
	}
	if _, err := j.run(ctx, time.Minute, j.t.heif, "-q", "92", j.in, "photo.jpg"); err != nil {
		return "", err
	}
	for _, n := range []string{"photo.jpg", "photo-1.jpg"} { // a file with several has them numbered
		if fi, err := os.Lstat(filepath.Join(j.dir, n)); err == nil && fi.Mode().IsRegular() {
			return n, nil
		}
	}
	return "", errDcBroken
}

// picture makes a grey picture of a photo, upright, of a size that Tesseract reads well.
func (j *dcJob) picture(ctx context.Context) error {
	in, err := j.photo(ctx)
	if err == nil {
		_, err = j.run(ctx, time.Minute, slices.Concat([]string{j.t.ffmpeg}, dcSafe, []string{in, "-frames:v", "1",
			"-vf", "scale=w='if(gt(max(iw,ih),3400),iw*3400/max(iw,ih),if(lt(max(iw,ih),1700),iw*2,iw))':h=-1,format=gray", "page.pgm"})...)
	}
	return err
}

type dcSize struct{ w, h float64 } // in points, 72 to an inch

var reDcSize = regexp.MustCompile(`(?m)^Page +(\d+) size: +([\d.]+) x ([\d.]+) pts`)

func (j *dcJob) pdfPages(ctx context.Context) (int, map[int]dcSize, error) {
	s, err := j.run(ctx, time.Minute, j.t.pdfinfo, "-f", "1", "-l", strconv.Itoa(dcMostPages), j.in)
	if err != nil {
		return 0, nil, err
	}
	count := 0
	for l := range strings.Lines(s) {
		if v, ok := strings.CutPrefix(l, "Pages:"); ok {
			count, _ = strconv.Atoi(strings.TrimSpace(v))
		}
	}
	if count < 1 {
		return 0, nil, errDcBroken
	}
	sizes := map[int]dcSize{}
	for _, m := range reDcSize.FindAllStringSubmatch(s, -1) {
		n, _ := strconv.Atoi(m[1])
		w, _ := strconv.ParseFloat(m[2], 64)
		h, _ := strconv.ParseFloat(m[3], 64)
		sizes[n] = dcSize{w, h}
	}
	return count, sizes, nil
}

func (j *dcJob) pdf(ctx context.Context) ([]string, int, error) {
	count, sizes, err := j.pdfPages(ctx)
	if err != nil {
		return nil, 0, err
	}
	s, err := j.run(ctx, 3*time.Minute, j.t.pdftotext, "-layout", "-enc", "UTF-8", "-l", strconv.Itoa(dcMostPages), j.in, "-")
	if err != nil {
		return nil, count, err
	}
	pages := strings.Split(strings.TrimSuffix(s, "\f"), "\f")
	for len(pages) < min(count, dcMostPages) {
		pages = append(pages, "")
	}
	scans := 0
	for i := range pages {
		pages[i] = seenOnly(pages[i])
		if !pictureOnly(pages[i]) {
			continue
		}
		if scans++; scans > dcMostScans {
			break
		}
		if err := j.draw(ctx, i+1, sizes[i+1]); err != nil {
			if ctx.Err() != nil || errors.Is(err, errDcTools) {
				return nil, count, err
			}
			continue // one bad page
		}
		s, err := j.look(ctx, "page.pgm")
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, errDcTools) {
				return nil, count, err
			}
			continue
		}
		if letters(s) > letters(pages[i]) {
			pages[i] = s
		}
	}
	return pages, count, nil
}

// draw makes a picture of one page for Tesseract: 200 dots to an inch, fewer for a plan as big as a wall.
func (j *dcJob) draw(ctx context.Context, n int, size dcSize) error {
	dots := 200.0
	if long := max(size.w, size.h) / 72; long > 0 {
		dots = min(dots, 5000/long)
		if long*dots < 1500 { // a small card
			dots = min(600, 1500/long)
		}
	}
	p := strconv.Itoa(n)
	_, err := j.run(ctx, 2*time.Minute, j.t.pdftoppm, "-r", strconv.Itoa(max(1, int(dots))), "-gray", "-f", p, "-l", p, "-singlefile", j.in, "page")
	return err
}

// look reads a picture. A second look finds the words that stand alone, such as in the cells of a
// table with lines around them, which the first one takes for a drawing.
func (j *dcJob) look(ctx context.Context, img string) (string, error) {
	langs, osd := j.t.languages()
	if langs == "" {
		return "", errDcTools
	}
	mode := "3"
	if osd { // it also finds out which side is up
		mode = "1"
	}
	limit := 2 * time.Minute
	if dcType(img) == "tiff" {
		limit = 30 * time.Minute
	} else {
		img = j.unrule(img)
	}
	ask := func(mode string) (string, error) {
		s, err := j.run(ctx, limit, j.t.tesseract, img, "stdout", "-l", langs, "--psm", mode, "-c", "thresholding_method=2")
		if dcType(img) != "tiff" {
			s = strings.ReplaceAll(s, "\f", "")
		}
		return seenOnly(s), err
	}
	first, err := ask(mode)
	if err != nil && mode == "1" && ctx.Err() == nil { // too little on it to tell which side is up
		first, err = ask("3")
	}
	if err != nil {
		return "", err
	}
	if dcType(img) == "tiff" {
		return first, nil
	}
	more, err := ask("11")
	if err != nil {
		return first, ctx.Err()
	}
	return addWords(first, more), nil
}

// unrule makes a copy of a page without the lines of its tables, and gives the page itself if that
// can't be done.
func (j *dcJob) unrule(img string) string {
	b, err := j.take(img, 80<<20)
	if err != nil {
		return img
	}
	v, w, h, err := dcGrey(b)
	if err != nil {
		return img
	}
	name := "look-" + randHex(8) + ".pgm"
	f, err := os.OpenFile(filepath.Join(j.dir, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return img
	}
	_, err = f.Write(dcGreyFile(dcUnrule(v, w, h), w, h))
	if err == nil && os.Geteuid() == 0 {
		err = f.Chown(j.uid, j.gid)
	}
	if e := f.Close(); err != nil || e != nil {
		return img
	}
	return name
}

var reDcCents = regexp.MustCompile(`\d[.,]\d\d(?:\D|$)`)

// addWords puts the lines of a second look below the first, those with words that weren't there. An
// amount comes with the line before it, such as "Total amount due", unless the first look has an amount
// for that already: next to Arabic, Tesseract often makes a stray figure of it.
func addWords(first, more string) string {
	have := map[string]bool{}
	words := func(s string) []string {
		return strings.FieldsFunc(foldText(s), func(r rune) bool { return !wordRune(r) })
	}
	for _, w := range words(first) {
		have[w] = true
	}
	var b strings.Builder
	b.WriteString(strings.TrimRight(first, " \n"))
	known := func(label string) bool {
		ws := words(label)
		for l := range strings.Lines(first) {
			if !reDcCents.MatchString(foldText(l)) {
				continue
			}
			have := words(l)
			if !slices.ContainsFunc(ws, func(w string) bool { return !slices.Contains(have, w) }) {
				return true
			}
		}
		return false
	}
	isSum := func(label string) bool {
		low := foldText(label)
		return slices.ContainsFunc(dcSums, func(re *regexp.Regexp) bool { return re.MatchString(low) })
	}
	gap, label := "\n\n", ""
	for l := range strings.Lines(more) {
		ws, fresh, n := words(l), 0, 0
		if len(ws) == 0 {
			continue
		}
		before := label
		label = strings.TrimSpace(l)
		for _, w := range ws {
			if utf8.RuneCountInString(w) < 2 {
				continue
			}
			if n++; !have[w] {
				fresh++
			}
		}
		if fresh == 0 || fresh*2 < n {
			continue
		}
		for _, w := range ws {
			have[w] = true
		}
		label = "" // it's in there now
		if isSum(before) && reDcCents.MatchString(foldText(l)) && !known(before) {
			b.WriteString(gap + before)
			gap = "\n"
		}
		b.WriteString(gap + strings.TrimSpace(l))
		gap = "\n"
	}
	return b.String()
}

// seenOnly takes out what nobody sees (marks for the direction of writing), and lines without a word.
func seenOnly(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t' || r == '\f':
			return r
		case r == 0xa0:
			return ' '
		case r == utf8.RuneError || unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	var b strings.Builder
	empty := 0
	for l := range strings.Lines(s) {
		end := ""
		if strings.HasSuffix(l, "\n") {
			end = "\n"
		}
		l = strings.TrimRight(l, " \n")
		if n := letters(l); n < 2 && !strings.ContainsFunc(l, unicode.IsDigit) && !strings.Contains(l, "\f") {
			if empty++; empty == 1 && b.Len() > 0 {
				b.WriteString("\n")
			}
			continue
		}
		empty = 0
		b.WriteString(l + end)
	}
	return b.String()
}

func letters(s string) (n int) {
	for _, r := range s {
		if wordRune(r) {
			n++
		}
	}
	return n
}

// pictureOnly says that a page of a PDF has no text, or signs that stand for nothing: some programs
// leave out which letter a sign is.
func pictureOnly(s string) bool {
	n, all := 0, 0
	for _, r := range s {
		if unicode.IsSpace(r) {
			continue
		}
		all++
		if wordRune(r) && !unicode.Is(unicode.Co, r) {
			n++
		}
	}
	return n < dcFewWords || n*2 < all
}

// ---------- files that already hold their text ----------

func dcPlainText(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte("\xef\xbb\xbf")):
		b = b[3:]
	case bytes.HasPrefix(b, []byte("\xff\xfe")), bytes.HasPrefix(b, []byte("\xfe\xff")):
		u := make([]uint16, 0, len(b)/2)
		for i := 2; i+1 < len(b); i += 2 {
			if b[0] == 0xff {
				u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
			} else {
				u = append(u, uint16(b[i])<<8|uint16(b[i+1]))
			}
		}
		return seenOnly(string(utf16.Decode(u)))
	}
	if !utf8.Valid(b) { // an old file: Arabic Windows if most of it isn't plain letters, or else Western
		high := 0
		for _, c := range b {
			if c >= 0x80 {
				high++
			}
		}
		page := charmap.Windows1252
		if high*3 > len(b) {
			page = charmap.Windows1256
		}
		if s, err := page.NewDecoder().Bytes(b); err == nil {
			b = s
		}
	}
	return seenOnly(string(b))
}

var reOfficePart = map[string]*regexp.Regexp{
	".docx": regexp.MustCompile(`^word/(?:document|header\d*|footer\d*|footnotes|endnotes)\.xml$`),
	".xlsx": regexp.MustCompile(`^xl/(?:sharedStrings|worksheets/sheet\d+)\.xml$`),
	".pptx": regexp.MustCompile(`^ppt/(?:slides/slide\d+|notesSlides/notesSlide\d+)\.xml$`),
}

// officeText takes the words out of a Word, Excel, PowerPoint or OpenDocument file.
func officeText(b []byte, ext string) (string, error) {
	if bytes.HasPrefix(b, []byte("\xd0\xcf\x11\xe0")) { // how Office wraps a file with a password
		return "", errDcLocked
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return "", errDcBroken
	}
	want := reOfficePart[ext]
	if want == nil {
		want = regexp.MustCompile(`^content\.xml$`)
	}
	parts := slices.DeleteFunc(slices.Clone(z.File), func(f *zip.File) bool { return !want.MatchString(f.Name) })
	slices.SortStableFunc(parts, func(a, b *zip.File) int { // slide2 before slide10, and the text itself before its headers
		main := func(s string) int {
			if s == "word/document.xml" {
				return 0
			}
			return 1
		}
		return cmp.Or(cmp.Compare(main(a.Name), main(b.Name)), cmp.Compare(path.Dir(a.Name), path.Dir(b.Name)), cmp.Compare(len(a.Name), len(b.Name)), cmp.Compare(a.Name, b.Name))
	})
	if len(parts) == 0 {
		return "", errDcBroken
	}
	var out strings.Builder
	for _, f := range parts {
		r, err := f.Open()
		if err != nil {
			return "", errDcBroken
		}
		officeXML(&out, io.LimitReader(r, 64<<20), strings.HasPrefix(f.Name, "xl/worksheets/"))
		r.Close()
		out.WriteString("\n")
		if out.Len() > dcMostText {
			break
		}
	}
	return seenOnly(out.String()), nil
}

// officeXML writes the text of an office file's part. sheet: only what's written in the cells itself,
// since texts are kept apart and the rest are numbers.
func officeXML(out *strings.Builder, r io.Reader, sheet bool) {
	dec := xml.NewDecoder(r)
	dec.Strict = false
	inline, skip := 0, 0
	for out.Len() <= dcMostText {
		tok, err := dec.Token()
		if err != nil {
			return
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "is":
				inline++
			case "tab", "tc", "table-cell", "s":
				out.WriteString(" ")
			case "br", "line-break":
				out.WriteString("\n")
			case "instrText", "delText", "tracked-changes", "rPh":
				skip++
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "is":
				inline--
				out.WriteString("\n")
			case "p", "tr", "h", "si", "table-row":
				out.WriteString("\n")
			case "instrText", "delText", "tracked-changes", "rPh":
				skip--
			}
		case xml.CharData:
			if skip == 0 && (!sheet || inline > 0) {
				out.Write(t)
			}
		}
	}
}

// ---------- pictures of the pages ----------

// thumb makes the small picture of the list.
func (j *dcJob) thumb(ctx context.Context) ([]byte, error) { return j.show(ctx, 1, 420) }

// show makes a picture of a page to look at.
func (j *dcJob) show(ctx context.Context, n, size int) ([]byte, error) {
	var err error
	name := "show.jpg"
	p, long := strconv.Itoa(n), strconv.Itoa(size)
	switch dcType(j.in) {
	case "pdf":
		_, err = j.run(ctx, time.Minute, j.t.pdftoppm, "-jpeg", "-jpegopt", "quality=82", "-scale-to", long, "-f", p, "-l", p, "-singlefile", j.in, "show")
	case "image", "tiff":
		if n != 1 {
			return nil, errDcBroken
		}
		var in string
		if in, err = j.photo(ctx); err == nil {
			_, err = j.run(ctx, time.Minute, slices.Concat([]string{j.t.ffmpeg}, dcSafe, []string{in, "-frames:v", "1",
				"-vf", "scale=w='if(gt(iw,ih),min(iw," + long + "),-2)':h='if(gt(iw,ih),-2,min(ih," + long + "))'", "-q:v", "4", name})...)
		}
	default:
		return nil, errDcBroken
	}
	if err != nil {
		return nil, err
	}
	return j.take(name, 30<<20)
}
