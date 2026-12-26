package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type dcEnv struct {
	*apkEnv
	d          *Documents
	share      string
	owner, app *Session
	now        time.Time
	said       []string
}

func newDcEnv(t *testing.T) *dcEnv {
	share := t.TempDir()
	t.Setenv("SHELF_ROOT", share)
	was := mountinfoFile
	mountinfoFile = filepath.Join(share, "no-such-file")
	t.Cleanup(func() { mountinfoFile = was })
	a := newApkEnv(t)
	e := &dcEnv{apkEnv: a, d: a.h.documents, share: share, now: time.Date(2026, 12, 26, 10, 0, 0, 0, time.Local)}
	e.owner = a.on()
	tok, _ := a.h.auth.NewAppSession(httptest.NewRequest("POST", "/api/app/login", nil), "My phone", "android")
	e.app = &Session{App: true, ID: tok}
	e.d.now = func() time.Time { return e.now }
	e.d.tell = func(page, subject, text string) error { e.said = append(e.said, page+"|"+subject+"|"+text); return nil }
	e.d.routes(a.mux)
	return e
}

func (e *dcEnv) do(s *Session, method, path string, body any, want int) map[string]any {
	e.t.Helper()
	code, v, _ := e.call(s, method, path, body)
	if code != want {
		e.t.Fatalf("%s %s: %d %v, not %d", method, path, code, v, want)
	}
	return v
}

func (e *dcEnv) put(name, text string) {
	e.t.Helper()
	p := filepath.Join(e.share, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

// round looks through the folder and reads what's new, and gives the documents by title.
func (e *dcEnv) round(look bool) map[string]map[string]any {
	e.t.Helper()
	e.d.mu.Lock()
	e.d.want = look
	e.d.mu.Unlock()
	e.d.round(context.Background())
	out := map[string]map[string]any{}
	for _, x := range e.do(e.owner, "GET", "/api/documents", nil, 200)["documents"].([]any) {
		x := x.(map[string]any)
		out[x["title"].(string)] = x
	}
	return out
}

func (e *dcEnv) find(q string) (titles []string, v map[string]any) {
	e.t.Helper()
	v = e.do(e.owner, "GET", "/api/documents/find?q="+url.QueryEscape(q), nil, 200)
	for _, x := range v["found"].([]any) {
		e.d.mu.Lock()
		titles = append(titles, e.d.find(x.(map[string]any)["id"].(string)).Title)
		e.d.mu.Unlock()
	}
	return titles, v
}

const dcBill = "Harbour Water & Power\nTax invoice\nAccount number: 2045 118 776\nBill date: 03/12/2026\nDue date: 29/12/2026\nTotal amount due AED 758.75\n"

func TestDocuments(t *testing.T) {
	e := newDcEnv(t)
	e.do(e.owner, "POST", "/api/documents?name=a.txt", "hello there", 400) // no folder yet
	for _, bad := range []string{"", "/", "..", "../../etc", ".hidden/x", "a/.b"} {
		if bad == ".." || bad == "../../etc" { // stays inside
			continue
		}
		e.do(e.owner, "PUT", "/api/documents/settings", map[string]any{"folder": bad}, 400)
	}
	e.put("Papers/old/contract.txt", "Employment contract between the parties\nStart date 01/02/2025\nvalid until 31/01/2027\nعقد عمل")
	e.put("Papers/.hidden/x.txt", "secret")
	e.put("Papers/setup.exe", "MZ")
	e.put("Private/diary.txt", "nobody reads this zebra")
	if err := os.Symlink(filepath.Join(e.share, "Private/diary.txt"), filepath.Join(e.share, "Papers/link.txt")); err != nil {
		t.Fatal(err)
	}
	if v := e.do(e.owner, "GET", "/api/documents/folders", nil, 200); fmt.Sprint(v["folders"]) != "[Papers Private]" {
		t.Errorf("folders: %v", v)
	}
	if v := e.do(e.owner, "GET", "/api/documents/folders?path=/Papers", nil, 200); fmt.Sprint(v["folders"], v["path"]) != "[old]Papers" {
		t.Errorf("folders in one: %v", v)
	}
	e.do(e.owner, "GET", "/api/documents/folders?path=.s71-trash", nil, 400)
	e.do(e.owner, "GET", "/api/documents/folders?path=nowhere", nil, 400)
	e.do(e.owner, "PUT", "/api/documents/settings", map[string]any{"folder": "/Papers/"}, 200)
	v := e.do(e.owner, "POST", "/api/documents?name="+url.QueryEscape("../../IMG 1.txt")+"&mod=1700000000000", dcBill, 200)
	if v["had"] != false {
		t.Errorf("%v", v)
	}
	if v := e.do(e.owner, "POST", "/api/documents?name=again.txt", dcBill, 200); v["had"] != true {
		t.Errorf("the same paper is taken twice: %v", v)
	}
	e.do(e.owner, "POST", "/api/documents?name=virus.exe", "MZ", 400)
	e.do(e.owner, "POST", "/api/documents?name=empty.txt", "", 400)

	docs := e.round(true)
	if len(docs) != 2 {
		t.Fatalf("%d documents: %v", len(docs), docs)
	}
	bill := docs["Tax invoice, Harbour Water & Power"]
	if bill == nil || bill["kind"] != "bill" || bill["until"] != "2026-12-29" || bill["date"] != "2026-12-03" || bill["amount"] != "AED 758.75" || bill["path"] != "2026/IMG 1.txt" || bill["state"] != "ok" {
		t.Fatalf("the bill: %v (%v)", bill, docs)
	}
	if fi, err := os.Stat(filepath.Join(e.share, "Papers", bill["path"].(string))); err != nil || fi.ModTime().UnixMilli() != 1700000000000 {
		t.Errorf("the uploaded file: %v", err)
	}
	if des, _ := os.ReadDir(filepath.Join(e.share, "Papers/2026")); len(des) != 1 {
		t.Errorf("something is left over: %v", des)
	}
	if des, _ := os.ReadDir(filepath.Join(e.d.dir, "work")); len(des) != 0 {
		t.Errorf("work is left over: %v", des)
	}
	contract := docs["contract"]
	if contract["kind"] != "contract" || contract["until"] != "2027-01-31" {
		t.Errorf("the contract: %v", contract)
	}

	// finding
	for q, want := range map[string][]string{"2045118776": {bill["title"].(string)}, "عقد": {"contract"}, "parties": {"contract"}, "zebra": nil, "secret": nil, "due invoice": {bill["title"].(string)}, "due parties": nil} {
		if got, v := e.find(q); !slices.Equal(got, want) || v["near"] == true {
			t.Errorf("%s: %v, not %v (%v)", q, got, want, v)
		}
	}
	if got, v := e.find("emploiment"); !slices.Equal(got, []string{"contract"}) || v["near"] != true {
		t.Errorf("with a mistake: %v %v", got, v)
	}
	if _, v := e.find("due"); !strings.Contains(v["found"].([]any)[0].(map[string]any)["bit"].(map[string]any)["text"].(string), "Due date: 29/12/2026") {
		t.Errorf("the piece of text: %v", v)
	}

	// an app may add, and nothing else
	if v := e.do(e.app, "POST", "/api/documents?name=phone.txt", "Receipt No 88123\nTotal 10.75 AED", 200); len(v) != 2 {
		t.Errorf("an app is told more than it needs: %v", v)
	}
	id := bill["id"].(string)
	for _, c := range [][2]string{{"GET", ""}, {"GET", "/find?q=due"}, {"PUT", "/settings"}, {"GET", "/folders"}, {"POST", "/look"}, {"POST", "/clear"}, {"PUT", "/" + id}, {"DELETE", "/" + id}, {"POST", "/" + id + "/read"}, {"GET", "/" + id + "/text"}, {"GET", "/" + id + "/thumb"}, {"GET", "/" + id + "/page/1"}, {"GET", "/" + id + "/file"}} {
		if code, _, _ := e.call(e.app, c[0], "/api/documents"+c[1], nil); code != 403 {
			t.Errorf("an app: %s %s: %d", c[0], c[1], code)
		}
	}

	// what you say stays, and the file can be called so too
	set := map[string]any{"title": "Water bill", "kind": "bill", "who": "Harbour", "until": "2026-12-29", "date": "2026-12-03", "amount": "AED 758.75", "tags": []string{"#home", "Home", "water"}, "rename": true}
	got := e.do(e.owner, "PUT", "/api/documents/"+id, set, 200)
	if got["path"] != "2026/2026-12-03 Water bill.txt" || len(got["tags"].([]any)) != 2 || got["sure"] != true {
		t.Errorf("changed: %v", got)
	}
	e.do(e.owner, "PUT", "/api/documents/"+id, map[string]any{"title": " "}, 400)
	e.do(e.owner, "PUT", "/api/documents/"+id, map[string]any{"title": "x", "until": "2026-02-31"}, 400)
	e.do(e.owner, "PUT", "/api/documents/ffffffffffff", set, 404)
	e.do(e.owner, "POST", "/api/documents/"+id+"/read", nil, 200)
	docs = e.round(true)
	if x := docs["Water bill"]; x == nil || x["who"] != "Harbour" || x["state"] != "ok" || len(docs) != 3 {
		t.Fatalf("after reading it again: %v", docs)
	}

	// moved in Shelf: the same document; changed there: read again; taken away: gone, and back again
	file := filepath.Join(e.share, "Papers/2026/2026-12-03 Water bill.txt")
	moved := filepath.Join(e.share, "Papers/Home/bill.txt")
	if err := errorsJoin(os.MkdirAll(filepath.Dir(moved), 0o755), os.Rename(file, moved)); err != nil {
		t.Fatal(err)
	}
	if x := e.round(true)["Water bill"]; x == nil || x["id"] != id || x["path"] != "Home/bill.txt" {
		t.Errorf("moved: %v", x)
	}
	e.put("Papers/old/contract.txt", "Employment contract between the parties, a new one with a giraffe\nvalid until 31/01/2028")
	if x := e.round(true)["contract"]; x["until"] != "2028-01-31" {
		t.Errorf("changed: %v", x)
	}
	if got, _ := e.find("giraffe"); len(got) != 1 {
		t.Errorf("the new words aren't found: %v", got)
	}
	away := filepath.Join(e.share, "away.txt")
	if err := os.Rename(moved, away); err != nil {
		t.Fatal(err)
	}
	if x := e.round(true)["Water bill"]; x["gone"] == nil {
		t.Errorf("gone: %v", x)
	}
	if got, _ := e.find("harbour"); len(got) != 0 {
		t.Errorf("a file that's gone is found: %v", got)
	}
	if err := os.Rename(away, moved); err != nil {
		t.Fatal(err)
	}
	if x := e.round(true)["Water bill"]; x["gone"] != nil || x["id"] != id {
		t.Errorf("back again: %v", x)
	}

	// the whole folder can't be reached: nothing is taken out
	if err := os.Rename(filepath.Join(e.share, "Papers"), filepath.Join(e.share, "x")); err != nil {
		t.Fatal(err)
	}
	if docs := e.round(true); len(docs) != 3 || docs["contract"]["gone"] != nil {
		t.Errorf("without the folder: %v", docs)
	}
	if v := e.do(e.owner, "GET", "/api/documents", nil, 200); !strings.Contains(v["problem"].(string), "Papers") {
		t.Errorf("no problem said: %v", v["problem"])
	}
	if err := os.Rename(filepath.Join(e.share, "x"), filepath.Join(e.share, "Papers")); err != nil {
		t.Fatal(err)
	}

	// the file itself
	_, _, w := e.call(e.owner, "GET", "/api/documents/"+id+"/file", nil)
	if w.Body.String() != dcBill || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") {
		t.Errorf("the file: %v %q", w.Header(), w.Body)
	}
	if err := errorsJoin(os.Remove(moved), os.Symlink(filepath.Join(e.d.h.cfg.ConfigDir, "state.json"), moved)); err != nil {
		t.Fatal(err)
	}
	if code, _, w := e.call(e.owner, "GET", "/api/documents/"+id+"/file", nil); code == 200 {
		t.Errorf("a link out of the folder was followed: %q", w.Body)
	}
	if code, _, _ := e.call(e.owner, "DELETE", "/api/documents/"+id, nil); code == 200 {
		t.Error("a link was deleted as a document")
	}
	if err := os.Remove(moved); err != nil {
		t.Fatal(err)
	}
	e.put("Papers/Home/bill.txt", dcBill)

	// deleting puts the file into Shelf's trash
	e.do(e.owner, "DELETE", "/api/documents/"+id, nil, 200)
	list, _ := filepath.Glob(filepath.Join(e.share, ".s71-trash/*/bill.txt"))
	if len(list) != 1 {
		t.Errorf("not in the trash: %v", list)
	}
	if _, err := os.Stat(e.d.textFile(id)); err == nil {
		t.Error("its words are still here")
	}
	if err := os.Remove(filepath.Join(e.share, "Papers/old/contract.txt")); err != nil {
		t.Fatal(err)
	}
	e.round(true)
	if v := e.do(e.owner, "POST", "/api/documents/clear", nil, 200); v["forgotten"] != 1.0 {
		t.Errorf("clear: %v", v)
	}

	// what's kept is read again after a restart
	d2 := newDocuments(e.h)
	if len(d2.st.Docs) != 1 || d2.st.Folder != "Papers" {
		t.Errorf("after a restart: %+v", d2.st)
	}
	if err := os.WriteFile(e.d.file(), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.d.reload()
	e.do(e.owner, "PUT", "/api/documents/settings", map[string]any{"folder": "Papers"}, 400)
	if b, _ := os.ReadFile(e.d.file()); string(b) != "{" {
		t.Error("a list that can't be read was written over")
	}
}

func errorsJoin(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func TestDocumentReminders(t *testing.T) {
	e := newDcEnv(t)
	e.now = time.Date(2026, 12, 1, 8, 0, 0, 0, time.Local)
	e.put("Papers/bill.txt", strings.ReplaceAll(dcBill, "29/12/2026", "20/12/2026"))
	e.put("Papers/old.txt", "Insurance policy number 12345\nexpiry date 01/02/2020")
	e.do(e.owner, "PUT", "/api/documents/settings", map[string]any{"folder": "Papers"}, 200)
	e.round(true)
	day := func(d, h int) int {
		e.now = time.Date(2026, 12, d, h, 0, 0, 0, time.Local)
		n := len(e.said)
		e.round(false)
		e.round(false)
		return len(e.said) - n
	}
	for _, c := range [][3]int{{1, 10, 0}, {16, 10, 0}, {17, 8, 0}, {17, 9, 1}, {18, 9, 0}, {19, 12, 0}, {20, 9, 1}, {21, 9, 0}, {30, 9, 0}} {
		if n := day(c[0], c[1]); n != c[2] {
			t.Errorf("on the %dth at %d: %d reminders, not %d (%q)", c[0], c[1], n, c[2], e.said)
		}
	}
	if len(e.said) != 2 || !strings.Contains(e.said[0], "bill has to be paid in 3 days (20 December 2026), AED 758.75. RaidPilot read this date itself") || !strings.HasPrefix(e.said[0], "documents/") || !strings.Contains(e.said[1], "today") {
		t.Errorf("%q", e.said)
	}
	x := &dcDoc{Kind: "passport", Until: "2027-06-01", Title: "Passport"}
	at := func(s string) bool {
		d, _ := time.Parse(dcDay, s)
		_, ok := x.due(d)
		return ok
	}
	for _, c := range []struct {
		day  string
		want bool
	}{{"2026-10-01", false}, {"2026-11-10", true}, {"2026-11-11", false}, {"2027-04-10", true}, {"2027-05-30", true}, {"2027-05-31", false}, {"2027-06-03", true}, {"2027-06-04", false}} {
		if got := at(c.day); got != c.want {
			t.Errorf("passport on %s: %v (%v)", c.day, got, x.Told)
		}
	}
	if x.Until, x.Quiet = "2028-01-01", true; at("2027-12-31") {
		t.Error("a quiet one reminds")
	}
	x.Quiet, x.Remind = false, []int{5}
	if at("2027-12-20") || !at("2027-12-28") {
		t.Error("days of its own")
	}
	s := x.calEvent()
	for _, want := range []string{"DTSTART;VALUE=DATE:20280101\r\n", "DTEND;VALUE=DATE:20280102\r\n", "TRIGGER:-P4DT15H\r\n", "SUMMARY:Runs out: Passport\r\n"} {
		if !strings.Contains(s, want) {
			t.Errorf("no %q in %s", want, s)
		}
	}
	if err := calOne(calPageItem{Kind: "calendar"}, s); err != nil {
		t.Error(err)
	}
}

func TestDocumentsOffice(t *testing.T) {
	pack := func(files map[string]string) []byte {
		var b bytes.Buffer
		z := zip.NewWriter(&b)
		for n, s := range files {
			w, _ := z.Create(n)
			_, _ = w.Write([]byte(s))
		}
		z.Close()
		return b.Bytes()
	}
	for ext, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		".docx": {map[string]string{"word/document.xml": `<w:document xmlns:w="w"><w:body><w:p><w:r><w:t>Tenancy </w:t></w:r><w:r><w:t>contract</w:t></w:r></w:p><w:p><w:r><w:instrText>PAGE</w:instrText><w:t>عقد إيجار</w:t></w:r></w:p></w:body></w:document>`, "word/header1.xml": `<w:hdr xmlns:w="w"><w:p><w:t>Letterhead</w:t></w:p></w:hdr>`, "word/styles.xml": `<x>no</x>`},
			"Tenancy contract\nعقد إيجار\nLetterhead"},
		".xlsx": {map[string]string{"xl/sharedStrings.xml": `<sst><si><t>Rent</t></si><si><t>Water</t></si></sst>`, "xl/worksheets/sheet1.xml": `<worksheet><c><v>45000</v></c><c><is><t>Inline</t></is></c></worksheet>`}, "Rent\nWater\nInline"},
		".pptx": {map[string]string{"ppt/slides/slide10.xml": `<a:p xmlns:a="a"><a:t>ten</a:t></a:p>`, "ppt/slides/slide2.xml": `<a:p xmlns:a="a"><a:t>two</a:t></a:p>`}, "two\nten"},
		".odt":  {map[string]string{"content.xml": `<office:x xmlns:office="o" xmlns:text="t"><text:h>Title</text:h><text:p>a<text:s/>b</text:p></office:x>`}, "Title\na b"},
	} {
		s, err := officeText(pack(c.files), ext)
		if got := strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r == '\n' }), "\n"); err != nil || got != c.want {
			t.Errorf("%s: %q %v, not %q", ext, got, err, c.want)
		}
	}
	if _, err := officeText([]byte("\xd0\xcf\x11\xe0 and so on"), ".docx"); err != errDcLocked {
		t.Errorf("with a password: %v", err)
	}
	if _, err := officeText([]byte("nothing"), ".docx"); err != errDcBroken {
		t.Errorf("broken: %v", err)
	}
	for in, want := range map[string]string{"\xef\xbb\xbfhello": "hello", "\xff\xfeh\x00i\x00": "hi", "caf\xe9 au lait, s'il vous pla\xeet": "café au lait, s'il vous plaît", "\xdd\xc7\xca\xe6\xd1\xc9": "فاتورة"} {
		if got := dcPlainText([]byte(in)); got != want {
			t.Errorf("%q: %q, not %q", in, got, want)
		}
	}
	// Next to Arabic the first look made "5 0" of the amount, and the second one has it below its label.
	if got := addWords("Electricity 412.50\n5 0 المبلغ المستحق Total amount due\n", "Electricity\n412.80\nالمبلغ المستحق\nTotal amount due\n\nAED 758.75\n"); got != "Electricity 412.50\n5 0 المبلغ المستحق Total amount due\n\n412.80\nTotal amount due\nAED 758.75" {
		t.Fatalf("%q", got)
	} else if g := guessPaper("Tax invoice for water\n"+got, "a.pdf", nil, time.Now()); g.Amount != "AED 758.75" {
		t.Fatalf("%+v", g)
	}
	if got := addWords("Harbour Water\nDue date 24/12/2026\n", "Harbour\nAED 758.75\n412.50\nDue date\n|\n"); got != "Harbour Water\nDue date 24/12/2026\n\nAED 758.75\n412.50" {
		t.Errorf("a second look: %q", got)
	}
}

// The programs themselves, where they're installed: as they are in the image.
func TestDocumentsWithTheRealPrograms(t *testing.T) {
	e := newDcEnv(t)
	if !e.d.tools.ready() {
		t.Skip("tesseract, pdftotext or ffmpeg isn't installed")
	}
	if l, _ := e.d.tools.languages(); l != "ara+eng" {
		t.Skip("Tesseract has no Arabic here: ", l)
	}
	for _, n := range []string{"bill.pdf", "scan.pdf", "photo.jpg", "photo.heic", "locked.pdf"} {
		b, err := os.ReadFile("testdata/documents/" + n)
		if err != nil {
			t.Fatal(err)
		}
		e.put("Papers/"+n, string(b))
	}
	e.put("Papers/broken one.pdf", "%PDF-1.4 but nothing more")
	e.put("Papers/broken three.png", "ffconcat version 1.0\nfile in.png\nfile bill.pdf\n")
	e.put("Papers/broken two.jpg", "\xff\xd8 but nothing more")
	e.do(e.owner, "PUT", "/api/documents/settings", map[string]any{"folder": "Papers"}, 200)
	e.round(true)
	docs := e.do(e.owner, "GET", "/api/documents", nil, 200)["documents"].([]any)
	by := func(p string) map[string]any {
		for _, x := range docs {
			if x := x.(map[string]any); x["path"] == p {
				return x
			}
		}
		t.Fatalf("no %s in %v", p, docs)
		return nil
	}
	for _, n := range []string{"bill.pdf", "scan.pdf"} { // one with text in it, one that's a picture
		if x := by(n); x["kind"] != "bill" || x["until"] != "2026-12-24" || x["amount"] != "AED 758.75" || x["state"] != "ok" || x["thumb"] != true || x["pages"] != 1.0 {
			t.Errorf("%s: %v", n, x)
		}
	}
	for _, n := range []string{"photo.jpg", "photo.heic"} {
		if _, err := exec.LookPath(e.d.tools.heif); err != nil && n == "photo.heic" {
			t.Log("without libheif's program")
			continue
		}
		if x := by(n); x["kind"] != "warranty" || x["until"] != "2027-03-14" || x["state"] != "ok" || x["thumb"] != true {
			t.Errorf("%s: %v", n, x)
		}
	}
	for _, p := range []string{"broken three.png"} { // a playlist that says it's a picture
		if x := by(p); x["state"] != "failed" {
			t.Errorf("%s: %v", p, x)
		}
	}
	if x := by("locked.pdf"); x["state"] != "locked" {
		t.Errorf("locked: %v", x)
	}
	for _, n := range []string{"broken one.pdf", "broken two.jpg"} {
		if x := by(n); x["state"] != "failed" || x["error"] == nil {
			t.Errorf("%s: %v", n, x)
		}
	}
	for _, q := range []string{"الكهرباء والمياه", "2045118776", "total amount due"} {
		if got, _ := e.find(q); len(got) < 2 {
			t.Errorf("%s: only %v", q, got)
		}
	}
	id := by("scan.pdf")["id"].(string)
	for _, p := range []string{"/thumb", "/page/1", "/page/1"} {
		if code, _, w := e.call(e.owner, "GET", "/api/documents/"+id+p, nil); code != 200 || http.DetectContentType(w.Body.Bytes()) != "image/jpeg" {
			t.Errorf("%s: %d %s", p, code, http.DetectContentType(w.Body.Bytes()))
		}
	}
	if code, _, _ := e.call(e.owner, "GET", "/api/documents/"+id+"/page/7", nil); code == 200 {
		t.Error("a page that isn't there")
	}
	if _, err := exec.LookPath("nice"); err != nil {
		t.Error("no nice")
	}
	j, _, err := e.d.job(strings.NewReader("x"), ".pdf")
	if err != nil {
		t.Fatal(err)
	}
	defer j.close()
	if err := os.Symlink("/etc/passwd", filepath.Join(j.dir, "show.jpg")); err != nil {
		t.Fatal(err)
	}
	if b, err := j.take("show.jpg", 1<<20); err == nil {
		t.Errorf("a link was followed: %q", b)
	}
	from := time.Now()
	if _, err := j.run(context.Background(), 200*time.Millisecond, "sleep", "20"); err != errDcSlow || time.Since(from) > 5*time.Second {
		t.Errorf("a program that hangs: %v after %s", err, time.Since(from))
	}
	b, _ := json.Marshal(docs)
	if strings.Contains(string(b), e.share) || strings.Contains(string(b), e.d.dir) {
		t.Errorf("the server's own paths: %s", b)
	}
}

// The dates in a calendar of their own, with the real Radicale.
func TestDocumentsCalendar(t *testing.T) {
	h, _, _ := calEnv(t)
	calOn(t, h)
	d := h.documents
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, time.Local)
	d.now = func() time.Time { return now }
	ctx := context.Background()
	d.st.Folder = "Papers"
	d.st.Docs = []*dcDoc{{ID: plID(), Path: "a.pdf", Title: "Passport, Sara", Kind: "passport", Until: "2027-06-01", State: "ok"}, {ID: plID(), Path: "b.pdf", Title: "فاتورة; water", Kind: "bill", Until: "2026-12-20", Amount: "AED 10"},
		{ID: plID(), Path: "c.pdf", Title: "long over", Kind: "bill", Until: "2020-01-01"}, {ID: plID(), Path: "d.pdf", Title: "quiet", Kind: "bill", Until: "2026-12-30", Quiet: true}}
	if err := d.setCalendar(ctx, true); err != nil {
		t.Fatal(err)
	}
	names := func() string {
		t.Helper()
		d.syncCalendar(ctx)
		if d.calErr != "" {
			t.Fatal(d.calErr)
		}
		it, err := h.calendars.item(ctx, d.st.Cal)
		if err != nil {
			t.Fatal(err)
		}
		_, b, err := h.calendars.do(ctx, h.calendars.owner, "GET", it.path(), "", nil)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for l := range strings.Lines(string(b)) {
			if s, ok := strings.CutPrefix(strings.TrimSpace(l), "SUMMARY:"); ok {
				out = append(out, s)
			}
		}
		slices.Sort(out)
		return strings.Join(out, "|")
	}
	if got := names(); got != `Pay by: فاتورة\; water|Runs out: Passport\, Sara` {
		t.Errorf("first: %q", got)
	}
	d.st.Docs[1].Done, d.st.Docs[0].Title = true, "Passport"
	if got := names(); got != "Runs out: Passport" {
		t.Errorf("paid and renamed: %q", got)
	}
	rev := d.st.Rev
	d.syncCalendar(ctx)
	if d.st.Rev != rev {
		t.Error("nothing changed, and it wrote again")
	}
	id := d.st.Cal
	if err := h.calendars.remove(ctx, id); err != nil { // by hand, on the Calendar page
		t.Fatal(err)
	}
	d.st.Docs[1].Done = false
	d.syncCalendar(ctx)
	if d.st.Cal != "" || d.calErr != "" {
		t.Errorf("after somebody deleted it: %q %q", d.st.Cal, d.calErr)
	}
	if err := errorsJoin(d.setCalendar(ctx, true), d.setCalendar(ctx, false)); err != nil || d.st.Cal != "" {
		t.Errorf("on and off: %v", err)
	}
}
