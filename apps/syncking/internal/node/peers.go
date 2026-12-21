package node

import (
	"sort"
)

type PeerView struct {
	Device   string   `json:"device"`
	Name     string   `json:"name"`
	Client   string   `json:"client"`
	OS       string   `json:"os"`
	Addr     string   `json:"addr"`
	Via      string   `json:"via"`
	LAN      bool     `json:"lan"`
	Since    int64    `json:"since"`
	Folders  []string `json:"folders"`
	RateIn   int64    `json:"rateIn"`
	RateOut  int64    `json:"rateOut"`
	BytesIn  int64    `json:"bytesIn"`
	BytesOut int64    `json:"bytesOut"`
}

func (n *Node) Peers() []PeerView {
	out := []PeerView{}
	for _, c := range n.allConns() {
		pv := PeerView{Device: c.Dev, Name: c.Name, Client: c.Client, OS: c.OS, Addr: c.Addr, Via: c.Via, LAN: c.lan,
			Since: c.Since.Unix(), RateIn: c.rateIn.Load(), RateOut: c.rateOut.Load(), BytesIn: c.in.Load(), BytesOut: c.out.Load(),
			Folders: []string{}}
		c.mu.Lock()
		fids := make([]string, 0, len(c.shared))
		for fid := range c.shared {
			fids = append(fids, fid)
		}
		c.mu.Unlock()
		for _, fid := range fids {
			if f := n.getFolder(fid); f != nil {
				cfg := f.Cfg()
				if cfg.Identity {
					pv.Folders = append(pv.Folders, "My devices")
				} else {
					pv.Folders = append(pv.Folders, cfg.Name)
				}
			}
		}
		sort.Strings(pv.Folders)
		if len(pv.Folders) == 0 {
			continue // connected but shares nothing (yet)
		}
		out = append(out, pv)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Reconfigured applies settings changes that don't need a restart.
func (n *Node) Reconfigured() {
	n.applyLimits()
	n.publishIdentity()
	if n.relays != nil {
		n.relays.reconfigure()
	}
	go func() {
		n.trackerAnnounce()
		n.dialOnce()
	}()
}
