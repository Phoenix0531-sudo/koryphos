package runs

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const (
	readAccess  = "read-only"
	writeAccess = "write"
)

func configuredAccess(config json.RawMessage) string {
	var settings struct {
		Sandbox string `json:"sandbox"`
	}
	if json.Unmarshal(config, &settings) == nil {
		switch settings.Sandbox {
		case "read-only", "plan":
			return readAccess
		}
	}
	return writeAccess
}

func (task *Task) access() string {
	if task.Access == "" {
		return configuredAccess(task.Config)
	}
	return task.Access
}

func (r *Run) checkOwnership(tree, access string) error {
	app := filepath.Dir(r.dir)
	entries, err := os.ReadDir(app)
	if err != nil {
		return err
	}
	var conflict error
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		run := r
		if id := entry.Name(); id != r.ID {
			dir := filepath.Join(app, id)
			// A run may be created concurrently, but its first ledger is empty.
			if _, err := os.Lstat(filepath.Join(dir, ledgerName)); errors.Is(err, os.ErrNotExist) {
				continue
			}
			run, err = Load(id)
			if err != nil {
				return fmt.Errorf("check ownership for run %q: %w", id, err)
			}
			if !samePath(run.Repo, r.Repo) {
				continue
			}
		}
		for _, task := range run.Tasks {
			if conflict == nil && task.holdsSlot() && (access != readAccess || task.access() != readAccess) &&
				samePath(tree, task.Tree) {
				conflict = worktreeHolder(run.ID, task)
			}
		}
	}
	return conflict
}

func worktreeHolder(runID string, task *Task) error {
	return fmt.Errorf("run %q task %q (%s) holds its worktree and must be reported, retired or stopped first",
		runID, task.ID, task.State)
}

func samePath(a, b string) bool {
	if a == b {
		return true
	}
	left, err := os.Stat(a)
	if err != nil {
		return false
	}
	right, err := os.Stat(b)
	return err == nil && os.SameFile(left, right)
}
