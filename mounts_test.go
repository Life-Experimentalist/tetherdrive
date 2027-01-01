package main

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The mount program of these tests is this test program, started to run the
// next test, which acts as sshfs does.
func TestFakeSshfs(t *testing.T) {
	switch os.Getenv("TETHERDRIVE_FAKE_SSHFS") {
	case "stay":
		time.Sleep(time.Minute)
	case "deny":
		fmt.Fprintln(os.Stderr, "me@h: Permission denied (publickey).")
		os.Exit(1)
	}
}

// fakeOps gives operations whose sshfs behaves as mode says, and counts what is
// asked of them.
type fakeOps struct {
	mountOps
	starts, looks, releases atomic.Int32
	args                    atomic.Value
}

func newFakeOps(mode string) *fakeOps {
	f := &fakeOps{}
	f.command = func(ctx context.Context, args []string) *exec.Cmd {
		f.starts.Add(1)
		f.args.Store(args)
		c := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestFakeSshfs$")
		c.Env = append(os.Environ(), "TETHERDRIVE_FAKE_SSHFS="+mode)
		return c
	}
	f.alive = func(string) bool { f.looks.Add(1); return true }
	f.release = func(string) { f.releases.Add(1) }
	return f
}

// hurry makes the waits short for one test.
func hurry(t *testing.T) {
	was := [5]time.Duration{firstWait, awayWait, longWait, lookEvery, hungAfter}
	t.Cleanup(func() { firstWait, awayWait, longWait, lookEvery, hungAfter = was[0], was[1], was[2], was[3], was[4] })
	firstWait, awayWait, longWait, lookEvery, hungAfter = 50*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond, 50*time.Millisecond, 300*time.Millisecond
}

// quiet keeps the tests from starting ssh and from touching the real addresses.
func quiet(t *testing.T) {
	wasAsk, wasFile := askAddresses, learnedFile
	t.Cleanup(func() { askAddresses, learnedFile = wasAsk, wasFile })
	askAddresses = func(context.Context, Machine, string) ([]string, error) { return nil, fmt.Errorf("no ssh here") }
	file := filepath.Join(t.TempDir(), "addresses.json")
	learnedFile = func() string { return file }
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("it did not happen in time:", what)
		}
	}
}

func serverOn(t *testing.T) Machine {
	l := listen(t, "127.0.0.1:0", "SSH-2.0-x\r\n")
	return Machine{Name: "Box", Host: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, User: "me", Folder: "/data"}
}

func TestSshfsArgs(t *testing.T) {
	m := Machine{Name: "Box", Host: "box.example", Port: 2222, User: "me", Folder: "/data"}
	got := strings.Join(sshfsArgs(m, "box.example", "/mnt/Box"), " ")
	want := "me@box.example:/data /mnt/Box -o BatchMode=yes -o StrictHostKeyChecking=accept-new -o idmap=user " +
		"-o ServerAliveInterval=15 -o ServerAliveCountMax=3 -o port=2222 -f"
	if got != want {
		t.Errorf("plain:\n%s", got)
	}

	m.ReadOnly, m.SFTPServer, m.KeyFile, m.Options = true, "/usr/lib/openssh/sftp-server", "/home/me/my keys/id", []string{"compression=yes"}
	got = strings.Join(sshfsArgs(m, "fd00::5", "/mnt/Box"), " ")
	for _, part := range []string{
		"me@[fd00::5]:/data", "-o StrictHostKeyChecking=yes", "-o HostKeyAlias=[box.example]:2222",
		`-o IdentityFile="/home/me/my keys/id"`, "-o ro", "-o sftp_server=/usr/lib/openssh/sftp-server -R", "-o compression=yes -f",
	} {
		if !strings.Contains(got, part) {
			t.Errorf("%q is not in %s", part, got)
		}
	}
	if strings.Index(got, "sftp_server") > strings.Index(got, "compression") {
		t.Error("the machine's own options must come last, to win")
	}
}

func TestOwnNetworks(t *testing.T) {
	addr := func(s string) net.Addr {
		p := netip.MustParsePrefix(s)
		return &net.IPNet{IP: p.Addr().AsSlice(), Mask: net.CIDRMask(p.Bits(), p.Addr().BitLen())}
	}
	addrs := []net.Addr{addr("192.168.5.20/24"), addr("169.254.3.4/16"), addr("fe80::1/64"), addr("10.0.0.7/32"), addr("fd00::7/64")}
	wired := net.FlagUp | net.FlagBroadcast | net.FlagMulticast
	if got, want := ownNetworks(wired, addrs), []netip.Prefix{netip.MustParsePrefix("192.168.5.0/24"), netip.MustParsePrefix("fd00::/64")}; !slices.Equal(got, want) {
		t.Errorf("wired: %v", got)
	}
	for name, flags := range map[string]net.Flags{
		"a VPN":    net.FlagUp | net.FlagPointToPoint | net.FlagMulticast,
		"loopback": net.FlagUp | net.FlagLoopback,
		"down":     net.FlagBroadcast,
	} {
		if got := ownNetworks(flags, addrs); got != nil {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestTryOrder(t *testing.T) {
	quiet(t)
	m := Machine{Host: "a.example", OtherHosts: []string{"b.example", "c.example"}}
	failed := map[string]bool{"a.example": true}
	strange := map[string]time.Time{"c.example": time.Now()}
	if got, want := tryOrder(m, failed, strange), []string{"b.example", "a.example"}; !slices.Equal(got, want) {
		t.Errorf("%v", got)
	}
	strange["c.example"] = time.Now().Add(-longWait - time.Second) // forgiven
	if got, want := tryOrder(m, failed, strange), []string{"b.example", "c.example", "a.example"}; !slices.Equal(got, want) || len(strange) != 0 {
		t.Errorf("%v", got)
	}
}

func TestMountsEveryMachineThatIsOn(t *testing.T) {
	hurry(t)
	quiet(t)
	m := serverOn(t)
	off := Machine{Name: "Away", Host: "127.0.0.1", Port: m.Port, User: "me", Folder: "/", Off: true}
	root := t.TempDir()
	f := newFakeOps("stay")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ended := make(chan struct{})
	go func() { mountAll(ctx, Config{Machines: []Machine{m, off}}, root, f.mountOps); close(ended) }()

	eventually(t, "the mount is watched", func() bool { return f.looks.Load() >= 3 })
	args := f.args.Load().([]string)
	if args[0] != "me@127.0.0.1:/data" || args[1] != filepath.Join(root, "Box") {
		t.Errorf("sshfs was given %v", args)
	}
	if st := f.starts.Load(); st != 1 {
		t.Errorf("%d mounts, and the machine that is off must have none", st)
	}
	if _, err := os.Stat(filepath.Join(root, "Away")); err == nil {
		t.Error("a folder was made for the machine that is off")
	}
	cancel()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("it did not stop")
	}
	if f.releases.Load() < 2 {
		t.Error("the folder was not let go of after the mount")
	}
}

func TestHungMountIsTakenDownAndMountedAgain(t *testing.T) {
	hurry(t)
	quiet(t)
	m := serverOn(t)
	f := newFakeOps("stay")
	quit := make(chan struct{})
	t.Cleanup(func() { close(quit) })
	f.alive = func(string) bool {
		f.looks.Add(1)
		if f.starts.Load() == 1 && f.looks.Load() > 3 {
			<-quit // the server has stopped answering, and a look at the mount hangs with it
		}
		return true
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ended := make(chan struct{})
	go func() { mountAll(ctx, Config{Machines: []Machine{m}}, t.TempDir(), f.mountOps); close(ended) }()

	eventually(t, "a second mount", func() bool { return f.starts.Load() >= 2 })
	cancel()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		t.Fatal("it did not stop")
	}
}

func TestMountFailureIsPutInWords(t *testing.T) {
	hurry(t)
	quiet(t)
	k := &keeper{m: serverOn(t), dir: filepath.Join(t.TempDir(), "Box")}
	k.ops = newFakeOps("deny").mountOps
	k.ops.alive = func(string) bool { return false }
	err := k.mountOnce(t.Context(), k.m.Host)
	if t1, ok := err.(trouble); !ok || t1.state != stProblem || !strings.Contains(t1.what, "refused the sign-in as me") {
		t.Errorf("%v", err)
	}

	k.ops.command = func(ctx context.Context, args []string) *exec.Cmd {
		return exec.CommandContext(ctx, "no-such-sshfs-program")
	}
	if err := k.mountOnce(t.Context(), k.m.Host); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Errorf("%v", err)
	}
}
