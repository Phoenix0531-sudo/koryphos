package transport

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	id        = "term_0123456789abcdef0123456789abcdef"
	tab       = "tab_0123456789abcdef0123456789abcdef"
	pane      = "pane_0123456789abcdef0123456789abcdef"
	workspace = "ws_0123456789abcdef0123456789abcdef"
	name      = "test-worker"
)

type fakeStep struct {
	Hang   bool     `json:"hang,omitempty"`
	Args   []string `json:"args"`
	Stdin  string   `json:"stdin"`
	Stdout string   `json:"stdout"`
	Stderr string   `json:"stderr"`
	Exit   int      `json:"exit"`
}

func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "fake cmux" {
		code, err := runFakeStep()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			code = 125
		}
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func runFakeStep() (int, error) {
	dir := os.Getenv("KORYPHOS_TEST_TRANSPORT")
	data, err := os.ReadFile(filepath.Join(dir, "steps.json"))
	if err != nil {
		return 0, err
	}
	var steps []fakeStep
	if err := json.Unmarshal(data, &steps); err != nil {
		return 0, err
	}
	position := filepath.Join(dir, "position")
	data, err = os.ReadFile(position)
	if err != nil {
		return 0, err
	}
	index, err := strconv.Atoi(string(data))
	if err != nil {
		return 0, err
	}
	if err := os.WriteFile(position, []byte(strconv.Itoa(index+1)), 0600); err != nil {
		return 0, err
	}
	if index >= len(steps) {
		return 0, fmt.Errorf("unexpected cmux call %q", os.Args[1:])
	}
	step := steps[index]
	if !slices.Equal(os.Args[1:], step.Args) {
		return 0, fmt.Errorf("cmux args %q, want %q", os.Args[1:], step.Args)
	}
	stdin, err := io.ReadAll(os.Stdin)
	if err != nil {
		return 0, err
	}
	if string(stdin) != step.Stdin {
		return 0, fmt.Errorf("cmux stdin %q, want %q", stdin, step.Stdin)
	}
	fmt.Fprint(os.Stdout, step.Stdout)
	fmt.Fprint(os.Stderr, step.Stderr)
	if step.Hang {
		time.Sleep(10 * time.Second)
	}
	return step.Exit, nil
}

func useFake(t *testing.T, steps ...fakeStep) string {
	t.Helper()
	dir := t.TempDir()
	body, err := json.Marshal(steps)
	if err != nil {
		t.Fatal(err)
	}
	position := filepath.Join(dir, "position")
	for path, content := range map[string][]byte{
		position:                         []byte("0"),
		filepath.Join(dir, "steps.json"): body,
	} {
		if err := os.WriteFile(path, content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "fake cmux")
	if err := os.Symlink(self, path); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CMUX_TUI_CLI", path)
	t.Setenv("KORYPHOS_TEST_TRANSPORT", dir)
	t.Cleanup(func() {
		got, err := os.ReadFile(position)
		if err != nil || string(got) != strconv.Itoa(len(steps)) {
			t.Errorf("fake cmux calls = %q, %v, want %d", got, err, len(steps))
		}
	})
	return path
}

func worker() Terminal {
	return Terminal{ID: id, Tab: tab, Pane: pane, Workspace: workspace, Name: name, Status: "idle"}
}

func listRow(status string) string {
	return fmt.Sprintf(`{"terminal":%q,"tab_id":%q,"pane_id":%q,"workspace_id":%q,"name":%q,"harness":"codex","status":%q,"last_reply":"latest"}`,
		id, tab, pane, workspace, name, status)
}

func list(rows string) fakeStep {
	return fakeStep{Args: []string{"--json", "terminal", "list", "--agents"}, Stdout: "[" + rows + "]"}
}

func show(running bool, lifecycle, exit string) fakeStep {
	return fakeStep{
		Args:   []string{"--json", "terminal", id, "show"},
		Stdout: fmt.Sprintf(`{"id":%q,"tab_id":%q,"running":%t,"lifecycle":%q%s}`, id, tab, running, lifecycle, exit),
	}
}

func startStep(dir, placement, state string, exit int, argv []string) fakeStep {
	args := []string{"--json", "agent", "start", name, "--pane", pane}
	if placement != "tab" {
		args = append(args, "--split", placement)
	}
	args = append(args, "--cwd", dir, "--no-focus", "--cmd", argv[0], "--harness", "codex", "--timeout", "20s", "--")
	args = append(args, argv[1:]...)
	return fakeStep{Args: args, Exit: exit,
		Stdout: fmt.Sprintf(`{"terminal":%q,"tab_id":%q,"pane_id":%q,"workspace_id":%q,"state":%q}`, id, tab, pane, workspace, state)}
}

func TestDoctorUsesNightlyOverride(t *testing.T) {
	path := useFake(t, fakeStep{Args: []string{"--version"}, Stdout: "cmux 2.0.0\n"}, list(""))
	got, err := Doctor()
	if err != nil || got != path+" (cmux 2.0.0)" {
		t.Fatalf("Doctor = %q, %v", got, err)
	}
}

func TestStartReadyThenDelayedDialog(t *testing.T) {
	dir := t.TempDir()
	argv := []string{"/usr/bin/env", "CODEX_HOME=/tmp/a b", "/Applications/Codex Binary", "--literal", "$(do nothing)"}
	useFake(t, startStep(dir, "right", "ready", 0, argv),
		list(listRow("idle")), show(true, "running", ""),
		list(listRow("blocked")), show(true, "running", ""),
		fakeStep{Args: []string{"--json", "terminal", id, "screen", "read"}, Stdout: `{"text":"Trust this folder?\n"}`},
		list(listRow("blocked")), show(true, "running", ""))
	got, err := Start(name, pane, "right", dir, "codex", argv)
	if err != nil || got.ID != id || got.Status != "idle" {
		t.Fatalf("Start = %+v, %v", got, err)
	}
	screen, err := Read(got)
	if err != nil || screen != "Trust this folder?\n" {
		t.Fatalf("Read = %q, %v", screen, err)
	}
	got, err = Send(got, "first message", 0)
	if err == nil || got.Status != "blocked" {
		t.Fatalf("Send = %+v, %v; want a blocked refusal", got, err)
	}
}

func TestStartProvisionalOutcomes(t *testing.T) {
	for _, tc := range []struct {
		state  string
		exit   int
		status string
	}{
		{"timeout", 124, "starting"},
		{"blocked", 4, "blocked"},
		{"exited", 1, "exited"},
	} {
		t.Run(tc.state, func(t *testing.T) {
			dir := t.TempDir()
			argv := []string{"/usr/bin/env"}
			useFake(t, startStep(dir, "tab", tc.state, tc.exit, argv))
			got, err := Start(name, pane, "tab", dir, "codex", argv)
			if err != nil || got.ID != id || got.Status != tc.status {
				t.Fatalf("Start = %+v, %v; want %s and an identity", got, err, tc.status)
			}
		})
	}
}

func TestStartRejectsWrongPaneForTabPlacement(t *testing.T) {
	dir := t.TempDir()
	argv := []string{"/usr/bin/env"}
	step := startStep(dir, "tab", "ready", 0, argv)
	step.Stdout = strings.Replace(step.Stdout, pane, "pane_other", 1)
	useFake(t, step)
	got, err := Start(name, pane, "tab", dir, "codex", argv)
	if err == nil || got != (Terminal{Name: name, Status: "starting"}) {
		t.Fatalf("Start = %+v, %v; want a provisional result without terminal identity and a placement error", got, err)
	}
}

func TestStartRejectsIncompleteIdentity(t *testing.T) {
	for _, tc := range []struct {
		name   string
		stdout string
	}{
		{
			name:   "missing fields",
			stdout: fmt.Sprintf(`{"terminal_id":%q,"pane_id":%q,"state":"ready"}`, id, pane),
		},
		{
			name:   "invalid terminal id",
			stdout: fmt.Sprintf(`{"terminal_id":"bad","tab_id":%q,"pane_id":%q,"workspace_id":%q,"state":"ready"}`, tab, pane, workspace),
		},
		{
			name:   "conflicting terminal id",
			stdout: fmt.Sprintf(`{"terminal":%q,"terminal_id":"term_other","tab_id":%q,"pane_id":%q,"workspace_id":%q,"state":"ready"}`, id, tab, pane, workspace),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			argv := []string{"/usr/bin/env"}
			step := startStep(dir, "tab", "ready", 0, argv)
			step.Stdout = tc.stdout
			useFake(t, step)
			got, err := Start(name, pane, "tab", dir, "codex", argv)
			if err == nil || got != (Terminal{Name: name, Status: "starting"}) {
				t.Fatalf("Start = %+v, %v; want a provisional result without terminal identity and an error", got, err)
			}
		})
	}
}

func TestInspectRejectsIdentityDisagreement(t *testing.T) {
	row := listRow("idle")
	wrongShow := show(true, "running", "")
	wrongShow.Stdout = strings.Replace(wrongShow.Stdout, tab, "tab_other", 1)
	for _, tc := range []struct {
		name  string
		steps []fakeStep
	}{
		{"missing", []fakeStep{list("")}},
		{"duplicate", []fakeStep{list(row + "," + row)}},
		{"other terminal on tab", []fakeStep{list(strings.Replace(row, id, "term_other", 1))}},
		{"moved workspace", []fakeStep{list(strings.Replace(row, workspace, "ws_other", 1))}},
		{"replaced pane", []fakeStep{list(strings.Replace(row, pane, "pane_other", 1))}},
		{"changed name", []fakeStep{list(strings.Replace(row, name, "other-worker", 1))}},
		{"wrong harness", []fakeStep{list(strings.Replace(row, "codex", "claude", 1))}},
		{"mismatched show", []fakeStep{list(row), wrongShow}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useFake(t, tc.steps...)
			got, err := Send(worker(), "must not send", 0)
			if err == nil || got.Status != "unknown" {
				t.Fatalf("Send = %+v, %v; want unknown and an error", got, err)
			}
		})
	}
}

func TestSendRefusesNonIdle(t *testing.T) {
	for _, tc := range []struct {
		status  string
		running bool
		want    string
	}{
		{"working", true, "working"},
		{"blocked", true, "blocked"},
		{"unknown", true, "unknown"},
		{"ended", true, "exited"},
		{"idle", false, "exited"},
	} {
		t.Run(tc.status, func(t *testing.T) {
			useFake(t, list(listRow(tc.status)), show(tc.running, "running", ""))
			got, err := Send(worker(), "must not send", 0)
			if err == nil || got.Status != tc.want {
				t.Fatalf("Send = %+v, %v; want %s and an error", got, err, tc.want)
			}
		})
	}
}

func TestSendAndWaitWithPendingTimeout(t *testing.T) {
	const prompt = "first line\nsecond line: $HOME and \"quotes\"\n"
	useFake(t,
		list(listRow("done")), show(true, "running", ""),
		fakeStep{
			Args:  []string{"--json", "terminal", id, "send", "--text", "-", "--wait", "idle", "--timeout", "30000ms"},
			Stdin: prompt, Exit: 124, Stdout: `{"timed_out":true}`,
		},
		list(listRow("working")), show(true, "running", ""),
		fakeStep{
			Args: []string{"--json", "terminal", id, "wait", "--until", "idle", "--timeout", "3000ms"},
			Exit: 124,
		},
		list(listRow("working")), show(true, "running", ""),
		fakeStep{Args: []string{"--json", "terminal", id, "wait", "--until", "idle", "--timeout", "3000ms"}},
		list(listRow("done")), show(true, "running", ""),
	)
	got, err := Send(worker(), prompt, 0)
	var exit *exec.ExitError
	want := worker()
	want.Status = "unknown"
	want.Reply = "latest"
	if !errors.As(err, &exit) || exit.ExitCode() != 124 || got != want {
		t.Errorf("Send = %+v, %v; want %+v and exit 124", got, err, want)
	}
	got, err = Wait(got, 3*time.Second)
	if err != nil || got.Status != "working" {
		t.Fatalf("Wait = %+v, %v; want working", got, err)
	}
	got, err = Wait(got, 3*time.Second)
	if err != nil || got.Status != "idle" || got.Reply != "latest" {
		t.Fatalf("Wait = %+v, %v; want idle with a reply", got, err)
	}
}

func TestSendRefreshesReply(t *testing.T) {
	useFake(t, list(strings.Replace(listRow("idle"), "latest", "older", 1)), show(true, "running", ""),
		fakeStep{Args: []string{"--json", "terminal", id, "send", "--text", "-", "--wait", "idle", "--timeout", "2000ms"}, Stdin: "prompt", Stdout: fmt.Sprintf(`{"sent":true,"terminal":%q}`, id)},
		list(listRow("done")), show(true, "running", ""))
	got, err := Send(worker(), "prompt", 2*time.Second)
	if err != nil || got.Status != "idle" || got.Reply != "latest" {
		t.Fatalf("Send = %+v, %v; want idle with a fresh reply", got, err)
	}
}

func TestSendReportsDialogRaisedAfterPreflight(t *testing.T) {
	useFake(t, list(listRow("idle")), show(true, "running", ""),
		fakeStep{
			Args:   []string{"--json", "terminal", id, "send", "--text", "-", "--wait", "idle", "--timeout", "30000ms"},
			Stdin:  "first message",
			Exit:   1,
			Stderr: `{"code":"agent.waiting_for_input"}`,
		})
	got, err := Send(worker(), "first message", 0)
	if err == nil || got.Status != "blocked" {
		t.Fatalf("Send = %+v, %v; want a blocked refusal", got, err)
	}
}

func TestInspectRetainsExitZero(t *testing.T) {
	useFake(t, list(listRow("ended")), show(false, "exited", `,"exit_status":0`),
		list(listRow("ended")), show(false, "exited", ""))
	got, err := Inspect(worker())
	if err != nil || got.Status != "exited" || got.Exit == nil || *got.Exit != 0 {
		t.Fatalf("Inspect = %+v, %v; want exited with exit 0", got, err)
	}
	got, err = Inspect(got)
	if err != nil || got.Status != "exited" || got.Exit == nil || *got.Exit != 0 {
		t.Fatalf("Inspect without exit_status = %+v, %v; want exited with retained exit 0", got, err)
	}
}

func TestReadRejectsMissingText(t *testing.T) {
	useFake(t, list(listRow("idle")), show(true, "running", ""),
		fakeStep{Args: []string{"--json", "terminal", id, "screen", "read"}, Stdout: "{}"})
	if _, err := Read(worker()); err == nil {
		t.Fatal("Read accepted a response without screen text")
	}
}

func TestDialogRequiresStructuredEvidence(t *testing.T) {
	if hasErrorCode([]byte(`{"message":"agent.waiting_for_input"}`), fmt.Errorf("unknown"), "agent.waiting_for_input") {
		t.Fatal("diagnostic text authorized a retry")
	}
}

func TestSecondaryHarnessIdentity(t *testing.T) {
	for _, h := range []string{"claude", "opencode"} {
		dir := t.TempDir()
		argv := []string{"/bin/" + h}
		start := startStep(dir, "tab", "ready", 0, argv)
		for i, arg := range start.Args {
			if arg == "codex" {
				start.Args[i] = h
			}
		}
		useFake(t, start, list(strings.Replace(listRow("idle"), "codex", h, 1)), show(true, "running", ""))
		got, err := Start(name, pane, "tab", dir, h, argv)
		if err != nil || got.Status != "idle" {
			t.Fatalf("%s: %+v %v", h, got, err)
		}
	}
}

func TestSendReceipt(t *testing.T) {
	for _, tc := range []struct {
		terminal string
		exit     int
		ok       bool
	}{{id, 124, true}, {"term_wrong", 0, false}, {"term_wrong", 124, false}} {
		useFake(t, list(listRow("idle")), show(true, "running", ""), fakeStep{
			Args: []string{"--json", "terminal", id, "send", "--text", "-", "--wait", "idle", "--timeout", "1000ms"}, Stdin: "prompt", Exit: tc.exit,
			Stdout: fmt.Sprintf(`{"sent":true,"timed_out":true,"terminal":%q,"status":"working"}`, tc.terminal)})
		got, err := Send(worker(), "prompt", time.Second)
		if (err == nil) != tc.ok || tc.ok && got.Status != "working" {
			t.Fatalf("receipt %+v returned %+v %v", tc, got, err)
		}
	}
}

func TestMinuteWait(t *testing.T) {
	useFake(t, list(listRow("working")), show(true, "running", ""),
		fakeStep{Args: []string{"--json", "terminal", id, "wait", "--until", "idle", "--timeout", "60000ms"}},
		list(listRow("idle")), show(true, "running", ""))
	if _, err := Wait(worker(), time.Minute); err != nil {
		t.Fatal(err)
	}
}

func TestReceiptBeforeProcessDeadline(t *testing.T) {
	useFake(t, list(listRow("idle")), show(true, "running", ""), fakeStep{
		Args: []string{"--json", "terminal", id, "send", "--text", "-", "--wait", "idle", "--timeout", "1ms"}, Stdin: "prompt", Hang: true,
		Stdout: fmt.Sprintf(`{"sent":true,"timed_out":true,"terminal":%q,"status":"working"}`, id)})
	got, err := Send(worker(), "prompt", time.Millisecond)
	if !errors.Is(err, ErrSubmitted) || got.ID != id || got.Status != "unknown" {
		t.Fatalf("receipt lost: %+v %v", got, err)
	}
}

func TestConflictingTimeout(t *testing.T) {
	for _, tc := range []struct {
		out, diagnostic string
		hang            bool
	}{
		{`{"sent":true,"timed_out":true,"terminal":"term_wrong","status":"working","code":"agent.waiting_for_input"}`, "", false},
		{"", `{"code":"agent.waiting_for_input"}`, true},
	} {
		useFake(t, list(listRow("idle")), show(true, "running", ""), fakeStep{
			Args: []string{"--json", "terminal", id, "send", "--text", "-", "--wait", "idle", "--timeout", "1ms"}, Stdin: "prompt", Exit: 124,
			Stdout: tc.out, Stderr: tc.diagnostic, Hang: tc.hang})
		got, err := Send(worker(), "prompt", time.Millisecond)
		if err == nil || errors.Is(err, ErrNotSent) || errors.Is(err, ErrSubmitted) || got.Status != "unknown" {
			t.Errorf("conflicting receipt: status %s, error %v", got.Status, err)
		}
	}
}
