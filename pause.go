package main

// "Disconnect all" is remembered in a file of its own, so that a restart does
// not bring the drives back. The settings stay as the person wrote them.

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// pause says whether every drive is disconnected, and until when. A zero time
// means until the person reconnects.
type pause struct {
	on    bool
	until time.Time
}

func pauseFile(stateDir string) string { return filepath.Join(stateDir, "disconnected") }

func readPause(stateDir string) pause {
	b, err := os.ReadFile(pauseFile(stateDir))
	if os.IsNotExist(err) {
		return pause{}
	}
	if err != nil {
		return pause{on: true} // in doubt, stay disconnected
	}
	until, _ := time.Parse(time.RFC3339, strings.TrimSpace(string(b)))
	return pause{true, until}
}

func writePause(stateDir string, p pause) error {
	if !p.on {
		if err := os.Remove(pauseFile(stateDir)); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	s := ""
	if !p.until.IsZero() {
		s = p.until.Format(time.RFC3339)
	}
	return os.WriteFile(pauseFile(stateDir), []byte(s), 0o600)
}

// over says whether the time to reconnect has come.
func (p pause) over(now time.Time) bool { return p.on && !p.until.IsZero() && !now.Before(p.until) }
