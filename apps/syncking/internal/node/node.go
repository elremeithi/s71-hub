// Package node ties together configuration, folders, peer connections,
// discovery, invitations, identity and bandwidth management.
package node

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"syncking/internal/config"
	"syncking/internal/db"
	"syncking/internal/folder"
	"syncking/internal/proto"
	"syncking/internal/secret"
)

const ClientName = "Syncking 1.0"

var Version = "1.0.0"

type Event struct {
	Seq        int64  `json:"seq"`
	Time       int64  `json:"time"`
	Type       string `json:"type"`
	Folder     string `json:"folder,omitempty"`
	FolderName string `json:"folderName,omitempty"`
	Path       string `json:"path,omitempty"`
	Device     string `json:"device,omitempty"`
	DeviceName string `json:"deviceName,omitempty"`
	Msg        string `json:"msg,omitempty"`
}

type KnownPeer struct {
	Device   string            `json:"device"`
	Name     string            `json:"name"`
	OS       string            `json:"os,omitempty"`
	LastSeen int64             `json:"lastSeen"`
	Folders  map[string]string `json:"folders"` // fid -> level
}

type Node struct {
	Home       string
	DeviceID   string
	short      string
	cfg        *config.Config
	identityMu sync.Mutex // serializes syncIdentity
	db         *db.DB
	cert       tls.Certificate
	limits     *limits

	ctx     context.Context
	cancel  context.CancelFunc
	writers sync.WaitGroup // what writes the list of the user's devices: Stop waits for it

	mu      sync.Mutex
	folders map[string]*folder.Folder
	conns   map[string]*Conn
	cands   map[string]map[string]candidate // dev -> addr -> info
	hostDev map[string]string               // predefined host -> device
	known   map[string]*KnownPeer

	evMu   sync.Mutex
	events []Event
	evSeq  int64
	evCond *sync.Cond

	listener   net.Listener
	relays     *relayClient
	srvClients sync.Map // relay.Address -> *http.Client, for private servers
	OnEvent    func(Event)
}

type candidate struct {
	source   string
	seen     time.Time
	lastFail time.Time
	fails    int
}

func Open(home string) (*Node, error) {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, err
	}
	cfg, err := config.Load(home)
	if err != nil {
		return nil, fmt.Errorf("config: %w", err)
	}
	d, err := db.Open(filepath.Join(home, "index.db"))
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	cert, pub, err := loadOrCreateCert(home)
	if err != nil {
		return nil, err
	}
	n := &Node{Home: home, cfg: cfg, db: d, cert: cert, DeviceID: DeviceIDFromPub(pub),
		folders: map[string]*folder.Folder{}, conns: map[string]*Conn{}, cands: map[string]map[string]candidate{},
		hostDev: map[string]string{}, known: map[string]*KnownPeer{}}
	n.short = ShortID(n.DeviceID)
	n.evCond = sync.NewCond(&n.evMu)
	n.limits = newLimits()
	_ = d.ForEach("peers", func(k string, js []byte) error {
		var kp KnownPeer
		if jsonUnmarshal(js, &kp) == nil {
			n.known[k] = &kp
		}
		return nil
	})
	return n, nil
}

func (n *Node) Config() *config.Config { return n.cfg }
func (n *Node) DB() *db.DB             { return n.db }

func (n *Node) Start(ctx context.Context) error {
	n.ctx, n.cancel = context.WithCancel(ctx)
	n.applyLimits()
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", n.cfg.ListenPort))
	if err != nil {
		ln, err = net.Listen("tcp", ":0")
		if err != nil {
			return err
		}
		n.cfg.Lock()
		n.cfg.ListenPort = ln.Addr().(*net.TCPAddr).Port
		n.cfg.Unlock()
		_ = n.cfg.Save()
	}
	n.listener = ln
	n.relays = newRelayClient(n) // before the folders: each announces itself with it
	go n.acceptLoop()

	n.cfg.Lock()
	fcs := append([]config.FolderConfig(nil), n.cfg.Folders...)
	n.cfg.Unlock()
	for _, fc := range fcs {
		if fc.Pending != nil || fc.Key == "" {
			continue
		}
		if err := n.startFolder(fc, false); err != nil {
			log.Printf("folder %s: %v", fc.Name, err)
		}
	}
	n.useHubServers()
	go n.relays.run(n.ctx)
	go n.lanLoop(n.ctx)
	go n.trackerLoop(n.ctx)
	go n.dialLoop(n.ctx)
	go n.statsLoop(n.ctx)
	for _, loop := range []func(context.Context){n.identityLoop, n.identityAutoLoop} {
		n.writers.Add(1)
		go func() { defer n.writers.Done(); loop(n.ctx) }()
	}
	n.Event("started", "", "", n.DeviceID, fmt.Sprintf("listening on port %d", n.ListenPort()))
	return nil
}

func (n *Node) ListenPort() int {
	if n.listener == nil {
		return n.cfg.ListenPort
	}
	return n.listener.Addr().(*net.TCPAddr).Port
}

func (n *Node) Stop() {
	if n.cancel != nil {
		n.cancel()
	}
	if n.listener != nil {
		n.listener.Close()
	}
	n.mu.Lock()
	conns := make([]*Conn, 0, len(n.conns))
	for _, c := range n.conns {
		conns = append(conns, c)
	}
	fs := make([]*folder.Folder, 0, len(n.folders))
	for _, f := range n.folders {
		fs = append(fs, f)
	}
	n.mu.Unlock()
	for _, c := range conns {
		c.Close()
	}
	written := make(chan struct{})
	go func() { n.writers.Wait(); close(written) }()
	select {
	case <-written:
	case <-time.After(5 * time.Second):
	}
	for _, f := range fs {
		f.Stop()
	}
	n.db.Close()
}

func (n *Node) acceptLoop() {
	for {
		raw, err := n.listener.Accept()
		if err != nil {
			if n.ctx.Err() != nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
			continue
		}
		go func() {
			if _, err := n.handshake(raw, false, "direct", ""); err != nil {
				raw.Close()
			}
		}()
	}
}

// register adds a connection, resolving duplicates deterministically.
func (n *Node) register(c *Conn) bool {
	n.mu.Lock()
	old := n.conns[c.Dev]
	if old != nil {
		preferredDialer := n.DeviceID
		if c.Dev < preferredDialer {
			preferredDialer = c.Dev
		}
		dialer := func(x *Conn) string {
			if x.Outgoing {
				return n.DeviceID
			}
			return x.Dev
		}
		keepOld := dialer(old) == preferredDialer
		if old.Via != "relay" && c.Via == "relay" {
			keepOld = true
		} else if old.Via == "relay" && c.Via != "relay" {
			keepOld = false
		}
		if keepOld {
			n.mu.Unlock()
			return false
		}
		n.conns[c.Dev] = c
		n.mu.Unlock()
		old.Close()
		return true
	}
	n.conns[c.Dev] = c
	n.mu.Unlock()
	return true
}

func (n *Node) unregister(c *Conn) {
	n.mu.Lock()
	if n.conns[c.Dev] == c {
		delete(n.conns, c.Dev)
	} else {
		n.mu.Unlock()
		return
	}
	fs := make([]*folder.Folder, 0)
	for fid, f := range n.folders {
		if _, ok := c.Shares(fid); ok {
			fs = append(fs, f)
		}
	}
	n.mu.Unlock()
	for _, f := range fs {
		f.PeerGone(c.Dev)
	}
	if len(fs) > 0 {
		n.Event("peer-disconnected", "", "", c.Dev, c.Name)
	}
}

func (n *Node) getFolder(fid string) *folder.Folder {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.folders[fid]
}

func (n *Node) FolderObj(fid string) *folder.Folder { return n.getFolder(fid) }

// folderIDsForPeer lists folders (incl. pending joins) that may be offered to dev.
func (n *Node) folderIDsForPeer(dev string) []string {
	n.cfg.Lock()
	defer n.cfg.Unlock()
	var out []string
	for _, fc := range n.cfg.Folders {
		if fc.Paused || config.Contains(fc.Banned, dev) {
			continue
		}
		out = append(out, fc.ID)
	}
	return out
}

func (n *Node) folderKeyOrPending(fid string) (*secret.Key, *config.PendingJoin) {
	if f := n.getFolder(fid); f != nil {
		return f.Key(), nil
	}
	n.cfg.Lock()
	defer n.cfg.Unlock()
	if fc := n.cfg.Folder(fid); fc != nil && fc.Pending != nil {
		p := *fc.Pending
		return nil, &p
	}
	return nil, nil
}

// ---------- folder.Net ----------

func (n *Node) Broadcast(fid string, recs []*proto.Record) {
	for _, c := range n.connsFor(fid) {
		c.sendIndex(fid, recs, false)
	}
	n.broadcastProgress(fid)
}

func (n *Node) Request(ctx context.Context, dev, fid, block string) ([]byte, error) {
	n.mu.Lock()
	c := n.conns[dev]
	n.mu.Unlock()
	if c == nil {
		return nil, errors.New("peer not connected")
	}
	if _, ok := c.Shares(fid); !ok {
		return nil, errors.New("folder not shared with peer")
	}
	return c.Request(ctx, fid, block)
}

func (n *Node) PeersFor(fid string) []string {
	var out []string
	for _, c := range n.connsFor(fid) {
		out = append(out, c.Dev)
	}
	sort.Strings(out)
	return out
}

func (n *Node) connsFor(fid string) []*Conn {
	n.mu.Lock()
	defer n.mu.Unlock()
	var out []*Conn
	for _, c := range n.conns {
		if _, ok := c.Shares(fid); ok {
			out = append(out, c)
		}
	}
	return out
}

func (n *Node) broadcastProgress(fid string) {
	f := n.getFolder(fid)
	if f == nil {
		return
	}
	p := f.Progress()
	for _, c := range n.connsFor(fid) {
		_ = c.send(&proto.Msg{T: "progress", Progress: &p})
	}
}

// ---------- events ----------

func (n *Node) Event(typ, fid, path, dev, msg string) {
	e := Event{Time: time.Now().Unix(), Type: typ, Folder: fid, Path: path, Device: dev, Msg: msg}
	if fid != "" {
		n.cfg.Lock()
		if fc := n.cfg.Folder(fid); fc != nil {
			e.FolderName = fc.Name
		}
		n.cfg.Unlock()
	}
	if dev != "" {
		e.DeviceName = n.deviceName(dev)
	}
	n.evMu.Lock()
	n.evSeq++
	e.Seq = n.evSeq
	n.events = append(n.events, e)
	if len(n.events) > 2000 {
		n.events = n.events[len(n.events)-1500:]
	}
	n.evCond.Broadcast()
	cb := n.OnEvent
	n.evMu.Unlock()
	if cb != nil {
		cb(e)
	}
}

func (n *Node) deviceName(dev string) string {
	if dev == n.DeviceID {
		return n.cfg.DeviceName + " (this device)"
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if c := n.conns[dev]; c != nil {
		return c.Name
	}
	if k := n.known[dev]; k != nil {
		return k.Name
	}
	return ShortID(dev)
}

// Events returns events after seq, waiting up to timeout for new ones.
func (n *Node) Events(since int64, timeout time.Duration) []Event {
	deadline := time.Now().Add(timeout)
	n.evMu.Lock()
	defer n.evMu.Unlock()
	for n.evSeq <= since && time.Now().Before(deadline) {
		t := time.AfterFunc(time.Until(deadline), func() {
			n.evMu.Lock()
			n.evCond.Broadcast()
			n.evMu.Unlock()
		})
		n.evCond.Wait()
		t.Stop()
	}
	var out []Event
	for _, e := range n.events {
		if e.Seq > since {
			out = append(out, e)
		}
	}
	return out
}

func (n *Node) rememberPeer(c *Conn, fid string, lvl secret.Level) {
	n.mu.Lock()
	kp := n.known[c.Dev]
	if kp == nil {
		kp = &KnownPeer{Device: c.Dev, Folders: map[string]string{}}
		n.known[c.Dev] = kp
	}
	kp.Name, kp.OS, kp.LastSeen = c.Name, c.OS, time.Now().Unix()
	kp.Folders[fid] = lvl.String()
	cp := *kp
	n.mu.Unlock()
	_ = n.db.Put("peers", c.Dev, &cp)
}

// ---------- device certificate ----------

func loadOrCreateCert(home string) (tls.Certificate, ed25519.PublicKey, error) {
	certF, keyF := filepath.Join(home, "device.crt"), filepath.Join(home, "device.key")
	if c, err := tls.LoadX509KeyPair(certF, keyF); err == nil {
		if pk, ok := c.PrivateKey.(ed25519.PrivateKey); ok {
			return c, pk.Public().(ed25519.PublicKey), nil
		}
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: "syncking"},
		NotBefore:    time.Now().Add(-24 * time.Hour),
		NotAfter:     time.Now().Add(30 * 365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		return tls.Certificate{}, nil, err
	}
	pk8, _ := x509.MarshalPKCS8PrivateKey(priv)
	if err := os.WriteFile(certF, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return tls.Certificate{}, nil, err
	}
	if err := os.WriteFile(keyF, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pk8}), 0o600); err != nil {
		return tls.Certificate{}, nil, err
	}
	c, err := tls.LoadX509KeyPair(certF, keyF)
	return c, pub, err
}

func osName() string {
	if isAndroid() {
		return "android/" + runtime.GOARCH
	}
	return runtime.GOOS + "/" + runtime.GOARCH
}

// isAndroid also covers the engine built as GOOS=linux for 32-bit ARM and x86_64 phones.
func isAndroid() bool { return runtime.GOOS == "android" || os.Getenv("ANDROID_ROOT") != "" }

// localAddrs lists the addresses other devices can reach this one on. SYNCKING_ADDRESS (comma-
// separated hosts or host:port) comes first: inside a bridge-networked container the interfaces
// only show the container's private address, so the host's LAN address has to be given.
func (n *Node) localAddrs() []string {
	port := fmt.Sprint(n.ListenPort())
	var out []string
	for _, a := range trimAll(strings.Split(os.Getenv("SYNCKING_ADDRESS"), ",")) {
		if _, _, err := net.SplitHostPort(a); err != nil {
			a = net.JoinHostPort(a, port)
		}
		out = append(out, a)
	}
	ifs, _ := net.InterfaceAddrs()
	for _, a := range ifs {
		if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLoopback() && ipn.IP.To4() != nil {
			out = append(out, net.JoinHostPort(ipn.IP.String(), port))
		}
	}
	return out
}

func trimAll(ss []string) []string {
	var out []string
	for _, s := range ss {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}
