package main

import (
	"os"
	"testing"
	"time"
)

func TestPauseIsRemembered(t *testing.T) {
	dir, now := t.TempDir(), time.Now().Truncate(time.Second)
	if readPause(dir).on {
		t.Fatal("paused with no file")
	}
	for _, p := range []pause{{on: true}, {on: true, until: now.Add(time.Hour)}} {
		if err := writePause(dir, p); err != nil {
			t.Fatal(err)
		}
		got := readPause(dir)
		if !got.on || !got.until.Equal(p.until) {
			t.Errorf("wrote %v, read %v", p, got)
		}
		if got.over(now) {
			t.Errorf("%v is over already", got)
		}
		if got.over(now.Add(2*time.Hour)) == p.until.IsZero() {
			t.Errorf("%v two hours on", got)
		}
	}
	if err := writePause(dir, pause{}); err != nil || readPause(dir).on {
		t.Errorf("not reconnected: %v", err)
	}
}

func TestUnreadablePauseStaysDisconnected(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(pauseFile(dir), 0o700); err != nil { // can't be read as a file
		t.Fatal(err)
	}
	if !readPause(dir).on {
		t.Error("reconnected although the file could not be read")
	}
}

func TestNothingIsMountedWhileDisconnected(t *testing.T) {
	tr := &tray{pause: pause{on: true}}
	tr.apply(Config{Machines: []Machine{{Name: "a", Host: "a.invalid", DriveLetter: "Q"}}}, "")
	if len(tr.drives) != 0 {
		t.Errorf("drives: %d", len(tr.drives))
	}
}
