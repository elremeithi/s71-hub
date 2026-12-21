package core

import (
	"testing"
	"time"
)

func TestHistory(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	h := NewHistory(dir)
	h.Add(Item{ID: "a", Text: "one", At: now.Add(-2 * time.Minute)},
		Item{ID: "b", Text: "code 123456", Kind: "otp", Code: "123456", At: now.Add(-time.Minute), Expires: now.Add(9 * time.Minute)},
		Item{ID: "old", Text: "long ago", At: now.Add(-31 * 24 * time.Hour)})
	h.Add(Item{ID: "a", Text: "one", At: now.Add(-2 * time.Minute)}) // again: no copy
	l := NewHistory(dir).List()                                      // read back from disk
	if len(l) != 2 || l[0].ID != "b" || l[1].ID != "a" {
		t.Fatalf("history = %+v", l)
	}
	h2 := NewHistory(dir)
	h2.now = func() time.Time { return now.Add(11 * time.Minute) }
	if _, ok := h2.Find("b"); ok {
		t.Fatal("an expired code is still in the history")
	}
	if _, ok := h2.Find("a"); !ok {
		t.Fatal("text left the history with the code")
	}
	h2.Delete("a")
	if len(NewHistory(dir).List()) != 0 {
		t.Fatal("delete not saved")
	}
}
