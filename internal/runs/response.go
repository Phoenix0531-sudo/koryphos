package runs

import (
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

type AttemptRecord struct {
	Brief    string    `json:"brief,omitempty"`
	Response *Response `json:"response,omitempty"`
}

type Response struct {
	Attempt    int       `json:"attempt"`
	Session    string    `json:"session"`
	Turn       string    `json:"turn"`
	Terminal   string    `json:"terminal"`
	File       string    `json:"file"`
	Bytes      int       `json:"bytes"`
	ReceivedAt time.Time `json:"received_at"`
}

// UpdateResponse bounds lock contention so the receiver can return to the harness.
func UpdateResponse(stateHome, id string, change func(*Run) error) error {
	dir, err := runDir(stateHome, id)
	if err != nil {
		return err
	}
	_, err = updateWithLock(id, dir, change, os.Rename, func(dir string) (*os.File, error) {
		return lockRunFor(dir, 5*time.Second)
	})
	return err
}

func (r *Run) StoreResponse(task *Task, response Response, text string) error {
	if err := checkRunDir(r.dir); err != nil {
		return err
	}
	// A stopped or rejected update may leave an unreferenced file. A later
	// receipt gets a fresh filename and cannot overwrite committed data.
	file, err := os.CreateTemp(r.dir, task.ID+"-*.response")
	if err != nil {
		return err
	}
	path := file.Name()
	_, err = file.WriteString(text)
	if err := finishFile(file, err); err != nil {
		os.Remove(path)
		return err
	}
	if err := syncDir(r.dir); err != nil {
		os.Remove(path)
		return err
	}
	response.File = path
	response.Bytes = len(text)
	response.ReceivedAt = time.Now().UTC()
	record := task.Attempts[response.Attempt]
	record.Response = &response
	task.SaveAttempt(response.Attempt, record)
	return nil
}

func (r *Run) ResponseText(response Response) (string, error) {
	if filepath.Dir(response.File) != r.dir {
		return "", fmt.Errorf("response file is outside run %q", r.ID)
	}
	file, err := openPrivate(response.File, syscall.O_RDONLY)
	if err != nil {
		return "", err
	}
	defer file.Close()
	text, err := io.ReadAll(file)
	if err == nil && len(text) != response.Bytes {
		err = fmt.Errorf("stored response has an unexpected byte count")
	}
	return string(text), err
}

// SaveAttempt replaces the map so the update's task snapshot can detect changes.
func (task *Task) SaveAttempt(attempt int, record AttemptRecord) {
	updated := make(map[int]AttemptRecord, len(task.Attempts)+1)
	maps.Copy(updated, task.Attempts)
	updated[attempt] = record
	task.Attempts = updated
}
