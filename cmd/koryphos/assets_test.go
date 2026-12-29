package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSkillPreservesEdits(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "skills", "koryphos")
	if err := installSkill(dir); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "SKILL.md")
	if err := os.WriteFile(file, []byte("custom"), 0600); err != nil {
		t.Fatal(err)
	}
	if installSkill(dir) == nil {
		t.Fatal("accepted existing destination")
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != "custom" {
		t.Fatal("lost edits", err)
	}
}
