package main

import (
	"encoding/json"
	"errors"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"rsc.io/qr"
)

// The wallet: made from 12 words, like the one in the phone app, and kept by this PC's own node.
// Sending always shows the exact fee first and asks for the PIN again.

type payment struct {
	id, wallet, psbt, to, amount, fee string
	made                              time.Time
}

type Wallets struct {
	app *App
	mu  sync.Mutex
	p   *payment
}

func (w *Wallets) call(v any, wallet, method string, params ...any) error {
	return w.app.rpcInto(v, "/wallet/"+pathEscape(wallet), method, params...)
}

type txRow struct {
	Category, Address, Label, Txid string
	Amount, Fee                    float64
	Confirmations                  int
	Time                           int64
}

func (w *Wallets) list() ([]obj, error) {
	var names []string
	if err := w.app.rpcInto(&names, "/", "listwallets"); err != nil {
		return nil, err
	}
	out := []obj{}
	own := w.app.store.Get().Wallet
	for _, n := range names {
		var b struct {
			Mine struct{ Trusted, Untrusted_pending, Immature json.Number }
		}
		var i struct {
			Unlocked_until       *int64
			Private_keys_enabled bool
			Txcount              int
		}
		if w.call(&b, n, "getbalances") != nil || w.call(&i, n, "getwalletinfo") != nil {
			continue
		}
		out = append(out, obj{"name": n, "balance": b.Mine.Trusted, "pending": b.Mine.Untrusted_pending, "immature": b.Mine.Immature, "encrypted": i.Unlocked_until != nil, "keys": i.Private_keys_enabled, "own": n == own, "txs": i.Txcount})
	}
	return out, nil
}

func (w *Wallets) page(name string) (obj, error) {
	ws, err := w.list()
	if err != nil {
		return nil, err
	}
	o := obj{"wallets": ws}
	if name == "" {
		for _, x := range ws {
			if name == "" || x["own"] == true {
				name = x["name"].(string)
			}
		}
	}
	o["name"] = name
	if len(ws) == 0 {
		return o, nil
	}
	var t []txRow
	if err := w.call(&t, name, "listtransactions", "*", 100); err != nil {
		return nil, err
	}
	rows := []obj{}
	for i := len(t) - 1; i >= 0; i-- {
		x := t[i]
		rows = append(rows, obj{"kind": x.Category, "address": x.Address, "label": x.Label, "txid": x.Txid, "amount": x.Amount, "conf": x.Confirmations, "time": x.Time})
	}
	o["txs"] = rows
	var r []struct {
		Address, Label string
		Amount         float64
	}
	w.call(&r, name, "listreceivedbyaddress", 0, true)
	as := []obj{}
	for _, x := range r {
		o := obj{"address": x.Address, "label": x.Label, "amount": x.Amount}
		if x.Address == w.app.store.Get().MineTo {
			as = append([]obj{o}, as...)
		} else {
			as = append(as, o)
		}
	}
	o["addresses"] = as[:min(len(as), 50)]
	o["mine_to"] = w.app.store.Get().MineTo
	return o, nil
}

func qrRows(s string) []string {
	c, err := qr.Encode(s, qr.M)
	if err != nil {
		return nil
	}
	var rows []string
	for y := 0; y < c.Size; y++ {
		b := make([]byte, c.Size)
		for x := range b {
			b[x] = '0'
			if c.Black(x, y) {
				b[x] = '1'
			}
		}
		rows = append(rows, string(b))
	}
	return rows
}

// feeRate is what a payment costs, in DBNC's smallest units a byte (about 0.000003 DBNC in all).
const feeRate = 2

var reAmount = regexp.MustCompile(`^\d{1,9}(\.\d{1,8})?$`)

// sats turns an amount as typed into whole units, with no rounding.
func sats(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if strings.Contains(s, ",") { // 1,5 is one and a half to some and fifteen to others
		return 0, errors.New("Write the amount without a comma, like 1.5 or 1000.")
	}
	if strings.HasPrefix(s, ".") {
		s = "0" + s
	}
	if !reAmount.MatchString(s) {
		return 0, errors.New("That isn't an amount. Use up to 8 decimals, like 12.5.")
	}
	r, _ := new(big.Rat).SetString(s)
	n := r.Mul(r, big.NewRat(coin, 1)).Num().Int64()
	if n <= 0 {
		return 0, errors.New("The amount has to be more than 0.")
	}
	return n, nil
}

func dbnc(n int64) string {
	s := strings.TrimRight(big.NewRat(n, coin).FloatString(8), "0")
	return strings.TrimSuffix(s, ".")
}

// preview builds the payment without sending it.
func (w *Wallets) preview(name, to, amount string, all bool) (obj, error) {
	to = strings.TrimSpace(to)
	var v struct {
		Isvalid bool
		Error   string
	}
	if !validAddress(to) || w.app.rpcInto(&v, "/", "validateaddress", to) != nil || !v.Isvalid {
		return nil, errors.New("That isn't a Dabn Coin address.")
	}
	opt := obj{"fee_rate": feeRate}
	if all {
		var b struct{ Mine struct{ Trusted json.Number } }
		if err := w.call(&b, name, "getbalances"); err != nil {
			return nil, err
		}
		amount = b.Mine.Trusted.String()
		opt["subtractFeeFromOutputs"] = []int{0}
	}
	n, err := sats(amount)
	if err != nil {
		return nil, err
	}
	var f struct {
		Psbt string
		Fee  json.Number
	}
	if err := w.call(&f, name, "walletcreatefundedpsbt", []any{}, []obj{{to: dbnc(n)}}, 0, opt); err != nil {
		return nil, tidyErr(err)
	}
	fee, _ := sats(f.Fee.String())
	if r, ok := new(big.Rat).SetString(f.Fee.String()); ok { // the node may write 1e-06
		fee = r.Mul(r, big.NewRat(coin, 1)).Num().Int64()
	}
	gets, total := n, n+fee
	if all {
		gets, total = n-fee, n
	}
	p := &payment{id: random(16), wallet: name, psbt: f.Psbt, to: to, amount: dbnc(gets), fee: dbnc(fee), made: time.Now()}
	w.mu.Lock()
	w.p = p
	w.mu.Unlock()
	return obj{"id": p.id, "wallet": name, "to": to, "amount": p.amount, "fee": p.fee, "total": dbnc(total)}, nil
}

func tidyErr(err error) error {
	s := err.Error()
	switch {
	case strings.Contains(s, "Insufficient funds"), strings.Contains(s, "exceeds your balance"):
		return errors.New("There isn't enough in this wallet. Mined coins can be spent after 100 blocks.")
	case strings.Contains(s, "passphrase entered was incorrect"):
		return errors.New("That's not this wallet's passphrase.")
	}
	return errors.New(strings.TrimSuffix(s, ".") + ".")
}

// unlocked runs f with an encrypted wallet opened for a moment.
func (w *Wallets) unlocked(name, pass string, f func() error) error {
	if c := w.app.store.Get(); name == c.Wallet && c.Pass != "" {
		pass = c.Pass
	}
	if pass != "" {
		if _, err := w.app.rpc("/wallet/"+pathEscape(name), "walletpassphrase", pass, 60); err != nil {
			return tidyErr(err)
		}
		defer w.app.rpc("/wallet/"+pathEscape(name), "walletlock")
	}
	return f()
}

// send signs and sends exactly the payment that was shown, once.
func (w *Wallets) send(id, pin, pass string) (string, error) {
	w.mu.Lock()
	p := w.p
	w.mu.Unlock()
	if p == nil || p.id != id || time.Since(p.made) > 3*time.Minute {
		return "", errors.New("That took too long. Look at the payment again.")
	}
	if !w.app.store.CheckPin(pin) {
		return "", errors.New("That's not the PIN.")
	}
	w.mu.Lock()
	if w.p != p {
		w.mu.Unlock()
		return "", errors.New("That payment was already used.")
	}
	w.p = nil
	w.mu.Unlock()
	txid := ""
	err := w.unlocked(p.wallet, pass, func() error {
		var s struct {
			Psbt     string
			Complete bool
		}
		if err := w.call(&s, p.wallet, "walletprocesspsbt", p.psbt); err != nil {
			return tidyErr(err)
		}
		var f struct {
			Hex      string
			Complete bool
		}
		if err := w.app.rpcInto(&f, "/", "finalizepsbt", s.Psbt); err != nil {
			return tidyErr(err)
		}
		if !f.Complete {
			return errors.New("The wallet couldn't sign it. Is it locked with a passphrase?")
		}
		return w.app.rpcInto(&txid, "/", "sendrawtransaction", f.Hex)
	})
	if err != nil {
		return "", err
	}
	w.app.log.add("Sent " + p.amount + " DBNC")
	return txid, nil
}

func (w *Wallets) newAddress(name, label string) (string, error) {
	var a string
	return a, w.call(&a, name, "getnewaddress", cleanName(label), "bech32")
}

// load opens the own wallet when the node didn't.
func (w *Wallets) load() {
	name := w.app.store.Get().Wallet
	var names []string
	if name == "" || w.app.rpcInto(&names, "/", "listwallets") != nil {
		return
	}
	for _, n := range names {
		if n == name {
			return
		}
	}
	if _, err := w.app.call(long, "/", "loadwallet", []any{name, true}); err != nil {
		w.app.log.add("Your wallet didn't open: " + err.Error())
	}
}

// create makes the wallet from 12 words: encrypted with a random passphrase that only this Windows
// user can read, and holding the same two descriptors as the phone app.
func (w *Wallets) create(words []string, restoring bool) error {
	a := w.app
	if a.store.Get().Wallet != "" {
		return errors.New("there is a wallet already")
	}
	d, err := descriptors(words)
	if err != nil {
		return err
	}
	var dir struct{ Wallets []struct{ Name string } }
	if err := a.rpcInto(&dir, "/", "listwalletdir"); err != nil {
		return err
	}
	name := "All In One"
	for n := 2; ; n++ {
		taken := false
		for _, x := range dir.Wallets {
			taken = taken || strings.EqualFold(x.Name, name)
		}
		if !taken {
			break
		}
		name = "All In One " + strconv.Itoa(n)
	}
	pass := random(24)
	if _, err := a.call(long, "/", "createwallet", obj{"wallet_name": name, "blank": true, "passphrase": pass, "load_on_startup": true}); err != nil {
		return err
	}
	if _, err := a.rpc("/wallet/"+pathEscape(name), "walletpassphrase", pass, 3600); err != nil {
		return err
	}
	defer a.rpc("/wallet/"+pathEscape(name), "walletlock")
	when := any("now")
	if restoring {
		when = 0
	}
	var req []obj
	for i, x := range d {
		var info struct{ Checksum string }
		if err := a.rpcInto(&info, "/", "getdescriptorinfo", x); err != nil {
			return errors.New("the wallet's keys weren't accepted")
		}
		req = append(req, obj{"desc": x + "#" + info.Checksum, "active": true, "internal": i == 1, "timestamp": when})
	}
	raw, err := a.call(long, "/wallet/"+pathEscape(name), "importdescriptors", []any{req})
	if err != nil {
		return err
	}
	var res []struct {
		Success bool
		Error   *rpcError
	}
	json.Unmarshal(raw, &res)
	if len(res) != 2 {
		return errors.New("the wallet's keys weren't added")
	}
	for _, r := range res {
		if !r.Success {
			return errors.New("the wallet's keys weren't added")
		}
	}
	var to string
	if err := a.rpcInto(&to, "/wallet/"+pathEscape(name), "getnewaddress", "Main", "bech32"); err != nil {
		return err
	}
	return a.store.Edit(func(c *Config) { c.Wallet, c.Pass, c.Words, c.MineTo = name, pass, strings.Join(words, " "), to })
}
