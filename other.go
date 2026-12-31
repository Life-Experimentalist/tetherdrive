//go:build !windows

package main

import (
	"errors"
	"io"
	"os/exec"
)

func hideWindow(*exec.Cmd) {}

func runTray() error {
	return errors.New("the tray icon and drives need Windows; \"tetherdrive mcp\" works here")
}

func servePlaceholder(string, string, io.Reader, io.Writer) error {
	return errors.New("drives need Windows")
}
