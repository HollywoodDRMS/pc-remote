// Package tunnel joins the person's private Tailscale network from inside the
// app, so nothing has to be installed and no port is opened to the internet.
package tunnel

import (
	"context"
	"net"
	"os"
	"sync"
	"time"

	"tailscale.com/envknob"
	"tailscale.com/tsnet"
)

// controlURL is only changed by tests. Empty means Tailscale's own service.
var controlURL string

type State struct {
	// Phase is "starting", "signin", "approve", "on" or "problem".
	Phase   string `json:"phase"`
	SignIn  string `json:"signIn"` // page to open when Phase is "signin"
	IP      string `json:"ip"`
	Account string `json:"account"`
	Problem string `json:"problem"`
}

type Tunnel struct {
	srv *tsnet.Server
	mu  sync.Mutex
	st  State
	me  int64
}

func Start(dir, name string, logf func(string, ...any)) (*Tunnel, error) {
	envknob.SetNoLogsNoSupport() // don't send usage logs to Tailscale
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	t := &Tunnel{st: State{Phase: "starting"}, srv: &tsnet.Server{Dir: dir, Hostname: name, ControlURL: controlURL, UserLogf: logf, Logf: func(string, ...any) {}}}
	if err := t.srv.Start(); err != nil {
		return nil, err
	}
	go t.follow()
	return t, nil
}

func (t *Tunnel) State() State {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.st
}

func (t *Tunnel) Listen(addr string) (net.Listener, error) { return t.srv.Listen("tcp", addr) }

func (t *Tunnel) Dial(ctx context.Context, addr string) (net.Conn, error) {
	return t.srv.Dial(ctx, "tcp", addr)
}

func (t *Tunnel) Close() { t.srv.Close() }

// Wake refreshes the network sockets. iOS kills them while an app is in the
// background, and the phone may have moved from Wi-Fi to cell data meanwhile.
func (t *Tunnel) Wake() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if lc, err := t.srv.LocalClient(); err == nil {
		lc.DebugAction(ctx, "rebind")
		lc.DebugAction(ctx, "restun")
	}
}

func (t *Tunnel) SignOut(ctx context.Context) error {
	lc, err := t.srv.LocalClient()
	if err != nil {
		return err
	}
	if err := lc.Logout(ctx); err != nil {
		return err
	}
	return lc.StartLoginInteractive(ctx)
}

// Mine says whether a connection comes from a device on the same account,
// rather than one somebody else shared into this network.
func (t *Tunnel) Mine(c net.Conn) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	lc, err := t.srv.LocalClient()
	if err != nil {
		return false
	}
	who, err := lc.WhoIs(ctx, c.RemoteAddr().String())
	if err != nil || who.UserProfile == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.me != 0 && int64(who.UserProfile.ID) == t.me
}

func (t *Tunnel) follow() {
	for {
		t.poll()
		time.Sleep(time.Second)
	}
}

func (t *Tunnel) poll() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	lc, err := t.srv.LocalClient()
	if err != nil {
		t.set(State{Phase: "problem", Problem: err.Error()}, 0)
		return
	}
	s, err := lc.StatusWithoutPeers(ctx)
	if err != nil {
		t.set(State{Phase: "problem", Problem: err.Error()}, 0)
		return
	}
	n := State{Phase: "starting"}
	var me int64
	switch s.BackendState {
	case "NeedsLogin":
		if s.AuthURL != "" {
			n.Phase, n.SignIn = "signin", s.AuthURL
		}
	case "NeedsMachineAuth":
		n.Phase = "approve"
	case "Running":
		n.Phase = "on"
		for _, ip := range s.TailscaleIPs {
			if ip.Is4() {
				n.IP = ip.String()
			}
		}
		if s.Self != nil {
			me = int64(s.Self.UserID)
			if u, ok := s.User[s.Self.UserID]; ok {
				n.Account = u.LoginName
			}
		}
	}
	t.set(n, me)
}

func (t *Tunnel) set(s State, me int64) {
	t.mu.Lock()
	t.st, t.me = s, me
	t.mu.Unlock()
}
