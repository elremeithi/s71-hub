package main

import (
	"sync"
	"time"

	"golang.zx2c4.com/wireguard/conn"
)

// heardBind wraps WireGuard's UDP socket and remembers the last packet that arrived, so the
// Phones page can tell "the router never passes anything to the hub" apart from "packets
// arrive but the phone's keys don't match".
type heardBind struct {
	conn.Bind
	mu    sync.Mutex
	at    time.Time
	from  string
	count int64
}

func (b *heardBind) Open(port uint16) ([]conn.ReceiveFunc, uint16, error) {
	fns, actual, err := b.Bind.Open(port)
	for i, fn := range fns {
		fns[i] = func(packets [][]byte, sizes []int, eps []conn.Endpoint) (int, error) {
			n, err := fn(packets, sizes, eps)
			if n > 0 {
				b.mu.Lock()
				b.at, b.count = time.Now(), b.count+int64(n)
				if eps[n-1] != nil {
					b.from = eps[n-1].DstIP().String()
				}
				b.mu.Unlock()
			}
			return n, err
		}
	}
	return fns, actual, err
}

type heard struct {
	At    time.Time `json:"at,omitzero"`
	From  string    `json:"from,omitempty"`
	Count int64     `json:"count"`
}

func (b *heardBind) last() heard {
	if b == nil {
		return heard{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return heard{b.at, b.from, b.count}
}
