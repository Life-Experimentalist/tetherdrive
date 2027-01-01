package main

// What Windows drives and Linux or macOS mounts have in common: how a mount
// fails, how its command line looks, and how the addresses of a machine are
// tried. The folder mounts of Linux and macOS are kept in mountAll and keeper.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	stConnecting = iota // the first try since the person or Windows asked for it
	stConnected
	stSilent  // mounted, but the server says nothing just now
	stAway    // the server can't be reached, which mends itself
	stProblem // it can't work until somebody changes something
)

// These are variables so that a test can shorten them.
var (
	firstWait = 10 * time.Second
	awayWait  = 30 * time.Second
	longWait  = 5 * time.Minute

	mountTime = 3 * time.Minute
	lookEvery = 3 * time.Second
	hungAfter = 15 * time.Second // a mount that says nothing for this long is taken down
)

// trouble says what is wrong and what to do about it, each in one sentence.
type trouble struct {
	state     int
	what, fix string
}

func (t trouble) Error() string { return t.what }

// strangeHost means that a further address belongs to another machine, or that
// this one's key is not known yet from its first address.
var strangeHost = trouble{state: stProblem, what: "another machine answered"}

// mountFailed puts what sshfs and ssh printed into words. The log has it all.
func mountFailed(m Machine, host, out string) trouble {
	has := func(s string) bool { return strings.Contains(out, s) }
	switch {
	case host != m.Host && (has("IDENTIFICATION HAS CHANGED") || has("Host key verification failed")):
		return strangeHost
	case has("IDENTIFICATION HAS CHANGED"), has("Host key verification failed"):
		return trouble{
			stProblem, m.Name + " doesn't look like the same computer as before, so nothing was sent to it.",
			"If you reinstalled it, run this once: ssh-keygen -R " + m.Host,
		}
	case has("Permission denied (") && has("no such identity"):
		return trouble{stProblem, "The key file for " + m.Name + " is not on this PC.", "Correct the key file in the settings of " + m.Name + "."}
	case has("Permission denied ("):
		return trouble{stProblem, m.Name + " refused the sign-in as " + m.User + ".", "Check the user and the key file in the settings of " + m.Name + "."}
	case has(m.Folder + ": No such file or directory"), has(m.Folder + ": Permission denied"), has(m.Folder + ": Not a directory"):
		return trouble{stProblem, "The folder " + m.Folder + " can't be opened on " + m.Name + ".", "Correct the folder in the settings of " + m.Name + "."}
	}
	return trouble{stAway, "The connection to " + m.Name + " broke off before the drive was ready.", "Tetherdrive keeps trying."}
}

// said keeps what the mount program printed, for the log and for mountFailed.
type said struct {
	name string
	mu   sync.Mutex
	all  string
}

func (s *said) Write(b []byte) (int, error) {
	for _, t := range strings.Split(string(b), "\n") {
		if t = strings.TrimSpace(t); t != "" && t != "The service sshfs has been started." {
			logf("%s: %s", s.name, t)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.all) < 10_000 {
		s.all += string(b)
	}
	return len(b), nil
}

// sshPath writes a path the way ssh reads it in an option.
func sshPath(p string) string {
	p = filepath.ToSlash(p)
	if strings.Contains(p, " ") {
		p = `"` + p + `"`
	}
	return p
}

// tryOrder gives the addresses of the machine in the order to try them. It
// leaves out the addresses where another machine answered lately, and puts those
// that just failed last.
func tryOrder(m Machine, failed map[string]bool, strange map[string]time.Time) (good []string) {
	var bad []string
	for _, h := range m.hosts() {
		if at, ok := strange[h]; ok && time.Since(at) < longWait {
			continue
		}
		delete(strange, h)
		if failed[h] {
			bad = append(bad, h)
		} else {
			good = append(good, h)
		}
	}
	return append(good, bad...)
}

// ownNetworks gives the networks of one adapter that is up and broadcasts, as
// Wi-Fi and Ethernet do. A VPN adapter is a point to point link, so its network
// is not among them.
func ownNetworks(flags net.Flags, addrs []net.Addr) (nets []netip.Prefix) {
	if flags&net.FlagUp == 0 || flags&net.FlagBroadcast == 0 || flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
		return nil
	}
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(n.IP)
		ones, _ := n.Mask.Size()
		if !ok || ip.Unmap().IsLinkLocalUnicast() {
			continue
		}
		p, err := ip.Unmap().Prefix(ones)
		if err == nil && p.Bits() < p.Addr().BitLen() { // one address alone is no network
			nets = append(nets, p)
		}
	}
	return nets
}

// sshfsArgs builds the command line that mounts the machine, reached at host,
// on dir and stays in the foreground. A read only machine is held read only by
// its server, as on Windows, and by the mount too.
func sshfsArgs(m Machine, host, dir string) []string {
	alias, check := m.keyAlias(host), "accept-new"
	if alias != "" {
		check = "yes"
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	opts := []string{
		"BatchMode=yes", "StrictHostKeyChecking=" + check,
		"idmap=user", "ServerAliveInterval=15", "ServerAliveCountMax=3", fmt.Sprintf("port=%d", m.Port),
	}
	if alias != "" {
		opts = append(opts, "HostKeyAlias="+alias)
	}
	if m.KeyFile != "" {
		opts = append(opts, "IdentityFile="+sshPath(m.KeyFile))
	}
	if m.ReadOnly {
		opts = append(opts, "ro", "sftp_server="+m.SFTPServer+" -R")
	}
	args := []string{m.User + "@" + host + ":" + m.Folder, dir}
	for _, o := range append(opts, m.Options...) {
		args = append(args, "-o", o)
	}
	return append(args, "-f")
}

// mountOps is what differs between Linux and macOS, and what a test replaces.
type mountOps struct {
	command func(ctx context.Context, args []string) *exec.Cmd // sshfs; it ends when ctx does
	alive   func(dir string) bool                              // dir is a mount and its server answers; may block
	release func(dir string)                                   // lets go of a mount that is stale or hung
}

// keeper keeps one machine mounted on one folder until ctx ends.
type keeper struct {
	m       Machine
	dir     string
	ops     mountOps
	failed  map[string]bool      // addresses that let this round down, tried last
	strange map[string]time.Time // addresses where another machine answered
}

// mountAll keeps every machine that is switched on mounted in its own folder
// under root, and returns once ctx has ended and all of them are unmounted.
func mountAll(ctx context.Context, c Config, root string, ops mountOps) {
	var wg sync.WaitGroup
	for _, m := range c.Machines {
		if m.Off {
			continue
		}
		k := &keeper{m, filepath.Join(root, m.Name), ops, map[string]bool{}, map[string]time.Time{}}
		wg.Go(func() { k.run(ctx) })
	}
	wg.Wait()
}

func (k *keeper) run(ctx context.Context) {
	wait := firstWait
	nap := func(d time.Duration) {
		select {
		case <-ctx.Done():
		case <-time.After(d):
		}
	}
	rest := func(most time.Duration) {
		nap(wait)
		wait = min(wait*2, most)
	}
	for ctx.Err() == nil {
		hosts := tryOrder(k.m, k.failed, k.strange)
		if len(hosts) == 0 {
			logf("%s: no address can be used just now", k.m.Name)
			rest(longWait)
			continue
		}
		via, err := k.pick(ctx, hosts)
		if err != nil {
			if ctx.Err() == nil {
				logf("%s: no answer: %v", k.m.Name, err)
				rest(awayWait)
			}
			continue
		}
		via = k.nearer(ctx, via)
		started := time.Now()
		err = k.mountOnce(ctx, via.host)
		if ctx.Err() != nil {
			return
		}
		lasted := time.Since(started).Round(time.Second)
		if err == nil { // it was up, so it is worth an early try
			logf("%s: the mount ended after %s", k.m.Name, lasted)
			wait = firstWait
			if lasted < time.Minute {
				nap(wait)
			}
			continue
		}
		var t trouble
		if !errors.As(err, &t) {
			t = trouble{stProblem, "The mount could not be started: " + err.Error() + ".", "Tetherdrive tries again by itself."}
		}
		if t == strangeHost {
			logf("%s: %s did not prove to be this machine, so it is left out for a while", k.m.Name, via.host)
			k.strange[via.host] = time.Now()
			continue
		}
		k.failed[via.host] = true
		if slices.ContainsFunc(tryOrder(k.m, k.failed, k.strange), func(h string) bool { return !k.failed[h] }) {
			logf("%s: %s Trying another address.", k.m.Name, t.what)
			continue
		}
		clear(k.failed)
		logf("%s: %s %s", k.m.Name, t.what, t.fix)
		if t.state == stAway {
			rest(awayWait)
		} else {
			rest(longWait)
		}
	}
}

// pick gives the address that answers first. One that took the connection but
// has not greeted yet is used too: a slow line can need long to greet.
func (k *keeper) pick(ctx context.Context, hosts []string) (route, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTime)
	defer cancel()
	r, err := pickRoute(ctx, k.m.Port, hosts, true)
	if err == errNoGreeting {
		err = nil
	}
	return r, err
}

// nearer is for a way that goes beyond this machine's own networks. It asks the
// other machine for an address on one of them, and gives that way if there is one.
func (k *keeper) nearer(ctx context.Context, via route) route {
	local := localNetworks()
	if onNetworks(local, via.host) {
		return via
	}
	ctx, cancel := context.WithTimeout(ctx, dialTime)
	defer cancel()
	near := slices.DeleteFunc(learn(ctx, k.m, via.host), func(h string) bool { return k.failed[h] || !onNetworks(local, h) })
	if len(near) > 0 {
		if r, err := pickRoute(ctx, k.m.Port, near, true); err == nil {
			return r
		}
	}
	return via
}

// mountOnce mounts the folder and returns when the mount has ended. The result
// is nil if it was ever up, so that a mount which just ended is tried again soon.
func (k *keeper) mountOnce(ctx context.Context, host string) error {
	k.ops.release(k.dir) // what a crash left behind
	if err := os.MkdirAll(k.dir, 0o700); err != nil {
		return err
	}
	stop, cancel := context.WithCancel(ctx)
	defer cancel()
	c := k.ops.command(stop, sshfsArgs(k.m, host, k.dir))
	out := &said{name: k.m.Name}
	c.Stderr = out
	if err := c.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return trouble{stProblem, "sshfs, which makes the mounts, is not installed.", "Install it: on Linux with your package manager, on macOS macFUSE and sshfs."}
		}
		return err
	}
	done := make(chan struct{})
	go func() { c.Wait(); close(done) }()
	was := k.watch(stop, cancel, done, host)
	k.ops.release(k.dir)
	if was || ctx.Err() != nil {
		return nil
	}
	out.mu.Lock()
	defer out.mu.Unlock()
	return mountFailed(k.m, host, out.all)
}

// answers says whether the mount answers. It never waits longer than lookEvery,
// since a hung mount blocks every plain look at it, and it returns at once when
// the mount has ended.
func (k *keeper) answers(done <-chan struct{}) bool {
	ch := make(chan bool, 1)
	go func() { ch <- k.ops.alive(k.dir) }()
	select {
	case ok := <-ch:
		return ok
	case <-done:
	case <-time.After(lookEvery):
	}
	return false
}

// watch follows a mount until it ends and reports whether it was ever up. A
// mount that stays silent is taken down, since a dead one hangs whatever looks
// at it.
func (k *keeper) watch(ctx context.Context, stop func(), done <-chan struct{}, host string) (up bool) {
	for end := time.Now().Add(mountTime); time.Now().Before(end); {
		if up = k.answers(done); up {
			break
		}
		select {
		case <-done:
			return false
		case <-ctx.Done():
			<-done
			return false
		case <-time.After(300 * time.Millisecond):
		}
	}
	if !up {
		stop()
		<-done
		return false
	}
	clear(k.failed)
	logf("%s: connected through %s, its files are in %s", k.m.Name, host, k.dir)
	learning := make(chan struct{})
	defer close(learning)
	go k.m.keepLearning(learning, host)
	for last := time.Now(); ; {
		select {
		case <-done:
			return true
		case <-ctx.Done():
			<-done
			return true
		case <-time.After(lookEvery):
		}
		if k.answers(done) {
			last = time.Now()
		} else if time.Since(last) >= hungAfter {
			logf("%s: no answer for %s, taking the mount down until the server is back", k.m.Name, hungAfter)
			stop()
			<-done
			return true
		}
	}
}
