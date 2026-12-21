package ignore

import "testing"

func TestMatch(t *testing.T) {
	m := Parse("*.tmp\n/build\ndocs/*.pdf\n!keep.tmp\n**/cache\n")
	cases := map[string]bool{
		"a.tmp": true, "x/y/a.tmp": true, "keep.tmp": false, "build": true, "build/out.o": true,
		"src/build": false, "docs/a.pdf": true, "docs/sub/a.pdf": false, "a/b/cache/x": true, "file.txt": false,
	}
	for p, want := range cases {
		if got := m.Match(p); got != want {
			t.Errorf("%s: got %v want %v", p, got, want)
		}
	}
}
