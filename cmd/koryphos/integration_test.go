package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalRun(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	for _, cmd := range [][]string{{"init", "-q"}, {"-c", "user.name=test", "-c", "user.email=test@example.org", "commit", "-qm", "fixture", "--allow-empty"}} {
		if out, err := exec.Command("git", cmd...).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	t.Setenv("CMUX_PANE_ID", "")
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("PATH", root+":"+os.Getenv("PATH"))
	write := func(name, value string) {
		if err := os.WriteFile(name, []byte(value), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("codex", "#!/bin/sh\nexit 1\n")
	write(".koryphos.toml", "[profiles.test]\nmodel='project'\neffort='medium'\n")
	write("brief", "MANAGER: DONE")
	write("cmux", `#!/bin/sh
set -eu
case "$2 $3" in
"pane current") echo '{"id":"pane_here"}';;
"agent start")
 echo "$4" > name
 echo "$@" > arguments
 printf '{"name":"%s","terminal_id":"term_here","workspace_id":"ws_here","pane_id":"pane_here","tab_id":"tab_here","state":"ready"}\n' "$4";;
"terminal list")
 printf '[{"name":"%s","harness":"codex","terminal":"term_here","workspace_id":"ws_here","pane_id":"pane_here","tab_id":"tab_here","status":"idle"}]\n' "$(cat name)";;
"terminal term_here")
 case "$4" in
 show) echo '{"id":"term_here","tab_id":"tab_here","running":true,"lifecycle":"running"}';;
 wait) echo '{"state":"idle"}';;
 send) cat >> sent; echo '{"state":"idle","sent":true,"terminal":"term_here"}';;
 *) exit 2;;
 esac;;
*) exit 2;;
esac
`)
	t.Setenv("CMUX_TUI_CLI", filepath.Join(root, "cmux"))
	call := func(args ...string) string {
		t.Helper()
		var out, diagnostic bytes.Buffer
		if execute(args, &out, &diagnostic, systemTerminal) != 0 || !json.Valid(out.Bytes()) {
			t.Fatal(args, diagnostic.String(), out.String())
		}
		return out.String()
	}
	call("run", "create", "local")
	start := []string{"worker", "start", "local", "test", "-profile", "test", "-brief", "brief", "-model", "other", "-worker-model", "chosen"}
	preview := call(append(start, "-dry-run")...)
	if !strings.Contains(preview, "chosen") || !strings.Contains(preview, "medium") {
		t.Fatal(preview)
	}
	call(start...)
	call("resume", "local")
	data, err := os.ReadFile("sent")
	if err != nil || string(data) != "MANAGER: DONE" {
		t.Fatal(err, string(data))
	}
	args, err := os.ReadFile("arguments")
	if err != nil || !strings.Contains(string(args), "-m chosen") || !strings.Contains(string(args), "model_reasoning_effort=medium") {
		t.Fatal(err, string(args))
	}

	write("second", "new instruction")
	follow := []string{"worker", "send", "local", "test", "-brief", "second", "-next", "2"}
	call(follow...)
	if execute(follow, &bytes.Buffer{}, &bytes.Buffer{}, systemTerminal) == 0 {
		t.Fatal("duplicate follow-up accepted")
	}
	data, err = os.ReadFile("sent")
	if err != nil || string(data) != "MANAGER: DONEnew instruction" {
		t.Fatal(err, string(data))
	}
}

func TestFailedLaunchStaysReserved(t *testing.T) {
	f := fixture(t, 1)
	t.Setenv("CMUX_TUI_CLI", filepath.Join(t.TempDir(), "missing"))
	start := []string{"worker", "start", "run", "failed", "-brief", f.brief}
	if code, _, _ := invoke(systemTerminal, start...); code == 0 {
		t.Fatal("missing cmux accepted")
	}
	mustInvoke(t, systemTerminal, "resume", "run")
	if task := mustTask(t, "failed"); task.State != "uncertain" || task.Attempt != 1 {
		t.Fatalf("lost launch reservation %+v", task)
	}
	if code, _, _ := invoke(systemTerminal, start...); code == 0 {
		t.Fatal("duplicate launch accepted")
	}
}
