// Package ignore implements the per-folder IgnoreList (.syncking/IgnoreList).
//
// Syntax, one pattern per line:
//
//	# comment
//	*.tmp          matches the name at any depth
//	/build         anchored to the folder root
//	docs/*.pdf     a pattern containing '/' is matched against the full path
//	!keep.tmp      negation: re-include something an earlier rule excluded
//	**/cache       '**' matches any number of directories
package ignore

import (
	"os"
	"path"
	"strings"
	"sync"
)

const DefaultList = `# Syncking IgnoreList — one pattern per line, see docs for syntax.
.DS_Store
.DS_Store?
._*
.Spotlight-V100
.Trashes
.fseventsd
Thumbs.db
ehthumbs.db
desktop.ini
$RECYCLE.BIN
*.part
*.synckpart
~$*
.~lock.*
*.crdownload
.thumbnails
`

type rule struct {
	pat      string
	neg      bool
	anchored bool
	hasSlash bool
}

type Matcher struct {
	mu    sync.RWMutex
	rules []rule
}

func Parse(text string) *Matcher {
	m := &Matcher{}
	m.Set(text)
	return m
}

func Load(file string) *Matcher {
	b, err := os.ReadFile(file)
	if err != nil {
		return Parse(DefaultList)
	}
	return Parse(string(b))
}

func (m *Matcher) Set(text string) {
	var rules []rule
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		r := rule{}
		if strings.HasPrefix(line, "!") {
			r.neg = true
			line = line[1:]
		}
		line = strings.TrimSuffix(line, "/")
		if strings.HasPrefix(line, "/") {
			r.anchored = true
			line = strings.TrimPrefix(line, "/")
		}
		r.hasSlash = strings.Contains(line, "/")
		r.pat = line
		rules = append(rules, r)
	}
	m.mu.Lock()
	m.rules = rules
	m.mu.Unlock()
}

// Match reports whether rel (slash-separated) or any parent dir is ignored.
func (m *Matcher) Match(rel string) bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	parts := strings.Split(rel, "/")
	// check each prefix so ignoring a directory ignores its content
	for i := 1; i <= len(parts); i++ {
		if m.matchOne(strings.Join(parts[:i], "/"), parts[i-1]) {
			return true
		}
	}
	return false
}

func (m *Matcher) matchOne(full, base string) bool {
	ignored := false
	for _, r := range m.rules {
		var ok bool
		switch {
		case r.anchored || r.hasSlash:
			ok = globPath(r.pat, full)
		default:
			ok, _ = path.Match(r.pat, base)
		}
		if ok {
			ignored = !r.neg
		}
	}
	return ignored
}

// globPath matches with support for '**' segments.
func globPath(pat, name string) bool {
	pp := strings.Split(pat, "/")
	np := strings.Split(name, "/")
	return globParts(pp, np)
}

func globParts(pp, np []string) bool {
	for len(pp) > 0 {
		if pp[0] == "**" {
			for i := 0; i <= len(np); i++ {
				if globParts(pp[1:], np[i:]) {
					return true
				}
			}
			return false
		}
		if len(np) == 0 {
			return false
		}
		if ok, _ := path.Match(pp[0], np[0]); !ok {
			return false
		}
		pp, np = pp[1:], np[1:]
	}
	return len(np) == 0
}
