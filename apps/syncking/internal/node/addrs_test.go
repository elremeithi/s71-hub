package node

import (
	"testing"

	"syncking/internal/config"
)

func TestLocalAddrsAdvertised(t *testing.T) {
	t.Setenv("SYNCKING_ADDRESS", "192.168.1.10, nas.lan:40000")
	n := &Node{cfg: &config.Config{ListenPort: 38400}}
	got := n.localAddrs()
	if len(got) < 2 || got[0] != "192.168.1.10:38400" || got[1] != "nas.lan:40000" {
		t.Fatalf("advertised addresses not first: %v", got)
	}
}
