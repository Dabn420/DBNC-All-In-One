package main

import (
	"archive/zip"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Mining programs are downloaded only when someone turns mining on, from XMRig's own GitHub page,
// one exact version. The downloads and the programs are checked against the fingerprints here, before
// they're unpacked and again before every start.

//go:embed randomx.dll
var randomxDLL []byte

type download struct {
	Name, URL, Sum string
	Size           int // MB
}

const (
	gh        = "https://github.com/xmrig/"
	xmrigName = "XMRig 6.27.0"
)

var (
	xmrigSum = "b4cb89df0aaa03aea57a4d91359c6a2ce6034b9ecc0c8d36f381e79d9b2b435c"
	xmrigZip = download{xmrigName, gh + "xmrig/releases/download/v6.27.0/xmrig-6.27.0-windows-x64.zip", "9511d0a00da3e7474e81bd7fb12ad58a8c95853cbd51fdc198fd2a05b6b74f34", 3}
)

// cudaTool is one build of XMRig's CUDA plugin. Which one works depends on the graphics driver.
type cudaTool struct {
	ID      string
	Driver  float64 // the oldest NVIDIA driver for Windows it runs on
	MaxCard float64 // the newest card generation it knows (compute capability)
	DLL     string  // fingerprint of xmrig-cuda.dll
	Zip     download
}

// Newest first.
var cudaTools = []cudaTool{
	{"CUDA 12.9", 576, 99, "af747282bf8a68dbd5d4b5db4fafbba61d0a418e27d62090844f36d039bef1f0",
		download{"NVIDIA tools (CUDA 12.9)", gh + "xmrig-cuda/releases/download/v6.22.1/xmrig-cuda-6.22.1-cuda12_9-win64.zip", "bc7a2fcee616b310c91d07f285a6a9f2d80257b365a339fe2f80bbf3da5567bd", 65}},
	{"CUDA 11.8", 522, 9, "be7d789edc32a61d4e310299642446c0830087e9401e5ad9201b4e6d125987ec",
		download{"NVIDIA tools (CUDA 11.8)", gh + "xmrig-cuda/releases/download/v6.22.1/xmrig-cuda-6.22.1-cuda11_8-win64.zip", "94dd9446129f7976016726f4923a561a0ffe89be5d73700e7186bbd16980722c", 45}},
	{"CUDA 10.2", 441, 7.9, "2e96f9d09b8d9cec883a46cc86c09e68eca00446e03440f26d7daa43227c9ae5",
		download{"NVIDIA tools (CUDA 10.2)", gh + "xmrig-cuda/releases/download/v6.22.1/xmrig-cuda-6.22.1-cuda10_2-win64.zip", "db5c54a7bbfb93046005ffbf65c835d0bb2abd9e5b2e0e7f4998e4a7d388e652", 20}},
}

// Card is the NVIDIA graphics card in this PC.
type Card struct {
	Name   string
	Driver string
	Kind   float64 // compute capability: 8.6 is an RTX 30, 0 when the driver doesn't say
}

func findCard() *Card {
	f := strings.Split(firstLine(askCard("name,driver_version")), ",")
	if len(f) < 2 || strings.TrimSpace(f[0]) == "" || number(f[1]) == 0 {
		return nil
	}
	return &Card{strings.TrimPrefix(strings.TrimSpace(f[0]), "NVIDIA "), strings.TrimSpace(f[1]), number(firstLine(askCard("compute_cap")))}
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return s
}

// pickCUDA chooses the tools for a card and its driver, or says why there are none.
func pickCUDA(c *Card) (*cudaTool, error) {
	if c == nil {
		return nil, errors.New("No NVIDIA graphics card was found. Only NVIDIA cards can mine here for now.")
	}
	d := number(c.Driver)
	for i := range cudaTools {
		if t := &cudaTools[i]; d >= t.Driver && c.Kind <= t.MaxCard {
			return t, nil
		}
	}
	return nil, fmt.Errorf("Your NVIDIA driver (%s) is too old for this card's mining tools. Update it at nvidia.com/drivers, then try again.", c.Driver)
}

func fileSum(name string) (string, error) {
	f, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func checkSum(name, want string) error {
	got, err := fileSum(name)
	if os.IsNotExist(err) {
		return errGone
	}
	if err != nil {
		return blocked(err)
	}
	if !same(got, want) {
		return errors.New(filepath.Base(name) + " isn't the file it should be, so it won't be started. Set up mining again")
	}
	return nil
}

// Windows Security treats every miner as unwanted. This program never changes its settings.
var errGone = errors.New("the mining program is missing. Windows Security may have removed it")

func blocked(err error) error {
	if s := strings.ToLower(err.Error()); strings.Contains(s, "virus") || strings.Contains(s, "unwanted software") {
		return errors.New("Windows Security blocked the mining program")
	}
	return err
}

// MinerFiles is the folder with XMRig and, when wanted, the CUDA tools next to it.
type MinerFiles struct {
	dir  string
	mu   sync.Mutex
	busy bool
	text string
	done int64
	all  int64
	err  string
}

func (m *MinerFiles) exe() string { return filepath.Join(m.dir, "xmrig.exe") }
func (m *MinerFiles) dll() string { return filepath.Join(m.dir, "xmrig-cuda.dll") }

func exists(name string) bool { _, err := os.Stat(name); return err == nil }

func (m *MinerFiles) cpuReady() bool { return exists(m.exe()) }

func (m *MinerFiles) gpuReady(t *cudaTool) bool {
	raw, _ := os.ReadFile(filepath.Join(m.dir, "cuda.txt"))
	return t != nil && exists(m.dll()) && strings.TrimSpace(string(raw)) == t.ID
}

func (m *MinerFiles) state() obj {
	m.mu.Lock()
	defer m.mu.Unlock()
	pct := 0
	if m.all > 0 {
		pct = int(m.done * 100 / m.all)
	}
	return obj{"busy": m.busy, "text": m.text, "percent": pct, "error": m.err, "folder": m.dir}
}

var slow = &http.Client{Timeout: 40 * time.Minute}

// get downloads what's missing: XMRig, and the CUDA tools when t isn't nil. It works in the background.
func (m *MinerFiles) get(t *cudaTool, then func(error)) {
	m.mu.Lock()
	if m.busy {
		m.mu.Unlock()
		return
	}
	m.busy, m.err, m.text, m.done, m.all = true, "", "Starting…", 0, 0
	m.mu.Unlock()
	go func() {
		err := m.fetch(xmrigZip, func() bool { return checkSum(m.exe(), xmrigSum) == nil })
		if err == nil {
			err = checkSum(m.exe(), xmrigSum)
		}
		if err == nil && t != nil {
			mark := filepath.Join(m.dir, "cuda.txt")
			if err = m.fetch(t.Zip, func() bool { return m.gpuReady(t) && checkSum(m.dll(), t.DLL) == nil }); err == nil {
				if err = checkSum(m.dll(), t.DLL); err == nil {
					err = os.WriteFile(mark, []byte(t.ID), 0o600)
				}
			}
		}
		m.mu.Lock()
		m.busy = false
		if err != nil {
			m.err = err.Error()
			log.Printf("mining setup: %v", err)
		}
		m.mu.Unlock()
		if then != nil {
			then(err)
		}
	}()
}

func (m *MinerFiles) fetch(d download, have func() bool) error {
	if have() {
		return nil
	}
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return err
	}
	m.mu.Lock()
	m.text, m.done, m.all = "Downloading "+d.Name+" from GitHub…", 0, 0
	m.mu.Unlock()
	r, err := slow.Get(d.URL)
	if err != nil {
		return errors.New("GitHub didn't answer. Check your internet connection")
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return fmt.Errorf("GitHub said %d", r.StatusCode)
	}
	m.mu.Lock()
	m.all = r.ContentLength
	m.mu.Unlock()
	tmp := filepath.Join(m.dir, "download.zip")
	defer os.Remove(tmp)
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h, counter{m}), io.LimitReader(r.Body, 300<<20))
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return errors.New("the download was cut off")
	}
	if hex.EncodeToString(h.Sum(nil)) != d.Sum {
		return errors.New("the download isn't the file it should be, so it was thrown away")
	}
	m.mu.Lock()
	m.text = "Unpacking " + d.Name + "…"
	m.mu.Unlock()
	return blocked2(unpack(tmp, m.dir))
}

func blocked2(err error) error {
	if err == nil {
		return nil
	}
	return blocked(err)
}

type counter struct{ m *MinerFiles }

func (c counter) Write(b []byte) (int, error) {
	c.m.mu.Lock()
	c.m.done += int64(len(b))
	c.m.mu.Unlock()
	return len(b), nil
}

// unpack puts the programs of a zip straight into dir, without the zip's own folder.
func unpack(file, dir string) error {
	z, err := zip.OpenReader(file)
	if err != nil {
		return err
	}
	defer z.Close()
	for _, f := range z.File {
		name := path.Base(strings.ReplaceAll(f.Name, `\`, "/"))
		if ext := strings.ToLower(path.Ext(name)); f.FileInfo().IsDir() || ext != ".exe" && ext != ".dll" {
			continue // no start-up scripts, and no driver
		}
		r, err := f.Open()
		if err != nil {
			return err
		}
		to := filepath.Join(dir, name)
		w, err := os.Create(to)
		if err == nil {
			_, err = io.Copy(w, io.LimitReader(r, 300<<20))
			if e := w.Close(); err == nil {
				err = e
			}
		}
		r.Close()
		if err != nil {
			return err
		}
	}
	return nil
}
