package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// A machine's addresses change, at home and elsewhere. After a drive connects,
// the machine is asked what addresses it has, and each one that lets this PC in
// is remembered. It stays while the machine still has it, so a VPN address is
// kept while that VPN is off here. They are kept apart from the settings, which
// stay as the person wrote them.

var learnedLock sync.Mutex

// learnedFile is where they are kept. A test puts its own in.
var learnedFile = func() string {
	_, state, err := paths()
	if err != nil {
		return ""
	}
	return filepath.Join(state, "addresses.json")
}

func (m Machine) learnedKey() string { return fmt.Sprintf("%s:%d", strings.ToLower(m.Host), m.Port) }

func readLearned() map[string][]string {
	all := map[string][]string{}
	if b, err := os.ReadFile(learnedFile()); err == nil {
		json.Unmarshal(b, &all) // a damaged file is learned again
	}
	return all
}

// learned gives the addresses the machine told of before. Only IP addresses are
// taken from the file, since they end up on an ssh command line.
func (m Machine) learned() (hosts []string) {
	learnedLock.Lock()
	defer learnedLock.Unlock()
	for _, h := range readLearned()[m.learnedKey()] {
		if _, err := netip.ParseAddr(h); err == nil {
			hosts = append(hosts, h)
		}
	}
	return hosts
}

// onNetworks says whether the address is on one of these networks.
func onNetworks(nets []netip.Prefix, host string) bool {
	ip, err := netip.ParseAddr(host)
	return err == nil && slices.ContainsFunc(nets, func(n netip.Prefix) bool { return n.Contains(ip) })
}

// askAddresses asks the machine, reached at host, what addresses it has. It
// works only for a server whose key is already known. A test puts its own in.
var askAddresses = func(ctx context.Context, m Machine, host string) ([]string, error) {
	c := exec.CommandContext(ctx, sshProgram(), sshTo(m, host, "hostname -I")...)
	hideWindow(c)
	c.WaitDelay = time.Second
	out, err := c.Output()
	return strings.Fields(string(out)), err
}

// signsIn says whether host leads to this machine and lets this PC in. The key
// known for the machine is what proves it. A test puts its own in.
var signsIn = func(ctx context.Context, m Machine, host string) bool {
	look, cancel := context.WithTimeout(ctx, quick)
	defer cancel()
	if _, err := knock(look, host, m.Port, true); err != nil {
		return false // no need to start ssh
	}
	_, err := askAddresses(ctx, m, host)
	return err == nil
}

// learn asks the machine through host for its addresses, remembers them and
// gives those it remembers.
func learn(ctx context.Context, m Machine, host string) (known []string) {
	told, err := askAddresses(ctx, m, host)
	if err != nil {
		return nil
	}
	// Only IP addresses are taken, and none that means something on one cable
	// or one machine only.
	told = slices.DeleteFunc(told, func(h string) bool {
		ip, err := netip.ParseAddr(h)
		return err != nil || ip.IsLinkLocalUnicast() || ip.IsLoopback()
	})
	told = told[:min(len(told), 32)]
	in := make([]bool, len(told))
	var wg sync.WaitGroup
	for i, h := range told {
		wg.Add(1)
		go func() {
			defer wg.Done()
			in[i] = signsIn(ctx, m, h)
		}()
	}
	wg.Wait()
	learnedLock.Lock()
	defer learnedLock.Unlock()
	all := readLearned()
	had := all[m.learnedKey()]
	for i, h := range told {
		if in[i] || slices.Contains(had, h) {
			known = append(known, h)
		}
	}
	if !slices.Equal(had, known) {
		all[m.learnedKey()] = known
		if b, err := json.Marshal(all); err == nil {
			os.WriteFile(learnedFile(), b, 0o600)
		}
	}
	return known
}
