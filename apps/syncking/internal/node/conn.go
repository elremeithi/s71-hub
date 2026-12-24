package node

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"syncking/internal/proto"
	"syncking/internal/relay"
	"syncking/internal/secret"
)

// Conn is one authenticated TLS connection to a peer device.
type Conn struct {
	n        *Node
	c        net.Conn // TLS
	r        *bufio.Reader
	wmu      sync.Mutex
	Dev      string
	Name     string
	Client   string
	OS       string
	Addr     string
	Via      string // direct | relay | lan
	Outgoing bool
	Since    time.Time
	binding  []byte
	lan      bool

	mu        sync.Mutex
	nonces    map[string][]byte // fid -> our challenge nonce
	peerHints map[string][]byte // their blinded hint -> their nonce
	answered  map[string]bool
	shared    map[string]secret.Level // fid -> verified peer level
	proved    map[string]bool         // fid -> our proof was sent, so the peer takes our file list
	progress  map[string]proto.Progress
	pending   map[uint64]chan *proto.Msg
	rid       atomic.Uint64
	closed    chan struct{}
	once      sync.Once

	in, out         atomic.Int64
	rateIn, rateOut atomic.Int64
	lastIn, lastOut int64
}

func DeviceIDFromPub(pub ed25519.PublicKey) string { return relay.DeviceID(pub) }

func ShortID(dev string) string {
	if len(dev) > 12 {
		return dev[:12]
	}
	return dev
}

func peerDevice(cs tls.ConnectionState) (string, error) {
	if len(cs.PeerCertificates) == 0 {
		return "", errors.New("no peer certificate")
	}
	pub, ok := cs.PeerCertificates[0].PublicKey.(ed25519.PublicKey)
	if !ok {
		return "", errors.New("unsupported peer key")
	}
	return DeviceIDFromPub(pub), nil
}

func (n *Node) tlsConfig() *tls.Config {
	return &tls.Config{
		Certificates:       []tls.Certificate{n.cert},
		MinVersion:         tls.VersionTLS13,
		ClientAuth:         tls.RequireAnyClientCert,
		InsecureSkipVerify: true, // peers are authenticated by device ID, not a CA
		NextProtos:         []string{"syncking/1"},
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return errors.New("no certificate")
			}
			_, err := x509.ParseCertificate(raw[0])
			return err
		},
	}
}

// handshake runs TLS and the hello exchange, then registers the connection.
func (n *Node) handshake(raw net.Conn, outgoing bool, via string, wantDev string) (*Conn, error) {
	var tc *tls.Conn
	if outgoing {
		tc = tls.Client(raw, n.tlsConfig())
	} else {
		tc = tls.Server(raw, n.tlsConfig())
	}
	_ = tc.SetDeadline(time.Now().Add(20 * time.Second))
	if err := tc.Handshake(); err != nil {
		tc.Close()
		return nil, err
	}
	cs := tc.ConnectionState()
	dev, err := peerDevice(cs)
	if err != nil {
		tc.Close()
		return nil, err
	}
	if dev == n.DeviceID {
		tc.Close()
		return nil, errors.New("connected to self")
	}
	if wantDev != "" && dev != wantDev {
		tc.Close()
		return nil, errors.New("unexpected device at address")
	}
	binding, err := cs.ExportKeyingMaterial("syncking-binding", nil, 32)
	if err != nil {
		tc.Close()
		return nil, err
	}
	c := &Conn{n: n, c: tc, r: bufio.NewReaderSize(tc, 64<<10), Dev: dev, Outgoing: outgoing, Via: via,
		Addr: raw.RemoteAddr().String(), Since: time.Now(), binding: binding,
		nonces: map[string][]byte{}, peerHints: map[string][]byte{}, answered: map[string]bool{}, shared: map[string]secret.Level{}, proved: map[string]bool{},
		progress: map[string]proto.Progress{}, pending: map[uint64]chan *proto.Msg{}, closed: make(chan struct{})}
	c.lan = via != "relay" && isPrivate(raw.RemoteAddr())
	if err := c.send(&proto.Msg{T: "hello", Device: n.DeviceID, Name: n.cfg.DeviceName, Client: ClientName,
		Version: proto.ProtocolVersion, OS: osName(), Addrs: n.localAddrs()}); err != nil {
		tc.Close()
		return nil, err
	}
	m, _, err := proto.ReadMsg(c.r)
	if err != nil || m.T != "hello" || m.Device != dev {
		tc.Close()
		return nil, errors.New("bad hello")
	}
	_ = tc.SetDeadline(time.Time{})
	c.Name, c.Client, c.OS = m.Name, m.Client, m.OS
	if !n.register(c) {
		tc.Close()
		return nil, errors.New("duplicate connection")
	}
	for _, a := range m.Addrs {
		if host, _, err := net.SplitHostPort(c.Addr); err == nil && via != "relay" {
			_, p, _ := net.SplitHostPort(a)
			if p != "" {
				n.addCandidate(dev, net.JoinHostPort(host, p), "peer")
			}
		}
	}
	// Our folder list goes first: a peer that gets our proof before it sends its file list before
	// its own proof, and we would drop that list.
	c.sendFolders()
	go c.readLoop()
	go func() {
		t := time.NewTicker(60 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-c.closed:
				return
			case <-t.C:
				if c.send(&proto.Msg{T: "ping"}) != nil {
					c.Close()
					return
				}
			}
		}
	}()
	return c, nil
}

func (c *Conn) send(m *proto.Msg) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_ = c.c.SetWriteDeadline(time.Now().Add(2 * time.Minute))
	err := proto.WriteMsg(c.c, m)
	if err == nil {
		c.out.Add(int64(len(m.Raw)) + 64)
	}
	return err
}

func (c *Conn) Close() {
	c.once.Do(func() {
		close(c.closed)
		c.c.Close()
		c.n.unregister(c)
		c.mu.Lock()
		for _, ch := range c.pending {
			close(ch)
		}
		c.pending = map[uint64]chan *proto.Msg{}
		c.mu.Unlock()
	})
}

// sendFolders announces (blinded) folder IDs with fresh challenges.
func (c *Conn) sendFolders() {
	var hints []proto.FolderHint
	c.mu.Lock()
	for _, fid := range c.n.folderIDsForPeer(c.Dev) {
		// One challenge per folder for the life of the connection (it is
		// already bound to this TLS channel). Re-issuing it on every
		// announcement invalidated proofs still in flight when folders were
		// added in quick succession, and that folder then never connected.
		nonce := c.nonces[fid]
		if nonce == nil {
			nonce = secret.RandomBytes(16)
			c.nonces[fid] = nonce
		}
		hints = append(hints, proto.FolderHint{Hint: secret.FolderHint(fid, c.binding, c.n.DeviceID), Nonce: nonce})
	}
	c.mu.Unlock()
	_ = c.send(&proto.Msg{T: "folders", Hints: hints})
}

func (c *Conn) Shares(fid string) (secret.Level, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	l, ok := c.shared[fid]
	return l, ok
}

func (c *Conn) readLoop() {
	defer c.Close()
	for {
		_ = c.c.SetReadDeadline(time.Now().Add(3 * time.Minute))
		m, n, err := proto.ReadMsg(c.r)
		if err != nil {
			return
		}
		c.in.Add(int64(n))
		switch m.T {
		case "ping":
		case "folders":
			c.onFolders(m)
		case "proof":
			c.onProof(m)
		case "index":
			c.onIndex(m)
		case "req":
			go c.onRequest(m)
		case "resp":
			c.mu.Lock()
			ch := c.pending[m.RID]
			delete(c.pending, m.RID)
			c.mu.Unlock()
			if ch != nil {
				ch <- m
			}
		case "invite":
			c.n.handleInvite(c, m)
		case "invite_res":
			c.n.handleInviteResult(c, m)
		case "progress":
			if m.Progress != nil {
				c.mu.Lock()
				c.progress[m.Progress.Fid] = *m.Progress
				c.mu.Unlock()
			}
		}
	}
}

func (c *Conn) onFolders(m *proto.Msg) {
	c.mu.Lock()
	for _, h := range m.Hints {
		c.peerHints[h.Hint] = h.Nonce
	}
	c.answered = map[string]bool{}
	c.mu.Unlock()
	c.answerHints()
}

// answerHints proves membership (or presents an invite) for every folder we
// share with the peer that we have not answered yet.
func (c *Conn) answerHints() {
	for _, fid := range c.n.folderIDsForPeer(c.Dev) {
		h := secret.FolderHint(fid, c.binding, c.Dev)
		c.mu.Lock()
		nonce, ok := c.peerHints[h]
		done := c.answered[fid]
		if ok {
			c.answered[fid] = true
		}
		c.mu.Unlock()
		if !ok || done {
			continue
		}
		key, pending := c.n.folderKeyOrPending(fid)
		if key != nil {
			p := key.Prove(nonce, c.binding)
			js, _ := json.Marshal(p)
			raw := json.RawMessage(js)
			_ = c.send(&proto.Msg{T: "proof", Fid: fid, Proof: &raw})
			c.mu.Lock()
			_, shared := c.shared[fid]
			first := !c.proved[fid]
			c.proved[fid] = true
			c.mu.Unlock()
			if f := c.n.getFolder(fid); f != nil && shared && first { // their proof came first (onProof)
				c.sendIndex(fid, f.Records(), true)
			}
		} else if pending != nil {
			_ = c.send(&proto.Msg{T: "invite", Fid: fid, Token: pending.Token, Name: c.n.cfg.DeviceName})
		}
	}
}

func (c *Conn) onProof(m *proto.Msg) {
	f := c.n.getFolder(m.Fid)
	if f == nil || m.Proof == nil {
		return
	}
	var p secret.Proof
	if json.Unmarshal(*m.Proof, &p) != nil {
		return
	}
	c.mu.Lock()
	nonce := c.nonces[m.Fid]
	c.mu.Unlock()
	if nonce == nil {
		return
	}
	lvl := f.Key().CheckProof(p, nonce, c.binding)
	if lvl == secret.None {
		c.n.Event("auth-failed", m.Fid, "", c.Dev, "peer failed folder key proof")
		return
	}
	c.mu.Lock()
	_, had := c.shared[m.Fid]
	c.shared[m.Fid] = lvl
	proved := c.proved[m.Fid]
	c.mu.Unlock()
	if !had {
		c.n.Event("peer-connected", m.Fid, "", c.Dev, c.Name)
		c.n.rememberPeer(c, m.Fid, lvl)
	}
	if proved { // else the peer would drop it: answerHints sends it after our proof
		c.sendIndex(m.Fid, f.Records(), true)
	}
}

func (c *Conn) sendIndex(fid string, recs []*proto.Record, full bool) {
	if _, ok := c.Shares(fid); !ok {
		return
	}
	first := true
	for len(recs) > 0 || first {
		n := min(len(recs), 1000)
		_ = c.send(&proto.Msg{T: "index", Fid: fid, Recs: recs[:n], Full: full && first})
		recs = recs[n:]
		first = false
	}
}

func (c *Conn) onIndex(m *proto.Msg) {
	if _, ok := c.Shares(m.Fid); !ok {
		return
	}
	f := c.n.getFolder(m.Fid)
	if f == nil {
		return
	}
	if bad := f.RemoteIndex(c.Dev, m.Recs, m.Full); bad > 0 {
		c.n.Event("bad-records", m.Fid, "", c.Dev, "rejected records with invalid signatures")
	}
}

func (c *Conn) onRequest(m *proto.Msg) {
	resp := &proto.Msg{T: "resp", RID: m.RID}
	f := c.n.getFolder(m.Fid)
	if _, ok := c.Shares(m.Fid); !ok || f == nil {
		resp.Err = "not shared"
	} else if ct, err := f.GetBlock(m.Block); err != nil {
		resp.Err = err.Error()
	} else {
		if err := c.n.limits.waitUp(context.Background(), len(ct), c.lan); err != nil {
			resp.Err = "paused"
		} else {
			resp.Raw = ct
		}
	}
	_ = c.send(resp)
}

func (c *Conn) Request(ctx context.Context, fid, block string) ([]byte, error) {
	rid := c.rid.Add(1)
	ch := make(chan *proto.Msg, 1)
	c.mu.Lock()
	c.pending[rid] = ch
	c.mu.Unlock()
	if err := c.send(&proto.Msg{T: "req", RID: rid, Fid: fid, Block: block}); err != nil {
		return nil, err
	}
	select {
	case m, ok := <-ch:
		if !ok {
			return nil, errors.New("connection closed")
		}
		if m.Err != "" {
			return nil, errors.New(m.Err)
		}
		if err := c.n.limits.waitDown(ctx, len(m.Raw), c.lan); err != nil {
			return nil, err
		}
		return m.Raw, nil
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, rid)
		c.mu.Unlock()
		return nil, ctx.Err()
	case <-c.closed:
		return nil, errors.New("connection closed")
	}
}

func isPrivate(a net.Addr) bool {
	ta, ok := a.(*net.TCPAddr)
	if !ok {
		return false
	}
	return ta.IP.IsPrivate() || ta.IP.IsLoopback() || ta.IP.IsLinkLocalUnicast()
}
