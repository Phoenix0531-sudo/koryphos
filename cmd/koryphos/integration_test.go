package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLocalRun(t *testing.T) {
	f := fixture(t, 3)
	root := f.repo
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
 case " $* " in *" --no-wait -- "*) ;; *) exit 2;; esac
 echo "$4" > name
 echo "$@" > arguments
 printf '{"name":"%s","terminal_id":"term_here","workspace_id":"ws_here","pane_id":"pane_here","tab_id":"tab_here","state":"started"}\n' "$4";;
"terminal list")
 if [ ! -f registered ]; then touch registered; echo '[]'; exit 0; fi
 printf '[{"name":"%s","harness":"codex","terminal":"term_here","workspace_id":"ws_here","pane_id":"pane_here","tab_id":"tab_here","status":"working"}]\n' "$(cat name)";;
"terminal term_here")
 case "$4" in
 show) echo '{"id":"term_here","tab_id":"tab_here","running":true,"lifecycle":"running"}';;
 status)
  if [ -f refuse ]; then
   echo '[{"app":"codex","id":"startup/trust","state":"blocked","updated_seq":"1"}]'
  elif [ -f sent ]; then
   echo '[{"app":"codex","state":"done","updated_seq":"4"}]'
  else
   echo '[{"app":"codex","state":"idle","updated_seq":"2"}]'
  fi;;
 send)
  [ "$*" = "--json terminal term_here send --text - --wait none" ] || exit 2
  cat >> sent
  echo '{"sent":true,"terminal":"term_here","wait":"none"}';;
 *) exit 2;;
 esac;;
*) exit 2;;
esac
`)
	t.Setenv("CMUX_TUI_CLI", filepath.Join(root, "cmux"))
	terminal := systemTerminal
	clock := &fakeClock{}
	clock.install(&terminal)
	call := func(args ...string) string {
		t.Helper()
		var out, diagnostic bytes.Buffer
		if execute(args, &out, &diagnostic, terminal) != 0 || !json.Valid(out.Bytes()) {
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
	write("refuse", "")
	code, output, diagnostic := invoke(terminal, start...)
	if code != 3 || !strings.Contains(output, "startup/trust") || !strings.Contains(diagnostic, "startup/trust") ||
		clock.time.Sub((fakeClock{}).time) != 500*time.Millisecond {
		t.Fatalf("delayed dialog = (%d, %q, %q) at %v", code, output, diagnostic, clock.time)
	}
	if !strings.Contains(call("status", "local"), `"dispatch":"pending"`) {
		t.Error("verified refusal lost the original brief")
	}
	if err := os.Rename("refuse", "resolved"); err != nil {
		t.Fatal(err)
	}
	call("resume", "local")
	call("worker", "send", "local", "test", "-brief", "brief")
	call("worker", "wait", "local", "test")
	if !strings.Contains(call("status", "local"), `"dispatch":"submitted"`) {
		t.Error("lost acknowledged submission")
	}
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
	if execute(follow, &bytes.Buffer{}, &bytes.Buffer{}, terminal) == 0 {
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
	checkWorkerResult(t, systemTerminal, 3, "failed", "locate cmux Nightly", start...)
	mustInvoke(t, systemTerminal, "resume", "run")
	if task := mustTask(t, "failed"); task.State != "uncertain" || task.Attempt != 1 ||
		!strings.Contains(task.Blocker, "locate cmux Nightly") || !strings.Contains(task.Blocker, "Locate the worker") {
		t.Fatalf("lost launch reservation %+v", task)
	}
	checkWorkerResult(t, systemTerminal, 3, "failed", "Locate the worker",
		"worker", "send", "run", "failed", "-brief", f.brief)
	if code, _, _ := invoke(systemTerminal, start...); code == 0 {
		t.Fatal("duplicate launch accepted")
	}
}
