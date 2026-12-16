package core

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// Place is a folder the phone is allowed to look in.
type Place struct {
	Name string
	Dir  string
}

type fileItem struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir"`
	Size int64  `json:"size"`
	Mod  int64  `json:"mod"`
}

type fileReq struct {
	T    string `json:"t"`
	Root string `json:"root"`
	Path string `json:"path"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

func (s *Server) filesSession(w *Wire) {
	for {
		var q fileReq
		if err := w.ReadJSON(&q); err != nil {
			return
		}
		var err error
		switch q.T {
		case "places":
			names := []string{}
			for _, p := range s.Places {
				names = append(names, p.Name)
			}
			err = w.WriteJSON(map[string]any{"t": "places", "names": names})
		case "list":
			err = s.list(w, q)
		case "get":
			err = s.sendFile(w, q)
		case "put":
			err = s.receiveFile(w, q)
		default:
			return
		}
		var soft softError
		if errors.As(err, &soft) {
			err = w.WriteJSON(map[string]any{"t": "error", "msg": soft.Error()})
		}
		if err != nil {
			return
		}
	}
}

// softError is something to tell the person, and then carry on.
type softError string

func (e softError) Error() string { return string(e) }

// openPlace opens one of the allowed folders. os.Root refuses any path that
// would lead out of it, including through "..", shortcuts and links.
func (s *Server) openPlace(name string) (*os.Root, error) {
	for _, p := range s.Places {
		if p.Name == name {
			r, err := os.OpenRoot(p.Dir)
			if err != nil {
				return nil, softError("Couldn't open " + name + " on your PC")
			}
			return r, nil
		}
	}
	return nil, softError("That folder isn't shared")
}

func relPath(p string) string {
	p = strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(p, "\\", "/")), "/")
	if p == "" {
		return "."
	}
	return filepath.FromSlash(p)
}

func (s *Server) list(w *Wire, q fileReq) error {
	r, err := s.openPlace(q.Root)
	if err != nil {
		return err
	}
	defer r.Close()
	f, err := r.Open(relPath(q.Path))
	if err != nil {
		return softError("Couldn't open that folder")
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil && len(entries) == 0 {
		return softError("Couldn't read that folder")
	}
	items := []fileItem{}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") || strings.EqualFold(e.Name(), "desktop.ini") || strings.EqualFold(e.Name(), "thumbs.db") {
			continue
		}
		i, err := e.Info()
		if err != nil || (!i.IsDir() && !i.Mode().IsRegular()) {
			continue
		}
		items = append(items, fileItem{e.Name(), i.IsDir(), i.Size(), i.ModTime().Unix()})
	}
	sort.Slice(items, func(a, b int) bool {
		if items[a].Dir != items[b].Dir {
			return items[a].Dir
		}
		if items[a].Dir {
			return strings.ToLower(items[a].Name) < strings.ToLower(items[b].Name)
		}
		return items[a].Mod > items[b].Mod // newest files first
	})
	more := 0
	if len(items) > 2000 {
		more = len(items) - 2000
		items = items[:2000]
	}
	return w.WriteJSON(map[string]any{"t": "list", "items": items, "more": more})
}

func (s *Server) sendFile(w *Wire, q fileReq) error {
	r, err := s.openPlace(q.Root)
	if err != nil {
		return err
	}
	defer r.Close()
	f, err := r.Open(relPath(q.Path))
	if err != nil {
		return softError("Couldn't open that file. Another program may be using it.")
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return softError("That isn't a file")
	}
	if err := w.WriteJSON(map[string]any{"t": "file", "name": st.Name(), "size": st.Size()}); err != nil {
		return err
	}
	// Send exactly the size promised, even if the file grows meanwhile.
	src := io.LimitReader(f, st.Size())
	buf := make([]byte, ChunkSize)
	var sent int64
	for sent < st.Size() {
		n, err := io.ReadFull(src, buf)
		if n > 0 {
			if werr := w.Write(KindChunk, buf[:n]); werr != nil {
				return werr
			}
			sent += int64(n)
		}
		if err != nil {
			break
		}
	}
	return w.WriteJSON(map[string]any{"t": "done", "ok": sent == st.Size()})
}

const maxUpload = 20 << 30

func (s *Server) receiveFile(w *Wire, q fileReq) error {
	if q.Size < 0 || q.Size > maxUpload {
		return errors.New("bad size")
	}
	if err := os.MkdirAll(s.InboxDir, 0o755); err != nil {
		return softError("Couldn't make the PC Remote folder in Downloads")
	}
	tmp, err := os.CreateTemp(s.InboxDir, "sending-*.part")
	if err != nil {
		return softError("Couldn't save to your PC")
	}
	kept := false
	defer func() {
		tmp.Close()
		if !kept {
			os.Remove(tmp.Name())
		}
	}()
	if err := w.WriteJSON(map[string]any{"t": "go"}); err != nil {
		return err
	}
	var got int64
	var diskErr error
	for got < q.Size {
		k, b, err := w.Read(maxIncoming)
		if err != nil {
			return err
		}
		if k != KindChunk || got+int64(len(b)) > q.Size || len(b) == 0 {
			return errors.New("bad file data")
		}
		got += int64(len(b))
		if diskErr == nil {
			_, diskErr = tmp.Write(b)
		}
	}
	if diskErr == nil {
		diskErr = tmp.Close()
	}
	if diskErr != nil {
		return softError("Your PC couldn't save the file. The disk may be full.")
	}
	name, err := placeFile(tmp.Name(), s.InboxDir, SafeName(q.Name))
	if err != nil {
		return softError("Couldn't save to your PC")
	}
	kept = true
	s.logf("saved %s (%d bytes)", name, got)
	return w.WriteJSON(map[string]any{"t": "saved", "name": name})
}

// placeFile moves the finished file to its name, never over an existing file.
func placeFile(tmp, dir, name string) (string, error) {
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; i < 10000; i++ {
		try := name
		if i > 1 {
			try = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		full := filepath.Join(dir, try)
		// Claim the name first, so nothing that appears meanwhile is replaced.
		f, err := os.OpenFile(full, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		f.Close()
		if err := os.Rename(tmp, full); err != nil {
			os.Remove(full)
			return "", err
		}
		return try, nil
	}
	return "", errors.New("no free name")
}

// SafeName turns whatever the phone sent into a plain file name Windows allows.
func SafeName(n string) string {
	n = strings.ReplaceAll(n, "\\", "/")
	n = n[strings.LastIndex(n, "/")+1:]
	n = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, n)
	n = strings.TrimLeft(strings.TrimRight(n, " ."), " ")
	if r := []rune(n); len(r) > 120 {
		ext := []rune(filepath.Ext(n))
		if len(ext) > 12 {
			ext = nil
		}
		n = string(r[:120-len(ext)]) + string(ext)
	}
	if n == "" {
		return "file"
	}
	base := strings.ToUpper(strings.TrimSpace(strings.SplitN(n, ".", 2)[0]))
	switch base {
	case "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$":
		return "_" + n
	}
	if len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '0' && base[3] <= '9' {
		return "_" + n
	}
	return n
}
