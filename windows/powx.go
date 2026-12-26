package main

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math/big"
)

// Dabn Coin proof of work, the same rules as mining/gateway/dbncpow.py and src/pow_randomx.cpp.

const (
	coin        = 100_000_000
	powNonceAt  = 39
	powBlobSize = 87
	epochSecs   = 7 * 24 * 60 * 60
)

func sha256b(b []byte) []byte { x := sha256.Sum256(b); return x[:] }

func powKey(ntime uint32) []byte {
	return sha256b([]byte(fmt.Sprintf("Dabn Coin DBNC RandomX epoch %d", ntime/epochSecs)))
}

func powBlob(version uint32, prev, root []byte, ntime, bits, nonce uint32) []byte {
	b := append([]byte("DBNCPOW"), prev...)
	b = binary.LittleEndian.AppendUint32(b, nonce)
	b = append(b, root...)
	b = binary.LittleEndian.AppendUint32(b, ntime)
	b = binary.LittleEndian.AppendUint32(b, bits)
	return binary.LittleEndian.AppendUint32(b, version)
}

func blockHeader(version uint32, prev, root []byte, ntime, bits, nonce uint32) []byte {
	b := binary.LittleEndian.AppendUint32(nil, version)
	b = append(append(b, prev...), root...)
	b = binary.LittleEndian.AppendUint32(b, ntime)
	b = binary.LittleEndian.AppendUint32(b, bits)
	return binary.LittleEndian.AppendUint32(b, nonce)
}

// leInt reads a hash as the little-endian number it stands for.
func dsha(b []byte) []byte { return sha256b(sha256b(b)) }

func leInt(h []byte) *big.Int { return new(big.Int).SetBytes(reversed(h)) }

func reversed(b []byte) []byte {
	o := make([]byte, len(b))
	for i, x := range b {
		o[len(b)-1-i] = x
	}
	return o
}

func varint(n int) []byte {
	switch {
	case n < 0xfd:
		return []byte{byte(n)}
	case n <= 0xffff:
		return binary.LittleEndian.AppendUint16([]byte{0xfd}, uint16(n))
	case n <= 0xffffffff:
		return binary.LittleEndian.AppendUint32([]byte{0xfe}, uint32(n))
	}
	return binary.LittleEndian.AppendUint64([]byte{0xff}, uint64(n))
}

func push(b []byte) []byte { return append([]byte{byte(len(b))}, b...) }

// heightScript is how a block's height starts its coinbase (BIP34).
func heightScript(h int) []byte {
	if h >= 1 && h <= 16 {
		return []byte{byte(0x50 + h)}
	}
	var b []byte
	for n := h; n > 0; n >>= 8 {
		b = append(b, byte(n))
	}
	if len(b) > 0 && b[len(b)-1]&0x80 != 0 {
		b = append(b, 0)
	}
	return push(b)
}

// merkleBranch: the hashes that join the coinbase to the merkle root.
func merkleBranch(txids [][]byte) [][]byte {
	var branch [][]byte
	layer := append([][]byte{nil}, txids...)
	for len(layer) > 1 {
		branch = append(branch, layer[1])
		if len(layer)%2 == 1 {
			layer = append(layer, layer[len(layer)-1])
		}
		next := [][]byte{nil}
		for i := 2; i < len(layer); i += 2 {
			next = append(next, dsha(append(append([]byte{}, layer[i]...), layer[i+1]...)))
		}
		layer = next
	}
	return branch
}

// rewards: first reward, halving interval, height without a reward (0: never).
type rewards struct {
	first         int64
	halving, last int
}

var schedules = map[string]rewards{
	"main":    {420_000_000, 100_100_000, 100_100_000},
	"regtest": {50 * coin, 150, 0},
}

func (r rewards) at(h int) int64 {
	if r.last > 0 && h >= r.last || h/r.halving >= 64 {
		return 0
	}
	return r.first >> (h / r.halving)
}

func (r rewards) supply(h int) int64 {
	if r.last > 0 {
		h = min(h, r.last-1)
	}
	var t int64
	for era := 0; era < 64; era++ {
		a, b := max(1, era*r.halving), min(h, (era+1)*r.halving-1)
		if a > b {
			break
		}
		t += int64(b-a+1) * (r.first >> era)
	}
	return t
}

func (r rewards) change(h int) (int, int64) {
	n := h + 1
	c := (n/r.halving + 1) * r.halving
	if r.last > 0 {
		if n >= r.last {
			return 0, 0
		}
		c = min(c, r.last)
	}
	return c, r.at(c)
}
