package runs

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestResponseWriterProcess(t *testing.T) {
	if os.Getenv("KORYPHOS_TEST_RESPONSE_WRITER") == "" {
		return
	}
	_, err := update(os.Getenv("KORYPHOS_TEST_RESPONSE_WRITER"), func(run *Run) error {
		return run.StoreResponse(run.Tasks["task"], Response{Attempt: 1, Turn: "new"}, "new response")
	}, func(_, _ string) error {
		fmt.Println("ready to rename")
		// The parent holds stdin open and kills this process before publication.
		var input [1]byte
		_, err := os.Stdin.Read(input[:])
		return err
	})
	t.Fatal(err)
}

func TestKilledResponseWriterPreservesOldRecord(t *testing.T) {
	repo := testRepo(t)
	run := testRun(t, repo, 1)
	reserveTask(t, run.ID, "task", repo)
	if err := UpdateResponse(os.Getenv("XDG_STATE_HOME"), run.ID, func(run *Run) error {
		return run.StoreResponse(run.Tasks["task"], Response{Attempt: 1, Turn: "old"}, "old response")
	}); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(executable, "-test.run=^TestResponseWriterProcess$")
	child.Env = append(os.Environ(), "KORYPHOS_TEST_RESPONSE_WRITER="+run.ID)
	child.Stderr = os.Stderr
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer input.Close()
	output, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = child.Process.Kill()
		_ = child.Wait()
	}()
	if line, err := bufio.NewReader(output).ReadString('\n'); err != nil || line != "ready to rename\n" {
		t.Fatalf("publication barrier = %q, %v", line, err)
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := child.Wait(); err == nil {
		t.Fatal("writer survived kill")
	}
	saved, err := Load(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	response := saved.Tasks["task"].Attempts[1].Response
	text, err := saved.ResponseText(*response)
	if err != nil || response.Turn != "old" || text != "old response" {
		t.Fatalf("committed response = %+v, %q, %v", response, text, err)
	}
}

func TestResponseLockTimeout(t *testing.T) {
	run := testRun(t, testRepo(t), 1)
	held, err := lockRun(run.dir)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := lockRunFor(run.dir, time.Nanosecond)
	if lock != nil {
		lock.Close()
	}
	if err == nil || err.Error() != "timed out waiting for run lock" {
		t.Fatalf("lock error = %v", err)
	}
	time.AfterFunc(50*time.Millisecond, func() { held.Close() })
	// The waiter that gave up must not keep the lock.
	for range 2 {
		lock, err := lockRunFor(run.dir, 10*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		lock.Close()
	}
}

func TestPublishPrivateFile(t *testing.T) {
	run := testRun(t, testRepo(t), 1)
	for _, suffix := range []string{".brief", ".response"} {
		t.Run(suffix, func(t *testing.T) {
			pattern := "task-*" + suffix
			before, err := publishPrivateFile(run.dir, pattern, "first")
			if err != nil {
				t.Fatal(err)
			}
			after, err := publishPrivateFile(run.dir, pattern, "second")
			if err != nil || after == before {
				t.Fatalf("second publication = %q, %v", after, err)
			}
			for path, want := range map[string]string{before: "first", after: "second"} {
				info, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				if filepath.Dir(path) != run.dir || filepath.Ext(path) != suffix || info.Mode().Perm() != 0600 {
					t.Fatalf("publication = %q, mode %o", path, info.Mode().Perm())
				}
				got, err := os.ReadFile(path)
				if err != nil || string(got) != want {
					t.Fatalf("publication content = %q, %v", got, err)
				}
			}
		})
	}
}
