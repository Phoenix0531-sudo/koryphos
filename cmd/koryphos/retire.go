package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/curedbylethe/koryphos/internal/runs"
	"github.com/curedbylethe/koryphos/internal/transport"
)

func (c cli) retire(runID, taskID, reason string, confirmStopped bool) (*runs.Task, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return nil, errors.New("-reason is required")
	}
	previous, err := loadTask(runID, taskID)
	if err != nil {
		return nil, err
	}
	switch previous.State {
	case "reported", "reviewed", "retired":
		return nil, fmt.Errorf("cannot retire task %q in state %s", taskID, previous.State)
	}
	confirmed, err := c.retirementEvidence(previous, confirmStopped)
	if err != nil {
		return nil, err
	}
	if confirmed {
		reason += " (manager confirmed worker stopped)"
	}
	run, err := runs.Update(runID, func(run *runs.Run) error {
		if current := run.Tasks[taskID]; current == nil || !sameSnapshot(current, previous) {
			return errors.New("worker changed while verifying retirement eligibility")
		}
		return run.Retire(taskID, reason)
	})
	if err != nil {
		return nil, err
	}
	return run.Tasks[taskID], nil
}

func (c cli) retirementEvidence(task *runs.Task, confirmStopped bool) (bool, error) {
	if len(task.Terminal) == 0 || string(task.Terminal) == "null" {
		if confirmStopped {
			return true, nil
		}
		return false, errors.New("no recorded terminal. Verify the worker stopped and use -confirm-stopped")
	}
	record, err := recordedTerminal(task)
	if err != nil {
		return false, err
	}
	if record.Status == "exited" {
		return false, nil
	}
	observed, inspectErr := c.observe(record)
	if inspectErr == nil && observed.Status == "exited" {
		return false, nil
	}

	hasProcess := record.PID != 0 || record.StartTime != ""
	var processErr error
	if hasProcess {
		var gone bool
		gone, processErr = c.terminal.processGone(record.ProcessIdentity)
		if gone && processErr == nil {
			return false, nil
		}
	}

	if errors.Is(inspectErr, transport.ErrTerminalMissing) {
		switch {
		case processErr != nil:
			return false, fmt.Errorf("terminal is gone but the recorded process could not be checked: %w", processErr)
		case hasProcess:
			return false, fmt.Errorf("process PID %d is still alive. cmux can take several seconds to end the process after the tab closes. Try again shortly", record.PID)
		case confirmStopped:
			return true, nil
		default:
			return false, errors.New("terminal is gone and no process identity was recorded. Verify the worker stopped and use -confirm-stopped")
		}
	}
	if inspectErr != nil {
		return false, fmt.Errorf("cannot verify terminal for retirement: %w", inspectErr)
	}

	next := withObservation(task, record, observed, nil)
	switch {
	case next.Status == "working":
		return false, errors.New("worker is still working")
	case next.Status == "blocked" && (next.State == "working" || next.Turn == running):
		return false, errors.New("worker is at a dialog in the middle of a turn")
	case next.Status == "blocked" && !strings.HasPrefix(next.Kind, "startup/"):
		return false, errors.New("worker is at a dialog. Retirement requires a startup dialog or a stopped worker")
	case next.Status == "idle" || next.Status == "blocked":
		switch {
		case next.Dispatch == sending || next.Dispatch == "":
			return false, errors.New("brief submission is unconfirmed in a live terminal")
		case next.Turn == running:
			return false, errors.New("worker has a running turn")
		case next.Turn == "" && next.Dispatch == submitted:
			return false, errors.New("worker turn could not be verified")
		case next.Dispatch == submitted && !turnOver(next.Turn):
			return false, errors.New("submitted brief may still start. Close the tab and try again after the worker process ends")
		default:
			return false, nil
		}
	default:
		return false, fmt.Errorf("worker is %s. Retirement requires verified exit, a gone process, a prompt or a startup dialog", next.Status)
	}
}
