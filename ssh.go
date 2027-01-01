package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/pkg/sftp"
)

// sshArgs builds the command for an agent's connection. Nothing an agent sends
// is ever part of it. Read only is enforced by the server itself through -R.
func sshArgs(m Machine, host string) []string {
	remote := m.SFTPServer
	if m.ReadOnly || !m.Agents.Write {
		remote += " -R"
	}
	return sshTo(m, host, remote)
}

// sshTo builds the command that runs remote on the machine through host.
func sshTo(m Machine, host, remote string) []string {
	a := []string{
		"-T", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=10",
		"-o", "ServerAliveInterval=10", "-o", "ServerAliveCountMax=2", "-o", "ForwardAgent=no", "-o", "ClearAllForwardings=yes",
		"-p", fmt.Sprint(m.Port), "-l", m.User,
	}
	if m.KeyFile != "" {
		a = append(a, "-i", m.KeyFile)
	}
	if alias := m.keyAlias(host); alias != "" {
		a = append(a, "-o", "HostKeyAlias="+alias)
	}
	return append(a, "--", host, remote)
}

func sshProgram() string {
	if runtime.GOOS == "windows" {
		if p := filepath.Join(os.Getenv("SystemRoot"), "System32", "OpenSSH", "ssh.exe"); fileExists(p) {
			return p
		}
	}
	return "ssh"
}

func fileExists(p string) bool { st, err := os.Stat(p); return err == nil && !st.IsDir() }

func dialSSH(ctx context.Context, m Machine) (*session, error) {
	if len(m.hosts()) == 1 {
		return startSFTP(ctx, exec.Command(sshProgram(), sshArgs(m, m.Host)...))
	}
	var failed routeErrors
	for left := m.hosts(); len(left) > 0; {
		look, cancel := context.WithTimeout(ctx, dialTime)
		r, err := pickRoute(look, m.Port, left, true)
		cancel()
		if err != nil && err != errNoGreeting {
			var none routeErrors
			errors.As(err, &none)
			return nil, append(failed, none...)
		}
		s, err := startSFTP(ctx, exec.Command(sshProgram(), sshArgs(m, r.host)...))
		if err == nil {
			return s, nil
		}
		failed = append(failed, routeError{r.host, err})
		left = slices.DeleteFunc(left, func(h string) bool { return h == r.host })
	}
	return nil, failed
}

// startSFTP runs a command that speaks SFTP on its input and output.
func startSFTP(ctx context.Context, c *exec.Cmd) (*session, error) {
	hideWindow(c)
	var said bytes.Buffer
	c.Stderr = &said
	in, err := c.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := c.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := c.Start(); err != nil {
		return nil, err
	}
	var once sync.Once
	end := func() { once.Do(func() { in.Close(); c.Process.Kill(); c.Wait() }) }
	stop := context.AfterFunc(ctx, func() { c.Process.Kill() })
	cl, err := sftp.NewClientPipe(out, in)
	stop()
	if err != nil {
		end() // also waits, so the text below is complete
		if t := strings.TrimSpace(said.String()); t != "" {
			return nil, errors.New(t)
		}
		return nil, err
	}
	return &session{Client: cl, close: end}, nil
}
