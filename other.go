//go:build !windows

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"
)

func hideWindow(*exec.Cmd) {}

func runTray() error {
	return errors.New("there is no tray icon here; \"tetherdrive mount\" mounts the folders and \"tetherdrive mcp\" serves agents")
}

func servePlaceholder(string, string, io.Reader, io.Writer) error {
	return errors.New("drives need Windows")
}

func logf(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, a...))
}
