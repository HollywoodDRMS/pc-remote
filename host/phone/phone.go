// Package phone is a stand-in for the iPhone app, used by the tests.
package phone

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"pcremote/host/core"
)

type Phone struct {
	Addr, FP, ID, Secret string
	Dial                 func(addr string) (net.Conn, error)
}

type M map[string]any

// open connects and checks the PC is the one we paired with.
func (p *Phone) open() (*core.Wire, string, error) {
	dial := p.Dial
	if dial == nil {
		dial = func(a string) (net.Conn, error) { return net.DialTimeout("tcp", a, 5*time.Second) }
	}
	c, err := dial(p.Addr)
	if err != nil {
		return nil, "", err
	}
	t := tls.Client(c, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS13, VerifyConnection: func(s tls.ConnectionState) error {
		sum := sha256.Sum256(s.PeerCertificates[0].Raw)
		if got := hex.EncodeToString(sum[:]); p.FP == "" {
			p.FP = got
		} else if got != p.FP {
			return errors.New("wrong PC")
		}
		return nil
	}})
	if err := t.Handshake(); err != nil {
		c.Close()
		return nil, "", err
	}
	w := core.NewWire(t)
	var h struct{ T, Nonce string }
	if err := w.ReadJSON(&h); err != nil {
		return nil, "", err
	}
	return w, h.Nonce, nil
}

func (p *Phone) Pair(code string) error {
	w, _, err := p.open()
	if err != nil {
		return err
	}
	defer w.Close()
	w.WriteJSON(M{"t": "pair", "code": code, "device": "Test phone"})
	var r struct{ T, Why, ID, Secret string }
	if err := w.ReadJSON(&r); err != nil {
		return err
	}
	if r.T != "paired" {
		return errors.New(r.Why)
	}
	p.ID, p.Secret = r.ID, r.Secret
	return nil
}

func (p *Phone) Open(role string) (*core.Wire, M, error) {
	w, nonce, err := p.open()
	if err != nil {
		return nil, nil, err
	}
	w.WriteJSON(M{"t": "auth", "id": p.ID, "mac": hex.EncodeToString(core.Proof(p.Secret, nonce, p.FP)), "role": role})
	var r M
	if err := w.ReadJSON(&r); err != nil {
		return nil, nil, err
	}
	if r["t"] != "ready" {
		w.Close()
		return nil, nil, fmt.Errorf("%v", r["why"])
	}
	return w, r, nil
}

// Video is what Watch collected.
type Video struct {
	Config []byte
	Frames int
	Keys   int
	Bytes  int
	First  time.Duration
	Notes  []string
	Kbps   []int
	H264   []byte // playable copy
}

// Watch plays the stream for a while, acknowledging like the real app.
func Watch(w *core.Wire, start M, d time.Duration) (Video, error) {
	var v Video
	began := time.Now()
	w.WriteJSON(start)
	stop := time.After(d)
	type msg struct {
		k   byte
		b   []byte
		err error
	}
	in := make(chan msg, 64)
	go func() {
		for {
			k, b, err := w.Read(32 << 20)
			in <- msg{k, b, err}
			if err != nil {
				return
			}
		}
	}()
	ping := time.NewTicker(2 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-stop:
			return v, nil
		case <-ping.C:
			w.WriteJSON(M{"t": "ping", "ts": 1})
		case m := <-in:
			if m.err != nil {
				return v, m.err
			}
			switch m.k {
			case core.KindJSON:
				var j M
				json.Unmarshal(m.b, &j)
				if j["t"] == "note" {
					v.Notes = append(v.Notes, fmt.Sprint(j["msg"]))
				}
				if j["t"] == "stream" {
					v.Kbps = append(v.Kbps, int(j["kbps"].(float64)))
				}
			case core.KindConfig:
				v.Config = m.b
				v.H264 = append(v.H264, annexConfig(m.b)...)
			case core.KindFrame:
				if v.Frames == 0 {
					v.First = time.Since(began)
				}
				w.WriteJSON(M{"t": "ack", "n": binary.BigEndian.Uint32(m.b)})
				v.Frames++
				v.Keys += int(m.b[4])
				v.Bytes += len(m.b)
				v.H264 = append(v.H264, annex(m.b[5:])...)
			}
		}
	}
}

func annex(b []byte) (out []byte) {
	for len(b) > 4 {
		n := int(binary.BigEndian.Uint32(b))
		if n > len(b)-4 {
			return
		}
		out = append(append(out, 0, 0, 0, 1), b[4:4+n]...)
		b = b[4+n:]
	}
	return
}

func annexConfig(c []byte) (out []byte) {
	b := c[5:]
	for range 2 { // SPS list, then PPS list
		n := int(b[0] & 0x1f)
		b = b[1:]
		for range n {
			l := int(binary.BigEndian.Uint16(b))
			out = append(append(out, 0, 0, 0, 1), b[2:2+l]...)
			b = b[2+l:]
		}
	}
	return
}
