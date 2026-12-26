package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestParseConfig(t *testing.T) {
	c, err := parseConfig([]byte(`{"machines":[{"name":"A","host":"box.example","user":"me","drive_letter":"r:"},{"name":"B","host":"192.0.2.7","user":"me"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	m := c.Machines[0]
	if m.DriveLetter != "R" || m.Port != 22 || m.Folder != "/" || m.SFTPServer != defaultSFTPServer || m.Agents.Enabled {
		t.Errorf("wrong defaults: %+v", m)
	}
	for bad, why := range map[string]string{
		`{"name":"A","host":"-oProxyCommand=x","user":"me"}`:                                                            "host",
		`{"name":"A","host":"h","user":"-x"}`:                                                                           "user",
		`{"name":"A","host":"h","user":"me","sftp_server":"/bin/sh -c x"}`:                                              "sftp_server",
		`{"name":"A","host":"h","user":"me","drive_letter":"C"}`:                                                        "D to Z",
		`{"name":"A","host":"h","user":"me","folder":"home"}`:                                                           "start with /",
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
		{"name":"A","host":"h","user":"me","folder":"/a","drive_letter":"T","read_only":true,"agents":{"enabled":true,"folders":["/a"]}},
		{"name":"B","off":true,"host":"h","user":"you","folder":"/b","drive_letter":"T"}]}`)
	before, err := loadConfig(f)
	if err != nil {
		t.Fatal("a machine that is off may share a letter:", err)
	}
	text, _ := os.ReadFile(f)
	if err := switchMachine(f, dir, "B", true); err == nil || !strings.Contains(err.Error(), "A and B") {
		t.Error("two machines got one letter:", err)
	}
	if err := changeMachine(f, "C", func(*Machine) {}); err == nil {
		t.Error("changed a machine that is not there")
	}
	if now, _ := os.ReadFile(f); string(now) != string(text) {
		t.Error("a refused change was written")
	}
	os.WriteFile(ejectedFile(dir, "B"), nil, 0o600)
	if err := switchMachine(f, dir, "A", false); err != nil {
		t.Fatal(err)
	}
	if err := switchMachine(f, dir, "b", true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ejectedFile(dir, "B")); err == nil {
		t.Error("switched on, but still ejected")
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
	if err := switchMachine(f, dir, "A", false); err == nil {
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
