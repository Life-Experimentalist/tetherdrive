package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// Machine is one server. With a drive letter it becomes a Windows drive; with
// Agents.Enabled it can be read through the MCP mode. Neither needs the other.
type Machine struct {
	Name        string   `json:"name"`
	Host        string   `json:"host"`
	Port        int      `json:"port,omitempty"`
	User        string   `json:"user"`
	KeyFile     string   `json:"key_file,omitempty"`
	Folder      string   `json:"folder"`
	DriveLetter string   `json:"drive_letter,omitempty"`
	ReadOnly    bool     `json:"read_only,omitempty"`
	SFTPServer  string   `json:"sftp_server,omitempty"`
	Options     []string `json:"options,omitempty"` // extra sshfs options
	Agents      Agents   `json:"agents"`
}

// Agents says what the MCP mode may do on a machine. The zero value is "nothing".
type Agents struct {
	Enabled bool     `json:"enabled"`
	Folders []string `json:"folders"`
	Write   bool     `json:"write"`
}

type Config struct {
	SSHFSWin string    `json:"sshfs_win_path,omitempty"`
	Machines []Machine `json:"machines"`
}

const defaultSFTPServer = "/usr/lib/openssh/sftp-server"

// These values end up on an ssh command line, so none may start with a dash or
// carry a space or a shell character.
var (
	nameRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _-]{0,30}$`)
	hostRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]*$`)
	userRe   = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)
	serverRe = regexp.MustCompile(`^/[A-Za-z0-9._/+-]+$`)
	letterRe = regexp.MustCompile(`^[D-Z]$`)
)

func parseConfig(b []byte) (Config, error) {
	var c Config
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields() // a misspelt "read_only" must not pass as "writable"
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("settings file: %w", err)
	}
	names, letters := map[string]bool{}, map[string]bool{}
	for i := range c.Machines {
		m := &c.Machines[i]
		if m.Port == 0 {
			m.Port = 22
		}
		if m.SFTPServer == "" {
			m.SFTPServer = defaultSFTPServer
		}
		if m.Folder == "" {
			m.Folder = "/"
		}
		m.DriveLetter = strings.TrimSuffix(strings.ToUpper(m.DriveLetter), ":")
		key := strings.ToLower(m.Name)
		switch {
		case !nameRe.MatchString(m.Name):
			return c, fmt.Errorf("machine %d: the name needs letters, digits, spaces, - or _, up to 31", i+1)
		case names[key]:
			return c, fmt.Errorf("two machines are called %q", m.Name)
		case !hostRe.MatchString(m.Host):
			return c, fmt.Errorf("%s: fill in a valid host", m.Name)
		case !userRe.MatchString(m.User):
			return c, fmt.Errorf("%s: fill in a valid user", m.Name)
		case m.Port < 1 || m.Port > 65535:
			return c, fmt.Errorf("%s: the port is out of range", m.Name)
		case !serverRe.MatchString(m.SFTPServer):
			return c, fmt.Errorf("%s: sftp_server must be a plain absolute path", m.Name)
		case !path.IsAbs(m.Folder):
			return c, fmt.Errorf("%s: folder must start with /", m.Name)
		case m.DriveLetter != "" && !letterRe.MatchString(m.DriveLetter):
			return c, fmt.Errorf("%s: drive_letter must be D to Z", m.Name)
		case m.DriveLetter != "" && letters[m.DriveLetter]:
			return c, fmt.Errorf("two machines want drive %s:", m.DriveLetter)
		}
		for _, f := range m.Agents.Folders {
			if !path.IsAbs(f) {
				return c, fmt.Errorf("%s: agent folder %q must start with /", m.Name, f)
			}
		}
		names[key] = true
		letters[m.DriveLetter] = m.DriveLetter != ""
	}
	return c, nil
}

const starterConfig = `{
  "machines": []
}
`

// loadConfig reads the settings and writes an empty file on the first run.
func loadConfig(file string) (Config, error) {
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			return Config{}, err
		}
		b = []byte(starterConfig)
		err = os.WriteFile(file, b, 0o600)
	}
	if err != nil {
		return Config{}, err
	}
	return parseConfig(b)
}
