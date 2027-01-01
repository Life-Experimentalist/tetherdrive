package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

// Machine is one server. With a drive letter it becomes a Windows drive; with
// Agents.Enabled it can be read through the MCP mode. Neither needs the other,
// and Off stops both.
type Machine struct {
	Name        string   `json:"name"`
	Off         bool     `json:"off,omitempty"`
	Host        string   `json:"host"`
	OtherHosts  []string `json:"other_hosts,omitempty"` // more addresses of the same machine
	Port        int      `json:"port,omitempty"`
	User        string   `json:"user"`
	KeyFile     string   `json:"key_file,omitempty"`
	Folder      string   `json:"folder"`
	DriveLetter string   `json:"drive_letter,omitempty"`
	ReadOnly    bool     `json:"read_only,omitempty"`
	Icon        string   `json:"icon,omitempty"` // of the drive; see iconNames
	SFTPServer  string   `json:"sftp_server,omitempty"`
	Options     []string `json:"options,omitempty"` // extra sshfs options
	Agents      Agents   `json:"agents"`
}

// Agents says what the MCP mode may do on a machine. The zero value is "nothing".
type Agents struct {
	Enabled bool     `json:"enabled"`
	Folders []string `json:"folders,omitempty"`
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

func decodeConfig(b []byte) (Config, error) {
	var c Config
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields() // a misspelt "read_only" must not pass as "writable"
	if err := dec.Decode(&c); err != nil {
		return c, fmt.Errorf("it can't be read: %w", err)
	}
	return c, nil
}

func parseConfig(b []byte) (Config, error) {
	c, err := decodeConfig(b)
	if err != nil {
		return c, err
	}
	names, letters := map[string]bool{}, map[string]string{}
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
		case !validIcon(m.Icon):
			return c, fmt.Errorf("%s: icon must be %s or the full path of an .ico file", m.Name, strings.Join(iconNames, ", "))
		case !path.IsAbs(m.Folder):
			return c, fmt.Errorf("%s: folder must start with /", m.Name)
		case m.DriveLetter != "" && !letterRe.MatchString(m.DriveLetter):
			return c, fmt.Errorf("%s: drive_letter must be D to Z", m.Name)
		case !m.Off && letters[m.DriveLetter] != "":
			return c, fmt.Errorf("two machines want drive %s:, %s and %s. Give one of them another letter, or switch it off first",
				m.DriveLetter, letters[m.DriveLetter], m.Name)
		}
		if len(m.OtherHosts) == 0 {
			m.OtherHosts = nil // "[]" and no setting are the same
		}
		for i, h := range m.OtherHosts {
			if !hostRe.MatchString(h) {
				return c, fmt.Errorf("%s: %q in other_hosts is not a valid address", m.Name, h)
			}
			if h == m.Host || slices.Contains(m.OtherHosts[:i], h) {
				return c, fmt.Errorf("%s: the address %s is there twice", m.Name, h)
			}
		}
		for _, f := range m.Agents.Folders {
			if !path.IsAbs(f) {
				return c, fmt.Errorf("%s: agent folder %q must start with /", m.Name, f)
			}
		}
		names[key] = true
		if !m.Off && m.DriveLetter != "" {
			letters[m.DriveLetter] = m.Name
		}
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

// changeMachine changes one machine in the settings file. The file is written
// only when the result is valid, and a file with a mistake is left alone.
func changeMachine(file, name string, change func(*Machine)) error {
	found := false
	return changeMachines(file, func(m *Machine) {
		if strings.EqualFold(m.Name, name) {
			change(m)
			found = true
		}
	}, func() error {
		if !found {
			return fmt.Errorf("no machine is called %q", name)
		}
		return nil
	})
}

// changeMachines runs change on every machine, then writes the file in one go.
func changeMachines(file string, change func(*Machine), check func() error) error {
	return editConfig(file, func(c *Config) error {
		for i := range c.Machines {
			change(&c.Machines[i])
		}
		return check()
	})
}

// editConfig changes the settings file. It is written only when the result is
// valid, and a file with a mistake is left alone.
func editConfig(file string, edit func(*Config) error) error {
	b, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	c, err := decodeConfig(b)
	if err != nil {
		return err
	}
	if err := edit(&c); err != nil {
		return err
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(c); err != nil {
		return err
	}
	if _, err := parseConfig(out.Bytes()); err != nil {
		return err
	}
	if err := os.WriteFile(file+".new", out.Bytes(), 0o600); err != nil {
		return err
	}
	return os.Rename(file+".new", file)
}

func indexMachine(c *Config, name string) (int, error) {
	i := slices.IndexFunc(c.Machines, func(m Machine) bool { return strings.EqualFold(m.Name, name) })
	if i < 0 {
		return i, fmt.Errorf("no machine is called %q", name)
	}
	return i, nil
}

// saveMachine puts m in the place of the machine called old, or adds it when old
// is empty. was is that machine as it was when the editing began: if the file says
// something else by now, saving would undo it, such as agent access taken away.
func saveMachine(file, old string, was, m Machine) error {
	return editConfig(file, func(c *Config) error {
		if old == "" {
			c.Machines = append(c.Machines, m)
			return nil
		}
		i, err := indexMachine(c, old)
		if err != nil {
			return err
		}
		now := c.Machines[i]
		for _, x := range []*Machine{&now, &was} {
			x.DriveLetter = strings.TrimSuffix(strings.ToUpper(x.DriveLetter), ":")
		}
		if !reflect.DeepEqual(now, was) {
			return errors.New("it was changed while this was open, so nothing was saved. Go back and open it again")
		}
		c.Machines[i] = m
		return nil
	})
}

func removeMachine(file, name string) error {
	return editConfig(file, func(c *Config) error {
		i, err := indexMachine(c, name)
		if err == nil {
			c.Machines = slices.Delete(c.Machines, i, i+1)
		}
		return err
	})
}

// letterHolder gives the machine that is switched on with the letter m wants, or
// an empty name.
func letterHolder(c Config, m Machine) Machine {
	for _, x := range c.Machines {
		if x.Name != m.Name && !x.Off && x.DriveLetter != "" && x.DriveLetter == m.DriveLetter {
			return x
		}
	}
	return Machine{}
}

// swapMachines turns one machine off and another on in one step, so that they
// can share a drive letter.
func swapMachines(file, off, on string) error {
	return changeMachines(file, func(m *Machine) {
		switch m.Name {
		case off:
			m.Off = true
		case on:
			m.Off = false
		}
	}, func() error { return nil })
}

// switchMachine turns a machine on or off.
func switchMachine(file, name string, on bool) error {
	return changeMachine(file, name, func(m *Machine) { m.Off = !on })
}
