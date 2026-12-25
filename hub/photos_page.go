package main

import (
	"cmp"
	"context"
	"errors"
	"io/fs"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// The photo folder's page. It's for the owner in a browser: apps' tokens and other people don't get here.

// photoChoice is one switch on the page.
type photoChoice struct {
	ID    string                   `json:"id"`
	On    bool                     `json:"on"`
	Title string                   `json:"title"`
	Text  string                   `json:"text"`
	off   func(*PhotosState) *bool // nil: the field below says "on"
	on    func(*PhotosState) *bool
}

func photoChoices() []photoChoice {
	return []photoChoice{
		{ID: "year", Title: "A folder for each year", Text: "Library/2026/2026-12-25 Dubai instead of Library/2026-12-25 Dubai", off: func(s *PhotosState) *bool { return &s.NoYear }},
		{ID: "place", Title: "The place in the folder's name", Text: "2026-12-25 Dubai instead of 2026-12-25. The town comes from a list on your server; nobody is asked", off: func(s *PhotosState) *bool { return &s.NoPlace }},
		{ID: "names", Title: "Keep the files' own names", Text: "IMG_1234.jpg. Off: 2026-12-25 13.05.11.jpg", off: func(s *PhotosState) *bool { return &s.NewNames }},
		{ID: "timeline", Title: "Find the place with the Timeline", Text: "For photos without a place: where you were when it was taken", off: func(s *PhotosState) *bool { return &s.NoTimeline }},
		{ID: "sidecar", Title: "Tell Immich the day and place", Text: "When the photo itself doesn't have them: in a small file beside it (.xmp), so Immich shows it on the right day and on its map. The photo isn't changed", off: func(s *PhotosState) *bool { return &s.NoSidecar }},
		{ID: "nameDate", Title: "Use the date in a file's name", Text: "When there's none in the photo, as with WhatsApp's IMG-20261225-WA0001.jpg. Off: those go to Needs a look", off: func(s *PhotosState) *bool { return &s.NoNameDate }},
		{ID: "copies", Title: "Delete exact copies from Drop here", Text: "Only when every byte is in the library already. Off: they go to the folder Copies", off: func(s *PhotosState) *bool { return &s.KeepCopies }},
		{ID: "dump", Title: "Keep copies of Immich's database here", Text: "The newest 7, in Immich backup, with a guide for moving to another PC. So there's one folder to copy", off: func(s *PhotosState) *bool { return &s.NoDump }},
		{ID: "deletes", Title: "Immich may delete files here", Text: "Off: Immich gets the folder read-only", on: func(s *PhotosState) *bool { return &s.Deletes }},
	}
}

func (c photoChoice) get(s *PhotosState) bool {
	if c.on != nil {
		return *c.on(s)
	}
	return !*c.off(s)
}

func (c photoChoice) set(s *PhotosState, on bool) {
	if c.on != nil {
		*c.on(s) = on
	} else {
		*c.off(s) = !on
	}
}

func (p *Photos) view(ctx context.Context) map[string]any {
	st := p.state()
	choices := photoChoices()
	for i := range choices {
		choices[i].On = choices[i].get(&st)
	}
	out := map[string]any{"folder": st.Folder, "choices": choices, "rights": immichRights, "shelf": p.h.appOn("shelf")}
	if st.Folder == "" {
		out["suggest"] = p.suggest()
		return out
	}
	base := p.base()
	im := p.immich(ctx)
	look := p.looks()
	p.mu.Lock()
	recent := append([]photoDone{}, p.mem.Recent...) // an empty list, never null
	slices.Reverse(recent)
	out["waiting"], out["doing"], out["todo"], out["error"] = p.wait, p.doing, p.todo, p.err
	out["sorted"], out["copies"], out["recent"] = p.mem.Sorted, p.mem.Copies, recent
	info := map[string]any{"url": st.URL, "version": im.Version, "error": im.Err, "scanned": msOr0(p.mem.Scanned), "scanError": p.mem.ScanErr,
		"pending": p.mem.LastAdd.After(p.mem.Scanned), "dump": p.mem.Dump, "dumped": msOr0(p.mem.Dumped), "dumpError": p.mem.DumpErr, "mount": im.Mount, "unraid": im.Unraid}
	p.mu.Unlock()
	if l := p.library(im); l != nil {
		info["library"] = map[string]any{"name": l.Name, "assets": l.Assets, "paths": l.Paths, "refreshed": msOr0(l.RefreshedAt)}
	}
	out["immich"], out["look"] = info, look
	out["host"] = p.hostPath(filepath.Join(base, photoLib))
	return out
}

func msOr0(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

// suggest is a name for the folder that isn't somebody's folder already.
func (p *Photos) suggest() string {
	for _, n := range []string{"Photos", "Photos for Immich", "Immich photos"} {
		if full, err := p.h.shelfDir(n); err == nil && !photoTaken(full) {
			return n
		}
	}
	return "Photos for Immich 2"
}

type photoLookAt struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	Why  string `json:"why"`
	Pic  bool   `json:"pic"`
	Date string `json:"date,omitempty"` // a guess: when the file was last changed
}

// looks lists "Needs a look".
func (p *Photos) looks() []photoLookAt {
	dir, out := filepath.Join(p.base(), photoLook), []photoLookAt{}
	_ = p.files(func() error {
		return filepath.WalkDir(dir, func(at string, d fs.DirEntry, err error) error {
			if err != nil || at == dir {
				return nil
			}
			if photoJunk(d.Name()) || len(out) >= 500 {
				if d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if fi, err := d.Info(); err == nil && fi.Mode().IsRegular() {
				rel, _ := filepath.Rel(dir, at)
				out = append(out, photoLookAt{Name: filepath.ToSlash(rel), Size: fi.Size(), Pic: isPhoto(at) || isVideo(at), Date: fi.ModTime().Format(time.DateOnly)})
			}
			return nil
		})
	})
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(out) < 500 {
		for n := range p.mem.Look { // you sorted or deleted it yourself
			if !slices.ContainsFunc(out, func(l photoLookAt) bool { return l.Name == n }) {
				delete(p.mem.Look, n)
			}
		}
	}
	for i := range out {
		out[i].Why = cmp.Or(p.mem.Look[out[i].Name], "Put here by hand.")
	}
	return out
}

// sortLooked puts files from "Needs a look" into the library, with the day you gave.
func (p *Photos) sortLooked(names []string, date, place string) (int, error) {
	day, err := time.Parse(time.DateOnly, date)
	if err != nil || day.Year() < 1826 || day.After(time.Now().Add(48*time.Hour)) {
		return 0, errors.New("pick the day it was taken")
	}
	p.work.Lock()
	defer p.work.Unlock()
	base := p.base()
	groups, order := map[string][]photoFile{}, []string{}
	for _, l := range p.looks() {
		if slices.Contains(names, l.Name) || !l.Pic { // what belongs to a photo goes with it
			at := filepath.FromSlash(l.Name)
			k := photoStem(at)
			if groups[k] == nil {
				order = append(order, k)
			}
			groups[k] = append(groups[k], photoFile{path: filepath.Join(base, photoLook, at), rel: at, size: l.Size})
		}
	}
	if p.towns, err = readTowns(); err != nil {
		return 0, err
	}
	p.index = p.readIndex(base)
	defer func() { p.towns, p.index = nil, nil }()
	st, n := p.state(), 0
	for _, k := range order {
		var media, rest []photoFile
		s := photoSpot{photoFacts: photoFacts{Wall: day, From: "you"}, Place: strings.TrimSpace(place), NoDay: true}
		for _, f := range groups[k] {
			if !isPhoto(f.path) && !isVideo(f.path) {
				rest = append(rest, f)
				continue
			}
			media = append(media, f)
			if s.Place == "" {
				_ = p.files(func() error {
					if x, _ := readPhoto(f.path); x.Placed {
						if t, ok := p.towns.at(x.Lat, x.Lon); ok {
							s.Place = cmp.Or(t.Town, t.Country)
						}
					}
					return nil
				})
			}
		}
		if len(media) == 0 {
			continue
		}
		done, err := p.place(base, st, media, rest, s, "date from you")
		p.mu.Lock()
		for _, d := range done {
			p.noteLocked(d)
			delete(p.mem.Look, filepath.ToSlash(d.Name))
			n++
		}
		if len(done) > 0 {
			p.addedLocked()
		}
		p.saveLocked()
		p.mu.Unlock()
		if err != nil {
			p.index.save()
			return n, dropDiskError(err)
		}
	}
	p.index.save()
	if n == 0 {
		return 0, errors.New("those files aren't there any more")
	}
	return n, nil
}

func (p *Photos) routes(mux *http.ServeMux) {
	on := func(fn func(w http.ResponseWriter, r *http.Request) error) http.HandlerFunc {
		return p.h.api(func(w http.ResponseWriter, r *http.Request, s *Session) {
			if s.App {
				jsonErr(w, 403, errors.New("the photo folder can only be managed in a browser signed in to RaidPilot"))
				return
			}
			if !p.Enabled() {
				jsonErr(w, 404, errors.New("the Immich tool is switched off"))
				return
			}
			if err := fn(w, r); err != nil {
				jsonErr(w, 400, err)
				return
			}
		})
	}
	show := func(w http.ResponseWriter, r *http.Request) error {
		writeJSON(w, 200, p.view(r.Context()))
		return nil
	}
	mux.HandleFunc("GET /api/immich", on(show))
	mux.HandleFunc("POST /api/immich/folder", on(func(w http.ResponseWriter, r *http.Request) error {
		var in struct{ Folder string }
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if err := p.make(in.Folder); err != nil {
			return err
		}
		p.forget()
		p.nudge()
		return show(w, r)
	}))
	mux.HandleFunc("PUT /api/immich/choices", on(func(w http.ResponseWriter, r *http.Request) error {
		in := map[string]bool{}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if err := p.h.store.Update(func(st *State) error {
			for _, c := range photoChoices() {
				if v, ok := in[c.ID]; ok {
					c.set(&st.Photos, v)
				}
			}
			return nil
		}); err != nil {
			return err
		}
		return show(w, r)
	}))
	mux.HandleFunc("POST /api/immich/connect", on(func(w http.ResponseWriter, r *http.Request) error {
		var in struct{ URL, Key string }
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if err := p.connect(r.Context(), in.URL, in.Key); err != nil {
			return err
		}
		p.nudge()
		return show(w, r)
	}))
	mux.HandleFunc("DELETE /api/immich/connect", on(func(w http.ResponseWriter, r *http.Request) error {
		if err := p.h.store.Update(func(st *State) error {
			st.Photos.URL, st.Photos.Key, st.Photos.User, st.Photos.Library = "", nil, "", ""
			return nil
		}); err != nil {
			return err
		}
		p.forget()
		return show(w, r)
	}))
	mux.HandleFunc("POST /api/immich/library", on(func(w http.ResponseWriter, r *http.Request) error {
		var in struct{ Path string }
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if err := p.addLibrary(r.Context(), in.Path); err != nil {
			return err
		}
		return show(w, r)
	}))
	mux.HandleFunc("POST /api/immich/scan", on(func(w http.ResponseWriter, r *http.Request) error {
		if err := p.scan(r.Context()); err != nil {
			return err
		}
		p.forget()
		return show(w, r)
	}))
	mux.HandleFunc("POST /api/immich/dump", on(func(w http.ResponseWriter, r *http.Request) error {
		if err := p.dump(r.Context(), true); err != nil {
			return err
		}
		return show(w, r)
	}))
	mux.HandleFunc("POST /api/immich/look", on(func(w http.ResponseWriter, r *http.Request) error {
		var in struct {
			Files       []string
			Date, Place string
		}
		if err := readJSON(r, &in); err != nil {
			return err
		}
		if _, err := p.sortLooked(in.Files, in.Date, in.Place); err != nil {
			return err
		}
		p.nudge()
		return show(w, r)
	}))
}
