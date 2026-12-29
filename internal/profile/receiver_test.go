package profile

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestCompletionReceiverArguments(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	for _, name := range []string{"codex", "claude", "opencode"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	executable := filepath.Join(dir, "kory phos '\\\" $")
	if err := os.WriteFile(executable, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	stateHome := filepath.Join(dir, "state home='")
	receiver := []string{executable, "turn", stateHome, "run", "task"}
	argv, err := Command(Settings{Harness: "codex"}, dir, "", receiver...)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(argv, func(arg string) bool { return strings.HasPrefix(arg, "notify=") })
	var decoded []string
	if i < 1 || argv[i-1] != "-c" || json.Unmarshal([]byte(strings.TrimPrefix(argv[i], "notify=")), &decoded) != nil ||
		!reflect.DeepEqual(decoded, receiver) {
		t.Fatalf("Codex notify argv = %q", argv)
	}

	argv, err = Command(Settings{Harness: "claude"}, dir, "", receiver...)
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Hooks struct {
			Stop []struct {
				Hooks []struct {
					Type    string
					Command string
				}
			}
		}
	}
	i = slices.Index(argv, "--settings")
	if i < 0 || i+1 == len(argv) || json.Unmarshal([]byte(argv[i+1]), &settings) != nil ||
		len(settings.Hooks.Stop) != 1 || len(settings.Hooks.Stop[0].Hooks) != 1 {
		t.Fatalf("Claude settings argv = %q", argv)
	}
	hook := settings.Hooks.Stop[0].Hooks[0]
	out, err := exec.Command("/bin/sh", "-c", hook.Command).CombinedOutput()
	if hook.Type != "command" || err != nil || string(out) != strings.Join(receiver[1:], "\n")+"\n" {
		t.Fatalf("Claude hook = %q, %v", out, err)
	}

	argv, err = Command(Settings{Harness: "opencode"}, dir, "", receiver...)
	if err != nil || len(argv) != 2 {
		t.Fatalf("OpenCode argv = %q, %v", argv, err)
	}
}
