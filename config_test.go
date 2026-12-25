package main

import (
	"path/filepath"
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

func TestFirstRunWritesAnEmptyConfig(t *testing.T) {
	f := filepath.Join(t.TempDir(), "sub", "config.json")
	for range 2 {
		if c, err := loadConfig(f); err != nil || len(c.Machines) != 0 {
			t.Fatalf("%+v, %v", c, err)
		}
	}
}
