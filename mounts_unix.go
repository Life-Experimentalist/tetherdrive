//go:build !windows

package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"syscall"
	"time"
)

// mountFolder is where the machines are mounted, each in a folder of its name.
const mountFolder = "Tetherdrive"

// localNetworks gives the networks of the Wi-Fi and Ethernet adapters that are
// up. A test puts its own in.
var localNetworks = func() (nets []netip.Prefix) {
	all, _ := net.Interfaces()
	for _, i := range all {
		addrs, _ := i.Addrs()
		nets = append(nets, ownNetworks(i.Flags, addrs)...)
	}
	return nets
}

// runMounts mounts every machine that is switched on in the foreground, keeps
// them mounted, and unmounts them when it is stopped.
func runMounts() error {
	file, _, err := paths()
	if err != nil {
		return err
	}
	c, err := loadConfig(file)
	if err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	if !slices.ContainsFunc(c.Machines, func(m Machine) bool { return !m.Off }) {
		return fmt.Errorf("no machine is switched on in %s", file)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() { <-ctx.Done(); stop() }() // a second signal ends the program at once
	mountAll(ctx, c, filepath.Join(home, mountFolder), mountOps{command, alive, release})
	return nil
}

// command runs sshfs. When ctx ends it is asked to unmount and stop, and is
// killed if it has not within a few seconds.
func command(ctx context.Context, args []string) *exec.Cmd {
	c := exec.CommandContext(ctx, "sshfs", args...)
	c.Cancel = func() error { return c.Process.Signal(syscall.SIGTERM) }
	c.WaitDelay = 5 * time.Second
	return c
}

// alive says whether dir is a mount and its server answers. It asks for the
// free space, which sshfs does not answer from memory. It blocks when the mount
// hangs, so it is never called without a time limit.
func alive(dir string) bool {
	var in, out syscall.Stat_t
	if syscall.Stat(dir, &in) != nil || syscall.Stat(filepath.Dir(dir), &out) != nil || in.Dev == out.Dev {
		return false // nothing is mounted there
	}
	var free syscall.Statfs_t
	return syscall.Statfs(dir, &free) == nil
}

// release detaches a mount that is stale or hung, which a plain unmount refuses
// while something still waits on it. It does nothing where nothing is mounted.
func release(dir string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if runtime.GOOS == "darwin" {
		exec.CommandContext(ctx, "umount", "-f", dir).Run()
	} else if err := exec.CommandContext(ctx, "fusermount3", "-u", "-z", dir).Run(); errors.Is(err, exec.ErrNotFound) {
		exec.CommandContext(ctx, "fusermount", "-u", "-z", dir).Run()
	}
}
