// Package transfer moves files between RaidPilot and its pages and apps. It works like BitTorrent, over
// ordinary web requests: a file is cut into pieces, every piece has its own checksum, pieces come in any
// order and several at once, and each is checked and kept the moment it's there. Whatever breaks off, a
// connection, the phone, the server, only what wasn't there yet is sent again. No request is big, so
// Cloudflare's limit of 100 MB for one, and any other proxy's, doesn't matter.
//
// The checksums are BitTorrent's own (version 2, BEP 52): the SHA-256 of every 16 KB, put together in pairs
// up to one for the piece, and one for the whole file, its "pieces root".
//
//	POST   …/start        {key, to, method, type, name, size, root?} -> State; the same key carries on where it was
//	PUT    …/{id}?from=n  pieces n, n+1, …: for each its checksum (32 bytes) and then its bytes -> State
//	GET    …/{id}         -> State
//	POST   …/{id}/finish  {root}: hands the file to the address it's for -> State, with the answer in it
//	DELETE …/{id}         forgets it
//	PUT    …/one          a small file in one request: what start takes is in the header X-Transfer
//	GET    …/read?of=address&from=n&count=k   the other way: pieces of what's at an address, in the same form
//
// client.go and transfer.js are the senders' side; the phone app has the same in Java.
package transfer

import (
	"crypto/sha256"
	"math/bits"
)

const (
	Leaf = 16 << 10
	// Measured on simulated lines: on a good one every size from 128 KB to 4 MB is as fast as the line; on a weak
	// one that breaks off, 128 KB pieces arrive a quarter sooner than 512 KB ones, as less is lost each time.
	MinPiece = 128 << 10
	maxCount = 1 << 17 // pieces of one file: bigger files get bigger pieces
	Sum      = sha256.Size
)

type Hash = [Sum]byte

// PieceSize is how big the pieces of a file are.
func PieceSize(size int64) int64 {
	p := int64(MinPiece)
	for (size+p-1)/p > maxCount {
		p *= 2
	}
	return p
}

// Count is how many pieces a file has.
func Count(size, piece int64) int { return int((size + piece - 1) / piece) }

func pair(a, b Hash) Hash {
	var x [2 * Sum]byte
	copy(x[:], a[:])
	copy(x[Sum:], b[:])
	return sha256.Sum256(x[:])
}

// tree puts sums together in pairs, up to one; missing ones, up to width, count as pad. It uses up l.
func tree(l []Hash, width int, pad Hash) Hash {
	if len(l) == 0 {
		return pad
	}
	for ; width > 1; width /= 2 {
		n := 0
		for i := 0; i < len(l); i += 2 {
			b := pad
			if i+1 < len(l) {
				b = l[i+1]
			}
			l[n] = pair(l[i], b)
			n++
		}
		l, pad = l[:n], pair(pad, pad)
	}
	return l[0]
}

func pow2(n int) int {
	if n <= 1 {
		return 1
	}
	return 1 << bits.Len(uint(n-1))
}

// PieceSum is the checksum of one piece. only: the file has no other.
func PieceSum(data []byte, piece int64, only bool) Hash {
	l := make([]Hash, 0, len(data)/Leaf+1)
	for i := 0; i < len(data); i += Leaf {
		l = append(l, sha256.Sum256(data[i:min(i+Leaf, len(data))]))
	}
	width := int(piece / Leaf)
	if only {
		width = pow2(len(l))
	}
	return tree(l, width, Hash{})
}

// Root is the checksum of the whole file, from those of its pieces.
func Root(sums []Hash, piece int64) Hash {
	if len(sums) == 0 {
		return Hash{}
	}
	if len(sums) == 1 {
		return sums[0]
	}
	pad := tree([]Hash{{}}, int(piece/Leaf), Hash{})
	return tree(append([]Hash(nil), sums...), pow2(len(sums)), pad)
}
