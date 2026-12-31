// The instructions for AI agents that travel with the program. They are built
// into it, so a copy on disk can always be brought to the version that runs.
package main

import (
	_ "embed"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

//go:embed skills/tetherdrive/SKILL.md
var skillTemplate string

func skillText() string {
	exe, err := os.Executable()
	if err != nil {
		exe = "tetherdrive.exe"
	}
	return strings.NewReplacer("{{version}}", version, "{{exe}}", exe).Replace(skillTemplate)
}

func skillFile(home, tool string) string {
	return filepath.Join(home, tool, "skills", "tetherdrive", "SKILL.md")
}

var skillTools = []string{".claude", ".agents"}

func writeSkill(file string) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(skillText()), 0o644)
}

// installSkill writes the skill for each agent tool that has a folder in home,
// and for Claude if none has. It returns the files written.
func installSkill(home string) ([]string, error) {
	var files []string
	for _, tool := range skillTools {
		if _, err := os.Stat(filepath.Join(home, tool)); err == nil {
			files = append(files, skillFile(home, tool))
		}
	}
	if files == nil {
		files = []string{skillFile(home, skillTools[0])}
	}
	for _, f := range files {
		if err := writeSkill(f); err != nil {
			return nil, err
		}
	}
	return files, nil
}

// refreshSkill rewrites the copies that were installed and differ from this
// version. It never adds one.
func refreshSkill(home string) error {
	var errs []error
	for _, tool := range skillTools {
		f := skillFile(home, tool)
		if old, err := os.ReadFile(f); err == nil && string(old) != skillText() {
			errs = append(errs, writeSkill(f))
		}
	}
	return errors.Join(errs...)
}
