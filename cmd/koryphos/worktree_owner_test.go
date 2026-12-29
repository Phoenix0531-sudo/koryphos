package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/curedbylethe/koryphos/internal/runs"
	"github.com/curedbylethe/koryphos/internal/transport"
)

func TestWorkerStartReplaces(t *testing.T) {
	f := fixture(t, 2)
	f.terminal.start = blockedTestWorker
	checkWorkerResult(t, f.terminal, 3, "original", "dialog", "worker", "start", "run", "original", "-brief", f.brief)

	args := []string{"worker", "start", "run", "next", "-brief", f.brief, "-replaces", "original"}
	if code, _, stderr := invoke(f.terminal, args...); code == 0 || !strings.Contains(stderr, `task "original" (blocked)`) {
		t.Fatalf("replacement of a blocked worker = (%d, %q)", code, stderr)
	}
	if _, err := runs.Update("run", func(r *runs.Run) error {
		r.Tasks["original"].State = "reported"
		r.Tasks["original"].Report = "Report contents"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	checkWorkerResult(t, f.terminal, 3, "next", "dialog", args...)
	task := mustTask(t, "next")
	if task.Replaces != "run/original" || task.Handoff == nil || task.Handoff.Head != f.revision {
		t.Fatalf("CLI handoff = %+v, evidence = %+v", task, task.Handoff)
	}
}

func TestResumePreservesRetiredWorker(t *testing.T) {
	for _, missing := range []bool{false, true} {
		name := "live"
		if missing {
			name = "missing"
		}
		t.Run(name, func(t *testing.T) {
			f := fixture(t, 1)
			f.terminal.start = blockedTestWorker
			checkWorkerResult(t, f.terminal, 3, "original", "dialog", "worker", "start", "run", "original", "-brief", f.brief)
			if _, err := runs.Update("run", func(r *runs.Run) error {
				return r.Retire("original", "worker stopped")
			}); err != nil {
				t.Fatal(err)
			}
			before := mustTask(t, "original")
			checkWorkerResult(t, f.terminal, 3, "next", "dialog", "worker", "start", "run", "next", "-brief", f.brief, "-replaces", "original")
			f.terminal.inspect = func(terminal transport.Terminal, _ bool) (transport.Terminal, error) {
				if terminal.ID == workerName("run", "original") {
					t.Error("resume inspected a retired worker")
					if missing {
						return terminal, errors.New("terminal missing")
					}
					terminal.Status = "idle"
				}
				return terminal, nil
			}
			mustInvoke(t, f.terminal, "resume", "run")
			if after := mustTask(t, "original"); !sameSnapshot(after, before) {
				t.Fatalf("resume changed retired worker: %+v", after)
			}
		})
	}
}

func TestLateDispatchWritesPreserveRetiredWorker(t *testing.T) {
	fixture(t, 1)
	if _, err := runs.Reserve("run", runs.Reservation{ID: "original", Tree: ".", Brief: "brief"}); err != nil {
		t.Fatal(err)
	}
	late := terminalRecord{Terminal: transport.Terminal{ID: "term_original"}, Dispatch: sending}
	if _, err := runs.Update("run", func(r *runs.Run) error {
		return r.Retire("original", "worker stopped")
	}); err != nil {
		t.Fatal(err)
	}
	before := mustTask(t, "original")
	if _, err := (cli{}).recordLaunch("run", "original", late.Terminal, nil); err == nil {
		t.Error("recorded a late launch on a retired task")
	}
	if after := mustTask(t, "original"); !sameSnapshot(after, before) {
		t.Errorf("late launch changed retired worker: %+v", after)
	}

	submittedFixture(t)
	claimed, err := updateTask("run", "task", func(task *runs.Task) error {
		record, err := recordedTerminal(task)
		if err != nil {
			return err
		}
		record.Dispatch = sending
		return storeTerminal(task, record)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runs.Update("run", func(r *runs.Run) error {
		return r.Retire("task", "worker stopped")
	}); err != nil {
		t.Fatal(err)
	}
	before = mustTask(t, "task")
	record, err := recordedTerminal(claimed)
	if err != nil {
		t.Fatal(err)
	}
	record.Dispatch = submitted
	if _, err := recordSubmission("run", claimed, record); err == nil {
		t.Error("recorded a late submission on a retired task")
	}
	if after := mustTask(t, "task"); !sameSnapshot(after, before) {
		t.Errorf("late submission changed retired worker: %+v", after)
	}
}
