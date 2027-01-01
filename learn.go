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
// is remembered. A VPN address stays while that VPN is off here. One is
// forgotten when the machine no longer has it, or when it has not let this PC in
// for a month, as happens after a VPN is removed from this PC. They are kept
// apart from the settings, which stay as the person wrote them.

const (
	forgetAfter = 30 * 24 * time.Hour
	learnEvery  = 30 * time.Minute // while a drive stays connected
)

// known is a remembered address and when it last let this PC in.
type known struct {
	Host string    `json:"host"`
	In   time.Time `json:"in"`
}

var (
	learnedLock sync.Mutex
	timeNow     = time.Now // a test puts its own in
)

// learnedFile is where they are kept. A test puts its own in.
var learnedFile = func() string {
	_, state, err := paths()
	if err != nil {
		return ""
	}
	return filepath.Join(state, "addresses.json")
}

func (m Machine) learnedKey() string { return fmt.Sprintf("%s:%d", strings.ToLower(m.Host), m.Port) }

func readLearned() map[string][]known {
	all := map[string][]known{}
	if b, err := os.ReadFile(learnedFile()); err == nil {
		json.Unmarshal(b, &all) // what is damaged is learned again
	}
	return all
}

// learned gives the addresses the machine told of before. The file is checked
// as the machine's answer is, since these end up on an ssh command line.
func (m Machine) learned() (hosts []string) {
	learnedLock.Lock()
	defer learnedLock.Unlock()
	for _, k := range readLearned()[m.learnedKey()] {
		if plainIP(k.Host) {
			hosts = append(hosts, k.Host)
		}
	}
	return hosts
}

// plainIP says whether h is an IP address written the one usual way. Anything
// else could carry text of the machine's own choosing, as the part after % does,
// onto a command line here. It also leaves out addresses that mean something on
// one cable or one machine only.
func plainIP(h string) bool {
	ip, err := netip.ParseAddr(h)
	return err == nil && ip.Zone() == "" && ip.String() == h &&
		!ip.IsLinkLocalUnicast() && !ip.IsLoopback() && !ip.IsUnspecified() && !ip.IsMulticast()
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
func learn(ctx context.Context, m Machine, host string) (hosts []string) {
	told, err := askAddresses(ctx, m, host)
	if err != nil {
		return nil
	}
	told = slices.DeleteFunc(told, func(h string) bool { return !plainIP(h) })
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
	var keep []known
	for i, h := range told {
		at := slices.IndexFunc(all[m.learnedKey()], func(k known) bool { return k.Host == h })
		switch {
		case in[i]:
			keep = append(keep, known{h, timeNow()})
		case at >= 0 && timeNow().Sub(all[m.learnedKey()][at].In) < forgetAfter:
			keep = append(keep, all[m.learnedKey()][at])
		default:
			continue
		}
		hosts = append(hosts, h)
	}
	all[m.learnedKey()] = keep
	if b, err := json.Marshal(all); err == nil {
		os.WriteFile(learnedFile(), b, 0o600)
	}
	return hosts
}

// keepLearning asks the machine for its addresses when the drive connects and
// now and then after, so that one that changes or a VPN added later is known
// before it is needed.
func (m Machine) keepLearning(done <-chan struct{}, host string) {
	for {
		ctx, cancel := context.WithTimeout(context.Background(), dialTime)
		learn(ctx, m, host)
		cancel()
		select {
		case <-done:
			return
		case <-time.After(learnEvery):
		}
	}
}
