package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseConfig(t *testing.T) {
	c, err := parseConfig([]byte(`{"machines":[{"name":"A","host":"box.example","user":"me","drive_letter":"r:","other_hosts":[]},{"name":"B","host":"192.0.2.7","user":"me"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	m := c.Machines[0]
	if m.DriveLetter != "R" || m.Port != 22 || m.Folder != "/" || m.SFTPServer != defaultSFTPServer || m.Agents.Enabled || m.OtherHosts != nil {
		t.Errorf("wrong defaults: %+v", m)
	}
	for bad, why := range map[string]string{
		`{"name":"A","host":"-oProxyCommand=x","user":"me"}`:                                                            "host",
		`{"name":"A","host":"h","user":"-x"}`:                                                                           "user",
		`{"name":"A","host":"h","user":"me","sftp_server":"/bin/sh -c x"}`:                                              "sftp_server",
		`{"name":"A","host":"h","user":"me","drive_letter":"C"}`:                                                        "D to Z",
		`{"name":"A","host":"h","user":"me","folder":"home"}`:                                                           "start with /",
		`{"name":"A","host":"h","user":"me","other_hosts":["-x"]}`:                                                      "not a valid address",
		`{"name":"A","host":"h","user":"me","other_hosts":["i","i"]}`:                                                   "there twice",
		`{"name":"A","host":"h","user":"me","other_hosts":["h"]}`:                                                       "there twice",
		`{"name":"A","host":"h","user":"me","readonly":true}`:                                                           "unknown field",
		`{"name":"A","host":"h","user":"me","agents":{"folders":["x"]}}`:                                                "agent folder",
		`{"name":"A","host":"h","user":"me"},{"name":"a","host":"h","user":"me"}`:                                       "two machines are called",
		`{"name":"A","host":"h","user":"me","drive_letter":"R"},{"name":"B","host":"h","user":"me","drive_letter":"r"}`: "two machines want",
	} {
		if _, err := parseConfig([]byte(`{"machines":[` + bad + `]}`)); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v, want %q", bad, err, why)
		}
	}
}

func TestChangeMachine(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "config.json")
	write := func(s string) {
		if err := os.WriteFile(f, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"sshfs_win_path":"C:/a&b/sshfs-win.exe","machines":[
		{"name":"A","host":"h","user":"me","other_hosts":["192.0.2.7"],"folder":"/a","drive_letter":"T","read_only":true,"agents":{"enabled":true,"folders":["/a"]}},
		{"name":"B","off":true,"host":"h","user":"you","folder":"/b","drive_letter":"T"}]}`)
	before, err := loadConfig(f)
	if err != nil {
		t.Fatal("a machine that is off may share a letter:", err)
	}
	text, _ := os.ReadFile(f)
	if err := switchMachine(f, "B", true); err == nil || !strings.Contains(err.Error(), "A and B") {
		t.Error("two machines got one letter:", err)
	}
	if err := changeMachine(f, "C", func(*Machine) {}); err == nil {
		t.Error("changed a machine that is not there")
	}
	if now, _ := os.ReadFile(f); string(now) != string(text) {
		t.Error("a refused change was written")
	}
	if err := switchMachine(f, "A", false); err != nil {
		t.Fatal(err)
	}
	if err := switchMachine(f, "b", true); err != nil {
		t.Fatal(err)
	}
	if err := changeMachine(f, "B", func(m *Machine) { m.DriveLetter = "U" }); err != nil {
		t.Fatal(err)
	}
	want := before
	want.Machines[0].Off, want.Machines[1].Off, want.Machines[1].DriveLetter = true, false, "U"
	if now, err := loadConfig(f); err != nil || !reflect.DeepEqual(now, want) {
		t.Errorf("%+v, %v, want %+v", now, err, want)
	}
	write(`{"machines":[{"name":"A","hosst":"h"}]}`)
	if err := switchMachine(f, "A", false); err == nil {
		t.Error("wrote over a file with a mistake")
	}
}

func TestFirstRunWritesAnEmptyConfig(t *testing.T) {
	f := filepath.Join(t.TempDir(), "sub", "config.json")
	for range 2 {
		if c, err := loadConfig(f); err != nil || len(c.Machines) != 0 {
			t.Fatalf("%+v, %v", c, err)
		}
	}
}

func TestSwapMachines(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "config.json")
	const text = `{"machines": [
		{"name": "one", "host": "192.0.2.1", "user": "a", "folder": "/a", "drive_letter": "Y"},
		{"name": "two", "off": true, "host": "192.0.2.1", "user": "b", "folder": "/b", "drive_letter": "Y"}
	]}`
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := loadConfig(file)
	if err != nil {
		t.Fatal(err)
	}
	if h := letterHolder(c, c.Machines[1]); h.Name != "one" {
		t.Fatalf("Y is held by %q", h.Name)
	}
	if err := switchMachine(file, "two", true); err == nil {
		t.Fatal("two machines share a letter")
	}
	if err := swapMachines(file, "one", "two"); err != nil {
		t.Fatal(err)
	}
	if c, err = loadConfig(file); err != nil || !c.Machines[0].Off || c.Machines[1].Off {
		t.Fatalf("after the swap: %+v, %v", c.Machines, err)
	}
}

func TestSaveAndRemoveMachine(t *testing.T) {
	file := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(file, []byte(`{"machines":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	m := Machine{Name: "Box", Host: "box.local", User: "me", DriveLetter: "T"}
	if err := saveMachine(file, "", Machine{}, m); err != nil {
		t.Fatal(err)
	}
	was := m
	m.Name, m.User = "Tower", "you"
	if err := saveMachine(file, "box", was, m); err != nil {
		t.Fatal(err)
	}
	c, err := loadConfig(file)
	if err != nil || len(c.Machines) != 1 || c.Machines[0].Name != "Tower" || c.Machines[0].User != "you" {
		t.Fatalf("after saving: %+v, %v", c.Machines, err)
	}
	if saveMachine(file, "Box", was, m) == nil || removeMachine(file, "Box") == nil {
		t.Fatal("a machine that is not there was changed")
	}
	if saveMachine(file, "", Machine{}, m) == nil {
		t.Fatal("two machines of one name were saved")
	}
	if saveMachine(file, "Tower", was, was) == nil {
		t.Fatal("a change made meanwhile was undone")
	}
	if err := removeMachine(file, "tower"); err != nil {
		t.Fatal(err)
	}
	if c, _ = loadConfig(file); len(c.Machines) != 0 {
		t.Fatalf("still there: %+v", c.Machines)
	}
}
