package main

import (
	"strings"
	"testing"

	"github.com/curedbylethe/koryphos/internal/runs"
)

func TestWorkerStartReplaces(t *testing.T) {
	f := fixture(t, 2)
	f.terminal.start = blockedTestWorker
	mustInvoke(t, f.terminal, "worker", "start", "run", "original", "-brief", f.brief)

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
	mustInvoke(t, f.terminal, args...)
	task := mustTask(t, "next")
	if task.Replaces != "run/original" || task.Handoff == nil || task.Handoff.Head != f.revision {
		t.Fatalf("CLI handoff = %+v, evidence = %+v", task, task.Handoff)
	}
}
