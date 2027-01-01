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

// A machine's address at home changes when its router says so. While a drive is
// connected another way, through a VPN say, the machine is asked what addresses
// it has, and those on this PC's own networks are remembered. They are kept
// apart from the settings, which stay as the person wrote them.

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

// learn asks the machine through host for its addresses on this PC's networks,
// and remembers and gives those where the same machine lets us in. Nothing is
// forgotten when there is none, as happens away from home.
func learn(ctx context.Context, m Machine, host string) (found []string) {
	nets := localNetworks()
	if len(nets) == 0 {
		return nil
	}
	told, err := askAddresses(ctx, m, host)
	if err != nil {
		return nil
	}
	for _, h := range told {
		if len(found) == 4 || !onNetworks(nets, h) {
			continue
		}
		// Signing in there, with the key known for the machine, proves that the
		// address leads to it and not to something else that has the same one.
		if _, err := askAddresses(ctx, m, h); err == nil {
			found = append(found, h)
		}
	}
	if found == nil {
		return nil
	}
	learnedLock.Lock()
	defer learnedLock.Unlock()
	all := readLearned()
	if !slices.Equal(all[m.learnedKey()], found) {
		all[m.learnedKey()] = found
		if b, err := json.Marshal(all); err == nil {
			os.WriteFile(learnedFile(), b, 0o600)
		}
	}
	return found
}
