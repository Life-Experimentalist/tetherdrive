package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// These tests need a real server. TETHERDRIVE_TEST_CONFIG names a settings file
// whose first machine has a free drive letter and a folder that may be written.
func testMachine(t *testing.T) Machine {
	file := os.Getenv("TETHERDRIVE_TEST_CONFIG")
	if file == "" {
		t.Skip("TETHERDRIVE_TEST_CONFIG is not set")
	}
	c, err := loadConfig(file)
	if err != nil {
		t.Fatal(err)
	}
	return c.Machines[0]
}

func startDrive(t *testing.T, m Machine) *drive {
	dir := t.TempDir()
	logPath = filepath.Join(dir, "log")
	d := newDrive(m, "", dir, func() {})
	go d.run()
	t.Cleanup(func() {
		d.stop()
		b, _ := os.ReadFile(logPath)
		t.Logf("%s", b)
	})
	return d
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(45 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("waited too long for: " + what)
}

func (d *drive) is(state int) bool { s, _, _ := d.status(); return s == state }

func TestDriveConnectsEjectsAndComesBack(t *testing.T) {
	m := testMachine(t)
	m.ReadOnly = false
	d := startDrive(t, m)
	waitFor(t, "connected", func() bool { return d.is(stConnected) })
	f := filepath.Join(d.root(), "tetherdrive-test.txt")
	if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(f); err != nil || string(b) != "x" {
		t.Fatal(string(b), err)
	}
	if err := os.Remove(f); err != nil {
		t.Fatal(err)
	}
	d.eject()
	waitFor(t, "the letter to be free", func() bool { return d.is(stOff) && !letterTaken(m.DriveLetter) })
	if again := newDrive(m, "", filepath.Dir(d.stateFile), nil); !again.ejected {
		t.Error("the eject was forgotten")
	}
	d.connect()
	waitFor(t, "connected again", func() bool { return d.is(stConnected) })
}

func TestReadOnlyDriveRefusesWrites(t *testing.T) {
	m := testMachine(t)
	m.ReadOnly = true
	d := startDrive(t, m)
	waitFor(t, "connected", func() bool { return d.is(stConnected) })
	if err := os.WriteFile(filepath.Join(d.root(), "no.txt"), []byte("x"), 0o600); err == nil {
		t.Error("a read only drive took a write")
	}
}

func TestLetterInUseIsLeftAlone(t *testing.T) {
	m := testMachine(t)
	m.DriveLetter = os.Getenv("SystemDrive")[:1]
	d := startDrive(t, m)
	waitFor(t, "the note", func() bool { _, note, _ := d.status(); return note != "" })
	if s, note, _ := d.status(); s == stConnected || note != "drive "+m.DriveLetter+": is in use by something else" {
		t.Error(s, note)
	}
}
