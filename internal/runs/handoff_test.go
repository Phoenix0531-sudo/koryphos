package runs

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestHandoffPreservesSourceWorktree(t *testing.T) {
	repo := testRepo(t)
	source := filepath.Join(t.TempDir(), "source")
	testGit(t, repo, "worktree", "add", "-b", "source", source)
	first := testRun(t, repo, 3)
	second := anotherRun(t, "second", repo, 3)
	original := reserveTask(t, first.ID, "original", source)

	const (
		unstaged  = "unstaged.txt"
		staged    = "staged.txt"
		oldName   = "old name.txt"
		newName   = "new \"name\".txt"
		untracked = "new folder/untracked file\nwith a newline.txt"
	)
	write := func(name, contents string) {
		t.Helper()
		path := filepath.Join(source, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(unstaged, "first")
	write(staged, "second")
	write(oldName, "rename this")
	testGit(t, source, "add", "--", unstaged, staged, oldName)
	testGit(t, source, "commit", "-m", "worker change")
	head := testGit(t, source, "rev-parse", "HEAD")
	if head == original.Start {
		t.Fatal("source HEAD did not advance")
	}
	write(unstaged, "changed")
	write(staged, "staged change")
	testGit(t, source, "add", "--", staged)
	testGit(t, source, "mv", "--", oldName, newName)
	write(untracked, "untracked contents")
	testGit(t, source, "config", "status.renames", "false")
	testGit(t, source, "config", "status.showUntrackedFiles", "no")

	paths := []string{unstaged, staged, newName, untracked}
	var snapshotPaths []string
	for _, name := range paths {
		snapshotPaths = append(snapshotPaths, filepath.Join(source, name))
	}
	for _, name := range []string{"HEAD", "index", "refs/heads/source"} {
		snapshotPaths = append(snapshotPaths, testGit(t, source, "rev-parse", "--path-format=absolute", "--git-path", name))
	}
	before := make(map[string][]byte)
	for _, path := range snapshotPaths {
		contents, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		before[path] = contents
	}
	reportTask(t, first.ID, original.ID)

	// Publish a new ledger snapshot while Git captures the handoff.
	ledger := filepath.Join(first.dir, ledgerName)
	data, err := os.ReadFile(ledger)
	if err != nil {
		t.Fatal(err)
	}
	updated := bytes.Replace(data, []byte(`"objective": "`+original.Objective+`"`),
		[]byte(`"objective": "another/objective"`), 1)
	if bytes.Equal(data, updated) {
		t.Fatal("fixture ledger did not contain the original objective")
	}
	replacement := filepath.Join(first.dir, "updated.json")
	if err := os.WriteFile(replacement, updated, 0600); err != nil {
		t.Fatal(err)
	}
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	wrapper := t.TempDir()
	if err := os.WriteFile(filepath.Join(wrapper, "git"), []byte(`#!/bin/sh
if [ "$1" = status ]; then
    if [ "$GIT_OPTIONAL_LOCKS" != 0 ]; then
        echo 'handoff Git status must disable optional locks' >&2
        exit 1
    fi
    mv "$KORY_RUNS_TEST_UPDATED_LEDGER" "$KORY_RUNS_TEST_LEDGER" || exit 1
fi
exec "$KORY_RUNS_TEST_GIT" "$@"
`), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("KORY_RUNS_TEST_GIT", realGit)
	t.Setenv("KORY_RUNS_TEST_LEDGER", ledger)
	t.Setenv("KORY_RUNS_TEST_UPDATED_LEDGER", replacement)
	t.Setenv("PATH", wrapper+string(os.PathListSeparator)+os.Getenv("PATH"))

	ref := first.ID + "/" + original.ID
	next, err := Reserve(second.ID, Reservation{ID: "next", Tree: repo, Replaces: ref})
	if err != nil {
		t.Fatal(err)
	}
	next, err = Load(next.ID)
	if err != nil {
		t.Fatal(err)
	}
	task := next.Tasks["next"]
	if task.Objective != original.Objective {
		t.Fatalf("handoff objective = %q, want %q from the predecessor snapshot", task.Objective, original.Objective)
	}
	if task.Replaces != ref || task.Handoff == nil || task.Handoff.Head != head || task.Start == head {
		t.Fatalf("cross-run handoff = %+v, evidence = %+v", task, task.Handoff)
	}
	want := append(paths, oldName)
	slices.Sort(want)
	got := slices.Clone(task.Handoff.Paths)
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("handoff paths = %q, want %q", got, want)
	}
	for path, previous := range before {
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(previous, after) {
			t.Errorf("handoff changed %q (read error %v)", path, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(source, oldName)); !os.IsNotExist(err) {
		t.Fatalf("old rename path should still be absent, got %v", err)
	}
	entries, err := os.ReadDir(source)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if want := []string{".git", newName, "new folder", staged, unstaged}; !slices.Equal(names, want) {
		t.Fatalf("source entries = %q, want %q", names, want)
	}
}

func TestHandoffPredecessorEligibility(t *testing.T) {
	repo, foreign := testRepo(t), testRepo(t)
	r := testRun(t, repo, 2)
	other := anotherRun(t, "foreign", foreign, 2)
	reserveTask(t, other.ID, "original", foreign)
	original := reserveTask(t, r.ID, "original", repo)
	tree := filepath.Join(t.TempDir(), "another")
	testGit(t, repo, "worktree", "add", "-b", "another", tree)
	updateRun(t, r.ID, func(r *Run) error {
		r.Tasks[original.ID].State = "active"
		return nil
	})
	_, err := Reserve(r.ID, Reservation{ID: "next", Tree: tree, Replaces: original.ID})
	requireHolder(t, err, r.ID, original.ID, "active")
	for _, tc := range []struct{ ref, message string }{
		{"missing", "unknown replacement task"},
		{"foreign/original", "different Git repository"},
		{"absent/original", `replacement run "absent"`},
		{"/original", "invalid name"},
		{"run/task/extra", "invalid replacement"},
	} {
		if _, err := Reserve(r.ID, Reservation{ID: "next", Tree: tree, Replaces: tc.ref}); err == nil ||
			!strings.Contains(err.Error(), tc.message) {
			t.Errorf("replacement %q = %v, want %q", tc.ref, err, tc.message)
		}
	}
	reportTask(t, r.ID, original.ID)
	next, err := Reserve(r.ID, Reservation{ID: "next", Tree: repo, Replaces: original.ID})
	if err != nil {
		t.Fatal(err)
	}
	task := next.Tasks["next"]
	if task.Replaces != r.ID+"/"+original.ID || task.Handoff == nil ||
		task.Handoff.Head != original.Start || len(task.Handoff.Paths) != 0 {
		t.Fatalf("same-run handoff = %+v, evidence = %+v", task, task.Handoff)
	}
}

func TestHandoffRefusesPredecessorTreeWriter(t *testing.T) {
	repo := testRepo(t)
	home := testRun(t, repo, 3)
	other := anotherRun(t, "other", repo, 3)
	original := reserveTask(t, home.ID, "original", repo)
	reportTask(t, home.ID, original.ID)
	reserveTask(t, other.ID, "writer", repo)
	tree := filepath.Join(t.TempDir(), "replacement")
	testGit(t, repo, "worktree", "add", "-b", "replacement", tree)
	request := Reservation{ID: "next", Tree: tree, Replaces: original.ID}
	_, err := Reserve(home.ID, request)
	requireHolder(t, err, other.ID, "writer", "reserved")

	reportTask(t, other.ID, "writer")
	if _, err := Reserve(other.ID, Reservation{ID: "reader", Tree: repo, Config: json.RawMessage(`{"sandbox":"read-only"}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := Reserve(home.ID, request); err != nil {
		t.Fatalf("handoff with a reader on the predecessor tree: %v", err)
	}
}
