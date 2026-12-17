package core

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Monitor is one screen plugged into the PC, in real pixels.
type Monitor struct {
	Index   int    `json:"index"`
	Name    string `json:"name"`
	X       int    `json:"-"`
	Y       int    `json:"-"`
	W       int    `json:"w"`
	H       int    `json:"h"`
	Primary bool   `json:"primary"`
	Adapter int    `json:"-"` // which graphics card it is plugged into
	Output  int    `json:"-"` // which socket on that card
}

// Quality is what the phone asked for.
type Quality struct {
	Height int // biggest picture height, 0 for the screen's own size
	FPS    int
	Kbps   int
}

func (q *Quality) clamp() {
	q.FPS = min(max(q.FPS, 10), 120)
	q.Kbps = min(max(q.Kbps, 500), 80000)
	if q.Height != 0 {
		q.Height = min(max(q.Height, 360), 4320)
	}
}

// Encoder is one way of recording the screen and squashing it into video.
type Encoder struct {
	Name string
	// Args builds everything between "ffmpeg" and the output.
	Args func(m Monitor, q Quality) []string
}

// outSize is the picture size sent to the phone: never bigger than the screen,
// and always even, which H.264 needs.
func outSize(m Monitor, q Quality) (int, int) {
	w, h := m.W, m.H
	if q.Height > 0 && h > q.Height {
		w, h = w*q.Height/h, q.Height
	}
	return w &^ 1, h &^ 1
}

func scaled(m Monitor, q Quality) bool {
	w, h := outSize(m, q)
	return w != m.W || h != m.H
}

func rate(q Quality) []string {
	k := strconv.Itoa(q.Kbps) + "k"
	return []string{"-b:v", k, "-maxrate", k, "-bufsize", strconv.Itoa(max(q.Kbps/6, 200)) + "k",
		"-g", strconv.Itoa(q.FPS), "-bf", "0"}
}

func x264(q Quality) []string {
	return append([]string{"-c:v", "libx264", "-preset", "ultrafast", "-tune", "zerolatency",
		"-sc_threshold", "0", "-pix_fmt", "yuv420p"}, rate(q)...)
}

// dda records with Windows' own fast screen grabber. When the picture is sent
// at full size it never leaves the graphics card.
func dda(m Monitor, q Quality, gpu bool) []string {
	f := fmt.Sprintf("ddagrab=output_idx=%d:framerate=%d:draw_mouse=1", m.Output, q.FPS)
	if !gpu || scaled(m, q) {
		w, h := outSize(m, q)
		f += fmt.Sprintf(",hwdownload,format=bgra,scale=%d:%d:flags=fast_bilinear,format=nv12", w, h)
	}
	return []string{"-init_hw_device", fmt.Sprintf("d3d11va=gpu:%d", m.Adapter), "-filter_hw_device", "gpu", "-filter_complex", f}
}

func gdi(m Monitor, q Quality) []string {
	w, h := outSize(m, q)
	return []string{"-f", "gdigrab", "-draw_mouse", "1", "-framerate", strconv.Itoa(q.FPS),
		"-offset_x", strconv.Itoa(m.X), "-offset_y", strconv.Itoa(m.Y),
		"-video_size", fmt.Sprintf("%dx%d", m.W, m.H), "-i", "desktop",
		"-vf", fmt.Sprintf("scale=%d:%d:flags=fast_bilinear", w, h)}
}

// WindowsEncoders, best first. The PC app tries each and keeps the first that works.
func WindowsEncoders() []Encoder {
	nv := []string{"-c:v", "h264_nvenc", "-preset", "p2", "-tune", "ull", "-rc", "vbr", "-zerolatency", "1", "-delay", "0", "-rc-lookahead", "0"}
	amf := []string{"-c:v", "h264_amf", "-usage", "ultralowlatency", "-quality", "speed", "-rc", "vbr_latency"}
	qsv := []string{"-c:v", "h264_qsv", "-preset", "veryfast", "-async_depth", "1"}
	mf := []string{"-c:v", "h264_mf", "-hw_encoding", "1", "-scenario", "display_remoting"}
	with := func(name string, gpu bool, codec []string) Encoder {
		return Encoder{name, func(m Monitor, q Quality) []string {
			return append(append(dda(m, q, gpu), codec...), rate(q)...)
		}}
	}
	return []Encoder{
		with("NVIDIA", true, nv),
		with("AMD", true, amf),
		with("Intel", false, qsv),
		with("Windows hardware", false, mf),
		with("Windows hardware (plain)", false, []string{"-c:v", "h264_mf", "-hw_encoding", "1"}),
		{"Processor", func(m Monitor, q Quality) []string { return append(dda(m, q, false), x264(q)...) }},
		{"Processor (basic)", func(m Monitor, q Quality) []string { return append(gdi(m, q), x264(q)...) }},
	}
}

// PictureEncoder plays a still picture as if it were the screen, for tests.
func PictureEncoder(file string) Encoder {
	return Encoder{"Demo", func(m Monitor, q Quality) []string {
		w, h := outSize(m, q)
		return append([]string{"-re", "-loop", "1", "-framerate", strconv.Itoa(q.FPS), "-i", file,
			"-vf", fmt.Sprintf("scale=%d:%d", w, h)}, x264(q)...)
	}}
}

// Recorder turns the screen into video using the ffmpeg that ships with the app.
type Recorder struct {
	FFmpeg   string
	Encoders []Encoder
	Logf     func(string, ...any)

	mu     sync.Mutex
	picked map[int]int // monitor index -> encoder index
}

func (r *Recorder) logf(f string, a ...any) {
	if r.Logf != nil {
		r.Logf(f, a...)
	}
}

// Pick finds the best encoder that really works on this PC for a monitor.
func (r *Recorder) Pick(ctx context.Context, m Monitor) (Encoder, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if i, ok := r.picked[m.Index]; ok {
		return r.Encoders[i], nil
	}
	q := Quality{Height: 0, FPS: 30, Kbps: 4000}
	for i, e := range r.Encoders {
		c, cancel := context.WithTimeout(ctx, 8*time.Second)
		args := append([]string{"-hide_banner", "-nostdin", "-loglevel", "error"}, e.Args(m, q)...)
		cmd := exec.CommandContext(c, r.FFmpeg, append(args, "-frames:v", "5", "-f", "null", "-")...)
		quiet(cmd)
		out, err := cmd.CombinedOutput()
		cancel()
		if ctx.Err() != nil {
			return Encoder{}, ctx.Err()
		}
		if err == nil {
			r.logf("screen %d: using %s", m.Index, e.Name)
			if r.picked == nil {
				r.picked = map[int]int{}
			}
			r.picked[m.Index] = i
			return e, nil
		}
		r.logf("screen %d: %s doesn't work here: %v %s", m.Index, e.Name, err, oneLine(out))
	}
	return Encoder{}, errors.New("couldn't record this screen")
}

// Forget makes the next Pick test again, for when the screen setup changed.
func (r *Recorder) Forget() {
	r.mu.Lock()
	r.picked = nil
	r.mu.Unlock()
}

// oneLine keeps everything ffmpeg said: the real reason is often the first line.
func oneLine(b []byte) string {
	s := strings.Join(strings.FieldsFunc(string(b), func(r rune) bool { return r == '\r' || r == '\n' }), " | ")
	if len(s) > 1500 {
		s = s[:1500]
	}
	return s
}

func lastLine(b []byte) string {
	l := strings.Split(strings.TrimSpace(string(b)), "\n")
	return strings.TrimSpace(l[len(l)-1])
}

// Picture is one piece of video. Config is true for the setup that has to come
// before the first real picture.
type Picture struct {
	Config bool
	Key    bool
	Data   []byte
}

// Run records until ctx ends or the recording breaks, handing over each picture.
func (r *Recorder) Run(ctx context.Context, e Encoder, m Monitor, q Quality, out func(Picture)) error {
	// FLV is used because every picture in it starts with its length, so the
	// phone gets it at once. A raw H.264 stream only shows where a picture ends
	// when the next one begins, which would add a whole frame of delay.
	args := append([]string{"-hide_banner", "-nostdin", "-loglevel", "error"}, e.Args(m, q)...)
	args = append(args, "-an", "-flush_packets", "1", "-flvflags", "no_duration_filesize", "-f", "flv", "pipe:1")
	cmd := exec.CommandContext(ctx, r.FFmpeg, args...)
	quiet(cmd)
	var errOut tail
	cmd.Stderr = &errOut
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	perr := readFLV(bufio.NewReaderSize(pipe, 1<<20), out)
	cmd.Process.Kill()
	cmd.Wait()
	if ctx.Err() != nil {
		return nil
	}
	if s := lastLine(errOut.Bytes()); s != "" {
		return errors.New(s)
	}
	return perr
}

func readFLV(r io.Reader, out func(Picture)) error {
	head := make([]byte, 13)
	if _, err := io.ReadFull(r, head); err != nil {
		return err
	}
	if !bytes.Equal(head[:3], []byte("FLV")) {
		return errors.New("unexpected video data")
	}
	tag := make([]byte, 11)
	for {
		if _, err := io.ReadFull(r, tag); err != nil {
			return err
		}
		n := int(tag[1])<<16 | int(tag[2])<<8 | int(tag[3])
		body := make([]byte, n+4) // plus the trailing length
		if _, err := io.ReadFull(r, body); err != nil {
			return err
		}
		body = body[:n]
		if tag[0]&0x1f != 9 || n < 5 || body[0]&0x0f != 7 {
			continue // not H.264 video
		}
		switch body[1] {
		case 0:
			out(Picture{Config: true, Data: body[5:]})
		case 1:
			if n > 5 {
				out(Picture{Key: body[0]>>4 == 1, Data: body[5:]})
			}
		}
	}
}

// tail keeps the end of what a program printed.
type tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > 8192 {
		t.b = append([]byte(nil), t.b[len(t.b)-4096:]...)
	}
	return len(p), nil
}

func (t *tail) Bytes() []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]byte(nil), t.b...)
}

func u32(n uint32) []byte { return binary.BigEndian.AppendUint32(nil, n) }
