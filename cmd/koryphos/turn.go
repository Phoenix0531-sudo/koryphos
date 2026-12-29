package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/curedbylethe/koryphos/internal/runs"
)

func receiveTurn(args []string, stdin io.Reader) error {
	if len(args) != 3 && len(args) != 4 {
		return errors.New("expected turn STATE_HOME RUN TASK with a completion payload")
	}
	harness := "claude"
	if len(args) == 4 {
		harness = "codex"
		stdin = strings.NewReader(args[3])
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

	stateHome, runID, taskID := args[0], args[1], args[2]
	ignored := errors.New("unmatched Codex session")
	err = runs.UpdateResponse(stateHome, runID, func(run *runs.Run) error {
		task := run.Tasks[taskID]
		if task == nil {
			return fmt.Errorf("unknown task %q in run %q", taskID, runID)
		}
		if err := rejectRetired(task); err != nil {
			return err
		}
		record, err := recordedTerminal(task)
		if err != nil {
			return err
		}
		if record.Harness != "" && record.Harness != harness {
			return errors.New("completion payload is from a different harness")
		}
		attempt := submittedAttempt(task, record.Dispatch)
		matched := 0
		if harness == "codex" {
			matched, err = matchCodexBriefs(task, attempt, input)
			if err != nil {
				return err
			}
		}

		knownSession := false
		for _, attempt := range task.Attempts {
			previous := attempt.Response
			if previous == nil || previous.Terminal != record.ID {
				continue
			}
			if previous.Session != session {
				if harness == "codex" && matched == 0 {
					return ignored
				}
				return errors.New("completion payload is from a different session")
			}
			knownSession = true
		}
		if harness == "codex" {
			if matched != 0 {
				attempt = matched
			} else if !knownSession {
				return ignored
			}
		}
		if attempt < 1 {
			return errors.New("no submitted brief for completion payload")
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
	if errors.Is(err, ignored) {
		return nil
	}
	return err
}

func submittedAttempt(task *runs.Task, dispatch string) int {
	switch dispatch {
	case sending, submitted:
		return task.Attempt
	case pending:
		return task.Attempt - 1
	default:
		return 0
	}
}

func matchCodexBriefs(task *runs.Task, last int, input []string) (int, error) {
	if len(input) == 0 {
		return 0, nil
	}
	for i, message := range input {
		input[i] = strings.TrimSpace(message)
	}
	matched, newest := 0, 0
	for candidate := 1; candidate <= last; candidate++ {
		path := task.Attempts[candidate].Brief
		if candidate == task.Attempt {
			path = task.Brief
		}
		index := -1
		if path != "" {
			brief, err := os.ReadFile(path)
			if err != nil {
				return 0, fmt.Errorf("read brief for attempt %d: %w", candidate, err)
			}
			index = slices.Index(input, strings.TrimSpace(string(brief)))
		}
		if matched == candidate-1 && index >= 0 {
			matched = candidate
			input = input[index+1:]
		} else if matched != 0 {
			break
		} else if index >= 0 {
			newest = candidate
		}
	}
	if matched != 0 {
		return matched, nil
	}
	// Compaction can remove the initial brief and leave only later messages.
	return newest, nil
}

func turnReceiver(runID, taskID string) ([]string, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	dir, err := runs.Dir(runID)
	if err != nil {
		return nil, err
	}
	stateHome := filepath.Dir(filepath.Dir(dir))
	return []string{executable, "turn", stateHome, runID, taskID}, nil
}
