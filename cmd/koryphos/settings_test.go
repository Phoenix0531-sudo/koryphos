package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/curedbylethe/koryphos/internal/profile"
)

func TestDryRunSettingsAndErrors(t *testing.T) {
	f := fixture(t, 3)
	userDir := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "koryphos")
	if err := os.MkdirAll(userDir, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(path, contents string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(userDir, "config.toml"), `[accounts]
team = "/private-team-home"
lab = "/private-lab-home"
[profiles.default]
account = "team"
[profiles.special]
`)
	start := []string{"worker", "start", "run", "task", "-brief", f.brief}
	code, stdout, stderr := invoke(f.terminal, append(start, "-dry-run")...)
	var preview struct {
		DryRun bool `json:"dry_run"`
		profile.Settings
		Inherited []string `json:"inherited"`
	}
	if err := json.Unmarshal([]byte(stdout), &preview); err != nil || code != 0 || stderr != "" ||
		!preview.DryRun || preview.Account != "team" || strings.Contains(stdout, "/private-") ||
		!reflect.DeepEqual(preview.Inherited, []string{"model", "effort", "speed", "native_profile"}) {
		t.Fatalf("dry run = (%d, %q, %q), parse error %v", code, stdout, stderr, err)
	}

	assertSameError := func(t *testing.T, flags []string, want string) {
		t.Helper()
		args := append(append([]string{}, start...), flags...)
		code, stdout, stderr := invoke(f.terminal, args...)
		dryCode, dryStdout, dryStderr := invoke(f.terminal, append(args, "-dry-run")...)
		if code != 1 || dryCode != code || stdout != "" || dryStdout != "" || stderr != dryStderr ||
			!strings.Contains(stderr, want) || strings.Contains(stderr, "/private-") {
			t.Fatalf("start = (%d, %q, %q), dry run = (%d, %q, %q); want %q", code, stdout, stderr, dryCode, dryStdout, dryStderr, want)
		}
	}
	for _, tt := range []struct {
		name  string
		flags []string
		want  string
	}{
		{"profile", []string{"-profile", "wrong"}, `profile "wrong". Accepted names are default, special`},
		{"account", []string{"-account", "wrong"}, `account alias "wrong". Accepted aliases are lab, team`},
		{"speed", []string{"-speed", "wrong"}, `speed "wrong". Accepted values are normal, fast`},
		{"effort", []string{"-effort", "wrong"}, `effort "wrong". Accepted values are none, minimal, low, medium, high, xhigh, max, ultra`},
		{"Codex-only", []string{"-profile", "special", "-harness", "claude", "-speed", "fast"}, `speed "fast" is Codex-only`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assertSameError(t, tt.flags, tt.want)
		})
	}
	project := filepath.Join(f.repo, ".koryphos.toml")
	write(project, "[profiles.default]\nspeed = ''\n")
	assertSameError(t, nil, `speed "" is empty. Remove the key to inherit, or use "normal" for the normal tier`)
	write(project, "[profiles.default]\neffort = ''\n")
	assertSameError(t, nil, `effort "" is empty. Remove the key to inherit`)
}

func TestDoctorProfileOutputAndExit(t *testing.T) {
	f := fixture(t, 3)
	f.terminal.doctor = func() (string, error) { return "fixture transport", nil }
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(f.repo, ".koryphos.toml"), []byte("[profiles.review]\nharness = 'claude'\nmodel = 'sonnet'\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		status string
		code   int
		want   string
	}{
		{"true", 0, "ok"},
		{"false", 1, "failed"},
	} {
		executable := filepath.Join(bin, "claude")
		script := "#!/bin/sh\n[ \"$*\" = 'auth status' ] || exit 99\nprintf '%s\\n' '{\"loggedIn\":" + tt.status + ",\"email\":\"private@example.invalid\"}'\nprintf '%s\\n' 'private stderr' >&2\n"
		if err := os.WriteFile(executable, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		code, stdout, stderr := invoke(f.terminal, "doctor", "-profile", "review")
		var result struct {
			Transport string          `json:"transport"`
			Available map[string]bool `json:"available"`
			profile.CheckResult
		}
		if err := json.Unmarshal([]byte(stdout), &result); code != tt.code || err != nil || strings.Contains(stdout+stderr, "private") ||
			result.Transport != "fixture transport" || !result.Available["claude"] || result.Profile != "review" || result.Settings.Model != "sonnet" ||
			!reflect.DeepEqual(result.Inherited, []string{"effort", "sandbox"}) || len(result.Checks) != 5 || result.Checks[1].Status != tt.want {
			t.Fatalf("doctor = (%d, %q, %q), parse error %v", code, stdout, stderr, err)
		}
	}
	t.Chdir(t.TempDir())
	code, stdout, stderr := invoke(f.terminal, "doctor")
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(stdout), &fields); err != nil || code != 0 || stderr != "" ||
		len(fields) != 2 || fields["transport"] == nil || fields["available"] == nil {
		t.Fatalf("plain doctor = (%d, %q, %q), parse error %v", code, stdout, stderr, err)
	}
}
