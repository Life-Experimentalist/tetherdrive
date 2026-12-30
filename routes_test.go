package main

import (
	"context"
	"errors"
	"net"
	"slices"
	"testing"
	"time"
)

// listen opens the port on one loopback address. A word is what it says to
// everybody who connects.
func listen(t *testing.T, addr, word string) net.Listener {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		t.Skip("no second loopback address here:", err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { c.Close() })
			c.Write([]byte(word))
		}
	}()
	return l
}

func TestPickRoute(t *testing.T) {
	first := listen(t, "127.0.0.1:0", "SSH-2.0-x\r\n")
	port := first.Addr().(*net.TCPAddr).Port
	_, p, _ := net.SplitHostPort(first.Addr().String())
	listen(t, "127.0.0.2:"+p, "SSH-2.0-x\r\n")
	hosts := []string{"127.0.0.1", "127.0.0.2"}
	pick := func() (route, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
		defer cancel()
		return pickRoute(ctx, port, hosts, true)
	}
	if r, err := pick(); err != nil || r.host != "127.0.0.1" {
		t.Error("both answer:", r, err)
	}
	first.Close()
	if r, err := pick(); err != nil || r.host != "127.0.0.2" {
		t.Error("the first is down:", r, err)
	}
	first = listen(t, "127.0.0.1:"+p, "")
	if r, err := pick(); err != nil || r.host != "127.0.0.2" {
		t.Error("the first connects but says nothing:", r, err)
	}
	hosts = hosts[:1]
	if r, err := pick(); err != errNoGreeting || r.host != "127.0.0.1" {
		t.Error("only a silent one:", r, err)
	}
	first.Close()
	hosts = []string{"127.0.0.1", "127.0.0.3"}
	_, err := pick()
	var each routeErrors
	if !errors.As(err, &each) || len(each) != 2 || each[0].host != "127.0.0.1" || each[1].host != "127.0.0.3" {
		t.Error("none answers:", err)
	}
}

func TestHostsOrder(t *testing.T) {
	m := Machine{Host: "box.example", OtherHosts: []string{"192.0.2.7", "fe80::1"}}
	if got := m.hosts(); !slices.Equal(got, []string{"fe80::1", "box.example", "192.0.2.7"}) {
		t.Error(got)
	}
}

func TestKeyAlias(t *testing.T) {
	m := Machine{Host: "Box.example", Port: 22, OtherHosts: []string{"192.0.2.7"}}
	if m.keyAlias(m.Host) != "" || m.keyAlias("192.0.2.7") != "box.example" {
		t.Error(m.keyAlias(m.Host), m.keyAlias("192.0.2.7"))
	}
	m.Port = 2222
	if got := m.keyAlias("192.0.2.7"); got != "[box.example]:2222" {
		t.Error(got)
	}
}
