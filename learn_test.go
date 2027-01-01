package main

import (
	"context"
	"errors"
	"net/netip"
	"path/filepath"
	"slices"
	"testing"
)

func TestLearnHomeAddresses(t *testing.T) {
	wasNets, wasAsk, wasFile := localNetworks, askAddresses, learnedFile
	defer func() { localNetworks, askAddresses, learnedFile = wasNets, wasAsk, wasFile }()
	file := filepath.Join(t.TempDir(), "addresses.json")
	learnedFile = func() string { return file }
	home := []netip.Prefix{netip.MustParsePrefix("192.168.5.0/24")}
	localNetworks = func() []netip.Prefix { return home }
	askAddresses = func(_ context.Context, _ Machine, host string) ([]string, error) {
		if host == "192.168.5.8" { // another machine has this one
			return nil, errors.New("host key mismatch")
		}
		return []string{"100.64.0.4", "172.17.0.1", "192.168.5.8", "192.168.5.9", "-oProxyCommand=x"}, nil
	}
	m := Machine{Host: "100.64.0.4", Port: 22}

	if got := learn(context.Background(), m, m.Host); !slices.Equal(got, []string{"192.168.5.9"}) {
		t.Fatalf("learned %v", got)
	}
	if got := m.hosts(); !slices.Equal(got, []string{"192.168.5.9", "100.64.0.4"}) {
		t.Errorf("at home: %v", got)
	}
	localNetworks = func() []netip.Prefix { return nil }
	if got := m.hosts(); !slices.Equal(got, []string{"100.64.0.4"}) {
		t.Errorf("away: %v", got)
	}
}
