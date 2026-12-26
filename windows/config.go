package main

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"
)

// Config is everything the program remembers. On Windows the file is encrypted for this Windows user.
type Config struct {
	PinSalt  string `json:"pin_salt"`
	PinHash  string `json:"pin_hash"`
	PinFails int    `json:"pin_fails"`
	PinWait  int64  `json:"pin_wait"`
	LockMin  int    `json:"lock_min"`
	DataDir  string `json:"data_dir"` // the Dabn Coin block chain and wallets

	Wallet string `json:"wallet"` // the wallet made here
	Pass   string `json:"pass"`   // its random passphrase
	Words  string `json:"words"`  // its 12 words, shown again only with the PIN

	Node   bool   `json:"node"`   // keep the node running
	Listen bool   `json:"listen"` // let other nodes connect here
	Extra  string `json:"extra"`  // extra nodes, "host:port host:port"

	Risk    bool   `json:"risk"` // the mining warning was accepted
	CPU     bool   `json:"cpu"`
	Percent int    `json:"percent"`
	Fast    bool   `json:"fast"` // large memory pages, with admin rights
	GPU     bool   `json:"gpu"`
	Payout  string `json:"payout"` // "" is the wallet made here
	MineTo  string `json:"mine_to"`
	Worker  string `json:"worker"`
	LAN     bool   `json:"lan"`
	Resume  bool   `json:"resume"`
}

const (
	pinMin, pinMax = 4, 12
	pinRounds      = 600_000
	freeTries      = 5
)

type Store struct {
	mu   sync.Mutex
	dir  string
	c    Config
	pinM sync.Mutex
}

var reWorker = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

func defaults() Config {
	h, _ := os.Hostname()
	h = regexp.MustCompile(`[^A-Za-z0-9_-]`).ReplaceAllString(h, "")
	if h = h[:min(len(h), 24)]; h == "" {
		h = "PC"
	}
	return Config{LockMin: 10, Node: true, Percent: 50, Worker: h}
}

func openStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, c: defaults()}
	raw, err := os.ReadFile(filepath.Join(dir, "settings.dat"))
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	plain, err := unprotect(raw)
	if err != nil {
		return nil, err
	}
	return s, json.Unmarshal(plain, &s.c)
}

func (s *Store) Get() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.c
}

// Edit changes the settings and saves them (to a new file first, so a crash can't leave half a file).
// Nothing changes when they can't be saved.
func (s *Store) Edit(f func(*Config)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.c
	f(&c)
	if err := writeSecret(filepath.Join(s.dir, "settings.dat"), c); err != nil {
		return err
	}
	s.c = c
	return nil
}

func writeSecret(file string, v any) error {
	raw, _ := json.Marshal(v)
	enc, err := protect(raw)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(file+".tmp", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(enc)
	if e := f.Sync(); err == nil { // on the disk before it takes the old one's place, also when the power goes
		err = e
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(file+".tmp", file)
}

func readSecret(file string, v any) bool {
	raw, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	plain, err := unprotect(raw)
	return err == nil && json.Unmarshal(plain, v) == nil
}

func random(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func sha(s string) string { return hex.EncodeToString(sha256b([]byte(s))) }

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func stretch(secret string, salt []byte) string {
	k, err := pbkdf2.Key(sha256.New, secret, salt, pinRounds, 32)
	if err != nil {
		panic(err)
	}
	return hex.EncodeToString(k)
}

func pinOK(p string) bool {
	if len(p) < pinMin || len(p) > pinMax {
		return false
	}
	for _, r := range p {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func (s *Store) SetPin(pin string) error {
	salt := random(16)
	raw, _ := hex.DecodeString(salt)
	h := stretch(pin, raw)
	return s.Edit(func(c *Config) { c.PinSalt, c.PinHash, c.PinFails, c.PinWait = salt, h, 0, 0 })
}

// penalty: 30 s after the 5th wrong try in a row, then doubling, up to 15 minutes.
func penalty(fails int) time.Duration {
	if fails < freeTries {
		return 0
	}
	return min(30*time.Second<<min(fails-freeTries, 10), 15*time.Minute)
}

func (s *Store) PinWait() time.Duration {
	return max(0, min(time.Until(time.UnixMilli(s.Get().PinWait)), 15*time.Minute))
}

// CheckPin allows one try at a time.
func (s *Store) CheckPin(pin string) bool {
	s.pinM.Lock()
	defer s.pinM.Unlock()
	c := s.Get()
	if c.PinHash == "" || s.PinWait() > 0 {
		return false
	}
	salt, _ := hex.DecodeString(c.PinSalt)
	ok := same(stretch(pin, salt), c.PinHash)
	if s.Edit(func(c *Config) {
		if ok {
			c.PinFails, c.PinWait = 0, 0
		} else {
			c.PinFails++
			c.PinWait = time.Now().Add(penalty(c.PinFails)).UnixMilli()
		}
	}) != nil && !ok {
		time.Sleep(3 * time.Second) // the count couldn't be saved, so go slow instead
	}
	return ok
}
