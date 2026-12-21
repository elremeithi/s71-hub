package secret

import "testing"

func TestKeyHierarchy(t *testing.T) {
	rw := Generate()
	ro, err := Parse(rw.At(ReadOnly))
	if err != nil {
		t.Fatal(err)
	}
	enc, err := Parse(rw.At(Encrypted))
	if err != nil {
		t.Fatal(err)
	}
	if rw.FolderID() != ro.FolderID() || ro.FolderID() != enc.FolderID() {
		t.Fatal("folder IDs differ across levels")
	}
	if ro.At(ReadWrite) != "" || enc.At(ReadOnly) != "" {
		t.Fatal("lower level derived a higher one")
	}
	if ro.At(Encrypted) != rw.At(Encrypted) {
		t.Fatal("encrypted key mismatch")
	}
	ct := rw.SealBlock([]byte("data"))
	if pt, err := ro.OpenBlock(ct); err != nil || string(pt) != "data" {
		t.Fatal("RO cannot decrypt")
	}
	if _, err := enc.OpenBlock(ct); err == nil {
		t.Fatal("encrypted peer decrypted content")
	}
	nonce, cb := RandomBytes(16), RandomBytes(32)
	for _, c := range []struct {
		k    *Key
		want Level
	}{{rw, ReadWrite}, {ro, ReadOnly}, {enc, Encrypted}} {
		if got := rw.CheckProof(c.k.Prove(nonce, cb), nonce, cb); got != c.want {
			t.Fatalf("proof level %v want %v", got, c.want)
		}
	}
	if rw.CheckProof(rw.Prove(nonce, cb), nonce, RandomBytes(32)) != None {
		t.Fatal("proof not channel bound")
	}
	other := Generate()
	if rw.CheckProof(other.Prove(nonce, cb), nonce, cb) != None {
		t.Fatal("foreign key accepted")
	}
}
