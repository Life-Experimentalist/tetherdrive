package main

import (
	"os"
	"path/filepath"
	"strings"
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
	d := newDrive(m, "", func() {})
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

func (d *drive) is(state int) bool { return d.status().state == state }

func TestDriveConnectsStopsAndComesBack(t *testing.T) {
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
	d.stop()
	if letterTaken(m.DriveLetter) {
		t.Error("the letter is still in use after the stop")
	}
	d = startDrive(t, m)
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
	waitFor(t, "the note", func() bool { return d.is(stProblem) })
	if now := d.status(); !strings.HasPrefix(now.what, m.DriveLetter+": is already used") {
		t.Error(now)
	}
}

func TestWrongKeyAndFolderAreNamed(t *testing.T) {
	m := testMachine(t)
	m.Folder = "/no/such/folder"
	d := startDrive(t, m)
	waitFor(t, "a word on the folder", func() bool { return strings.Contains(d.status().what, "/no/such/folder") })
	d.stop()
	m = testMachine(t)
	m.KeyFile = "C:/no/such/key"
	d = startDrive(t, m)
	waitFor(t, "a word on the key", func() bool { return strings.Contains(d.status().what, "key file") })
}

func TestMountFailed(t *testing.T) {
	m := Machine{Name: "Box", Host: "h", User: "me", Folder: "/data"}
	for out, want := range map[string]trouble{
		"me@h: Permission denied (publickey).\r\nread: Connection reset by peer":                {state: stProblem, what: "refused the sign-in as me"},
		"no such identity: /k: No such file or directory\nme@h: Permission denied (publickey).": {state: stProblem, what: "key file"},
		"WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!":                                      {state: stProblem, what: "same computer"},
		"h:/data: No such file or directory":                                                    {state: stProblem, what: "/data can't be opened"},
		"Connection to h port 22 timed out\nread: Connection reset by peer":                     {state: stAway, what: "broke off"},
		"": {state: stAway, what: "broke off"},
	} {
		if got := mountFailed(m, "h", out); got.state != want.state || !strings.Contains(got.what, want.what) || got.fix == "" {
			t.Errorf("%q gave %+v", out, got)
		}
	}
}

func TestColour(t *testing.T) {
	at := func(states ...int) (ds []*drive) {
		for _, s := range states {
			ds = append(ds, &drive{now: trouble{state: s}})
		}
		return ds
	}
	for _, x := range []struct {
		drives []*drive
		want   int
	}{
		{nil, grey},
		{at(stConnected), green},
		{at(stAway, stConnected), amber},
		{at(stConnected, stSilent), amber},
		{at(stProblem, stConnected), red},
		{at(stProblem, stAway), red},
	} {
		if got := colour(x.drives, false); got != x.want {
			t.Errorf("got %d, want %d", got, x.want)
		}
	}
}
