package main

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// The tray starts its own program for the placeholder, which is the test here.
func TestMain(m *testing.M) {
	if len(os.Args) == 4 && os.Args[1] == "placeholder" {
		if err := servePlaceholder(os.Args[2], os.Args[3], os.Stdin, os.Stdout); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestPlaceholder(t *testing.T) {
	letter := ""
	for c := 'P'; c <= 'Z'; c++ {
		if !letterTaken(string(c)) {
			letter = string(c)
			break
		}
	}
	d := newDrive(Machine{Name: "Test box", DriveLetter: letter}, "", func() {})
	d.lose(trouble{stAway, "Test box doesn't answer.", "Wait."})
	if !d.held() {
		t.Skip("WinFsp is not installed")
	}
	defer d.leave()
	root := d.root()
	name := make([]uint16, 64)
	if err := windows.GetVolumeInformation(u16(root), &name[0], 64, nil, nil, nil, nil, 0); err != nil || windows.UTF16ToString(name) != "Test box (disconnected)" {
		t.Errorf("name %q, %v", windows.UTF16ToString(name), err)
	}
	note := root + "Test box is disconnected.txt"
	if b, err := os.ReadFile(note); err != nil || !strings.Contains(string(b), "doesn't answer") {
		t.Errorf("note %q, %v", b, err)
	}
	if _, err := os.Stat(root + `work\deep\a.txt`); !errors.Is(err, windows.ERROR_HOST_UNREACHABLE) {
		t.Errorf("a path on the machine gave %v", err)
	}
	for what, err := range map[string]error{
		"new file":  os.WriteFile(root+"a.txt", []byte("x"), 0o600),
		"overwrite": os.WriteFile(note, []byte("x"), 0o600),
		"folder":    os.Mkdir(root+"b", 0o700),
		"rename":    os.Rename(note, root+"c.txt"),
	} {
		if err == nil {
			t.Errorf("%s was accepted, so it would be lost", what)
		}
	}
	d.leave()
	if letterTaken(letter) {
		t.Error("the letter is still in use")
	}
}

func TestMountedDriveHasItsName(t *testing.T) {
	args := mountArgs(Machine{Name: "My box", Host: "h", Port: 22, DriveLetter: "X"}, "h", "k")
	if !slices.Contains(args, "volname=My box") {
		t.Error(args)
	}
}
