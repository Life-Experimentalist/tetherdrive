package main

import (
	"os"
	"strings"
	"testing"
)

func TestSkillFollowsTheVersion(t *testing.T) {
	home := t.TempDir()
	file := skillFile(home, ".claude")

	if err := refreshSkill(home); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("refresh added a skill nobody asked for")
	}

	files, err := installSkill(home)
	if err != nil || len(files) != 1 || files[0] != file {
		t.Fatalf("install: %v %v", files, err)
	}
	b, _ := os.ReadFile(file)
	if !strings.Contains(string(b), "Skill version: "+version+".") || strings.Contains(string(b), "{{") {
		t.Fatalf("not filled in:\n%s", b)
	}

	if err := os.WriteFile(file, []byte("from an older version"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := refreshSkill(home); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(file); string(after) != string(b) {
		t.Fatalf("not brought up to date: %s", after)
	}
}
