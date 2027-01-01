package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	headStart = 2 * time.Second  // how long the preferred address may try alone
	dialTime  = 15 * time.Second // a slow line can need several seconds to answer
)

// errNoGreeting means that something took the connection, which a VPN can do on
// its own, but that no SSH server has said anything yet.
var errNoGreeting = errors.New("the connection opened, but SSH has not answered yet")

// route is one address of a machine, and the network adapter that leads to it.
type route struct{ host, over string }

func (r route) String() string {
	if r.over == "" {
		return r.host
	}
	return r.over + " (" + r.host + ")"
}

type routeError struct {
	host string
	err  error
}

// routeErrors says for each address why it could not be used.
type routeErrors []routeError

func (e routeErrors) Error() string {
	var s []string
	for _, r := range e {
		s = append(s, r.host+": "+r.err.Error())
	}
	return strings.Join(s, "; ")
}

// hosts gives every address of the machine, the preferred one first. An address
// on the network this PC is plugged into or joined to by Wi-Fi is the shortest
// way there, and so is a link-local one: those go before the others, which may
// lead through a VPN.
func (m Machine) hosts() []string {
	var near, far []string
	local := localNetworks()
	// An address the machine told of counts only while this PC is on its network.
	for _, h := range m.learned() {
		if onNetworks(local, h) && h != m.Host && !slices.Contains(m.OtherHosts, h) {
			near = append(near, h)
		}
	}
	for _, h := range append([]string{m.Host}, m.OtherHosts...) {
		if ip, err := netip.ParseAddr(h); onNetworks(local, h) || err == nil && ip.IsLinkLocalUnicast() {
			near = append(near, h)
		} else {
			far = append(far, h)
		}
	}
	return append(near, far...)
}

// localNetworks gives the networks of the Wi-Fi and Ethernet adapters that are
// up. A VPN adapter is of another kind, so its network is not among them. A test
// puts its own in.
var localNetworks = func() (nets []netip.Prefix) {
	size := uint32(16 << 10)
	for range 3 {
		buf := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, 0, 0, first, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			return nil
		}
		for a := first; a != nil; a = a.Next {
			wired := a.IfType == windows.IF_TYPE_ETHERNET_CSMACD || a.IfType == windows.IF_TYPE_IEEE80211
			if !wired || a.OperStatus != windows.IfOperStatusUp {
				continue
			}
			for u := a.FirstUnicastAddress; u != nil; u = u.Next {
				ip, ok := netip.AddrFromSlice(u.Address.IP())
				if !ok || ip.Unmap().IsLinkLocalUnicast() {
					continue
				}
				n, err := ip.Unmap().Prefix(int(u.OnLinkPrefixLength))
				if err == nil && n.Bits() < n.Addr().BitLen() { // one address alone is no network
					nets = append(nets, n)
				}
			}
		}
		return nets
	}
	return nil
}

// keyAlias makes ssh check another address against the key it knows for the
// first one, so a stranger at that address is never taken for this machine.
func (m Machine) keyAlias(host string) string {
	switch {
	case host == m.Host:
		return ""
	case m.Port != 22: // the way ssh itself writes it in known_hosts
		return fmt.Sprintf("[%s]:%d", strings.ToLower(m.Host), m.Port)
	}
	return strings.ToLower(m.Host)
}

// pickRoute tries the addresses side by side and gives the first that answers.
// With greet, an address counts once its SSH server has spoken. If none has in
// time, one that took the connection is given together with errNoGreeting.
func pickRoute(ctx context.Context, port int, hosts []string, greet bool) (route, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type answer struct {
		r   route
		err error
	}
	answers, firstFailed := make(chan answer, len(hosts)), make(chan struct{})
	for i, h := range hosts {
		go func() {
			if i > 0 {
				select {
				case <-firstFailed:
				case <-time.After(headStart):
				case <-ctx.Done():
				}
			}
			over, err := knock(ctx, h, port, greet)
			answers <- answer{route{h, over}, err}
			if i == 0 && err != nil {
				close(firstFailed)
			}
		}()
	}
	var failed routeErrors
	var quiet []route
	for range hosts {
		a := <-answers
		switch {
		case a.err == nil:
			return a.r, nil
		case a.err == errNoGreeting:
			quiet = append(quiet, a.r)
		default:
			failed = append(failed, routeError{a.r.host, a.err})
		}
	}
	place := func(h string) int { return slices.Index(hosts, h) }
	if quiet != nil {
		return slices.MinFunc(quiet, func(a, b route) int { return cmp.Compare(place(a.host), place(b.host)) }), errNoGreeting
	}
	slices.SortFunc(failed, func(a, b routeError) int { return cmp.Compare(place(a.host), place(b.host)) })
	return route{}, failed
}

// knock connects to one address and says which adapter led there.
func knock(ctx context.Context, host string, port int, greet bool) (over string, err error) {
	c, err := new(net.Dialer).DialContext(ctx, "tcp", net.JoinHostPort(host, fmt.Sprint(port)))
	if err != nil {
		return "", err
	}
	defer c.Close()
	over = adapter(c.LocalAddr())
	if !greet {
		return over, nil
	}
	defer context.AfterFunc(ctx, func() { c.Close() })()
	if _, err := c.Read(make([]byte, 1)); err != nil {
		if ctx.Err() != nil {
			return over, errNoGreeting
		}
		return over, err // it hung up without a word
	}
	return over, nil
}

func adapter(local net.Addr) string {
	a, ok := local.(*net.TCPAddr)
	if !ok || a.IP.IsLoopback() {
		return ""
	}
	all, _ := net.Interfaces()
	for _, i := range all {
		addrs, _ := i.Addrs()
		for _, x := range addrs {
			if n, ok := x.(*net.IPNet); ok && n.IP.Equal(a.IP) {
				return i.Name
			}
		}
	}
	return ""
}
