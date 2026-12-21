// Package secret implements Syncking folder keys and all content cryptography.
//
// Key hierarchy (each level can derive everything below it, never above):
//
//	Read-Write  "W..." = 32-byte Ed25519 seed. Signs every file record.
//	Read-Only   "R..." = signing public key + read key. Decrypts content, verifies records.
//	Encrypted   "E..." = signing public key + store-auth key. Stores/relays ciphertext only.
//
// All data on the wire and on encrypted peers is encrypted with keys derived
// from the read key, so encrypted peers (untrusted storage/relay servers)
// never see file names or content.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"io"
	"strings"

	"golang.org/x/crypto/hkdf"
)

type Level int

const (
	None Level = iota
	Encrypted
	ReadOnly
	ReadWrite
)

func (l Level) String() string {
	switch l {
	case ReadWrite:
		return "rw"
	case ReadOnly:
		return "ro"
	case Encrypted:
		return "enc"
	}
	return "none"
}

func ParseLevel(s string) Level {
	switch strings.ToLower(s) {
	case "rw", "readwrite", "read-write":
		return ReadWrite
	case "ro", "readonly", "read-only":
		return ReadOnly
	case "enc", "encrypted":
		return Encrypted
	}
	return None
}

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// Key is a folder key at some access level.
type Key struct {
	Level   Level
	seed    []byte // RW only
	priv    ed25519.PrivateKey
	Pub     ed25519.PublicKey
	read    []byte // RO and RW
	encAuth []byte // all levels

	contentKey []byte
	indexKey   []byte
	aead       cipher.AEAD
}

func derive(secret []byte, info string) []byte {
	out := make([]byte, 32)
	r := hkdf.New(sha256.New, secret, nil, []byte("syncking/"+info))
	if _, err := io.ReadFull(r, out); err != nil {
		panic(err)
	}
	return out
}

// Generate creates a brand-new read-write folder key.
func Generate() *Key {
	seed := make([]byte, 32)
	if _, err := rand.Read(seed); err != nil {
		panic(err)
	}
	k, _ := fromSeed(seed)
	return k
}

func fromSeed(seed []byte) (*Key, error) {
	if len(seed) != 32 {
		return nil, errors.New("bad seed length")
	}
	priv := ed25519.NewKeyFromSeed(seed)
	k := &Key{Level: ReadWrite, seed: seed, priv: priv, Pub: priv.Public().(ed25519.PublicKey)}
	k.read = derive(seed, "read")
	k.encAuth = derive(k.read, "encauth")
	k.init()
	return k, nil
}

func (k *Key) init() {
	if k.read != nil {
		k.contentKey = derive(k.read, "content")
		k.indexKey = derive(k.read, "index")
		blk, _ := aes.NewCipher(k.contentKey)
		k.aead, _ = cipher.NewGCM(blk)
	}
}

// Parse decodes a key string (W..., R..., E...).
func Parse(s string) (*Key, error) {
	s = strings.ToUpper(strings.TrimSpace(s))
	if len(s) < 2 {
		return nil, errors.New("key too short")
	}
	raw, err := b32.DecodeString(s[1:])
	if err != nil {
		return nil, errors.New("invalid key encoding")
	}
	switch s[0] {
	case 'W':
		return fromSeed(raw)
	case 'R':
		if len(raw) != 64 {
			return nil, errors.New("bad read-only key")
		}
		k := &Key{Level: ReadOnly, Pub: ed25519.PublicKey(raw[:32]), read: raw[32:]}
		k.encAuth = derive(k.read, "encauth")
		k.init()
		return k, nil
	case 'E':
		if len(raw) != 64 {
			return nil, errors.New("bad encrypted key")
		}
		return &Key{Level: Encrypted, Pub: ed25519.PublicKey(raw[:32]), encAuth: raw[32:]}, nil
	}
	return nil, errors.New("unknown key type")
}

// String returns the key at its own level.
func (k *Key) String() string { return k.At(k.Level) }

// At returns the key string for a level at or below this key's level, or "".
func (k *Key) At(l Level) string {
	if l > k.Level {
		return ""
	}
	switch l {
	case ReadWrite:
		return "W" + b32.EncodeToString(k.seed)
	case ReadOnly:
		return "R" + b32.EncodeToString(append(append([]byte{}, k.Pub...), k.read...))
	case Encrypted:
		return "E" + b32.EncodeToString(append(append([]byte{}, k.Pub...), k.encAuth...))
	}
	return ""
}

// FolderID is the public identifier of the folder, identical for every level.
func (k *Key) FolderID() string { return FolderIDFromPub(k.Pub) }

func FolderIDFromPub(pub []byte) string {
	h := sha256.Sum256(append([]byte("syncking/fid"), pub...))
	return hex.EncodeToString(h[:20])
}

func (k *Key) CanRead() bool  { return k.Level >= ReadOnly }
func (k *Key) CanWrite() bool { return k.Level == ReadWrite }

// ---- records ----

func (k *Key) Sign(msg []byte) []byte {
	if k.priv == nil {
		return nil
	}
	return ed25519.Sign(k.priv, msg)
}

func (k *Key) Verify(msg, sig []byte) bool {
	return len(sig) == ed25519.SignatureSize && ed25519.Verify(k.Pub, msg, sig)
}

// PathID maps a relative path to its opaque record ID.
func (k *Key) PathID(path string) string {
	m := hmac.New(sha256.New, k.indexKey)
	m.Write([]byte(path))
	return hex.EncodeToString(m.Sum(nil)[:20])
}

// seal is deterministic (nonce derived from plaintext) so equal inputs give
// equal ciphertext on every peer; this enables convergent dedup and lets
// independent peers produce byte-identical records.
func (k *Key) seal(domain string, pt []byte) []byte {
	m := hmac.New(sha256.New, k.contentKey)
	m.Write([]byte(domain))
	m.Write(pt)
	nonce := m.Sum(nil)[:k.aead.NonceSize()]
	return k.aead.Seal(append([]byte{}, nonce...), nonce, pt, []byte(domain))
}

func (k *Key) open(domain string, ct []byte) ([]byte, error) {
	if k.aead == nil {
		return nil, errors.New("no read access")
	}
	ns := k.aead.NonceSize()
	if len(ct) < ns {
		return nil, errors.New("ciphertext too short")
	}
	return k.aead.Open(nil, ct[:ns], ct[ns:], []byte(domain))
}

func (k *Key) SealMeta(pt []byte) []byte           { return k.seal("meta", pt) }
func (k *Key) OpenMeta(ct []byte) ([]byte, error)  { return k.open("meta", ct) }
func (k *Key) SealBlock(pt []byte) []byte          { return k.seal("block", pt) }
func (k *Key) OpenBlock(ct []byte) ([]byte, error) { return k.open("block", ct) }

// BlockID is the content address of an encrypted block; anyone can verify it.
func BlockID(ct []byte) string {
	h := sha256.Sum256(ct)
	return hex.EncodeToString(h[:])
}

// ---- access proofs (channel-bound challenge/response) ----

type Proof struct {
	RW  []byte `json:"rw,omitempty"`
	RO  []byte `json:"ro,omitempty"`
	Enc []byte `json:"enc,omitempty"`
}

func proofMsg(tag, fid string, nonce, binding []byte) []byte {
	b := []byte("syncking/proof/" + tag + "/" + fid + "/")
	b = append(b, nonce...)
	return append(b, binding...)
}

func mac(key, msg []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write(msg)
	return m.Sum(nil)
}

// Prove answers a peer's nonce with every level this key holds.
func (k *Key) Prove(nonce, binding []byte) Proof {
	fid := k.FolderID()
	var p Proof
	p.Enc = mac(k.encAuth, proofMsg("enc", fid, nonce, binding))
	if k.read != nil {
		p.RO = mac(k.read, proofMsg("ro", fid, nonce, binding))
	}
	if k.priv != nil {
		p.RW = ed25519.Sign(k.priv, proofMsg("rw", fid, nonce, binding))
	}
	return p
}

// CheckProof returns the highest level the proof demonstrates that this key can verify.
func (k *Key) CheckProof(p Proof, nonce, binding []byte) Level {
	fid := k.FolderID()
	if len(p.RW) == ed25519.SignatureSize && ed25519.Verify(k.Pub, proofMsg("rw", fid, nonce, binding), p.RW) {
		return ReadWrite
	}
	if k.read != nil && hmac.Equal(p.RO, mac(k.read, proofMsg("ro", fid, nonce, binding))) {
		return ReadOnly
	}
	if hmac.Equal(p.Enc, mac(k.encAuth, proofMsg("enc", fid, nonce, binding))) {
		if k.read == nil {
			// An encrypted peer cannot tell RO from Enc; it only needs to know the peer is a member.
			return Encrypted
		}
		return Encrypted
	}
	return None
}

// FolderHint lets two peers recognise shared folders without revealing IDs to strangers.
func FolderHint(fid string, binding []byte, sender string) string {
	return hex.EncodeToString(mac([]byte(fid), append(append([]byte{}, binding...), sender...))[:16])
}

func RandomBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}
