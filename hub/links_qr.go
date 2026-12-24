package main

// QR codes for Links: encoded with rsc.io/qr (BSD licence, already used for the WireGuard
// phone codes), with the mask chosen by the standard penalty rules so phones read them
// easily, drawn as SVG or PNG.

import (
	"bytes"
	"errors"
	"fmt"

	"rsc.io/qr"
	"rsc.io/qr/coding"
)

const qrMaxText = 2000

// qrMake encodes text at level M (15% can be damaged), picking the best of the eight masks.
func qrMake(text string) (*qr.Code, error) {
	if text == "" {
		return nil, errors.New("enter some text or an address")
	}
	if len(text) > qrMaxText {
		return nil, fmt.Errorf("too long for a QR code (at most %d characters)", qrMaxText)
	}
	var enc coding.Encoding
	switch {
	case coding.Num(text).Check() == nil:
		enc = coding.Num(text)
	case coding.Alpha(text).Check() == nil:
		enc = coding.Alpha(text)
	default:
		enc = coding.String(text)
	}
	l := coding.M
	v := coding.Version(coding.MinVersion)
	for ; enc.Bits(v) > v.DataBytes(l)*8; v++ {
		if v >= coding.MaxVersion {
			return nil, errors.New("too long for a QR code")
		}
	}
	var best *coding.Code
	bestScore := -1
	for m := coding.Mask(0); m < 8; m++ {
		p, err := coding.NewPlan(v, l, m)
		if err != nil {
			return nil, err
		}
		c, err := p.Encode(enc)
		if err != nil {
			return nil, err
		}
		if s := qrPenalty(c); bestScore < 0 || s < bestScore {
			best, bestScore = c, s
		}
	}
	return &qr.Code{Bitmap: best.Bitmap, Size: best.Size, Stride: best.Stride, Scale: 8}, nil
}

// qrPenalty scores a symbol by the four rules of ISO/IEC 18004 (lower is easier to read).
func qrPenalty(c *coding.Code) int {
	n := c.Size
	dark := func(x, y int) bool { return c.Black(x, y) }
	score := 0
	// 1: runs of five or more of the same colour in a row or column
	for pass := 0; pass < 2; pass++ {
		for i := 0; i < n; i++ {
			run, prev := 0, false
			for j := 0; j < n; j++ {
				d := dark(j, i)
				if pass == 1 {
					d = dark(i, j)
				}
				if j > 0 && d == prev {
					run++
				} else {
					if run >= 5 {
						score += run - 2
					}
					run, prev = 1, d
				}
			}
			if run >= 5 {
				score += run - 2
			}
		}
	}
	// 2: 2x2 blocks of one colour
	for y := 0; y+1 < n; y++ {
		for x := 0; x+1 < n; x++ {
			d := dark(x, y)
			if dark(x+1, y) == d && dark(x, y+1) == d && dark(x+1, y+1) == d {
				score += 3
			}
		}
	}
	// 3: patterns that look like a finder (1:1:3:1:1 with four light modules beside)
	pat := []bool{true, false, true, true, true, false, true, false, false, false, false}
	match := func(get func(k int) bool, rev bool) bool {
		for k, want := range pat {
			idx := k
			if rev {
				idx = len(pat) - 1 - k
			}
			if get(idx) != want {
				return false
			}
		}
		return true
	}
	for i := 0; i < n; i++ {
		for j := 0; j+len(pat) <= n; j++ {
			row := func(k int) bool { return dark(j+k, i) }
			col := func(k int) bool { return dark(i, j+k) }
			if match(row, false) || match(row, true) {
				score += 40
			}
			if match(col, false) || match(col, true) {
				score += 40
			}
		}
	}
	// 4: balance of dark and light
	nd := 0
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			if dark(x, y) {
				nd++
			}
		}
	}
	pct := nd * 100 / (n * n)
	dev := pct - 50
	if dev < 0 {
		dev = -dev
	}
	return score + dev/5*10
}

// qrSVG draws the code as one path, with a four-module quiet zone.
func qrSVG(c *qr.Code) []byte {
	const quiet = 4
	n := c.Size + 2*quiet
	var b bytes.Buffer
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" width="%d" height="%d" shape-rendering="crispEdges">`, n, n, n*8, n*8)
	fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="#fff"/><path fill="#000" d="`, n, n)
	for y := 0; y < c.Size; y++ {
		for x := 0; x < c.Size; x++ {
			if !c.Black(x, y) {
				continue
			}
			w := 1
			for x+w < c.Size && c.Black(x+w, y) {
				w++
			}
			fmt.Fprintf(&b, "M%d %dh%dv1h-%dz", x+quiet, y+quiet, w, w)
			x += w - 1
		}
	}
	b.WriteString(`"/></svg>`)
	return b.Bytes()
}

// qrPNGImage draws the code as a PNG, scale pixels per module (rsc.io/qr adds the quiet zone).
func qrPNGImage(c *qr.Code, scale int) []byte {
	cp := *c
	cp.Scale = scale
	return cp.PNG()
}
