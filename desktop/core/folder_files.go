package core

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
)

type folderClient struct {
	base, token string
	http        *http.Client
}
type remoteFile struct {
	P    string
	S, M int64
}

func (c folderClient) request(ctx context.Context, method, route string, body io.Reader) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+route, body)
	if err != nil {
		return nil, err
	}
	if req.URL.Scheme != "https" {
		return nil, errors.New("folder sync requires HTTPS")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("X-Shelf", "1")
	req.Header.Set("X-S71", "1")
	if method == "POST" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		resp.Body.Close()
		return nil, fmt.Errorf("folder service returned HTTP %d", resp.StatusCode)
	}
	return resp.Body, nil
}
func (c folderClient) json(ctx context.Context, method, route string, body io.Reader, out any) error {
	r, err := c.request(ctx, method, route, body)
	if err != nil {
		return err
	}
	defer r.Close()
	return json.NewDecoder(io.LimitReader(r, 64<<20)).Decode(out)
}
func (c folderClient) mkdir(ctx context.Context, name string) error {
	b, _ := json.Marshal(map[string]string{"path": name})
	return c.json(ctx, "POST", "/api/sync/mkdir", bytes.NewReader(b), &struct{}{})
}
func (c folderClient) upload(ctx context.Context, root *os.Root, rel, dst, sum string, info fs.FileInfo, replace bool) error {
	f, err := root.Open(rel)
	if err != nil {
		return err
	}
	defer f.Close()
	id := make([]byte, 16)
	if _, err = rand.Read(id); err != nil {
		return err
	}
	q := url.Values{"id": {hex.EncodeToString(id)}, "p": {path.Dir(dst)}, "name": {path.Base(dst)}, "size": {strconv.FormatInt(info.Size(), 10)}, "mtime": {strconv.FormatInt(info.ModTime().UnixMilli(), 10)}, "sha256": {sum}}
	if replace {
		q.Set("mode", "backup")
	}
	for offset := int64(0); ; {
		n := min(4<<20, info.Size()-offset)
		q.Set("offset", strconv.FormatInt(offset, 10))
		if offset+n == info.Size() {
			q.Set("final", "1")
		}
		var out struct {
			Offset       int64
			Sha256, Path string
		}
		if err = c.json(ctx, "PUT", "/api/sync/upload?"+q.Encode(), io.LimitReader(f, n), &out); err != nil {
			return err
		}
		offset += n
		if offset == info.Size() {
			if out.Sha256 != sum || strings.TrimPrefix(out.Path, "/") != dst {
				return errors.New("server copy changed, check both files")
			}
			return nil
		}
		if out.Offset != offset {
			return errors.New("unexpected upload offset")
		}
	}
}

func localHash(root *os.Root, name string) (string, error) {
	f, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (c folderClient) download(ctx context.Context, root *os.Root, src, rel, sum, prior string, size int64) error {
	route := (&url.URL{Path: "/files/" + src}).EscapedPath()
	r, err := c.request(ctx, "GET", route, nil)
	if err != nil {
		return err
	}
	defer r.Close()
	tmp := filepath.Join(filepath.Dir(rel), ".raidpilot-"+rand.Text())
	f, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, size+1))
	closed := f.Close()
	if err != nil {
		return err
	}
	if closed != nil {
		return closed
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if n != size || hex.EncodeToString(h.Sum(nil)) != sum {
		return errors.New("download changed during transfer")
	}
	if prior == "" {
		return root.Link(tmp, rel)
	}
	// Preserve the previous local file before replacing it, including any late edit.
	if err = root.MkdirAll(".raidpilot-history", 0700); err != nil {
		return err
	}
	old := filepath.Join(".raidpilot-history", rand.Text()+"-"+filepath.Base(rel))
	if err = root.Rename(rel, old); err != nil {
		return err
	}
	restore := func() {
		if root.Link(old, rel) == nil {
			root.Remove(old)
		}
	}
	if got, e := localHash(root, old); e != nil || got != prior {
		restore()
		return errors.New("local file changed during transfer")
	}
	if err = root.Link(tmp, rel); err != nil {
		restore()
		return err
	}
	return nil
}

func (c folderClient) sync(ctx context.Context, p FolderPair, db string) error {
	actual, err := filepath.EvalSymlinks(p.Local)
	if err != nil {
		return err
	}
	if !strings.EqualFold(actual, p.Local) {
		return errors.New("local folder now points somewhere else")
	}
	if !safeRelative(p.Remote) {
		return errors.New("invalid remote directory")
	}
	root, err := os.OpenRoot(p.Local)
	if err != nil {
		return err
	}
	defer root.Close()
	var tree struct {
		Exists, Whole bool
		Files         []remoteFile
		Dirs          []string
	}
	if err = c.json(ctx, "GET", "/api/sync/tree?p="+url.QueryEscape(p.Remote), nil, &tree); err != nil {
		return err
	}
	if tree.Exists && !tree.Whole {
		return errors.New("incomplete folder listing")
	}
	if !tree.Exists {
		if err = c.mkdir(ctx, p.Remote); err != nil {
			return err
		}
	}
	local := map[string]fs.FileInfo{}
	dirs := map[string]bool{}
	if err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if name == "." {
			return nil
		}
		if !safeRelative(name) || d.Type()&fs.ModeSymlink != 0 {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			dirs[name] = true
			return nil
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		if info.Mode().IsRegular() {
			local[name] = info
		}
		return nil
	}); err != nil {
		return err
	}
	for _, dir := range tree.Dirs {
		if !safeRelative(dir) {
			continue
		}
		if err = root.MkdirAll(dir, 0700); err != nil {
			return err
		}
		delete(dirs, dir)
	}
	for dir := range dirs {
		if err = c.mkdir(ctx, path.Join(p.Remote, dir)); err != nil {
			return err
		}
	}
	prev := map[string]syncStamp{}
	if data, e := os.ReadFile(db); e == nil {
		if err = json.Unmarshal(data, &prev); err != nil {
			return err
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	next := map[string]syncStamp{}
	for _, rf := range tree.Files {
		if !safeRelative(rf.P) || rf.S < 0 {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		info := local[rf.P]
		delete(local, rf.P)
		old := prev[rf.P]
		if info != nil && old.Sum != "" && old.LocalTime == info.ModTime().UnixNano() && old.RemoteTime == rf.M && old.Size == rf.S && rf.S == info.Size() {
			next[rf.P] = old
			continue
		}
		dst := path.Join(p.Remote, rf.P)
		var remote struct {
			Sha256 string
			S, M   int64
		}
		if err = c.json(ctx, "GET", "/api/sync/hash?p="+url.QueryEscape(dst), nil, &remote); err != nil {
			return err
		}
		if remote.S != rf.S || remote.M != rf.M || len(remote.Sha256) != 64 {
			return errors.New("remote file changed during scan")
		}
		sum := ""
		if info != nil {
			sum, err = localHash(root, rf.P)
			if err != nil {
				return err
			}
		}
		if sum != remote.Sha256 {
			if sum != "" && remote.Sha256 == old.Sum {
				if err = c.upload(ctx, root, rf.P, dst, sum, info, true); err != nil {
					return err
				}
				next[rf.P] = syncStamp{info.ModTime().UnixNano(), info.ModTime().UnixMilli(), info.Size(), sum}
				continue
			}
			if sum != "" && sum != old.Sum {
				// Concurrent edits or first merge. Give the PC copy a stable name on both sides.
				ext := path.Ext(rf.P)
				copyName := strings.TrimSuffix(rf.P, ext) + " (PC " + sum[:12] + ")" + ext
				if err = root.Link(rf.P, copyName); err != nil {
					if existing, e := localHash(root, copyName); e != nil || existing != sum {
						return err
					}
				}
				if err = c.upload(ctx, root, rf.P, path.Join(p.Remote, copyName), sum, info, false); err != nil {
					return err
				}
			}
			if err = c.download(ctx, root, dst, rf.P, remote.Sha256, sum, rf.S); err != nil {
				return err
			}
			info, err = root.Stat(rf.P)
			if err != nil {
				return err
			}
		}
		next[rf.P] = syncStamp{info.ModTime().UnixNano(), rf.M, rf.S, remote.Sha256}
	}
	for name, info := range local {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		sum, e := localHash(root, name)
		if e != nil {
			return e
		}
		if err = c.upload(ctx, root, name, path.Join(p.Remote, name), sum, info, false); err != nil {
			return err
		}
		next[name] = syncStamp{info.ModTime().UnixNano(), info.ModTime().UnixMilli(), info.Size(), sum}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if maps.Equal(prev, next) {
		return nil
	}
	return writeIndex(db, next)
}
