package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/curedbylethe/koryphos/internal/runs"
	"github.com/curedbylethe/koryphos/internal/transport"
)

func TestCommandContract(t *testing.T) {
	f := fixture(t)
	for _, command := range [][]string{{"help"}, {"version"}, {"init"}, {"profiles", "list"}} {
		code, stdout, stderr := invoke(f.terminal, command...)
		if code != 0 || !json.Valid([]byte(stdout)) || stderr != "" {
			t.Fatalf("%v = (%d, %q, %q)", command, code, stdout, stderr)
		}
	}
	config := filepath.Join(f.repo, ".koryphos.toml")
	before, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	for _, command := range [][]string{{"init"}, {"run", "create", "-limit", "2", "run"}, {"worker", "wait", "run", "task", "-timeout", "0s"}} {
		code, stdout, stderr := invoke(f.terminal, command...)
		if code == 0 || stdout != "" || stderr == "" {
			t.Fatalf("%v = (%d, %q, %q)", command, code, stdout, stderr)
		}
	}
	after, err := os.ReadFile(config)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("init changed existing config: %v", err)
	}
}

func TestDryRunDoesNotDiscloseOrLaunch(t *testing.T) {
	f := fixture(t)
	code, stdout, stderr := invoke(f.terminal, "worker", "start", "run", "task", "-brief", f.brief, "-model", "secret-model", "-dry-run")
	if code != 0 || !strings.Contains(stdout, `"dry_run":true`) || strings.Contains(stdout+stderr, "secret") {
		t.Fatalf("dry run = (%d, %q, %q)", code, stdout, stderr)
	}
	run, err := runs.Load("run")
	if err != nil || len(run.Tasks) != 0 {
		t.Fatalf("dry run changed the ledger: %v, %v", run, err)
	}
	code, stdout, stderr = invoke(f.terminal, "worker", "start", "run", "task", "-brief", f.brief, "-mode", "exec")
	if code == 0 || stdout != "" || !strings.Contains(stderr, "exec mode") {
		t.Fatalf("exec = (%d, %q, %q)", code, stdout, stderr)
	}
}

func TestStartReportReview(t *testing.T) {
	f := fixture(t)
	terminal := transport.Terminal{ID: "terminal", Tab: "tab", Pane: "pane", Status: "idle"}
	f.terminal.start = func(_, pane, _, dir, _ string, argv []string) (transport.Terminal, error) {
		task := mustTask(t, "task")
		if task.State != "reserved" || len(task.Terminal) != 0 || pane != "pane_fixture" || dir != f.repo {
			t.Fatalf("launch with invalid reservation: %+v, %s, %s", task, pane, dir)
		}
		command := strings.Join(argv, " ")
		if !strings.Contains(command, "worker-model") || strings.Contains(command, "invocation-model") || strings.Contains(command, "secret prompt") {
			t.Fatalf("unexpected launch argv: %v", argv)
		}
		return terminal, nil
	}
	f.terminal.inspect = echoTerminal
	f.terminal.wait = echoWait
	f.terminal.send = func(observed transport.Terminal, brief string, timeout time.Duration) (transport.Terminal, error) {
		task := mustTask(t, "task")
		record, err := recordedTerminal(task)
		if err != nil || record.ID != terminal.ID || record.Dispatch != sending || task.State != "uncertain" {
			t.Fatalf("submission intent was not durable: %+v (%v)", task, err)
		}
		if timeout != sendTimeout || !sameTerminal(terminal, observed) ||
			!strings.Contains(brief, "engentic-engineer skill") || !strings.Contains(brief, "engineer workflow") ||
			!strings.HasSuffix(brief, "secret prompt\n") {
			t.Fatalf("invalid submission: %v, %q, %v", observed, brief, timeout)
		}
		return observed, nil
	}
	f.terminal.read = func(transport.Terminal) (string, error) { return "MANAGER: DONE", nil }
	mustInvoke(t, f.terminal, "worker", "start", "run", "task", "-brief", f.brief,
		"-model", "invocation-model", "-worker-model", "worker-model", "-skill", "engentic-engineer", "-workflow", "engineer")
	mustInvoke(t, f.terminal, "worker", "inspect", "run", "task")
	code, _, _ := invoke(f.terminal, "worker", "review", "run", "task", "-revision", f.revision)
	if code == 0 {
		t.Fatal("terminal screen authorized review without a report")
	}
	code, _, _ = invoke(f.terminal, "worker", "start", "run", "dependent", "-brief", f.brief, "-after", "task")
	if code == 0 {
		t.Fatal("unreviewed task released dependency")
	}

	mustInvoke(t, f.terminal, "worker", "report", "run", "task", "-file", f.brief)
	mustInvoke(t, f.terminal, "worker", "review", "run", "task", "-revision", f.revision)
	if task := mustTask(t, "task"); task.State != "reviewed" || task.Reviewed != f.revision {
		t.Fatalf("review evidence missing: %+v", task)
	}
	f.terminal.start = func(string, string, string, string, string, []string) (transport.Terminal, error) {
		return transport.Terminal{ID: "dependent-terminal", Status: "blocked"}, nil
	}
	mustInvoke(t, f.terminal, "worker", "start", "run", "dependent", "-brief", f.brief, "-after", "task")
	f.git(t, "commit", "--allow-empty", "-m", "New revision")
	mustInvoke(t, f.terminal, "resume", "run")
	if task := mustTask(t, "task"); task.State != "stale" {
		t.Fatalf("changed reviewed Git revision remained valid: %+v", task)
	}
	if task := mustTask(t, "dependent"); task.State != "stale" {
		t.Fatalf("Git change did not invalidate dependent: %+v", task)
	}
}

func TestPendingAndConcurrentSend(t *testing.T) {
	f := fixture(t)
	terminal := transport.Terminal{ID: "terminal", Workspace: "workspace", Status: "starting"}
	f.terminal.start = func(string, string, string, string, string, []string) (transport.Terminal, error) {
		return terminal, nil
	}
	f.terminal.inspect = echoTerminal
	f.terminal.wait = func(observed transport.Terminal, _ time.Duration) (transport.Terminal, error) {
		return observed, context.DeadlineExceeded
	}
	code, stdout, stderr := invoke(f.terminal, "worker", "start", "run", "task", "-brief", f.brief)
	if code != 124 || stdout != "" || !strings.Contains(stderr, "pending") {
		t.Fatalf("readiness timeout = (%d, %q, %q)", code, stdout, stderr)
	}

	f.terminal.inspect = func(observed transport.Terminal) (transport.Terminal, error) {
		observed.Workspace = "wrong-workspace"
		return observed, nil
	}
	if code, _, _ := invoke(f.terminal, "worker", "send", "run", "task", "-brief", f.brief); code == 0 {
		t.Fatal("send accepted a mismatched terminal identity")
	}
	if task := mustTask(t, "task"); task.State != "uncertain" || !strings.Contains(task.Blocker, "identity") {
		t.Fatalf("identity mismatch was not recorded: %+v", task)
	}

	f.terminal.inspect = func(observed transport.Terminal) (transport.Terminal, error) {
		observed.Status = "blocked"
		return observed, nil
	}
	mustInvoke(t, f.terminal, "worker", "send", "run", "task", "-brief", f.brief)
	if task := mustTask(t, "task"); task.State != "blocked" {
		t.Fatalf("blocked evidence was not persisted: %+v", task)
	}

	f.terminal.inspect = func(observed transport.Terminal) (transport.Terminal, error) {
		observed.Status = "idle"
		return observed, nil
	}
	f.terminal.wait = echoWait
	entered, release := make(chan struct{}), make(chan struct{})
	f.terminal.send = func(observed transport.Terminal, _ string, _ time.Duration) (transport.Terminal, error) {
		select {
		case <-entered:
			t.Error("attempted duplicate submission")
			return observed, context.DeadlineExceeded
		default:
			close(entered)
		}
		<-release
		return observed, context.DeadlineExceeded
	}
	done := make(chan int, 1)
	go func() {
		code, _, _ := invoke(f.terminal, "worker", "send", "run", "task", "-brief", f.brief)
		done <- code
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("first submission did not reach transport")
	}
	code, _, _ = invoke(f.terminal, "worker", "send", "run", "task", "-brief", f.brief)
	close(release)
	if first := <-done; code == 0 || first != 124 {
		t.Fatalf("concurrent/recovering sends returned %d and %d", code, first)
	}
	mustInvoke(t, f.terminal, "resume", "run")
	task := mustTask(t, "task")
	record, err := recordedTerminal(task)
	if err != nil || record.Dispatch != sending || task.State != "uncertain" {
		t.Fatalf("resume discarded submission uncertainty: %+v (%v)", task, err)
	}
}

func TestResumeInterruptedLaunch(t *testing.T) {
	f := fixture(t)
	_, err := runs.Update("run", func(run *runs.Run) error {
		return run.Reserve("crashed", f.repo, "brief", nil, json.RawMessage("{}"))
	})
	if err != nil {
		t.Fatal(err)
	}
	mustInvoke(t, f.terminal, "resume", "run")
	if task := mustTask(t, "crashed"); task.State != "uncertain" || task.Blocker == "" {
		t.Fatalf("unrecorded launch was not recovered: %+v", task)
	}
}

type testFixture struct {
	repo, brief, revision string
	terminal              terminalAPI
}

func fixture(t *testing.T) testFixture {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("CMUX_PANE_ID", "pane_fixture")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmp, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(tmp, "state"))
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	bin := filepath.Join(tmp, "bin")
	repo := filepath.Join(tmp, "repo")
	for _, dir := range []string{bin, repo} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	root, err := filepath.EvalSymlinks(repo)
	if err != nil {
		t.Fatal(err)
	}
	f := testFixture{repo: root, brief: filepath.Join(tmp, "brief")}
	f.git(t, "-c", "init.templateDir=", "init", "-b", "fixture")
	f.git(t, "commit", "--allow-empty", "-m", "Fixture")
	f.revision = f.git(t, "rev-parse", "HEAD")
	if err := os.WriteFile(f.brief, []byte("secret prompt\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(f.repo)
	mustInvoke(t, f.terminal, "run", "create", "run", "-limit", "3")
	return f
}

func (f testFixture) git(t *testing.T, args ...string) string {
	t.Helper()
	cmdArgs := []string{"-C", f.repo, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false"}
	cmd := exec.Command("git", append(cmdArgs, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s (%v)", args, out, err)
	}
	return strings.TrimSpace(string(out))
}

func echoTerminal(terminal transport.Terminal) (transport.Terminal, error) {
	return terminal, nil
}

func echoWait(terminal transport.Terminal, _ time.Duration) (transport.Terminal, error) {
	return terminal, nil
}

func invoke(terminal terminalAPI, args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := execute(args, &stdout, &stderr, terminal)
	return code, stdout.String(), stderr.String()
}

func mustInvoke(t *testing.T, terminal terminalAPI, args ...string) {
	t.Helper()
	if code, stdout, stderr := invoke(terminal, args...); code != 0 || !json.Valid([]byte(stdout)) || stderr != "" {
		t.Fatalf("%v = (%d, %q, %q)", args, code, stdout, stderr)
	}
}

func mustTask(t *testing.T, id string) *runs.Task {
	t.Helper()
	task, err := loadTask("run", id)
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func TestCmuxCommandFixture(t *testing.T) {
	f := fixture(t)
	file := filepath.Join(filepath.Dir(f.brief), "cmux-fixture")
	const fake = `#!/bin/sh
if [ "$1" = "--version" ]; then
	printf '%s\n' 'cmux fixture'
	exit 0
fi
case "$2 $3" in
	'agent start')
		[ "$5 $6" = "--pane pane_fixture" ] || exit 2
		printf '%s' "$4" > "$KORY_CLI_TEST_NAME"
		printf '{"terminal_id":"term_fixture","tab_id":"tab_fixture","pane_id":"pane_fixture","workspace_id":"workspace_fixture","state":"ready"}\n'
		;;
	'terminal list')
		name=$(/bin/cat "$KORY_CLI_TEST_NAME")
		printf '[{"terminal":"term_fixture","tab_id":"tab_fixture","pane_id":"pane_fixture","workspace_id":"workspace_fixture","name":"%s","harness":"codex","status":"idle"}]\n' "$name"
		;;
	'terminal term_fixture')
		case "$4" in
			show) printf '{"id":"term_fixture","tab_id":"tab_fixture","running":true}\n' ;;
			wait) exit 0 ;;
			send)
				/bin/cat > "$KORY_CLI_TEST_SUBMISSION"
				exit 124
				;;
			*) exit 2 ;;
		esac
		;;
	*) exit 2 ;;
esac
`
	if err := os.WriteFile(file, []byte(fake), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CMUX_TUI_CLI", file)
	t.Setenv("KORY_CLI_TEST_NAME", file+".name")
	t.Setenv("KORY_CLI_TEST_SUBMISSION", file+".brief")
	mustInvoke(t, systemTerminal, "doctor")
	code, stdout, stderr := invoke(systemTerminal, "worker", "start", "run", "task", "-brief", f.brief)
	if code != 124 || stdout != "" || !strings.Contains(stderr, "pending") {
		t.Fatalf("cmux send timeout = (%d, %q, %q)", code, stdout, stderr)
	}
	submission, err := os.ReadFile(file + ".brief")
	if err != nil || string(submission) != "secret prompt\n" {
		t.Fatalf("fixture submission = %q (%v)", submission, err)
	}
	record, err := recordedTerminal(mustTask(t, "task"))
	if err != nil || record.Dispatch != sending || record.Status != "unknown" {
		t.Fatalf("cmux send timeout lost uncertainty: %+v (%v)", record, err)
	}
}
