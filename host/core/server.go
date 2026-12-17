package core

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"strings"
	"sync"
	"time"
)

const Port = 47800

// Hands moves the real mouse and keyboard.
type Hands interface {
	Move(m Monitor, x, y float64) // 0..1 across that monitor
	Nudge(dx, dy int)
	Button(name string, down bool)
	Wheel(dx, dy int)
	Key(code string, down bool) bool // false if the key name isn't known
	Text(s string)
}

type Server struct {
	Name     string
	Store    *Store
	Recorder *Recorder
	Hands    Hands
	Monitors func() []Monitor
	Places   []Place
	InboxDir string
	// Allow can turn away a connection before anything is read from it.
	Allow func(net.Conn) bool
	// OnWatch is told when a phone starts or stops watching.
	OnWatch func(watching bool)
	Logf    func(string, ...any)

	mu       sync.Mutex
	pair     *pairing
	fails    int
	lockedTo time.Time
	watcher  *watch
	conns    map[*Wire]string // signed-in connections -> phone id
	waiting  int
}

// pairing is open only while the QR code is on the PC's screen.
type pairing struct {
	token, code string
	until       time.Time
}

type watch struct {
	phone Phone
	wire  *Wire
	since time.Time
}

func (s *Server) logf(f string, a ...any) {
	if s.Logf != nil {
		s.Logf(f, a...)
	}
}

const pairFor = 3 * time.Minute

// OpenPairing lets one new phone in, for three minutes. The token goes in the
// QR code; the code is for typing by hand.
func (s *Server) OpenPairing() (token, code string, until time.Time) {
	n, err := rand.Int(rand.Reader, big.NewInt(100_000_000))
	if err != nil {
		panic(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fails = 0
	s.lockedTo = time.Time{}
	s.pair = &pairing{token: randHex(16), code: fmt.Sprintf("%08d", n), until: time.Now().Add(pairFor)}
	return s.pair.token, s.pair.code, s.pair.until
}

func (s *Server) ClosePairing() {
	s.mu.Lock()
	s.pair = nil
	s.mu.Unlock()
}

func (s *Server) PairingOpen() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pair != nil && time.Now().Before(s.pair.until)
}

// Watching says which phone is looking at the screen right now.
func (s *Server) Watching() (name, id string, since time.Time, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.watcher == nil {
		return "", "", time.Time{}, false
	}
	return s.watcher.phone.Name, s.watcher.phone.ID, s.watcher.since, true
}

// Kick closes every connection, or only one phone's if id isn't empty.
func (s *Server) Kick(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for w, p := range s.conns {
		if id == "" || p == id {
			w.Close()
		}
	}
}

func (s *Server) RemovePhone(id string) error {
	err := s.Store.RemovePhone(id)
	s.Kick(id)
	return err
}

// Serve answers phones on l until it is closed.
func (s *Server) Serve(l net.Listener) error {
	conf := &tls.Config{Certificates: []tls.Certificate{s.Store.cert}, MinVersion: tls.VersionTLS13}
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		s.mu.Lock()
		full := s.waiting >= 16
		if !full {
			s.waiting++
		}
		s.mu.Unlock()
		if full {
			c.Close()
			continue
		}
		go s.handle(c, conf)
	}
}

type hello struct {
	T      string `json:"t"`
	Code   string `json:"code"`
	Device string `json:"device"`
	ID     string `json:"id"`
	Mac    string `json:"mac"`
	Role   string `json:"role"`
}

func (s *Server) handle(raw net.Conn, conf *tls.Config) {
	defer raw.Close()
	defer func() {
		if r := recover(); r != nil {
			s.logf("connection crashed: %v", r)
		}
	}()
	stillWaiting := true
	doneWaiting := func() {
		if stillWaiting {
			stillWaiting = false
			s.mu.Lock()
			s.waiting--
			s.mu.Unlock()
		}
	}
	defer doneWaiting()

	if t, ok := raw.(*net.TCPConn); ok {
		t.SetNoDelay(true)
	}
	raw.SetDeadline(time.Now().Add(15 * time.Second))
	if s.Allow != nil && !s.Allow(raw) {
		s.logf("turned away %v", raw.RemoteAddr())
		return
	}
	c := tls.Server(raw, conf)
	if err := c.Handshake(); err != nil {
		return
	}
	w := NewWire(c)
	defer w.Close()
	nonce := randHex(24)
	asked := time.Now()
	if w.WriteJSON(map[string]any{"t": "hello", "v": 1, "name": s.Name, "nonce": nonce}) != nil {
		return
	}
	var h hello
	if w.ReadJSON(&h) != nil {
		return
	}
	trip := time.Since(asked) // how long a round trip takes before any video is sent
	switch h.T {
	case "pair":
		s.doPair(w, h)
	case "auth":
		phone, ok := s.doAuth(h, nonce)
		if !ok {
			w.WriteJSON(map[string]any{"t": "denied", "why": "This phone isn't paired with this PC anymore"})
			return
		}
		raw.SetDeadline(time.Time{})
		doneWaiting()
		s.mu.Lock()
		if s.conns == nil {
			s.conns = map[*Wire]string{}
		}
		s.conns[w] = phone.ID
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			delete(s.conns, w)
			s.mu.Unlock()
		}()
		// It may have been removed in the moment before it was listed above.
		if !s.stillPaired(phone.ID) {
			return
		}
		if w.WriteJSON(map[string]any{"t": "ready", "name": s.Name, "monitors": s.Monitors()}) != nil {
			return
		}
		switch h.Role {
		case "files":
			s.filesSession(w)
		case "screen":
			s.screenSession(w, phone, trip)
		}
	}
}

func (s *Server) stillPaired(id string) bool {
	for _, p := range s.Store.Phones() {
		if p.ID == id {
			return true
		}
	}
	return false
}

func (s *Server) doPair(w *Wire, h hello) {
	s.mu.Lock()
	p := s.pair
	ok := p != nil && time.Now().Before(p.until)
	why := "Pairing isn't open on your PC. Click Add a phone there first."
	if ok {
		got := strings.Map(func(r rune) rune {
			if r == ' ' || r == '-' {
				return -1
			}
			return r
		}, h.Code)
		ok = subtle.ConstantTimeCompare([]byte(got), []byte(p.token)) == 1 ||
			subtle.ConstantTimeCompare([]byte(got), []byte(p.code)) == 1
		why = "That code isn't right. Check it on your PC."
		if ok {
			s.pair = nil // a code only ever works once
		} else if s.fails++; s.fails >= 5 {
			s.pair = nil
			why = "Too many wrong codes. Click Add a phone on your PC to get a new one."
		}
	}
	s.mu.Unlock()
	if !ok {
		w.WriteJSON(map[string]any{"t": "denied", "why": why})
		return
	}
	phone, err := s.Store.addPhone(h.Device)
	if err != nil {
		w.WriteJSON(map[string]any{"t": "denied", "why": "Your PC couldn't save the pairing"})
		return
	}
	s.logf("paired with %s", phone.Name)
	w.WriteJSON(map[string]any{"t": "paired", "id": phone.ID, "secret": phone.Secret, "name": s.Name})
}

func (s *Server) doAuth(h hello, nonce string) (Phone, bool) {
	return s.Store.check(h.ID, nonce, h.Mac)
}

// ---- watching the screen ----

type screenMsg struct {
	T       string  `json:"t"`
	Monitor int     `json:"monitor"`
	Height  int     `json:"height"`
	FPS     int     `json:"fps"`
	Kbps    int     `json:"kbps"`
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	B       string  `json:"b"`
	K       string  `json:"k"`
	S       string  `json:"s"`
	Down    bool    `json:"down"`
	N       uint32  `json:"n"`
	TS      float64 `json:"ts"`
}

func (s *Server) screenSession(w *Wire, phone Phone, trip time.Duration) {
	me := &watch{phone: phone, wire: w, since: time.Now()}
	s.mu.Lock()
	old := s.watcher
	s.watcher = me
	s.mu.Unlock()
	if old != nil {
		old.wire.WriteJSON(map[string]any{"t": "bye", "why": "Another phone took over"})
		old.wire.Close()
	}
	s.logf("%s connected", phone.Name)
	if s.OnWatch != nil {
		s.OnWatch(true)
	}
	held := newHeld(s.Hands)
	st := &stream{s: s, w: w, rtt: trip}
	defer func() {
		// Whatever was pressed must not stay pressed if the phone vanishes.
		held.releaseAll()
		w.Close()
		st.stop()
		s.mu.Lock()
		last := s.watcher == me
		if last {
			s.watcher = nil
		}
		s.mu.Unlock()
		if last && s.OnWatch != nil {
			s.OnWatch(false)
		}
		s.logf("%s disconnected", phone.Name)
	}()
	mon := Monitor{W: 1, H: 1}
	for {
		// The phone pings every couple of seconds, so silence means it's gone.
		w.c.SetReadDeadline(time.Now().Add(12 * time.Second))
		k, b, err := w.Read(maxIncoming)
		if err != nil {
			return
		}
		if k != KindJSON {
			return
		}
		var m screenMsg
		if json.Unmarshal(b, &m) != nil {
			return
		}
		switch m.T {
		case "start":
			ms := s.Monitors()
			if len(ms) == 0 {
				w.WriteJSON(map[string]any{"t": "note", "msg": "No screen found on your PC"})
				continue
			}
			mon = ms[0]
			for _, x := range ms {
				if x.Index == m.Monitor {
					mon = x
				}
			}
			q := Quality{Height: m.Height, FPS: m.FPS, Kbps: m.Kbps}
			q.clamp()
			st.start(mon, q)
		case "stop":
			held.releaseAll()
			st.stop()
		case "ack":
			st.ack(m.N)
		case "ping":
			w.WriteJSON(map[string]any{"t": "pong", "ts": m.TS})
		case "move":
			s.Hands.Move(mon, unit(m.X), unit(m.Y))
		case "rel":
			s.Hands.Nudge(whole(m.X), whole(m.Y))
		case "wheel":
			s.Hands.Wheel(whole(m.X), whole(m.Y))
		case "btn":
			held.button(m.B, m.Down)
		case "key":
			held.key(m.K, m.Down)
		case "text":
			if len(m.S) <= 4000 {
				s.Hands.Text(m.S)
			}
		}
	}
}

func unit(f float64) float64 { return min(max(f, 0), 1) }
func whole(f float64) int    { return int(min(max(f, -10000), 10000)) }

// held remembers what is pressed so it can always be let go.
type held struct {
	h    Hands
	down map[string]bool
}

func newHeld(h Hands) *held { return &held{h, map[string]bool{}} }

func (h *held) button(b string, down bool) {
	if b != "left" && b != "right" && b != "middle" {
		return
	}
	h.h.Button(b, down)
	h.note("btn:"+b, down)
}

func (h *held) key(k string, down bool) {
	if h.h.Key(k, down) {
		h.note("key:"+k, down)
	}
}

func (h *held) note(k string, down bool) {
	if down {
		h.down[k] = true
	} else {
		delete(h.down, k)
	}
}

func (h *held) releaseAll() {
	for k := range h.down {
		kind, name, _ := strings.Cut(k, ":")
		if kind == "btn" {
			h.h.Button(name, false)
		} else {
			h.h.Key(name, false)
		}
		delete(h.down, k)
	}
}

// stream sends video to one phone and keeps the delay low. If the connection
// can't keep up it skips pictures rather than letting them queue, and if that
// keeps happening it lowers the quality.
type stream struct {
	s *Server
	w *Wire

	cancel context.CancelFunc
	done   chan struct{}

	mu       sync.Mutex
	sent     uint32
	acked    uint32
	flying   map[uint32]flight // pictures sent but not yet acknowledged
	landed   []flight          // what arrived in the last couple of seconds
	rtt      time.Duration     // the quickest trip seen
	lastAck  time.Time
	skipping bool
	skips    []time.Time
	calmFrom time.Time
	raiseIn  time.Duration
}

type flight struct {
	at    time.Time
	bytes int
	busy  time.Duration // time the connection spent carrying it
}

func (t *stream) stop() {
	if t.cancel != nil {
		t.cancel()
		<-t.done
		t.cancel = nil
	}
}

func (t *stream) start(m Monitor, q Quality) {
	t.stop()
	ctx, cancel := context.WithCancel(context.Background())
	t.cancel, t.done = cancel, make(chan struct{})
	go func() {
		defer close(t.done)
		t.loop(ctx, m, q)
	}()
}

func (t *stream) ack(n uint32) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if int32(n-t.acked) <= 0 || int32(t.sent-n) < 0 {
		return
	}
	if f, ok := t.flying[n]; ok {
		t.rtt = min(t.rtt, time.Since(f.at))
	}
	now := time.Now()
	got := flight{at: now}
	first := now
	for k, f := range t.flying {
		if int32(k-n) <= 0 {
			got.bytes += f.bytes
			if f.at.Before(first) {
				first = f.at
			}
			delete(t.flying, k)
		}
	}
	// Quiet moments don't count against the connection, only time spent busy.
	if first.Before(t.lastAck) {
		first = t.lastAck
	}
	t.lastAck = now
	got.busy = now.Sub(first)
	t.landed = append(t.landed, got)
	for len(t.landed) > 0 && now.Sub(t.landed[0].at) > 2*time.Second {
		t.landed = t.landed[1:]
	}
	t.acked = n
}

// waiting is how many pictures are on their way beyond what the distance alone
// explains.
func (t *stream) waiting(fps int) int {
	trip := min(t.rtt, 600*time.Millisecond)
	return int(t.sent-t.acked) - int(float64(fps)*trip.Seconds())
}

// carried is the speed the connection really managed lately, in kbps.
func (t *stream) carried() int {
	if len(t.landed) == 0 {
		return 0
	}
	n, busy := 0, time.Duration(0)
	for _, f := range t.landed {
		n += f.bytes
		busy += f.busy
	}
	return int(float64(n) * 8 / 1000 / max(busy.Seconds(), 0.05))
}

func (t *stream) loop(ctx context.Context, m Monitor, want Quality) {
	t.mu.Lock()
	t.raiseIn = 20 * time.Second
	t.mu.Unlock()
	now := want
	enc, err := t.s.Recorder.Pick(ctx, m)
	if err != nil {
		if ctx.Err() == nil {
			t.w.WriteJSON(map[string]any{"t": "note", "msg": "Your PC couldn't start recording the screen"})
		}
		return
	}
	broken := 0
	for ctx.Err() == nil {
		w, h := outSize(m, now)
		t.w.WriteJSON(map[string]any{"t": "stream", "w": w, "h": h, "fps": now.FPS, "kbps": now.Kbps, "encoder": enc.Name})
		run, stop := context.WithCancel(ctx)
		next := now
		t.mu.Lock()
		t.skipping = true // wait for a full picture first
		t.skips = nil
		t.calmFrom = time.Now()
		t.mu.Unlock()
		began := time.Now()
		pics := 0
		err := t.s.Recorder.Run(run, enc, m, now, func(p Picture) {
			if p.Config {
				if t.w.Write(KindConfig, p.Data) != nil {
					stop()
				}
				return
			}
			pics++
			if pics == 1 {
				t.s.logf("video started after %v", time.Since(began).Round(time.Millisecond))
			}
			n, send, change := t.plan(p, now, want)
			if change != 0 {
				next.Kbps = change
				stop()
				return
			}
			if !send {
				return
			}
			key := byte(0)
			if p.Key {
				key = 1
			}
			if t.w.Write(KindFrame, u32(n), []byte{key}, p.Data) != nil {
				t.w.Close()
				stop()
			}
		})
		stop()
		if ctx.Err() != nil {
			return
		}
		if next.Kbps != now.Kbps {
			t.s.logf("video now %d kbps", next.Kbps)
			now = next
			continue
		}
		// The recording ended by itself: the lock screen, an admin pop-up, a
		// resolution change or a game taking over the screen all do this.
		if err == nil {
			err = errors.New("recording stopped")
		}
		t.s.logf("recording stopped: %v", err)
		if time.Since(began) > 10*time.Second || pics > 60 {
			broken = 0
		}
		broken++
		if broken == 3 {
			t.w.WriteJSON(map[string]any{"t": "note", "msg": "Can't see the screen. Your PC may be locked or showing an admin pop-up. Still trying…"})
		}
		if broken%5 == 0 {
			t.s.Recorder.Forget()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(min(time.Duration(broken)*300*time.Millisecond, 2*time.Second)):
		}
		for _, x := range t.s.Monitors() {
			if x.Index == m.Index {
				m = x // the size may have changed
			}
		}
		if e, err := t.s.Recorder.Pick(ctx, m); err == nil {
			enc = e
		}
	}
}

// plan decides what to do with one picture: send it (with its number), skip
// it, or restart the video at a different quality (change is the new kbps).
func (t *stream) plan(p Picture, now, want Quality) (n uint32, send bool, change int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	late := t.waiting(now.FPS) > 3+now.FPS/5
	if !t.skipping && late {
		t.skipping = true
		at := time.Now()
		t.skips = append(t.skips, at)
		for len(t.skips) > 0 && at.Sub(t.skips[0]) > 8*time.Second {
			t.skips = t.skips[1:]
		}
		t.calmFrom = at
		if len(t.skips) >= 2 && now.Kbps > 800 {
			t.raiseIn = min(t.raiseIn*2, 5*time.Minute) // it didn't hold, so wait longer before trying again
			return 0, false, max(min(max(t.carried()*8/10, now.Kbps*3/10), now.Kbps*8/10), 800)
		}
	}
	if t.skipping {
		// Each picture builds on the one before, so after a gap only a full
		// picture (a keyframe) makes sense to the phone.
		// Let the queue drain first, or the delay would come straight back.
		if !p.Key || t.waiting(now.FPS) > 2 {
			return 0, false, 0
		}
		t.skipping = false
	}
	if now.Kbps < want.Kbps && time.Since(t.calmFrom) > t.raiseIn && p.Key {
		return 0, false, min(now.Kbps*3/2, want.Kbps)
	}
	t.sent++
	if t.flying == nil {
		t.flying = map[uint32]flight{}
	}
	t.flying[t.sent] = flight{at: time.Now(), bytes: len(p.Data)}
	return t.sent, true, 0
}
