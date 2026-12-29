package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/curedbylethe/koryphos/internal/profile"
	"github.com/curedbylethe/koryphos/internal/runs"
)

const usage = `koryphos help | version | init
koryphos doctor [-profile NAME]
koryphos profiles list
koryphos skill install DIR
koryphos run create RUN [-limit N]
koryphos status RUN
koryphos resume RUN
koryphos worker start RUN TASK -brief FILE [-tree DIR -profile NAME -after a,b -replaces [RUN/]TASK -reviews TASK -over-budget REASON -pane current -dry-run]
koryphos worker send RUN TASK -brief FILE [-next N [-over-budget REASON]]
koryphos worker wait RUN TASK [-timeout 30s]
koryphos worker inspect RUN TASK
koryphos worker result RUN TASK [-attempt N]
koryphos worker report RUN TASK [-file FILE] [-confirm-stopped]
koryphos worker review RUN TASK -revision SHA
koryphos worker retire RUN TASK -reason TEXT [-confirm-stopped]
koryphos turn STATE_HOME RUN TASK (internal)

Worker start accepts invocation settings -harness, -model, -effort, -speed,
-account, -sandbox, -skill, -workflow, -mode, -placement, -native-profile
and -concurrency. Prefix any of these with -worker- for a worker override.
Use init to create .koryphos.toml. User profiles live in $XDG_CONFIG_HOME/koryphos/config.toml
(default ~/.config/koryphos/config.toml). Use -dry-run to inspect launch settings.
After terminal closure, a plain report requires a finished turn.
After a verified exit, use worker report -confirm-stopped to report any turn.
Use worker retire to release a worker without a report.
Start and send check readiness for up to 60 seconds and return after delivery.

Exit codes
  0    Command completed. For wait, the turn finished.
  1    Command error.
  3    Worker needs attention (blocked, failed, uncertain, or turn error or ended).
  124  Deadline passed with work still pending.
Exit 3 or 124 includes the task on stdout and the reason and next step on stderr.`

func main() {
	os.Exit(execute(os.Args[1:], os.Stdout, os.Stderr, systemTerminal))
}

// resultError is a failure that still has a result for stdout.
type resultError struct {
	error
	value any
	code  int
}

func execute(args []string, stdout, stderr io.Writer, terminal terminalAPI) int {
	return executeWithInput(args, os.Stdin, stdout, stderr, terminal)
}

func executeWithInput(args []string, stdin io.Reader, stdout, stderr io.Writer, terminal terminalAPI) int {
	if len(args) > 0 && args[0] == "turn" {
		if err := receiveTurn(args[1:], stdin); err != nil {
			fmt.Fprintln(stderr, "cannot store turn:", strings.Join(strings.Fields(err.Error()), " "))
		}
		return 0
	}
	value, err := (cli{terminal: terminal}).command(args)
	code := 1
	var result resultError
	if errors.As(err, &result) {
		value, code = result.value, result.code
	}
	if err == nil || result.value != nil {
		err = errors.Join(err, json.NewEncoder(stdout).Encode(value))
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return code
	}
	return 0
}

type cli struct {
	terminal terminalAPI
}

func (c cli) command(args []string) (any, error) {
	if len(args) == 0 {
		return nil, errors.New("missing command, see koryphos help")
	}
	switch args[0] {
	case "help", "-h", "--help":
		if len(args) == 1 {
			return struct {
				Usage string `json:"usage"`
			}{usage}, nil
		}
	case "version", "--version":
		if len(args) == 1 {
			return struct {
				Version string `json:"version"`
			}{version}, nil
		}
	case "doctor":
		set := flags("doctor")
		name := set.String("profile", "", "check a worker profile")
		if err := parse(set, args[1:]); err != nil {
			return nil, err
		}
		evidence, transportErr := c.terminal.doctor()
		available := map[string]bool{}
		for _, name := range []string{"git", "codex", "claude", "opencode"} {
			path, lookupErr := exec.LookPath(name)
			available[name] = lookupErr == nil && filepath.IsAbs(path)
		}
		result := struct {
			Transport string          `json:"transport"`
			Available map[string]bool `json:"available"`
			*profile.CheckResult
		}{Transport: evidence, Available: available}
		if set.NFlag() == 0 {
			return result, transportErr
		}
		root, err := gitRoot(".")
		if err != nil {
			return nil, err
		}
		check, err := profile.CheckProfile(context.Background(), root, *name)
		if err != nil {
			return nil, err
		}
		result.CheckResult = &check
		for _, item := range check.Checks {
			if item.Status == "failed" {
				return nil, resultError{errors.Join(errors.New("profile check failed"), transportErr), result, 1}
			}
		}
		if transportErr != nil {
			return nil, resultError{transportErr, result, 1}
		}
		return result, nil
	case "init", "profiles":
		if (args[0] == "init" && len(args) == 1) ||
			(args[0] == "profiles" && len(args) == 2 && args[1] == "list") {
			root, err := gitRoot(".")
			if err != nil {
				return nil, err
			}
			if args[0] == "init" {
				return initProject(root)
			}
			names, err := profile.List(root)
			if names == nil {
				names = []string{}
			}
			return names, err
		}
	case "skill":
		if len(args) == 3 && args[1] == "install" && positional(args[2]) {
			return pathResult{args[2]}, installSkill(args[2])
		}
	case "run":
		if len(args) >= 3 && args[1] == "create" && positional(args[2]) {
			return createRun(args[2], args[3:])
		}
	case "status", "resume":
		if len(args) == 2 && positional(args[1]) {
			if args[0] == "resume" {
				return c.resume(args[1])
			}
			run, err := runs.Load(args[1])
			if err != nil {
				return nil, err
			}
			objectives, err := run.Objectives()
			result := struct {
				*runs.Run
				Objectives      *[]runs.ObjectiveStatus `json:"objectives,omitempty"`
				ObjectivesError string                  `json:"objectives_error,omitempty"`
			}{Run: run}
			if err != nil {
				result.ObjectivesError = err.Error()
			} else {
				result.Objectives = &objectives
			}
			return result, nil
		}
	case "worker":
		if len(args) >= 4 && positional(args[2]) && positional(args[3]) {
			return c.worker(args[1], args[2], args[3], args[4:])
		}
	}
	return nil, errors.New("invalid command or positionals, see koryphos help")
}

func positional(value string) bool {
	return value != "" && !strings.HasPrefix(value, "-")
}

func flags(name string) *flag.FlagSet {
	set := flag.NewFlagSet(name, flag.ContinueOnError)
	set.SetOutput(io.Discard)
	return set
}

func parse(set *flag.FlagSet, args []string) error {
	if err := set.Parse(args); err != nil {
		return fmt.Errorf("%s: %w", set.Name(), err)
	}
	if set.NArg() != 0 {
		return fmt.Errorf("%s: unexpected argument %q", set.Name(), set.Arg(0))
	}
	return nil
}

func gitRoot(dir string) (string, error) {
	return gitPath(dir, "--show-toplevel")
}

func gitCommon(dir string) (string, error) {
	return gitPath(dir, "--path-format=absolute", "--git-common-dir")
}

func gitPath(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"rev-parse"}, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{}
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "GIT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("resolve Git path for %q: %w", dir, err)
	}
	path := strings.TrimSuffix(string(out), "\n")
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("invalid Git path for %q", dir)
	}
	return filepath.EvalSymlinks(path)
}

type pathResult struct {
	Path string `json:"path"`
}

func initProject(root string) (pathResult, error) {
	path := filepath.Join(root, ".koryphos.toml")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return pathResult{}, err
	}
	_, writeErr := io.WriteString(f, profile.Example)
	return pathResult{path}, errors.Join(writeErr, f.Close())
}

func createRun(id string, args []string) (*runs.Run, error) {
	set := flags("run create")
	limit := set.Int("limit", 0, "maximum concurrent workers")
	if err := parse(set, args); err != nil {
		return nil, err
	}
	root, err := gitRoot(".")
	if err != nil {
		return nil, err
	}
	if set.NFlag() == 0 {
		settings, err := profile.Resolve(root, "default", profile.Settings{}, profile.Settings{})
		if err != nil {
			return nil, err
		}
		*limit = settings.Concurrency
	}
	if *limit < 1 {
		return nil, errors.New("run limit must be positive")
	}
	return runs.Create(id, root, *limit)
}
