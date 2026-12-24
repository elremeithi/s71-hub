package node

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"syncking/internal/proto"
	"syncking/internal/secret"
)

// A peer takes our file list only after our proof, and drops it silently before that. So when its
// proof overtakes its folder list, our file list has to wait, or neither side syncs until a file
// changes.
func TestIndexWaitsForOurProof(t *testing.T) {
	n := newTestNode(t, "a")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	fid := mustAdd(t, n, AddOptions{Path: dir})
	f := n.getFolder(fid)
	waitFor(t, "the file to be scanned", 10*time.Second, func() bool { return len(f.Records()) == 1 })

	const peer = "PEER"
	ours, theirs := net.Pipe()
	defer theirs.Close()
	binding, nonce := secret.RandomBytes(32), secret.RandomBytes(16)
	c := &Conn{n: n, c: ours, Dev: peer, binding: binding, nonces: map[string][]byte{fid: nonce}, peerHints: map[string][]byte{},
		answered: map[string]bool{}, shared: map[string]secret.Level{}, proved: map[string]bool{},
		progress: map[string]proto.Progress{}, pending: map[uint64]chan *proto.Msg{}, closed: make(chan struct{})}
	got := make(chan *proto.Msg, 20)
	go func() {
		r := bufio.NewReader(theirs)
		for {
			m, _, err := proto.ReadMsg(r)
			if err != nil {
				close(got)
				return
			}
			got <- m
		}
	}()

	js, _ := json.Marshal(f.Key().Prove(nonce, binding))
	raw := json.RawMessage(js)
	proof := &proto.Msg{T: "proof", Fid: fid, Proof: &raw}
	folders := &proto.Msg{T: "folders", Hints: []proto.FolderHint{{Hint: secret.FolderHint(fid, binding, peer), Nonce: secret.RandomBytes(16)}}}
	c.onProof(proof)
	c.onFolders(folders)
	c.onProof(proof) // a repeated proof gets the list again, as before
	ours.Close()

	var order []string
	for m := range got {
		if m.T == "index" && len(m.Recs) != 1 {
			t.Errorf("index with %d files, want 1", len(m.Recs))
		}
		order = append(order, m.T)
	}
	if len(order) != 3 || order[0] != "proof" || order[1] != "index" || order[2] != "index" {
		t.Fatalf("sent %v, want our proof, then the file list, and the list again", order)
	}
}
