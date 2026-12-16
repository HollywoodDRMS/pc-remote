// Package core is the part of PC Remote that runs on the computer: it checks
// who is connecting, sends the screen as video, and does what the phone asks.
package core

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

// Every message is: 1 byte kind, 4 bytes length (big endian), then the body.
const (
	KindJSON   = 1 // a JSON object with a "t" field
	KindConfig = 2 // video setup (avcC), sent before the first picture and after changes
	KindFrame  = 3 // u32 number, u8 is-keyframe, then the picture (length-prefixed H.264)
	KindChunk  = 4 // a piece of a file

	maxIncoming = 1 << 20 // nothing a phone sends should be bigger than this
	ChunkSize   = 256 << 10
)

var errTooBig = errors.New("message too big")

// Wire reads and writes messages on one connection. Writes are safe to call
// from several goroutines.
type Wire struct {
	c  net.Conn
	r  *bufio.Reader
	mu sync.Mutex
}

func NewWire(c net.Conn) *Wire { return &Wire{c: c, r: bufio.NewReaderSize(c, 64<<10)} }

func (w *Wire) Close() error { return w.c.Close() }

func (w *Wire) Write(kind byte, parts ...[]byte) error {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	buf := make([]byte, 5, 5+n)
	buf[0] = kind
	binary.BigEndian.PutUint32(buf[1:], uint32(n))
	for _, p := range parts {
		buf = append(buf, p...)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.c.SetWriteDeadline(time.Now().Add(15 * time.Second))
	_, err := w.c.Write(buf)
	return err
}

func (w *Wire) WriteJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return w.Write(KindJSON, b)
}

// Read returns the next message, refusing anything over limit bytes.
func (w *Wire) Read(limit int) (byte, []byte, error) {
	var h [5]byte
	if _, err := io.ReadFull(w.r, h[:]); err != nil {
		return 0, nil, err
	}
	n := binary.BigEndian.Uint32(h[1:])
	if uint64(n) > uint64(limit) {
		return 0, nil, errTooBig
	}
	b := make([]byte, n)
	_, err := io.ReadFull(w.r, b)
	return h[0], b, err
}

// ReadJSON reads a message that has to be JSON.
func (w *Wire) ReadJSON(v any) error {
	k, b, err := w.Read(maxIncoming)
	if err != nil {
		return err
	}
	if k != KindJSON {
		return errors.New("expected a JSON message")
	}
	return json.Unmarshal(b, v)
}
