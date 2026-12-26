package main

import (
	"bytes"
	"testing"
	"time"
)

func TestDocumentRules(t *testing.T) {
	const w, h = 1240, 1754
	v := bytes.Repeat([]byte{235}, w*h)
	put := func(x, y, dx, dy int) {
		for yy := y; yy < y+dy; yy++ {
			for xx := x; xx < x+dx; xx++ {
				v[yy*w+xx] = 30
			}
		}
	}
	dark := func(p []byte, x, y, dx, dy int) (n int) {
		for yy := y; yy < y+dy; yy++ {
			for xx := x; xx < x+dx; xx++ {
				if p[yy*w+xx] < 128 {
					n++
				}
			}
		}
		return n
	}
	for i := range 6 { // a table, its lines a little tilted
		for x := 100; x < 1100; x++ {
			put(x, 300+i*60+x/60, 1, 2)
		}
		put(100+i*200, 302, 2, 315)
	}
	letters := [][4]int{{150, 340, 4, 24}, {160, 340, 60, 4}, {240, 330, 12, 30}, {150, 900, 70, 3}, {400, 900, 500, 20}}
	for _, l := range letters {
		put(l[0], l[1], l[2], l[3])
	}
	before := dark(v, 0, 0, w, h)
	from := time.Now()
	out := dcUnrule(v, w, h)
	t.Logf("%s, %d dark dots, then %d", time.Since(from), before, dark(out, 0, 0, w, h))
	kept := 0
	for _, l := range letters {
		if n := dark(out, l[0], l[1], l[2], l[3]); n != l[2]*l[3] {
			t.Errorf("a letter at %v lost dots: %d of %d", l, n, l[2]*l[3])
		}
		kept += l[2] * l[3]
	}
	if n := dark(out, 0, 0, w, h) - kept; n > (before-kept)/50 {
		t.Errorf("%d dots of the lines are left, of %d", n, before-kept)
	}

	if v, w, h, err := dcGrey(dcGreyFile([]byte{1, 2, 3, 4, 5, 6}, 3, 2)); err != nil || w != 3 || h != 2 || len(v) != 6 || v[5] != 6 {
		t.Errorf("%v %d %d %v", v, w, h, err)
	}
	if _, w, _, err := dcGrey([]byte("P5\n# made by\n2 1 255\n\n\n")); err != nil || w != 2 {
		t.Errorf("with a remark: %d %v", w, err)
	}
	for _, s := range []string{"", "P5", "P5\n", "P6\n1 1\n255\nx", "P5\n2 2\n255\nxxx", "P5\n999999 999999\n255\n", "P5\n-1 1\n255\nx", "P5\n1 1\n65535\nxx", "P5 1 1 255"} {
		if _, _, _, err := dcGrey([]byte(s)); err == nil {
			t.Errorf("%q was taken", s)
		}
	}
	for _, s := range [][2]int{{1, 1}, {16, 900}, {900, 3}, {17, 17}} {
		if out := dcUnrule(make([]byte, s[0]*s[1]), s[0], s[1]); len(out) != s[0]*s[1] {
			t.Errorf("%v: %d", s, len(out))
		}
	}
}
