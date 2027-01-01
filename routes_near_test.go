package main

import (
	"net/netip"
	"slices"
	"testing"
)

func TestHomeNetworkGoesFirst(t *testing.T) {
	was := localNetworks
	defer func() { localNetworks = was }()
	m := Machine{Host: "100.64.0.4", OtherHosts: []string{"box.example", "192.168.5.9"}}

	localNetworks = func() []netip.Prefix { return []netip.Prefix{netip.MustParsePrefix("192.168.5.0/24")} }
	if got, want := m.hosts(), []string{"192.168.5.9", "100.64.0.4", "box.example"}; !slices.Equal(got, want) {
		t.Errorf("at home: %v", got)
	}
	localNetworks = func() []netip.Prefix { return nil }
	if got, want := m.hosts(), []string{"100.64.0.4", "box.example", "192.168.5.9"}; !slices.Equal(got, want) {
		t.Errorf("away: %v", got)
	}
}
