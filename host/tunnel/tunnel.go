// Package tunnel joins the person's private Tailscale network from inside the
// app, so nothing has to be installed and no port is opened to the internet.
package tunnel

import (
	"context"
	"net"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"tailscale.com/envknob"
	"tailscale.com/net/netns"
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

	logf   func(string, ...any)
	stuck  time.Time // when it last stopped getting anywhere
	looked bool      // the checks below have been written to the log
}

func Start(dir, name string, logf func(string, ...any)) (*Tunnel, error) {
	envknob.SetNoLogsNoSupport() // don't send usage logs to Tailscale
	if runtime.GOOS == "windows" {
		// By default Tailscale ties its connections to the main network adapter,
		// so its own network card can't swallow them. There is no such card
		// here, and it makes VPNs with a kill switch refuse every connection.
		// Going the way Windows chooses respects the VPN instead.
		netns.SetEnabled(false)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	t := &Tunnel{logf: logf, st: State{Phase: "starting"}, srv: &tsnet.Server{Dir: dir, Hostname: name, ControlURL: controlURL, UserLogf: func(string, ...any) {}, Logf: func(string, ...any) {}}}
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
	if n.Phase != "starting" {
		t.stuck, t.looked = time.Time{}, false
	} else if t.stuck.IsZero() {
		t.stuck = time.Now()
	} else if time.Since(t.stuck) > 10*time.Second {
		n.Phase, n.Problem = "problem", explain(s.Health)
		if !t.looked {
			t.looked = true
			t.logf("link stuck in %s: %s", s.BackendState, strings.Join(s.Health, " | "))
			go look(t.logf)
		}
	}
	t.set(n, me)
}

// explain turns Tailscale's own words into something a person can act on.
func explain(health []string) string {
	all := strings.ToLower(strings.Join(health, " "))
	switch {
	case strings.Contains(all, "forbidden by its access permissions"):
		return "Something on this PC is blocking PC Remote from the internet. It's usually a VPN, antivirus or firewall app. Allow PC Remote in it, or pause it for a moment to check."
	case strings.Contains(all, "no such host"), strings.Contains(all, "lookup"):
		return "This PC can't find Tailscale's website. Check that the internet works in your browser."
	}
	return "PC Remote can't reach Tailscale yet."
}

// look writes down how this PC's network behaves, to find out what's in the way.
func look(logf func(string, ...any)) {
	if list, err := net.Interfaces(); err == nil {
		for _, i := range list {
			if i.Flags&net.FlagUp != 0 && i.Flags&net.FlagLoopback == 0 {
				logf("network adapter in use: %s", i.Name)
			}
		}
	}
	for _, a := range []string{"controlplane.tailscale.com:443", "login.tailscale.com:443", "github.com:443"} {
		c, err := net.DialTimeout("tcp", a, 8*time.Second)
		if err != nil {
			logf("plain connection to %s: %v", a, err)
			continue
		}
		c.Close()
		logf("plain connection to %s: works", a)
	}
}

func (t *Tunnel) set(s State, me int64) {
	t.mu.Lock()
	t.st, t.me = s, me
	t.mu.Unlock()
}
