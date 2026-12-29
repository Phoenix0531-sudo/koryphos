package runs

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestConcurrentReservations(t *testing.T) {
	repo := testRepo(t)
	for _, test := range []struct {
		name      string
		limit     int
		duplicate bool
		want      int
	}{
		{name: "limit", limit: 3, want: 3},
		{name: "duplicate", limit: 12, duplicate: true, want: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := testRun(t, repo, test.limit)
			const writers = 12
			start := make(chan struct{})
			results := make(chan error, writers)
			var group sync.WaitGroup
			for i := 0; i < writers; i++ {
				id := "task"
				if !test.duplicate {
					id = fmt.Sprintf("task-%02d", i)
				}
				group.Add(1)
				go func() {
					defer group.Done()
					<-start
					_, err := Reserve(r.ID, Reservation{
						ID: id, Tree: repo, Brief: id, Config: json.RawMessage(`{"sandbox":"read-only"}`),
					})
					results <- err
				}()
			}
			close(start)
			group.Wait()
			close(results)
			accepted := 0
			for err := range results {
				if err == nil {
					accepted++
					continue
				}
				want := "concurrency limit"
				if test.duplicate {
					want = "already exists"
				}
				if !strings.Contains(err.Error(), want) {
					t.Errorf("unexpected update failure: %v", err)
				}
			}
			got, err := Load(r.ID)
			if err != nil {
				t.Fatal(err)
			}
			if accepted != test.want || len(got.Tasks) != test.want {
				t.Fatalf("accepted %d updates, persisted %d tasks, want %d", accepted, len(got.Tasks), test.want)
			}
			for id, task := range got.Tasks {
				brief, err := os.ReadFile(task.Brief)
				if err != nil || string(brief) != id {
					t.Fatalf("brief for %s = %q, %v", id, brief, err)
				}
			}
		})
	}
}

func TestUpdateFailurePreservesLedger(t *testing.T) {
	repo := testRepo(t)
	r := testRun(t, repo, 1)
	dir, err := Dir(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	stable := reserveTask(t, r.ID, "stable", repo)
	ledger := filepath.Join(dir, ledgerName)
	before, err := os.ReadFile(ledger)
	if err != nil {
		t.Fatal(err)
	}
	abort := errors.New("stop")
	if _, err := Update(r.ID, func(r *Run) error {
		r.Tasks[stable.ID].Blocker = "unpublished"
		return abort
	}); !errors.Is(err, abort) {
		t.Fatalf("update error = %v, want callback error", err)
	}
	if _, err := Update(r.ID, func(r *Run) error {
		r.Tasks[stable.ID].Terminal = json.RawMessage("{")
		return nil
	}); err == nil {
		t.Fatal("invalid JSON update succeeded")
	}
	after, err := os.ReadFile(ledger)
	if err != nil || string(before) != string(after) {
		t.Fatalf("failed updates changed ledger: %s, %v", after, err)
	}
}

func TestStatePath(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", "")
	got, err := Dir("release.1")
	want := filepath.Join(os.Getenv("HOME"), ".local", "state", "koryphos", "release.1")
	if err != nil || got != want {
		t.Fatalf("Dir = %q, %v, want %q", got, err, want)
	}
	for _, name := range []string{"", ".", "..", "/absolute", "sub/path", "sub\\path", " spaces", "x\x00"} {
		if _, err := Dir(name); err == nil {
			t.Errorf("accepted run name %q", name)
		}
	}
	t.Setenv("XDG_STATE_HOME", "relative")
	if _, err := Dir("valid"); err == nil {
		t.Fatal("accepted relative state home")
	}
}

func TestRejectSharedAndSymlinkRunDirectory(t *testing.T) {
	repo := testRepo(t)
	r := testRun(t, repo, 1)
	dir, err := Dir(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(r.ID); err == nil {
		t.Fatal("opened a shared ledger directory")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	link, err := Dir("alias")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Create("alias", repo, 1); err == nil {
		t.Fatal("created ledger through a run directory symlink")
	}
	if _, err := Load("alias"); err == nil {
		t.Fatal("loaded ledger through a run directory symlink")
	}
}
