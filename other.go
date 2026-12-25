//go:build !windows

package main

import (
	"errors"
	"os/exec"
)

func hideWindow(*exec.Cmd) {}

func runTray() error {
	return errors.New("the tray icon and drives need Windows; \"tetherdrive mcp\" works here")
}
