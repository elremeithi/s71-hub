// Package proto defines the Syncking wire protocol: framed JSON messages with
// an optional raw binary payload, plus the signed file Record format.
package proto

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
)

const (
	BlockSize       = 1 << 20 // 1 MiB plaintext blocks
	ProtocolVersion = 1
	MaxFrame        = 8 << 20
)

// ---------- version vectors ----------

type Vector map[string]uint64

type Ordering int

const (
	Equal Ordering = iota
	Greater
	Lesser
	Concurrent
)

func (v Vector) Copy() Vector {
	n := Vector{}
	for k, c := range v {
		n[k] = c
	}
	return n
}

func (v Vector) Bump(dev string) Vector {
	n := v.Copy()
	n[dev]++
	return n
}

func (v Vector) Merge(o Vector) Vector {
	n := v.Copy()
	for k, c := range o {
		if c > n[k] {
			n[k] = c
		}
	}
	return n
}

func (v Vector) Sum() uint64 {
	var s uint64
	for _, c := range v {
		s += c
	}
	return s
}

// Compare returns how v relates to o.
func (v Vector) Compare(o Vector) Ordering {
	gt, lt := false, false
	keys := map[string]bool{}
	for k := range v {
		keys[k] = true
	}
	for k := range o {
		keys[k] = true
	}
	for k := range keys {
		a, b := v[k], o[k]
		if a > b {
			gt = true
		} else if a < b {
			lt = true
		}
	}
	switch {
	case gt && lt:
		return Concurrent
	case gt:
		return Greater
	case lt:
		return Lesser
	}
	return Equal
}

// ---------- records ----------

// Record describes one path. Everything identifying is encrypted in Sealed;
// encrypted peers can store, verify and relay records without reading them.
type Record struct {
	ID      string   `json:"id"`
	Ver     Vector   `json:"ver"`
	Deleted bool     `json:"del,omitempty"`
	Sealed  []byte   `json:"sealed"`
	Blocks  []string `json:"blocks,omitempty"`
	Size    int64    `json:"size"` // sum of encrypted block sizes (for progress)
	Author  string   `json:"author"`
	Sig     []byte   `json:"sig,omitempty"`
}

// SigningBytes is the canonical byte string covered by the folder signature.
func (r *Record) SigningBytes(fid string) []byte {
	c := *r
	c.Sig = nil
	b, _ := json.Marshal(&c)
	return append([]byte("syncking/rec/"+fid+"/"), b...)
}

func (r *Record) Clone() *Record {
	c := *r
	c.Ver = r.Ver.Copy()
	c.Blocks = append([]string(nil), r.Blocks...)
	return &c
}

func (r *Record) SameContent(o *Record) bool {
	if r.Deleted != o.Deleted || len(r.Blocks) != len(o.Blocks) {
		return false
	}
	for i := range r.Blocks {
		if r.Blocks[i] != o.Blocks[i] {
			return false
		}
	}
	return true
}

// Winner deterministically picks between two concurrent versions using only
// fields every peer (including encrypted peers) can see.
func Winner(a, b *Record) *Record {
	if a.Deleted != b.Deleted {
		if a.Deleted {
			return b
		}
		return a
	}
	if sa, sb := a.Ver.Sum(), b.Ver.Sum(); sa != sb {
		if sa > sb {
			return a
		}
		return b
	}
	if a.Author != b.Author {
		if a.Author > b.Author {
			return a
		}
		return b
	}
	if string(a.Sig) >= string(b.Sig) {
		return a
	}
	return b
}

// FileInfo is the plaintext metadata inside Record.Sealed.
type FileInfo struct {
	Path    string `json:"p"`
	Dir     bool   `json:"d,omitempty"`
	Size    int64  `json:"s,omitempty"`
	MTime   int64  `json:"m,omitempty"` // unix nanoseconds
	Mode    uint32 `json:"o,omitempty"`
	Deleted bool   `json:"x,omitempty"`
}

// ---------- messages ----------

type Msg struct {
	T string `json:"t"`

	// hello
	Device  string   `json:"device,omitempty"`
	Name    string   `json:"name,omitempty"`
	Client  string   `json:"client,omitempty"`
	Version int      `json:"version,omitempty"`
	Addrs   []string `json:"addrs,omitempty"`
	OS      string   `json:"os,omitempty"`

	// folders / proof / index / request
	Hints []FolderHint     `json:"hints,omitempty"`
	Hint  string           `json:"hint,omitempty"`
	Proof *json.RawMessage `json:"proof,omitempty"`
	Fid   string           `json:"fid,omitempty"`
	Full  bool             `json:"full,omitempty"`
	Recs  []*Record        `json:"recs,omitempty"`
	RID   uint64           `json:"rid,omitempty"`
	Block string           `json:"block,omitempty"`
	Err   string           `json:"err,omitempty"`

	// invites
	Token  string `json:"token,omitempty"`
	Status string `json:"status,omitempty"`
	Key    string `json:"key,omitempty"`
	Folder string `json:"folder,omitempty"`

	// folder state summary (sync progress of peer)
	Progress *Progress `json:"progress,omitempty"`

	Raw []byte `json:"-"`
}

type FolderHint struct {
	Hint  string `json:"h"`
	Nonce []byte `json:"n"`
}

type Progress struct {
	Fid   string `json:"fid"`
	Need  int64  `json:"need"`
	Have  int64  `json:"have"`
	Files int    `json:"files"`
	Level string `json:"level"`
}

// WriteMsg frames: u32 total | u32 jsonLen | json | raw
func WriteMsg(w io.Writer, m *Msg) error {
	js, err := json.Marshal(m)
	if err != nil {
		return err
	}
	total := 4 + len(js) + len(m.Raw)
	if total > MaxFrame {
		return errors.New("frame too large")
	}
	hdr := make([]byte, 8)
	binary.BigEndian.PutUint32(hdr[0:], uint32(total))
	binary.BigEndian.PutUint32(hdr[4:], uint32(len(js)))
	buf := make([]byte, 0, 8+len(js)+len(m.Raw))
	buf = append(buf, hdr...)
	buf = append(buf, js...)
	buf = append(buf, m.Raw...)
	_, err = w.Write(buf)
	return err
}

func ReadMsg(r *bufio.Reader) (*Msg, int, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, 0, err
	}
	total := binary.BigEndian.Uint32(hdr[:])
	if total < 4 || total > MaxFrame {
		return nil, 0, errors.New("bad frame size")
	}
	buf := make([]byte, total)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, 0, err
	}
	jl := binary.BigEndian.Uint32(buf[:4])
	if int(jl) > len(buf)-4 {
		return nil, 0, errors.New("bad json length")
	}
	m := &Msg{}
	if err := json.Unmarshal(buf[4:4+jl], m); err != nil {
		return nil, 0, err
	}
	if rest := buf[4+jl:]; len(rest) > 0 {
		m.Raw = rest
	}
	return m, int(total) + 4, nil
}

// CleanPath validates a relative, slash-separated path from a peer.
func CleanPath(p string) (string, bool) {
	if p == "" || strings.HasPrefix(p, "/") || strings.Contains(p, "\\") || strings.ContainsRune(p, 0) {
		return "", false
	}
	for _, part := range strings.Split(p, "/") {
		if part == "" || part == "." || part == ".." {
			return "", false
		}
	}
	if p == ".syncking" || strings.HasPrefix(p, ".syncking/") {
		return "", false
	}
	return p, true
}

// SortRecordsForApply orders directories first (shallow to deep).
func SortPaths(paths []string, deepestFirst bool) {
	sort.Slice(paths, func(i, j int) bool {
		di, dj := strings.Count(paths[i], "/"), strings.Count(paths[j], "/")
		if di != dj {
			if deepestFirst {
				return di > dj
			}
			return di < dj
		}
		return paths[i] < paths[j]
	})
}
