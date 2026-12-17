package tunnel

import (
	"context"
	"io"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"tailscale.com/net/netns"
	"tailscale.com/tailcfg"
	"tailscale.com/tstest/integration"
	"tailscale.com/tstest/integration/testcontrol"
	"tailscale.com/types/logger"
)

// network makes a private copy of Tailscale's service on this machine, so the
// tunnel can be tested without an account.
func network(t *testing.T, sameAccount bool) (pc, phone *Tunnel) {
	netns.SetEnabled(false)
	c := &testcontrol.Server{DERPMap: integration.RunDERPAndSTUN(t, logger.Discard, "127.0.0.1"), DNSConfig: &tailcfg.DNSConfig{Proxied: true},
		MagicDNSDomain: "tail-scale.ts.net", AllNodesSameUser: sameAccount}
	c.HTTPTestServer = httptest.NewUnstartedServer(c)
	c.HTTPTestServer.Start()
	t.Cleanup(c.HTTPTestServer.Close)
	controlURL = c.HTTPTestServer.URL
	join := func(name string) *Tunnel {
		x, err := Start(t.TempDir(), name, func(string, ...any) {})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(x.Close)
		for range 60 {
			if s := x.State(); s.Phase == "on" && s.IP != "" {
				t.Logf("%s: %+v", name, s)
				return x
			}
			time.Sleep(500 * time.Millisecond)
		}
		t.Fatalf("%s never connected: %+v", name, x.State())
		return nil
	}
	return join("pc"), join("phone")
}

func talk(t *testing.T, pc, phone *Tunnel) (mine bool) {
	l, err := pc.Listen(":47800")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	got := make(chan bool, 1)
	go func() {
		c, err := l.Accept()
		if err != nil {
			return
		}
		got <- pc.Mine(c)
		io.Copy(c, c)
		c.Close()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	c, err := phone.Dial(ctx, net.JoinHostPort(pc.State().IP, "47800"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	phone.Wake() // must not break a connection that's in use
	c.Write([]byte("hello"))
	b := make([]byte, 5)
	if _, err := io.ReadFull(c, b); err != nil || string(b) != "hello" {
		t.Fatalf("got %q %v", b, err)
	}
	return <-got
}

func TestExplain(t *testing.T) {
	for in, want := range map[string]string{
		"You are logged out. The last login error was: dial tcp: connectex: An attempt was made to access a socket in a way forbidden by its access permissions.": "blocking PC Remote",
		"fetch control key: dial tcp: lookup controlplane.tailscale.com: no such host":                                                                            "can't find",
		"": "can't reach",
	} {
		if got := explain([]string{in}); !strings.Contains(got, want) {
			t.Errorf("%q -> %q", in, got)
		}
	}
}

// A tunnel that can't reach Tailscale has to say so, not wait in silence.
func TestSaysWhenStuck(t *testing.T) {
	controlURL = "http://127.0.0.1:1"
	defer func() { controlURL = "" }()
	x, err := Start(t.TempDir(), "pc", t.Logf)
	if err != nil {
		t.Fatal(err)
	}
	for range 60 {
		if s := x.State(); s.Phase == "problem" && s.Problem != "" {
			t.Log(s.Problem)
			x.Close()
			time.Sleep(9 * time.Second) // let the checks finish writing to the log
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	x.Close()
	t.Fatalf("still says %+v", x.State())
}

func TestSameAccountGetsThrough(t *testing.T) {
	pc, phone := network(t, true)
	if !talk(t, pc, phone) {
		t.Fatal("didn't recognise my own phone")
	}
}

func TestOtherAccountIsNotMine(t *testing.T) {
	pc, phone := network(t, false)
	if talk(t, pc, phone) {
		t.Fatal("treated somebody else's device as mine")
	}
}
