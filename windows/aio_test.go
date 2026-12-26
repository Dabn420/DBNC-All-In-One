//go:build !windows

package main

import (
	"encoding/hex"
	"os"
	"strings"
	"testing"
)

func TestSeed(t *testing.T) { // the published BIP39 and BIP32 examples
	if len(wordList) != 2048 {
		t.Fatal(len(wordList))
	}
	for e, w := range map[string]string{
		"00000000000000000000000000000000":                                 strings.Repeat("abandon ", 11) + "about",
		"7f7f7f7f7f7f7f7f7f7f7f7f7f7f7f7f":                                 "legal winner thank year wave sausage worth useful legal winner thank yellow",
		"ffffffffffffffffffffffffffffffff":                                 strings.Repeat("zoo ", 11) + "wrong",
		"8080808080808080808080808080808080808080808080808080808080808080": "letter advice cage absurd amount doctor acoustic avoid letter advice cage absurd amount doctor acoustic avoid letter advice cage absurd amount doctor acoustic bless",
	} {
		b, _ := hex.DecodeString(e)
		if g := strings.Join(wordsFrom(b), " "); g != w {
			t.Errorf("%s: %s", e, g)
		}
		if _, err := checkWords("  " + strings.ToUpper(w) + "\n"); err != nil {
			t.Error(err)
		}
	}
	d, _ := descriptors(strings.Fields(strings.Repeat("abandon ", 11) + "about"))
	if d[0] != "wpkh(xprv9s21ZrQH143K3GJpoapnV8SFfukcVBSfeCficPSGfubmSFDxo1kuHnLisriDvSnRRuL2Qrg5ggqHKNVpxR86QEC8w35uxmGoggxtQTPvfUu/84h/4200h/0h/0/*)" {
		t.Error(d[0])
	}
	for _, bad := range []string{"", "abandon", strings.Repeat("abandon ", 12), strings.Repeat("zoo ", 11) + "wrongg"} {
		if _, err := checkWords(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	seen := map[string]bool{}
	for range 200 {
		w := strings.Join(newWords(), " ")
		if _, err := checkWords(w); err != nil || seen[w] {
			t.Fatal(w, err)
		}
		seen[w] = true
	}
}

func TestCUDA(t *testing.T) {
	for _, x := range []struct {
		driver string
		kind   float64
		want   string
	}{{"591.44", 8.6, "CUDA 12.9"}, {"566.36", 8.6, "CUDA 11.8"}, {"566.36", 12, ""}, {"580.10", 12, "CUDA 12.9"}, {"472.12", 7.5, "CUDA 10.2"}, {"472.12", 8.6, ""}, {"457.51", 6.1, "CUDA 10.2"}, {"391.35", 5.2, ""}, {"528.02", 0, "CUDA 11.8"}} {
		c, err := pickCUDA(&Card{"x", x.driver, x.kind})
		got := ""
		if c != nil {
			got = c.ID
		}
		if got != x.want || (err == nil) != (x.want != "") {
			t.Errorf("%v: %q %v", x, got, err)
		}
	}
	if _, err := pickCUDA(nil); err == nil {
		t.Error("no card")
	}
	fakeCard = "NVIDIA GeForce RTX 3050, 591.44\n"
	if c := findCard(); c == nil || c.Name != "GeForce RTX 3050" || c.Driver != "591.44" {
		t.Error(c)
	}
	fakeCard = ""
	if findCard() != nil {
		t.Error("card from nowhere")
	}
}

func TestTyped(t *testing.T) {
	for in, want := range map[string]int64{"1": coin, "0.00000001": 1, ".5": coin / 2, "1,5": 0, "-1": 0, "1e3": 0, "0": 0, "1.123456789": 0} {
		if n, _ := sats(in); n != want {
			t.Error(in, n)
		}
	}
	if s, err := tidyNodes("addnode=192.168.1.23\nexample.com:1234"); err != nil || s != "192.168.1.23:24200 example.com:1234" {
		t.Error(s, err)
	}
	for _, bad := range []string{"-rpcallowip=0.0.0.0/0", "a b=c", "x:y", "10.0.0.1:24200 -x"} {
		if s, err := tidyNodes(bad); err == nil && strings.Contains(s, "-") {
			t.Error(bad, s)
		}
	}
	if (Job{Percent: 5, Address: "dbnc1qqqqqqqqqqqqqqqqqqqqqqq", Worker: "a", Pool: "3333"}).ok() || (Job{Percent: 50, Address: "x --url evil", Worker: "a", Pool: "3333"}).ok() {
		t.Error("bad job")
	}
}

// Downloads everything for real: AIO_NET=1 go test -run Download
func TestDownload(t *testing.T) {
	if os.Getenv("AIO_NET") == "" {
		t.Skip()
	}
	for i := range cudaTools {
		m := &MinerFiles{dir: t.TempDir()}
		done := make(chan error)
		m.get(&cudaTools[i], func(e error) { done <- e })
		if err := <-done; err != nil || !m.cpuReady() || !m.gpuReady(&cudaTools[i]) || m.gpuReady(&cudaTools[(i+1)%3]) {
			t.Error(cudaTools[i].ID, err, m.state())
		}
		l, _ := os.ReadDir(m.dir)
		for _, f := range l {
			t.Log(cudaTools[i].ID, f.Name())
			if strings.HasSuffix(f.Name(), ".sys") || strings.HasSuffix(f.Name(), ".cmd") {
				t.Error("left", f.Name())
			}
		}
	}
	// something else than what it should be is thrown away
	m := &MinerFiles{dir: t.TempDir()}
	bad := xmrigZip
	bad.Sum = strings.Repeat("0", 64)
	if err := m.fetch(bad, func() bool { return false }); err == nil || m.cpuReady() {
		t.Error("took a wrong file")
	}
}
