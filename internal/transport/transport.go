// Package transport operates local interactive workers through cmux Nightly.
package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	bundledCLI     = "/Applications/cmux NIGHTLY.app/Contents/Resources/bin/cmux"
	queryTimeout   = 5 * time.Second
	startTimeout   = 20 * time.Second
	defaultTimeout = 30 * time.Second
)

// Terminal identifies a worker and carries its last observed status and reply.
type Terminal struct {
	Harness   string `json:"harness,omitempty"`
	ID        string `json:"id"`
	Tab       string `json:"tab"`
	Pane      string `json:"pane"`
	Workspace string `json:"workspace"`
	Name      string `json:"name"`
	Status    string `json:"status"`
	Reply     string `json:"reply"`
	Exit      *int   `json:"exit,omitempty"`
}

type cli string

func nightly() (cli, error) {
	path := os.Getenv("CMUX_TUI_CLI")
	if path == "" {
		path = bundledCLI
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("CMUX_TUI_CLI must point to an absolute executable path")
	}
	if _, err := exec.LookPath(path); err != nil {
		return "", fmt.Errorf("locate cmux Nightly: %w", err)
	}
	return cli(path), nil
}

// Doctor checks the configured binary and local terminal listing.
func Doctor() (string, error) {
	c, err := nightly()
	if err != nil {
		return "", err
	}
	out, err := c.run(queryTimeout, "", "--version")
	if err != nil {
		return "", fmt.Errorf("check cmux version: %w", err)
	}
	version := strings.TrimSpace(string(out))
	if version == "" {
		return "", errors.New("cmux version is empty")
	}
	var rows []agentRow
	if err := c.readJSON(&rows, "terminal", "list", "--agents"); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s (%s)", c, version), nil
}

var (
	workerName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	paneID     = regexp.MustCompile(`^pane_[[:alnum:]_-]+$`)
	terminalID = regexp.MustCompile(`^term_[[:alnum:]_-]+$`)
)

// Start launches a worker. A worker that reaches a dialog or times out
// keeps its identity so the caller can inspect it without launching again.
func Start(name, pane, placement, dir, harness string, argv []string) (Terminal, error) {
	t := Terminal{Name: name, Status: "starting"}
	if pane == "current" {
		c, err := nightly()
		if err != nil {
			return t, err
		}
		var current struct{ ID string }
		if err := c.readJSON(&current, "pane", "current", "show"); err != nil {
			return t, err
		}
		pane = current.ID
	}
	if !workerName.MatchString(name) || !paneID.MatchString(pane) {
		return t, errors.New("start requires a valid worker name and an explicit local pane ID")
	}
	if (harness != "codex" && harness != "claude" && harness != "opencode") || len(argv) == 0 || !filepath.IsAbs(argv[0]) || !filepath.IsAbs(dir) {
		return t, errors.New("start requires a supported harness and absolute executable and working directory paths")
	}
	args := []string{"agent", "start", name, "--pane", pane}
	switch placement {
	case "", "tab":
	case "right", "down":
		args = append(args, "--split", placement)
	default:
		return t, fmt.Errorf("unsupported cmux placement %q", placement)
	}
	args = append(args, "--cwd", dir, "--no-focus", "--cmd", argv[0],
		"--harness", harness, "--timeout", startTimeout.String(), "--")
	args = append(args, argv[1:]...)
	c, err := nightly()
	if err != nil {
		return t, err
	}
	out, runErr := c.json(startTimeout, "", args...)
	var launch launchRecord
	if err := json.Unmarshal(out, &launch); err != nil {
		if runErr != nil {
			return t, fmt.Errorf("cmux start has no confirmed terminal identity: %w", runErr)
		}
		return t, fmt.Errorf("decode cmux start: %w", err)
	}
	t, err = launch.terminal(name)
	if err != nil {
		return t, err
	}
	t.Harness = harness
	if placement == "" || placement == "tab" {
		if t.Pane != pane {
			return Terminal{Name: name, Status: "starting"}, errors.New("cmux start returned a different pane for tab placement")
		}
	}
	switch {
	case commandExit(runErr, 124):
		t.Status = "starting"
		return t, nil
	case commandExit(runErr, 4) || (runErr == nil && launch.state() == "blocked"):
		t.Status = "blocked"
		return t, nil
	case launch.state() == "exited" && (runErr == nil || commandExit(runErr, 1)):
		t.Status = "exited"
		return t, nil
	case runErr != nil:
		return t, fmt.Errorf("cmux start outcome is uncertain: %w", runErr)
	case launch.state() != "ready":
		return t, fmt.Errorf("unexpected cmux start state %q", launch.state())
	default:
		// Readiness can precede a trust or login dialog.
		return c.inspect(t)
	}
}

type launchRecord struct {
	Terminal    string `json:"terminal"`
	TerminalID  string `json:"terminal_id"`
	Tab         string `json:"tab"`
	TabID       string `json:"tab_id"`
	Pane        string `json:"pane"`
	PaneID      string `json:"pane_id"`
	Workspace   string `json:"workspace"`
	WorkspaceID string `json:"workspace_id"`
	Name        string `json:"name"`
	State       string `json:"state"`
	Status      string `json:"status"`
	Reason      string `json:"reason"`
	ExitStatus  *int   `json:"exit_status"`
}

func (r launchRecord) terminal(name string) (Terminal, error) {
	t := Terminal{Name: name, Status: "starting"}
	if (r.Name != "" && r.Name != name) ||
		conflict(r.Terminal, r.TerminalID) || conflict(r.Tab, r.TabID) ||
		conflict(r.Pane, r.PaneID) || conflict(r.Workspace, r.WorkspaceID) {
		return t, errors.New("cmux start returned conflicting terminal identity")
	}
	t.ID = first(r.Terminal, r.TerminalID)
	t.Tab = first(r.Tab, r.TabID)
	t.Pane = first(r.Pane, r.PaneID)
	t.Workspace = first(r.Workspace, r.WorkspaceID)
	t.Reply = r.Reason
	t.Exit = r.ExitStatus
	if err := t.validate(); err != nil {
		return Terminal{Name: name, Status: "starting"}, err
	}
	return t, nil
}

func (r launchRecord) state() string {
	return first(r.State, r.Status)
}

func conflict(a, b string) bool {
	return a != "" && b != "" && a != b
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (t Terminal) validate() error {
	if !terminalID.MatchString(t.ID) || t.Tab == "" || !paneID.MatchString(t.Pane) ||
		t.Workspace == "" || !workerName.MatchString(t.Name) {
		return errors.New("cmux terminal identity requires an ID, tab, pane, workspace and worker name")
	}
	return nil
}

type agentRow struct {
	Terminal  string `json:"terminal"`
	Tab       string `json:"tab_id"`
	Pane      string `json:"pane_id"`
	Workspace string `json:"workspace_id"`
	Name      string `json:"name"`
	Harness   string `json:"harness"`
	Status    string `json:"status"`
	Reply     string `json:"last_reply"`
}

type terminalRecord struct {
	ID         string `json:"id"`
	Tab        string `json:"tab_id"`
	Running    *bool  `json:"running"`
	Lifecycle  string `json:"lifecycle"`
	ExitStatus *int   `json:"exit_status"`
}

// Inspect reconciles the stored identity with the current agent list and terminal record.
func Inspect(t Terminal) (Terminal, error) {
	c, err := nightly()
	if err != nil {
		t.Status = "unknown"
		return t, err
	}
	return c.inspect(t)
}

func (c cli) inspect(t Terminal) (Terminal, error) {
	starting := t.Status == "starting"
	t.Status = "unknown"
	if err := t.validate(); err != nil {
		return t, err
	}
	var rows []agentRow
	if err := c.readJSON(&rows, "terminal", "list", "--agents"); err != nil {
		return t, err
	}
	var row *agentRow
	for i := range rows {
		if rows[i].Terminal != t.ID && rows[i].Tab != t.Tab {
			continue
		}
		if row != nil {
			return t, fmt.Errorf("ambiguous cmux terminal %q", t.ID)
		}
		row = &rows[i]
	}
	if row == nil || row.Terminal != t.ID || row.Tab != t.Tab || row.Pane != t.Pane ||
		row.Workspace != t.Workspace || row.Name != t.Name || row.Harness != first(t.Harness, "codex") {
		return t, fmt.Errorf("no exact agent identity for cmux terminal %q", t.ID)
	}
	var record terminalRecord
	if err := c.readJSON(&record, "terminal", t.ID, "show"); err != nil {
		return t, err
	}
	if record.ID != t.ID || record.Tab != t.Tab || record.Running == nil {
		return t, fmt.Errorf("incomplete or mismatched cmux show record for %q", t.ID)
	}
	t.Reply = row.Reply
	switch {
	case !*record.Running || record.Lifecycle == "ended" || record.Lifecycle == "exited" || row.Status == "ended":
		t.Status = "exited"
	case row.Status == "done":
		t.Status = "idle"
	case row.Status == "idle", row.Status == "working", row.Status == "blocked", row.Status == "starting":
		t.Status = row.Status
	case starting:
		t.Status = "starting"
	}
	if record.ExitStatus != nil || t.Status != "exited" {
		t.Exit = record.ExitStatus
	}
	return t, nil
}

// Only these outcomes establish delivery when Send also returns an error.
var (
	ErrNotSent   = errors.New("brief not sent")
	ErrSubmitted = errors.New("brief submitted but status unavailable")
)

// Send submits text once. A matching receipt survives a later process error.
func Send(t Terminal, text string, timeout time.Duration) (Terminal, error) {
	timeout, err := waitDuration(timeout)
	if err != nil {
		return t, errors.Join(ErrNotSent, err)
	}
	c, err := nightly()
	if err != nil {
		return t, errors.Join(ErrNotSent, err)
	}
	t, err = c.inspect(t)
	if err != nil {
		return t, errors.Join(ErrNotSent, err)
	}
	if t.Status != "idle" {
		return t, fmt.Errorf("%w: cmux terminal %q in state %s", ErrNotSent, t.ID, t.Status)
	}
	out, err := c.json(timeout, text, "terminal", t.ID, "send", "--text", "-", "--wait", "idle", "--timeout", durationArg(timeout))
	var receipt struct {
		Terminal, Status string
		Sent             bool
		TimedOut         bool `json:"timed_out"`
	}
	confirmed := json.Unmarshal(out, &receipt) == nil && receipt.Sent && receipt.Terminal == t.ID
	// Nightly can acknowledge submission before its wait for idle expires.
	if confirmed && err != nil {
		if commandExit(err, 124) && receipt.TimedOut && (receipt.Status == "working" || receipt.Status == "blocked") {
			t.Status = receipt.Status
			return t, nil
		}
		t.Status = "unknown"
		return t, errors.Join(ErrSubmitted, err)
	}
	if err != nil {
		t.Status = "unknown"
		// An unconfirmed timeout cannot prove that cmux refused input.
		if commandExit(err, 124) || errors.Is(err, context.DeadlineExceeded) {
			return t, err
		}
		if hasErrorCode(out, err, "agent.waiting_for_input") {
			err = errors.Join(ErrNotSent, err)
			t.Status = "blocked"
		}
		return t, fmt.Errorf("cmux send to %q: %w", t.ID, err)
	}
	if !confirmed {
		t.Status = "unknown"
		return t, errors.New("cmux did not confirm submission to the expected terminal")
	}
	t, err = c.inspect(t)
	if err != nil {
		return t, errors.Join(ErrSubmitted, err)
	}
	return t, nil
}

// Wait waits for a verified worker to reach idle and refreshes its status.
// A cmux timeout leaves the worker pending for later inspection.
func Wait(t Terminal, timeout time.Duration) (Terminal, error) {
	timeout, err := waitDuration(timeout)
	if err != nil {
		return t, err
	}
	c, err := nightly()
	if err != nil {
		return t, err
	}
	t, err = c.inspect(t)
	if err != nil || t.Status == "blocked" || t.Status == "exited" {
		return t, err
	}
	_, err = c.json(timeout, "", "terminal", t.ID, "wait", "--until", "idle", "--timeout", durationArg(timeout))
	if commandExit(err, 124) {
		if t.Status == "idle" {
			t.Status = "unknown"
		}
		return t, nil
	}
	if err != nil {
		t.Status = "unknown"
		return t, fmt.Errorf("cmux wait for %q: %w", t.ID, err)
	}
	return c.inspect(t)
}

// Read returns the screen text of a verified terminal, including a retained
// screen for a worker that is blocked or has exited.
func Read(t Terminal) (string, error) {
	c, err := nightly()
	if err != nil {
		return "", err
	}
	t, err = c.inspect(t)
	if err != nil {
		return "", err
	}
	var screen struct {
		Text *string `json:"text"`
	}
	if err := c.readJSON(&screen, "terminal", t.ID, "screen", "read"); err != nil {
		return "", err
	}
	if screen.Text == nil {
		return "", errors.New("cmux screen response has no text field")
	}
	return *screen.Text, nil
}

// Nightly accepts one unit, unlike time.Duration.String (for example 1m0s).
func durationArg(timeout time.Duration) string {
	return fmt.Sprintf("%dms", 1+(timeout-1)/time.Millisecond)
}

func waitDuration(timeout time.Duration) (time.Duration, error) {
	switch {
	case timeout < 0:
		return 0, errors.New("cmux timeout must be non-negative")
	case timeout == 0:
		return defaultTimeout, nil
	default:
		return timeout, nil
	}
}

func (c cli) readJSON(dst any, args ...string) error {
	out, err := c.json(queryTimeout, "", args...)
	if err != nil {
		return fmt.Errorf("cmux %s: %w", strings.Join(args, " "), err)
	}
	if err := json.Unmarshal(out, dst); err != nil {
		return fmt.Errorf("decode cmux %s: %w", strings.Join(args, " "), err)
	}
	return nil
}

func (c cli) json(timeout time.Duration, input string, args ...string) ([]byte, error) {
	return c.run(timeout+queryTimeout, input, append([]string{"--json"}, args...)...)
}

type cliError struct {
	cause  error
	stderr string
}

func (e *cliError) Error() string {
	if e.stderr == "" {
		return e.cause.Error()
	}
	return e.cause.Error() + ": " + e.stderr
}

func (e *cliError) Unwrap() error { return e.cause }

func (c cli) run(timeout time.Duration, input string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, string(c), args...)
	cmd.WaitDelay = time.Second
	cmd.Stdin = strings.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err == nil {
		return out, nil
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	return out, &cliError{cause: err, stderr: strings.TrimSpace(stderr.String())}
}

func commandExit(err error, code int) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == code
}

func hasErrorCode(out []byte, err error, code string) bool {
	var response struct{ Code string }
	var failure *cliError
	if len(out) == 0 && errors.As(err, &failure) {
		out = []byte(failure.stderr)
	}
	return json.Unmarshal(out, &response) == nil && response.Code == code
}
