package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/curedbylethe/koryphos/internal/runs"
)

type workerResponse struct {
	Run        string    `json:"run"`
	Task       string    `json:"task"`
	Attempt    int       `json:"attempt"`
	Session    string    `json:"session"`
	Turn       string    `json:"turn"`
	ReceivedAt time.Time `json:"received_at"`
	Text       string    `json:"text"`
}

func workerResult(runID, taskID string, args []string) (any, error) {
	set := flags("worker result")
	attempt := set.Int("attempt", 0, "attempt number")
	if err := parse(set, args); err != nil {
		return nil, err
	}
	if set.NFlag() != 0 && *attempt <= 0 {
		return nil, errors.New("-attempt must be positive")
	}
	run, err := runs.Load(runID)
	if err != nil {
		return nil, err
	}
	task := run.Tasks[taskID]
	if task == nil {
		return nil, fmt.Errorf("unknown task %q in run %q", taskID, runID)
	}
	if *attempt == 0 {
		*attempt = task.Attempt
	}
	response := task.Attempts[*attempt].Response
	if response == nil {
		return nil, missingResponse(task, *attempt)
	}
	text, err := run.ResponseText(*response)
	if err != nil {
		return nil, err
	}
	return workerResponse{runID, taskID, response.Attempt, response.Session, response.Turn, response.ReceivedAt, text}, nil
}

func missingResponse(task *runs.Task, attempt int) error {
	message := fmt.Sprintf("no stored response for task %q attempt %d. worker inspect shows only the screen, which may be cut", task.ID, attempt)
	record, _ := recordedTerminal(task)
	if record.Harness == "" {
		var config struct{ Harness string }
		if json.Unmarshal(task.Config, &config) == nil {
			record.Harness = config.Harness
		}
	}
	if record.Harness == "opencode" {
		message += ". OpenCode has no completion interface"
	}
	return errors.New(message)
}
