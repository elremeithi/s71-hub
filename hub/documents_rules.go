package main

// Lines out of a picture, before its words are read. Tesseract takes a table with lines around its
// cells for a drawing and leaves its rows out: of a bill's 17 lines it read 8 with them, 16 without.

import (
	"bytes"
	"errors"
	"fmt"
)

// dcRules marks the thin dark lines of a grey picture that go down, straight or slightly tilted: d is
// how far to the sides it has to be lighter, least how long a line is.
func dcRules(v []byte, w, h, d, least, gap int) []bool {
	type run struct{ all, dark, off int32 } // how long so far, how much of it dark, how much not at the end
	was, now := make([]run, w+2), make([]run, w+2)
	fore := make([]run, w*h)
	hit := make([]bool, w*h)
	dark := func(y, x int) bool {
		if x < d || x >= w-d {
			return false
		}
		p := v[y*w+x-d : y*w+x+d+1]
		return int(p[d])+24 < min(int(p[0]), int(p[2*d]))
	}
	step := func(y int, back bool) {
		for x := range w {
			r := was[x+1]
			if was[x].dark > r.dark {
				r = was[x]
			}
			if was[x+2].dark > r.dark {
				r = was[x+2]
			}
			on := dark(y, x)
			switch {
			case on:
				r.all, r.dark, r.off = r.all+1, r.dark+1, 0
			case r.dark > 0 && int(r.off) < gap:
				r.all, r.off = r.all+1, r.off+1
			default:
				r = run{}
			}
			now[x+1] = r
			if !back {
				fore[y*w+x] = r
			} else if on {
				f := fore[y*w+x]
				all := int(f.all + r.all - 1)
				hit[y*w+x] = all >= least && int(f.dark+r.dark-1)*20 >= all*17
			}
		}
		was, now = now, was
	}
	for y := range h {
		step(y, false)
	}
	clear(was)
	for y := h - 1; y >= 0; y-- {
		step(y, true)
	}
	return hit
}

func dcTurned(v []byte, w, h int) []byte {
	out := make([]byte, len(v))
	for y := range h {
		for x, b := range v[y*w : y*w+w] {
			out[x*h+y] = b
		}
	}
	return out
}

// dcUnrule gives the picture without its lines.
func dcUnrule(v []byte, w, h int) []byte {
	short := min(w, h)
	d, gap := max(4, short/200), max(3, short/300)
	if w <= 4*d || h <= 4*d {
		return v
	}
	wipe := func(v []byte, w, h, least int) []byte {
		out := bytes.Clone(v)
		for i, on := range dcRules(v, w, h, d, least, gap) {
			if !on {
				continue
			}
			paper := max(v[i-d], v[i+d])
			for k := i - 2; k <= i+2; k++ { // a line has soft edges
				out[k] = max(out[k], paper)
			}
		}
		return out
	}
	v = wipe(v, w, h, short/20)                                    // down
	return dcTurned(wipe(dcTurned(v, w, h), h, w, short/10), h, w) // across: longer, since long words have strokes too
}

// dcGrey takes a PGM picture apart, the kind that ffmpeg and pdftoppm write: a line for the size, then the dots.
func dcGrey(b []byte) (v []byte, w, h int, err error) {
	bad := errors.New("not a grey picture")
	if !bytes.HasPrefix(b, []byte("P5")) {
		return nil, 0, 0, bad
	}
	b = b[2:]
	var n [3]int
	for i := range n {
		b = bytes.TrimLeft(b, " \t\r\n")
		for bytes.HasPrefix(b, []byte("#")) {
			_, b, _ = bytes.Cut(b, []byte("\n"))
			b = bytes.TrimLeft(b, " \t\r\n")
		}
		k := 0
		for k < len(b) && k < 6 && b[k] >= '0' && b[k] <= '9' {
			n[i] = n[i]*10 + int(b[k]-'0')
			k++
		}
		if k == 0 || k == len(b) {
			return nil, 0, 0, bad
		}
		b = b[k:]
	}
	if n[2] != 255 || n[0] < 1 || n[1] < 1 || len(b)-1 != n[0]*n[1] {
		return nil, 0, 0, bad
	}
	return b[1:], n[0], n[1], nil
}

func dcGreyFile(v []byte, w, h int) []byte {
	return append(fmt.Appendf(nil, "P5\n%d %d\n255\n", w, h), v...)
}
