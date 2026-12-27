package transfer

import (
	"bytes"
	"math/rand/v2"
	"net/http"
	"os"
	"os/exec"
	"sync"
	"testing"
)

// The pages' sender in node, with XMLHttpRequest put together from node's own: its checksums, and files over
// the bad network.
func TestJS(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("no node")
	}
	b := setup(t)
	var mu sync.Mutex
	b.mu.Lock()
	b.front = bad(rand.New(rand.NewPCG(3, 4)), &mu)
	b.mu.Unlock()
	inner := b.front
	b.front = func(next http.Handler) http.Handler { return inner(next) }
	c := exec.Command(node, "transfer_test.cjs", b.net.URL)
	c.Env = os.Environ()
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for name, n := range map[string]int{"js0": 0, "js1": 100, "js2": 3 << 20, "js3": 9<<20 + 12345, "js4": 24 << 20} {
		x := make([]byte, n)
		for i := range x {
			x[i] = byte(i*7 + i/251)
		}
		b.arrived(name, x, 0)
	}
	if !bytes.Contains(out, []byte("ok")) {
		t.Errorf("%s", out)
	}
}

// The phone app's sender, over the same network: TRANSFER_JAVA is the class path with its classes and tests.
func TestJava(t *testing.T) {
	path := os.Getenv("TRANSFER_JAVA")
	if path == "" {
		t.Skip("set TRANSFER_JAVA to the phone app's classes")
	}
	b := setup(t)
	var mu sync.Mutex
	b.mu.Lock()
	b.front = bad(rand.New(rand.NewPCG(5, 6)), &mu)
	b.mu.Unlock()
	out, err := exec.Command("java", "-cp", path, "app.shelf.sync.TransferRun", b.net.URL).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	x := make([]byte, 30<<20)
	for i := range x {
		x[i] = byte(i*7 + i/251)
	}
	b.arrived("java3", x[:9<<20+12345], 0)
	b.arrived("java4", x[:24<<20], 0)
	b.arrived("cut", x, 0)
}
