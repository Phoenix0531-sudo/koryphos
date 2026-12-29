package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/curedbylethe/koryphos/internal/runs"
)

func receiveTurn(args []string, stdin io.Reader) error {
	if len(args) != 2 && len(args) != 3 {
		return errors.New("expected turn RUN TASK with a completion payload")
	}
	harness := "claude"
	if len(args) == 3 {
		harness = "codex"
		stdin = strings.NewReader(args[2])
	}
	data, err := io.ReadAll(stdin)
	if err != nil {
		return err
	}
	var session, turn string
	var message *string
	var input []string
	if harness == "codex" {
		var event struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(data, &event); err != nil {
			return fmt.Errorf("decode completion payload: %w", err)
		}
		if event.Type != "agent-turn-complete" {
			return nil
		}
		var payload struct {
			Session string   `json:"thread-id"`
			Turn    string   `json:"turn-id"`
			Input   []string `json:"input-messages"`
			Message *string  `json:"last-assistant-message"`
		}
		if err := json.Unmarshal(data, &payload); err != nil {
			return fmt.Errorf("decode completion payload: %w", err)
		}
		session, turn, message, input = payload.Session, payload.Turn, payload.Message, payload.Input
	} else {
		var event struct {
			Name string `json:"hook_event_name"`
		}
		if err := json.Unmarshal(data, &event); err != nil {
			return fmt.Errorf("decode completion payload: %w", err)
		}
		if event.Name != "Stop" {
			return nil
		}
		var payload struct {
			Session string  `json:"session_id"`
			Turn    string  `json:"prompt_id"`
			Message *string `json:"last_assistant_message"`
		}
		if err := json.Unmarshal(data, &payload); err != nil {
			return fmt.Errorf("decode completion payload: %w", err)
		}
		session, turn, message = payload.Session, payload.Turn, payload.Message
	}
	if session == "" || message == nil || (harness == "codex" && turn == "") {
		return errors.New("completion payload is missing session, turn or message")
	}

	runID, taskID := args[0], args[1]
	return runs.UpdateResponse(runID, func(run *runs.Run) error {
		task := run.Tasks[taskID]
		if task == nil {
			return fmt.Errorf("unknown task %q in run %q", taskID, runID)
		}
		record, err := recordedTerminal(task)
		if err != nil {
			return err
		}
		if record.Harness != "" && record.Harness != harness {
			return errors.New("completion payload is from a different harness")
		}
		for _, attempt := range task.Attempts {
			previous := attempt.Response
			if previous != nil && previous.Terminal == record.ID && previous.Session != session {
				return errors.New("completion payload is from a different session")
			}
		}

		attempt, err := responseAttempt(task, record.Dispatch, input)
		if err != nil {
			return err
		}
		if err := run.StoreResponse(task, runs.Response{
			Attempt: attempt, Session: session, Turn: turn, Terminal: record.ID,
		}, *message); err != nil {
			return err
		}
		if attempt == task.Attempt {
			record.Turn = finished
			return storeTerminal(task, record)
		}
		return nil
	})
}

func responseAttempt(task *runs.Task, dispatch string, input []string) (int, error) {
	attempt := task.Attempt
	switch dispatch {
	case sending, submitted:
	case pending:
		attempt--
	default:
		attempt = 0
	}
	if attempt < 1 {
		return 0, errors.New("no submitted brief for completion payload")
	}
	if len(input) == 0 {
		return attempt, nil
	}
	messages := make(map[string]bool, len(input))
	for _, message := range input {
		messages[strings.TrimSpace(message)] = true
	}
	// Search newest first so reusing a brief selects its latest submission.
	for candidate := attempt; candidate > 0; candidate-- {
		path := task.Attempts[candidate].Brief
		if candidate == task.Attempt {
			path = task.Brief
		}
		if path == "" {
			continue
		}
		brief, err := os.ReadFile(path)
		if err != nil {
			return 0, fmt.Errorf("read brief for attempt %d: %w", candidate, err)
		}
		if messages[strings.TrimSpace(string(brief))] {
			return candidate, nil
		}
	}
	return attempt, nil
}

func turnReceiver(runID, taskID string) ([]string, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return []string{executable, "turn", runID, taskID}, nil
}
