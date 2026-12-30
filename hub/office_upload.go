package main

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
	"unicode/utf8"
)

const officeUploadLimit = 64 << 20

var officePackages = map[string]struct{ part, kind string }{
	".docx": {"word/document.xml", "wordprocessingml.document"},
	".xlsx": {"xl/workbook.xml", "spreadsheetml.sheet"},
	".pptx": {"ppt/presentation.xml", "presentationml.presentation"},
}

// Inspect the package in place. Reject encrypted, macro and ambiguous packages.
// No member is extracted to the filesystem.
func validOfficePackage(f *os.File, n int64, ext string) bool {
	spec, ok := officePackages[ext]
	if !ok {
		return false
	}
	z, err := zip.NewReader(f, n)
	if err != nil || len(z.File) > 10000 {
		return false
	}
	var total uint64
	found, main := false, false
	seen := map[string]bool{}
	for _, item := range z.File {
		name := strings.TrimSuffix(item.Name, "/")
		key := strings.ToLower(name)
		if !fs.ValidPath(name) || strings.ContainsAny(name, "\\:") || seen[key] || item.Flags&1 != 0 || item.Mode()&os.ModeSymlink != 0 || strings.HasSuffix(key, "vbaproject.bin") || strings.Contains(key, "/activex/") {
			return false
		}
		seen[key] = true
		if item.UncompressedSize64 > 256<<20-total {
			return false
		}
		total += item.UncompressedSize64
		if item.FileInfo().IsDir() {
			continue
		}
		r, e := item.Open()
		if e != nil {
			return false
		}
		if name == spec.part {
			d := xml.NewDecoder(r)
			for {
				token, err := d.Token()
				if err == io.EOF {
					break
				}
				if err != nil {
					r.Close()
					return false
				}
				if v, ok := token.(xml.StartElement); ok && !main {
					main = v.Name.Local == map[string]string{".docx": "document", ".xlsx": "workbook", ".pptx": "presentation"}[ext]
					if !main {
						r.Close()
						return false
					}
				}
			}
			r.Close()
		} else if name == "[Content_Types].xml" {
			if item.UncompressedSize64 > 1<<20 {
				r.Close()
				return false
			}
			b, e := io.ReadAll(io.LimitReader(r, 1<<20+1))
			r.Close()
			var types struct {
				XMLName   xml.Name `xml:"Types"`
				Overrides []struct {
					Part string `xml:"PartName,attr"`
					Type string `xml:"ContentType,attr"`
				} `xml:"Override"`
			}
			if e != nil || xml.Unmarshal(b, &types) != nil || strings.Contains(strings.ToLower(string(b)), "macroenabled") {
				return false
			}
			for _, v := range types.Overrides {
				if v.Part == "/"+spec.part && v.Type == "application/vnd.openxmlformats-officedocument."+spec.kind+".main+xml" {
					found = true
				}
			}
		} else {
			size, err := io.Copy(io.Discard, io.LimitReader(r, int64(item.UncompressedSize64)+1))
			r.Close()
			if err != nil || size != int64(item.UncompressedSize64) || name == spec.part && size == 0 {
				return false
			}
		}
	}
	return found && main
}

func (o *Office) uploadDocument(w http.ResponseWriter, r *http.Request, _ *Session) {
	fail := func(status int, msg string) { jsonErr(w, status, errors.New(msg)) }
	q := r.URL.Query()
	name, dir := q.Get("name"), q.Get("dir")
	ext := strings.ToLower(path.Ext(name))
	a := officeAppFor(name)
	if _, ok := officePackages[ext]; !ok || a == nil || !utf8.ValidString(name) || len(name) > 180 || name != cleanShareName(name) || len(q["name"]) != 1 || len(q["dir"]) > 1 {
		fail(400, "Choose a DOCX, XLSX or PPTX document with a valid filename")
		return
	}
	_, editors := o.installed()
	if editors == "" {
		fail(409, "Install Office first")
		return
	}
	if fi, err := os.Stat(path.Join(editors, a.ID, "index.html")); err != nil || !fi.Mode().IsRegular() {
		fail(409, "This editor is unavailable")
		return
	}
	if r.ContentLength > officeUploadLimit {
		fail(413, "Choose a document up to 64 MiB")
		return
	}
	if dir != "" && (!fs.ValidPath(dir) || dir != strings.TrimSpace(dir) || strings.ContainsAny(dir, "\\:")) {
		fail(400, "Invalid folder")
		return
	}
	if _, err := o.h.shelfDir(dir); err != nil {
		fail(400, "Invalid folder")
		return
	}
	root, err := os.OpenRoot(o.h.shelfRoot())
	if err != nil {
		fail(404, "Storage unavailable")
		return
	}
	defer root.Close()
	folder, err := root.OpenRoot(path.Join(".", dir))
	if err != nil {
		fail(404, "Folder unavailable")
		return
	}
	defer folder.Close()
	tmp := ".office-save-" + randHex(16)
	f, err := folder.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		fail(500, "Cannot create a document here")
		return
	}
	defer folder.Remove(tmp)
	defer f.Close()
	n, err := io.Copy(f, io.LimitReader(r.Body, officeUploadLimit+1))
	if n > officeUploadLimit {
		fail(413, "Choose a document up to 64 MiB")
		return
	}
	if err != nil || n == 0 || r.ContentLength >= 0 && n != r.ContentLength || !validOfficePackage(f, n, ext) {
		fail(400, "Incomplete or unsupported Office document. Choose a valid macro-free DOCX, XLSX or PPTX file.")
		return
	}
	if err = f.Sync(); err != nil {
		fail(500, "Cannot save document")
		return
	}
	base := strings.TrimSuffix(name, path.Ext(name))
	for i := 1; i <= 999; i++ {
		if i > 1 {
			name = fmt.Sprintf("%s (%d)%s", base, i, ext)
		}
		err = folder.Link(tmp, name)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			// Filesystems without hard links still get exclusive creation.
			out, e := folder.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if errors.Is(e, os.ErrExist) {
				continue
			}
			if e != nil {
				break
			}
			_, e = io.CopyN(out, io.NewSectionReader(f, 0, n), n)
			if e == nil {
				e = out.Sync()
			}
			if closeErr := out.Close(); e != nil || closeErr != nil {
				folder.Remove(name)
				break
			}
		}
		_ = folder.Chown(name, o.h.cfg.PUID, o.h.cfg.PGID)
		_ = folder.Chmod(name, 0664)
		writeJSON(w, 201, map[string]string{"path": path.Join(dir, name), "name": name})
		return
	}
	fail(500, "Cannot save a new copy. Check the folder or try a different filename.")
}
