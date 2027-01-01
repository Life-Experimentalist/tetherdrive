package main

import (
	"context"
	"net/netip"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestLearnHomeAddresses(t *testing.T) {
	wasNets, wasAsk, wasFile, wasIn := localNetworks, askAddresses, learnedFile, signsIn
	defer func() { localNetworks, askAddresses, learnedFile, signsIn = wasNets, wasAsk, wasFile, wasIn }()
	file := filepath.Join(t.TempDir(), "addresses.json")
	learnedFile = func() string { return file }
	home := []netip.Prefix{netip.MustParsePrefix("192.168.5.0/24")}
	localNetworks = func() []netip.Prefix { return home }
	told := []string{"100.70.0.1", "172.17.0.1", "192.168.5.8", "192.168.5.9", "fe80::1", "fd00::1%x;calc", "-oProxyCommand=x"}
	askAddresses = func(context.Context, Machine, string) ([]string, error) { return told, nil }
	vpn := true
	signsIn = func(_ context.Context, _ Machine, host string) bool {
		return host == "192.168.5.9" || vpn && host == "100.70.0.1" // 192.168.5.8 is another machine
	}
	m := Machine{Host: "box.example", Port: 22}

	want := []string{"100.70.0.1", "192.168.5.9"}
	if got := learn(context.Background(), m, m.Host); !slices.Equal(got, want) {
		t.Fatalf("learned %v", got)
	}
	vpn = false
	if got := learn(context.Background(), m, m.Host); !slices.Equal(got, want) {
		t.Errorf("with the VPN off: %v", got)
	}
	if got := m.hosts(); !slices.Equal(got, []string{"192.168.5.9", "box.example", "100.70.0.1"}) {
		t.Errorf("at home: %v", got)
	}
	localNetworks = func() []netip.Prefix { return nil }
	if got := m.hosts(); !slices.Equal(got, []string{"box.example", "100.70.0.1", "192.168.5.9"}) {
		t.Errorf("away: %v", got)
	}
	timeNow = func() time.Time { return time.Now().Add(forgetAfter + time.Hour) } // the VPN was removed here
	defer func() { timeNow = time.Now }()
	if got := learn(context.Background(), m, m.Host); !slices.Equal(got, []string{"192.168.5.9"}) {
		t.Errorf("a month on: %v", got)
	}
	vpn = true // and installed again
	if got := learn(context.Background(), m, m.Host); !slices.Equal(got, want) {
		t.Errorf("installed again: %v", got)
	}
	told = []string{"192.168.5.9"} // the machine left the VPN
	if got := learn(context.Background(), m, m.Host); !slices.Equal(got, told) {
		t.Errorf("after it dropped one: %v", got)
	}
}
