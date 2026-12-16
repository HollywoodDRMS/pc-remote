// Package app is the PC Remote window and what its buttons do.
package app

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/skip2/go-qrcode"

	"pcremote/host/core"
)

//go:embed page.html
var Page string

// Tunnel is the private link, as the window sees it.
type Tunnel struct {
	Phase   string `json:"phase"`
	SignIn  string `json:"-"`
	IP      string `json:"ip"`
	Account string `json:"account"`
	Problem string `json:"problem"`
}

type pairState struct {
	QR    string `json:"qr"`
	Code  string `json:"code"`
	Until int64  `json:"until"`
}

type phoneState struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Seen int64  `json:"seen"`
}

type state struct {
	PC         string       `json:"pc"`
	Problem    string       `json:"problem"`
	Tunnel     Tunnel       `json:"tunnel"`
	Pair       *pairState   `json:"pair"`
	Phones     []phoneState `json:"phones"`
	Watching   string       `json:"watching"`
	WatchingID string       `json:"watchingId"`
	KeepAwake  bool         `json:"keepAwake"`
	AutoStart  bool         `json:"autoStart"`
}

type App struct {
	Server       *core.Server
	Tunnel       func() Tunnel
	Problem      string
	OpenLink     func(string)
	OpenFolder   func()
	SignOut      func()
	AutoStart    func() bool
	SetAutoStart func(bool)
	SetAwake     func(bool)

	mu   sync.Mutex
	pair *pairState
}

// State is everything the window shows, as JSON.
func (a *App) State() string {
	s := state{Problem: a.Problem, Phones: []phoneState{}, Tunnel: a.Tunnel(), AutoStart: a.AutoStart()}
	if a.Server != nil {
		s.PC = a.Server.Name
		s.KeepAwake = a.Server.Store.Settings().KeepAwake
		for _, p := range a.Server.Store.Phones() {
			s.Phones = append(s.Phones, phoneState{p.ID, p.Name, p.Seen.Unix()})
		}
		s.Watching, s.WatchingID, _, _ = a.Server.Watching()
		a.mu.Lock()
		if a.pair != nil && !a.Server.PairingOpen() {
			a.pair = nil // used or run out
		}
		s.Pair = a.pair
		a.mu.Unlock()
	}
	b, _ := json.Marshal(s)
	return string(b)
}

// Act does what a button asked for.
func (a *App) Act(name, args string) {
	var v []any
	json.Unmarshal([]byte(args), &v)
	str := func(i int) string {
		if i < len(v) {
			s, _ := v[i].(string)
			return s
		}
		return ""
	}
	if a.Server == nil {
		return
	}
	switch name {
	case "signIn":
		a.OpenLink(a.Tunnel().SignIn)
	case "signOut":
		a.Server.ClosePairing()
		a.Server.Kick("")
		a.SignOut()
	case "openPair":
		a.openPair()
	case "closePair":
		a.Server.ClosePairing()
	case "remove":
		a.Server.RemovePhone(str(0))
	case "kick":
		a.Server.Kick("")
	case "folder":
		a.OpenFolder()
	case "set":
		on := len(v) > 1 && v[1] == true
		switch str(0) {
		case "keepAwake":
			a.Server.Store.SetSettings(core.Settings{KeepAwake: on})
			a.SetAwake(on)
		case "autoStart":
			a.SetAutoStart(on)
		}
	}
}

func (a *App) openPair() {
	token, code, until := a.Server.OpenPairing()
	png, err := qrcode.Encode(PairLink(a.Tunnel().IP, core.Port, a.Server.Store.Fingerprint(), token, a.Server.Name), qrcode.Medium, 424)
	if err != nil {
		return
	}
	a.mu.Lock()
	a.pair = &pairState{QR: "data:image/png;base64," + base64.StdEncoding.EncodeToString(png), Code: code, Until: until.Add(-time.Second).Unix()}
	a.mu.Unlock()
}

// PairLink is what the QR code says.
func PairLink(host string, port int, fingerprint, token, name string) string {
	q := url.Values{"h": {host}, "p": {strconv.Itoa(port)}, "f": {fingerprint}, "c": {token}, "n": {name}}
	return "pcremote://pair?" + q.Encode()
}
