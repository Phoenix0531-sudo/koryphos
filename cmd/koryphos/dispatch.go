package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"time"

	"github.com/curedbylethe/koryphos/internal/runs"
	"github.com/curedbylethe/koryphos/internal/transport"
)

type terminalAPI struct {
	doctor  func() (string, error)
	start   func(string, string, string, string, string, []string) (transport.Terminal, error)
	inspect func(transport.Terminal) (transport.Terminal, error)
	send    func(transport.Terminal, string, time.Duration) (transport.Terminal, error)
	wait    func(transport.Terminal, time.Duration) (transport.Terminal, error)
	read    func(transport.Terminal) (string, error)
}

var systemTerminal = terminalAPI{
	doctor: transport.Doctor, start: transport.Start, inspect: transport.Inspect,
	send: transport.Send, wait: transport.Wait, read: transport.Read,
}

const (
	pending   = "pending"
	sending   = "sending"
	submitted = "submitted"
	stopped   = "stopped"
)

type pendingTimeout struct {
	taskID string
}

func (e pendingTimeout) Error() string {
	return fmt.Sprintf("task %q timed out with terminal work pending", e.taskID)
}

func timedOut(err error) bool {
	var exit *exec.ExitError
	return errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &exit) && exit.ExitCode() == 124)
}

type terminalRecord struct {
	transport.Terminal
	Dispatch string `json:"dispatch,omitempty"`
}

func recordedTerminal(task *runs.Task) (terminalRecord, error) {
	var record terminalRecord
	if len(task.Terminal) != 0 {
		if err := json.Unmarshal(task.Terminal, &record); err != nil {
			return record, fmt.Errorf("decode recorded terminal for %q: %w", task.ID, err)
		}
	}
	if record.ID == "" {
		return record, fmt.Errorf("task %q has no recorded terminal identity", task.ID)
	}
	return record, nil
}

func storeTerminal(task *runs.Task, record terminalRecord) error {
	// Keep free-form transport replies out of the run ledger.
	record.Reply = ""
	data, err := json.Marshal(record)
	if err == nil {
		task.Terminal = data
	}
	return err
}

func sameTerminal(old, observed transport.Terminal) bool {
	return old.ID != "" && old.ID == observed.ID &&
		(old.Tab == "" || old.Tab == observed.Tab) &&
		(old.Pane == "" || old.Pane == observed.Pane) &&
		(old.Workspace == "" || old.Workspace == observed.Workspace) &&
		(old.Name == "" || old.Name == observed.Name)
}

func verifyTerminal(old, observed transport.Terminal, err error) error {
	if err != nil {
		return err
	}
	if !sameTerminal(old, observed) {
		return errors.New("recorded terminal identity could not be verified")
	}
	return nil
}

func recordLaunch(runID, taskID string, terminal transport.Terminal, launchErr error) (*runs.Task, error) {
	return updateTask(runID, taskID, func(task *runs.Task) error {
		if len(task.Terminal) != 0 {
			return errors.New("worker already has a recorded terminal")
		}
		if terminal.ID != "" {
			if err := storeTerminal(task, terminalRecord{terminal, pending}); err != nil {
				return err
			}
		}
		if task.State != "reserved" && task.State != "uncertain" {
			return nil
		}
		if launchErr != nil || terminal.ID == "" {
			task.State, task.Blocker = "uncertain", "launch did not confirm a terminal"
			if terminal.ID != "" {
				task.Blocker = "launch returned an error with a terminal identity"
			}
			return nil
		}
		applyObservation(task, terminalRecord{terminal, pending}, nil)
		return nil
	})
}

func (c cli) dispatch(runID string, task *runs.Task, brief string) (*runs.Task, error) {
	record, err := recordedTerminal(task)
	if err != nil {
		return nil, err
	}
	if !mayDispatch(task, record) {
		return nil, fmt.Errorf("task %q cannot submit a brief in state %s (dispatch %q)", task.ID, task.State, record.Dispatch)
	}
	content, err := os.ReadFile(task.Brief)
	if err != nil {
		return nil, fmt.Errorf("read reserved brief: %w", err)
	}
	if string(content) != brief {
		return nil, errors.New("brief differs from the reserved brief")
	}

	observed, inspectErr := c.terminal.inspect(record.Terminal)
	inspectErr = verifyTerminal(record.Terminal, observed, inspectErr)
	if inspectErr != nil || observed.Status == "blocked" || observed.Status == "exited" {
		saved, err := recordObservation(runID, task, record, observed, inspectErr)
		return saved, errors.Join(inspectErr, err)
	}
	record.Terminal = observed
	ready, waitErr := c.terminal.wait(observed, sendTimeout)
	if waitErr != nil || ready.Status != "idle" {
		return finishWait(runID, task, record, ready, waitErr)
	}
	if identityErr := verifyTerminal(observed, ready, nil); identityErr != nil {
		_, err := recordObservation(runID, task, record, ready, identityErr)
		return nil, errors.Join(identityErr, err)
	}

	if _, err := refreshGit(runID); err != nil {
		return nil, err
	}

	// Commit dispatch intent before the only call that can submit input.
	record.Terminal, record.Dispatch = ready, sending
	claimed, err := updateTask(runID, task.ID, func(current *runs.Task) error {
		if !sameSnapshot(current, task) {
			return errors.New("worker changed while waiting for readiness")
		}
		current.State, current.Blocker = "uncertain", "brief submission has not been confirmed"
		return storeTerminal(current, record)
	})
	if err != nil {
		return nil, err
	}

	result, sendErr := c.terminal.send(ready, string(content), sendTimeout)
	sendErr = verifyTerminal(ready, result, sendErr)
	if sendErr != nil && !timedOut(sendErr) && result.Status == "exited" && sameTerminal(ready, result) {
		// Send can return a verified exit with an error when its preflight rejects the worker.
		record.Dispatch = stopped
		_, err := recordSubmission(runID, claimed, record, result, nil)
		return nil, errors.Join(sendErr, err)
	}
	if timedOut(sendErr) || (sendErr == nil && (result.Status == "unknown" || result.Status == "")) {
		result.Status = "unknown"
		_, err := recordSubmission(runID, claimed, record, result, sendErr)
		return nil, errors.Join(pendingTimeout{task.ID}, err)
	}
	if sendErr == nil {
		record.Dispatch = submitted
	}
	saved, err := recordSubmission(runID, claimed, record, result, sendErr)
	if sendErr != nil {
		return nil, errors.Join(fmt.Errorf("brief submission is unconfirmed: %w", sendErr), err)
	}
	return saved, err
}

func recordSubmission(runID string, claimed *runs.Task, record terminalRecord, result transport.Terminal, sendErr error) (*runs.Task, error) {
	return updateTask(runID, claimed.ID, func(task *runs.Task) error {
		current, err := recordedTerminal(task)
		if err != nil {
			return err
		}
		if current.Dispatch != sending || task.Attempt != claimed.Attempt || !sameTerminal(record.Terminal, current.Terminal) {
			return errors.New("worker dispatch record changed during submission")
		}
		if sendErr == nil {
			current.Dispatch = record.Dispatch
		}
		if current.Status != "exited" || (record.Dispatch == stopped && current.Exit == nil) {
			if sendErr == nil {
				current.Terminal = result
			} else {
				current.Status = "unknown"
			}
		}
		applyObservation(task, current, sendErr)
		return storeTerminal(task, current)
	})
}

func mayDispatch(task *runs.Task, record terminalRecord) bool {
	return record.Dispatch == pending &&
		(task.State == "active" || task.State == "blocked" || task.State == "uncertain")
}

func sameSnapshot(current, previous *runs.Task) bool {
	return current.Attempt == previous.Attempt && current.State == previous.State &&
		current.Blocker == previous.Blocker && sameJSON(current.Terminal, previous.Terminal)
}

func sameJSON(a, b json.RawMessage) bool {
	if bytes.Equal(a, b) {
		return true
	}
	var left, right bytes.Buffer
	return json.Compact(&left, a) == nil && json.Compact(&right, b) == nil && bytes.Equal(left.Bytes(), right.Bytes())
}

func recordObservation(runID string, previous *runs.Task, record terminalRecord, observed transport.Terminal, observationErr error) (*runs.Task, error) {
	switch {
	case record.Status == "exited":
		// A later lookup cannot undo an exit verified for this identity.
		observationErr = nil
	case observationErr != nil:
		record.Status = "unknown"
	default:
		record.Terminal = observed
	}
	return updateTask(runID, previous.ID, func(task *runs.Task) error {
		if !sameSnapshot(task, previous) {
			return nil
		}
		applyObservation(task, record, observationErr)
		return storeTerminal(task, record)
	})
}

func applyObservation(task *runs.Task, record terminalRecord, observationErr error) {
	switch task.State {
	case "reported", "reviewed", "failed":
		return
	case "stale":
		if observationErr == nil && record.Status == "exited" && record.Dispatch != sending {
			switch task.StaleFrom {
			case "reserved", "active", "uncertain", "blocked":
				// Keep the Git evidence stale while releasing the stopped worker's slot.
				task.StaleFrom = "failed"
			}
		}
		return
	}
	switch {
	case record.Dispatch == sending || record.Dispatch == "":
		task.State, task.Blocker = "uncertain", "brief submission has not been confirmed"
	case observationErr != nil:
		task.State, task.Blocker = "uncertain", "cannot confirm terminal state: "+observationErr.Error()
	case record.Status == "exited":
		task.State, task.Blocker = "failed", "terminal exited before an explicit report"
	case record.Status == "blocked":
		task.State, task.Blocker = "blocked", "terminal requires manual resolution"
	case record.Status == "unknown" || record.Status == "":
		task.State, task.Blocker = "uncertain", "terminal state is unknown"
	case record.Dispatch == pending:
		task.State, task.Blocker = "active", "brief pending submission"
	default:
		task.State, task.Blocker = "active", ""
	}
}

func (c cli) wait(runID, taskID string, timeout time.Duration) (*runs.Task, error) {
	task, err := loadTask(runID, taskID)
	if err != nil {
		return nil, err
	}
	record, err := recordedTerminal(task)
	if err != nil {
		return nil, err
	}
	observed, waitErr := c.terminal.wait(record.Terminal, timeout)
	return finishWait(runID, task, record, observed, waitErr)
}

func finishWait(runID string, task *runs.Task, record terminalRecord, observed transport.Terminal, waitErr error) (*runs.Task, error) {
	observationErr := verifyTerminal(record.Terminal, observed, waitErr)
	if timedOut(waitErr) && sameTerminal(record.Terminal, observed) {
		observationErr = nil
	}
	current, err := recordObservation(runID, task, record, observed, observationErr)
	if timedOut(waitErr) || (observationErr == nil && observed.Status != "idle" &&
		observed.Status != "blocked" && observed.Status != "exited") {
		return nil, errors.Join(pendingTimeout{task.ID}, err)
	}
	return current, errors.Join(observationErr, err)
}

func (c cli) inspect(runID, taskID string) (any, error) {
	task, err := loadTask(runID, taskID)
	if err != nil {
		return nil, err
	}
	record, err := recordedTerminal(task)
	if err != nil {
		return nil, err
	}
	observed, inspectErr := c.terminal.inspect(record.Terminal)
	inspectErr = verifyTerminal(record.Terminal, observed, inspectErr)
	current, err := recordObservation(runID, task, record, observed, inspectErr)
	if err != nil {
		return nil, err
	}
	if inspectErr != nil {
		return nil, inspectErr
	}
	screen, err := c.terminal.read(observed)
	return struct {
		Task   *runs.Task `json:"task"`
		Screen string     `json:"screen"`
	}{current, screen}, err
}

func (c cli) resume(runID string) (*runs.Run, error) {
	run, err := refreshGit(runID)
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(run.Tasks))
	for id := range run.Tasks {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		task := run.Tasks[id]
		record, err := recordedTerminal(task)
		if err != nil {
			if _, err := markUnrecorded(runID, task); err != nil {
				return nil, err
			}
			continue
		}
		observed, inspectErr := c.terminal.inspect(record.Terminal)
		inspectErr = verifyTerminal(record.Terminal, observed, inspectErr)
		if _, err := recordObservation(runID, task, record, observed, inspectErr); err != nil {
			return nil, err
		}
	}
	return runs.Load(runID)
}

func markUnrecorded(runID string, previous *runs.Task) (*runs.Task, error) {
	return updateTask(runID, previous.ID, func(task *runs.Task) error {
		if sameSnapshot(task, previous) {
			switch task.State {
			case "reserved", "active", "blocked", "uncertain":
				task.State = "uncertain"
				task.Blocker = "launch has no verifiable terminal identity for " + workerName(runID, task.ID)
			}
		}
		return nil
	})
}
