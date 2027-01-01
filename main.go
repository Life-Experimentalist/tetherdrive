// Tetherdrive mounts folders of other machines as Windows drives over SSH, from
// one tray icon, and can open chosen folders to AI agents as an MCP server.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var version = "0.5.0"

const usage = `tetherdrive          show the tray icon and connect the drives
tetherdrive mount    Linux and macOS: mount the machines in ~/Tetherdrive and keep them mounted
tetherdrive mcp      serve the folders opened to agents, over MCP on stdin and stdout
tetherdrive on NAME  turn a machine on, off NAME turns it off
tetherdrive skill    write the instructions for AI agents, kept at this version
tetherdrive version  show the version`

// paths gives the settings file and the folder for logs. TETHERDRIVE_DIR puts
// both in one place, for a second copy that leaves the first alone.
func paths() (config, state string, err error) {
	if d := os.Getenv("TETHERDRIVE_DIR"); d != "" {
		return filepath.Join(d, "config.json"), d, os.MkdirAll(d, 0o700)
	}
	c, err := os.UserConfigDir()
	if err != nil {
		return "", "", err
	}
	s, err := os.UserCacheDir()
	if err != nil {
		return "", "", err
	}
	state = filepath.Join(s, "Tetherdrive")
	return filepath.Join(c, "Tetherdrive", "config.json"), state, os.MkdirAll(state, 0o700)
}

func serveMCP() error {
	config, state, err := paths()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	a := &agentServer{
		config: func() (Config, error) {
			if p := readPause(state); p.on && !p.over(time.Now()) {
				return Config{}, errors.New(`the user pressed "Disconnect all" in Tetherdrive; ask before going on`)
			}
			return loadConfig(config)
		},
		dial:    dialSSH,
		logFile: filepath.Join(state, "agents.log"),
	}
	defer func() {
		for _, o := range a.open {
			o.s.close()
		}
	}()
	return a.server().Run(ctx, &mcp.StdioTransport{})
}

// keepSkill brings an installed skill to this version. A second copy started
// with TETHERDRIVE_DIR leaves it to the first.
func keepSkill() {
	if home, err := os.UserHomeDir(); err == nil && os.Getenv("TETHERDRIVE_DIR") == "" {
		if err := refreshSkill(home); err != nil {
			fmt.Fprintln(os.Stderr, "tetherdrive: skill:", err)
		}
	}
}

func main() {
	var err error
	if len(os.Args) == 1 || os.Args[1] == "mcp" {
		keepSkill()
	}
	switch {
	case len(os.Args) == 1:
		err = runTray()
	case os.Args[1] == "mcp":
		err = serveMCP()
	case os.Args[1] == "mount":
		err = runMounts()
	case (os.Args[1] == "on" || os.Args[1] == "off") && len(os.Args) == 3:
		var config string
		if config, _, err = paths(); err == nil {
			err = switchMachine(config, os.Args[2], os.Args[1] == "on")
		}
	case os.Args[1] == "placeholder" && len(os.Args) == 4: // started by the tray
		err = servePlaceholder(os.Args[2], os.Args[3], os.Stdin, os.Stdout)
	case os.Args[1] == "skill":
		var home string
		var files []string
		if home, err = os.UserHomeDir(); err == nil {
			files, err = installSkill(home)
		}
		for _, f := range files {
			fmt.Println(f)
		}
	case os.Args[1] == "version":
		fmt.Println(version)
	default:
		fmt.Println(usage)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "tetherdrive:", err)
		os.Exit(1)
	}
}
