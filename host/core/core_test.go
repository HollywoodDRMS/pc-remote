package core_test

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"pcremote/host/core"
	"pcremote/host/phone"
)

type fakeHands struct {
	mu  sync.Mutex
	log []string
}

func (f *fakeHands) add(s string, a ...any) {
	f.mu.Lock()
	f.log = append(f.log, fmt.Sprintf(s, a...))
	f.mu.Unlock()
}
func (f *fakeHands) all() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.log, ",")
}
func (f *fakeHands) Move(m core.Monitor, x, y float64) { f.add("move %d %.2f %.2f", m.Index, x, y) }
func (f *fakeHands) Nudge(x, y int)                    { f.add("nudge %d %d", x, y) }
func (f *fakeHands) Button(b string, d bool)           { f.add("%s %v", b, d) }
func (f *fakeHands) Wheel(x, y int)                    { f.add("wheel %d %d", x, y) }
func (f *fakeHands) Key(k string, d bool) bool {
	if k == "Bogus" {
		return false
	}
	f.add("%s %v", k, d)
	return true
}
func (f *fakeHands) Text(s string) { f.add("text %s", s) }

type rig struct {
	*core.Server
	hands *fakeHands
	addr  string
	share string
}

func start(t *testing.T) *rig {
	t.Helper()
	ff, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("needs ffmpeg")
	}
	st, err := core.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	test := core.Encoder{Name: "Test", Args: func(m core.Monitor, q core.Quality) []string {
		return []string{"-re", "-f", "lavfi", "-i", fmt.Sprintf("testsrc2=size=1280x720:rate=%d,noise=alls=30:allf=t", q.FPS),
			"-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency", "-pix_fmt", "yuv420p",
			"-b:v", fmt.Sprintf("%dk", q.Kbps), "-maxrate", fmt.Sprintf("%dk", q.Kbps), "-bufsize", fmt.Sprintf("%dk", q.Kbps/6), "-g", fmt.Sprint(q.FPS)}
	}}
	broken := core.Encoder{Name: "Broken", Args: func(core.Monitor, core.Quality) []string {
		return []string{"-f", "lavfi", "-i", "testsrc2", "-c:v", "no_such_encoder"}
	}}
	share := t.TempDir()
	h := &fakeHands{}
	s := &core.Server{Name: "TEST-PC", Store: st, Hands: h, Logf: t.Logf,
		Recorder: &core.Recorder{FFmpeg: ff, Encoders: []core.Encoder{broken, test}, Logf: t.Logf},
		Monitors: func() []core.Monitor { return []core.Monitor{{Index: 0, Name: "Main", W: 1280, H: 720, Primary: true}} },
		Places:   []core.Place{{Name: "Documents", Dir: share}}, InboxDir: filepath.Join(share, "PC Remote")}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go s.Serve(l)
	t.Cleanup(func() { l.Close(); s.Kick(""); time.Sleep(300 * time.Millisecond) })
	return &rig{s, h, l.Addr().String(), share}
}

func (r *rig) paired(t *testing.T) *phone.Phone {
	t.Helper()
	tok, _, _ := r.OpenPairing()
	p := &phone.Phone{Addr: r.addr, FP: r.Store.Fingerprint()}
	if err := p.Pair(tok); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPairing(t *testing.T) {
	r := start(t)
	p := &phone.Phone{Addr: r.addr}
	if p.Pair("00000000") == nil || p.Pair("") == nil {
		t.Fatal("paired while pairing was closed")
	}
	_, code, _ := r.OpenPairing()
	if err := p.Pair(code[:4] + " " + code[4:]); err != nil {
		t.Fatal(err)
	}
	if (&phone.Phone{Addr: r.addr}).Pair(code) == nil {
		t.Fatal("a code worked twice")
	}
	if _, _, err := p.Open("screen"); err != nil {
		t.Fatal(err)
	}
	// Guessing closes pairing, even for the right code afterwards.
	tok, code, _ := r.OpenPairing()
	for range 5 {
		if p.Pair("x") == nil {
			t.Fatal("wrong code worked")
		}
	}
	if p.Pair(code) == nil || p.Pair(tok) == nil || r.PairingOpen() {
		t.Fatal("pairing should have closed after 5 wrong codes")
	}
}

func TestStrangers(t *testing.T) {
	r := start(t)
	p := r.paired(t)
	bad := *p
	bad.Secret = strings.Repeat("00", 32)
	if _, _, err := bad.Open("screen"); err == nil {
		t.Fatal("wrong secret got in")
	}
	none := phone.Phone{Addr: r.addr, FP: p.FP}
	if _, _, err := none.Open("files"); err == nil {
		t.Fatal("empty phone got in")
	}
	other := *p
	other.FP = strings.Repeat("ab", 32)
	if _, _, err := other.Open("screen"); err == nil {
		t.Fatal("phone accepted the wrong PC")
	}
	w, _, err := p.Open("screen")
	if err != nil {
		t.Fatal(err)
	}
	r.RemovePhone(p.ID)
	if _, _, err := w.Read(1 << 20); err == nil {
		t.Fatal("removed phone stayed connected")
	}
	if _, _, err := p.Open("screen"); err == nil {
		t.Fatal("removed phone got back in")
	}
}

func TestHandsAndLettingGo(t *testing.T) {
	r := start(t)
	p := r.paired(t)
	w, _, err := p.Open("screen")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []phone.M{
		{"t": "move", "x": 0.5, "y": 7}, {"t": "rel", "x": 3, "y": -4}, {"t": "wheel", "x": 0, "y": 120},
		{"t": "btn", "b": "left", "down": true}, {"t": "btn", "b": "evil", "down": true},
		{"t": "key", "k": "KeyW", "down": true}, {"t": "key", "k": "Bogus", "down": true},
		{"t": "key", "k": "Space", "down": true}, {"t": "key", "k": "Space", "down": false}, {"t": "text", "s": "hé 😭"},
	} {
		w.WriteJSON(m)
	}
	time.Sleep(200 * time.Millisecond)
	if _, _, _, ok := r.Watching(); !ok {
		t.Fatal("should say a phone is watching")
	}
	w.Close()
	time.Sleep(300 * time.Millisecond)
	got := r.hands.all()
	for _, want := range []string{"move 0 0.50 1.00", "nudge 3 -4", "wheel 0 120", "left true", "text hé 😭", "KeyW false", "left false"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %s", want, got)
		}
	}
	if strings.Contains(got, "evil") || strings.Contains(got, "Bogus") || strings.Count(got, "Space false") != 1 {
		t.Errorf("unexpected input: %s", got)
	}
	if _, _, _, ok := r.Watching(); ok {
		t.Fatal("still says watching")
	}
}

func TestFiles(t *testing.T) {
	r := start(t)
	p := r.paired(t)
	secret := filepath.Join(filepath.Dir(r.share), "secret.txt")
	os.WriteFile(secret, []byte("private"), 0o600)
	defer os.Remove(secret)
	os.Symlink(secret, filepath.Join(r.share, "link.txt"))
	data := make([]byte, 700_000)
	rand.Read(data)
	os.WriteFile(filepath.Join(r.share, "pic.png"), data, 0o600)
	w, _, err := p.Open("files")
	if err != nil {
		t.Fatal(err)
	}
	ask := func(m phone.M) phone.M {
		t.Helper()
		w.WriteJSON(m)
		var a phone.M
		if err := w.ReadJSON(&a); err != nil {
			t.Fatal(m, err)
		}
		return a
	}
	for _, path := range []string{"../secret.txt", "..\\secret.txt", "link.txt", secret, "a/../../secret.txt", "C:\\Windows\\win.ini"} {
		if a := ask(phone.M{"t": "get", "root": "Documents", "path": path}); a["t"] != "error" {
			t.Errorf("%s: got %v", path, a)
		}
	}
	if a := ask(phone.M{"t": "list", "root": "Windows"}); a["t"] != "error" {
		t.Error("listed a folder that isn't shared")
	}
	if a := ask(phone.M{"t": "list", "root": "Documents"}); len(a["items"].([]any)) != 1 {
		t.Errorf("list: %v", a)
	}
	a := ask(phone.M{"t": "get", "root": "Documents", "path": "pic.png"})
	var got []byte
	for len(got) < int(a["size"].(float64)) {
		_, b, err := w.Read(1 << 20)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, b...)
	}
	var done phone.M
	w.ReadJSON(&done)
	if !bytes.Equal(got, data) || done["ok"] != true {
		t.Fatal("download is different from the file")
	}
	// The same name twice must keep both.
	for i, want := range []string{"IMG_1.png", "IMG_1 (2).png"} {
		if a := ask(phone.M{"t": "put", "name": "../../IMG_1.png", "size": len(data)}); a["t"] != "go" {
			t.Fatal(i, a)
		}
		for b := data; len(b) > 0; {
			n := min(len(b), core.ChunkSize)
			w.Write(core.KindChunk, b[:n])
			b = b[n:]
		}
		var s phone.M
		w.ReadJSON(&s)
		if s["name"] != want {
			t.Fatalf("saved as %v", s)
		}
		b, _ := os.ReadFile(filepath.Join(r.InboxDir, want))
		if !bytes.Equal(b, data) {
			t.Fatal("upload is different from the file")
		}
	}
	// Stopping half way must leave nothing behind.
	ask(phone.M{"t": "put", "name": "half.bin", "size": 1000})
	w.Write(core.KindChunk, make([]byte, 10))
	w.Close()
	time.Sleep(200 * time.Millisecond)
	if e, _ := os.ReadDir(r.InboxDir); len(e) != 2 {
		t.Fatalf("leftovers: %v", e)
	}
}

func TestSafeName(t *testing.T) {
	for in, want := range map[string]string{"a.txt": "a.txt", "../../x": "x", "..\\y.exe": "y.exe", "con.txt": "_con.txt", "COM1": "_COM1",
		"a:b?.png": "a_b_.png", "..": "file", "trail. ": "trail", "": "file", "Pokémon 1.jpg": "Pokémon 1.jpg"} {
		if got := core.SafeName(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestVideo(t *testing.T) {
	r := start(t)
	p := r.paired(t)
	w, _, err := p.Open("screen")
	if err != nil {
		t.Fatal(err)
	}
	v, err := phone.Watch(w, phone.M{"t": "start", "monitor": 0, "height": 720, "fps": 30, "kbps": 4000}, 4*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d pictures, %d full, first after %v, %d kbps", v.Frames, v.Keys, v.First, v.Bytes*8/4000)
	if v.Frames < 80 || len(v.Config) == 0 {
		t.Fatal("not enough video")
	}
	c := exec.Command("ffprobe", "-v", "error", "-count_frames", "-show_entries", "stream=width,height,nb_read_frames", "-of", "csv=p=0", "-f", "h264", "-")
	c.Stdin = bytes.NewReader(v.H264)
	out, err := c.CombinedOutput()
	if err != nil || !strings.Contains(string(out), fmt.Sprintf("1280,720,%d", v.Frames)) {
		t.Fatalf("doesn't play back: %s %v (%d frames)", out, err, v.Frames)
	}
}

// slow is a connection that only carries so many bytes a second.
type slow struct {
	net.Conn
	rate int
	free time.Time
}

func (s *slow) Read(b []byte) (int, error) {
	if len(b) > 4096 {
		b = b[:4096]
	}
	n, err := s.Conn.Read(b)
	if late := time.Now().Add(-50 * time.Millisecond); s.free.Before(late) {
		s.free = late
	}
	s.free = s.free.Add(time.Duration(n) * time.Second / time.Duration(s.rate))
	time.Sleep(time.Until(s.free))
	return n, err
}

func TestSlowConnection(t *testing.T) {
	r := start(t)
	p := r.paired(t)
	p.Dial = func(a string) (net.Conn, error) {
		c, err := net.Dial("tcp", a)
		if err != nil {
			return nil, err
		}
		c.(*net.TCPConn).SetReadBuffer(128 << 10)
		return &slow{Conn: c, rate: 350_000}, nil // about 2.8 Mbps
	}
	w, _, err := p.Open("screen")
	if err != nil {
		t.Fatal(err)
	}
	v, err := phone.Watch(w, phone.M{"t": "start", "height": 720, "fps": 30, "kbps": 12000}, 14*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d pictures, %d bytes; quality went %v kbps", v.Frames, v.Bytes, v.Kbps)
	if last := v.Kbps[len(v.Kbps)-1]; last > 3000 || v.Frames < 100 {
		t.Fatal("didn't adapt to the slow connection")
	}
}
