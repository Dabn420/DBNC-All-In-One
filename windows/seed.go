package main

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha512"
	_ "embed"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"strings"
)

// The 12-word recovery phrase (BIP39) and the wallet's master key (BIP32), the same as in the phone
// app: m/84'/4200'/0' and dbnc1q... addresses, so the same words bring back the same wallet on a PC
// and on a phone.

//go:embed words.txt
var wordFile string

var wordList = strings.Fields(wordFile)

const b58 = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

func base58check(b []byte) string {
	b = append(append([]byte{}, b...), dsha(b)[:4]...)
	n, m, s := new(big.Int).SetBytes(b), new(big.Int), []byte{}
	for n.Sign() > 0 {
		n.DivMod(n, big.NewInt(58), m)
		s = append(s, b58[m.Int64()])
	}
	for _, x := range b {
		if x != 0 {
			break
		}
		s = append(s, '1')
	}
	for i, j := 0, len(s)-1; i < j; i, j = i+1, j-1 {
		s[i], s[j] = s[j], s[i]
	}
	return string(s)
}

func wordsFrom(entropy []byte) []string {
	bits := new(big.Int).SetBytes(entropy)
	cs := uint(len(entropy) / 4)
	bits.Lsh(bits, cs).Or(bits, big.NewInt(int64(sha256b(entropy)[0]>>(8-cs))))
	n := (len(entropy)*8 + int(cs)) / 11
	out := make([]string, n)
	for i := n - 1; i >= 0; i-- {
		out[i] = wordList[new(big.Int).And(bits, big.NewInt(2047)).Int64()]
		bits.Rsh(bits, 11)
	}
	return out
}

func newWords() []string {
	e := make([]byte, 16)
	if _, err := rand.Read(e); err != nil {
		panic(err)
	}
	return wordsFrom(e)
}

// checkWords tidies typed words, or says what's wrong with them.
func checkWords(text string) ([]string, error) {
	w := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool { return r < 'a' || r > 'z' })
	if n := len(w); n != 12 && n != 15 && n != 18 && n != 21 && n != 24 {
		return nil, fmt.Errorf("A recovery phrase has 12 words (or 24). You entered %d.", n)
	}
	bits := new(big.Int)
	for i, x := range w {
		k := sort.SearchStrings(wordList, x)
		if k == len(wordList) || wordList[k] != x {
			return nil, fmt.Errorf("Word %d (%q) isn't a recovery word. Check the spelling.", i+1, x)
		}
		bits.Lsh(bits, 11).Or(bits, big.NewInt(int64(k)))
	}
	cs := uint(len(w) / 3)
	sum := new(big.Int).And(bits, big.NewInt(1<<cs-1)).Int64()
	entropy := bits.Rsh(bits, cs).FillBytes(make([]byte, cs*4))
	if int64(sha256b(entropy)[0]>>(8-cs)) != sum {
		return nil, errors.New("These words don't fit together. Check that every word is right and in the right order.")
	}
	return w, nil
}

// descriptors gives the wallet's receiving and change descriptors.
func descriptors(words []string) ([2]string, error) {
	seed, err := pbkdf2.Key(sha512.New, strings.Join(words, " "), []byte("mnemonic"), 2048, 64)
	if err != nil {
		return [2]string{}, err
	}
	x := masterKey(seed)
	return [2]string{"wpkh(" + x + "/84h/4200h/0h/0/*)", "wpkh(" + x + "/84h/4200h/0h/1/*)"}, nil
}

func masterKey(seed []byte) string {
	m := hmac.New(sha512.New, []byte("Bitcoin seed"))
	m.Write(seed)
	i := m.Sum(nil)
	version := []byte{0x04, 0x88, 0xad, 0xe4}
	if network != "main" {
		version = []byte{0x04, 0x35, 0x83, 0x94}
	}
	b := append(version, make([]byte, 9)...) // depth, parent, child number
	b = append(append(append(b, i[32:]...), 0), i[:32]...)
	return base58check(b)
}
