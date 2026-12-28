package profile

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
)

func (s Settings) withHarnessDefaults() Settings {
	if s.Harness == "" {
		s.Harness = "codex"
	}
	if s.Mode == "" {
		s.Mode = "interactive"
	}
	if s.Harness == "codex" && s.Sandbox == "" {
		s.Sandbox = "workspace-write"
	}
	return s
}

func (s Settings) validateValues() error {
	for _, field := range []struct{ name, value string }{
		{"account", s.Account},
		{"native_profile", s.NativeProfile},
		{"skill", s.Skill},
		{"workflow", s.Workflow},
	} {
		if field.value != "" && !identifier.MatchString(field.value) {
			return fmt.Errorf("%s must be an identifier", field.name)
		}
	}
	if strings.HasPrefix(s.Model, "-") || strings.TrimSpace(s.Model) != s.Model ||
		strings.ContainsFunc(s.Model, unicode.IsControl) {
		return fmt.Errorf("invalid model argument")
	}
	for _, field := range []struct {
		name, value string
		allowed     []string
	}{
		{"harness", s.Harness, []string{"codex", "claude", "opencode"}},
		{"mode", s.Mode, []string{"interactive", "exec"}},
		{"speed", s.Speed, []string{"fast"}},
		{"effort", s.Effort, []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}},
		{"sandbox", s.Sandbox, []string{"workspace-write", "read-only", "default", "acceptEdits", "plan", "dontAsk"}},
		{"placement", s.Placement, []string{"tab", "right", "down"}},
	} {
		if field.value != "" && !oneOf(field.value, field.allowed...) {
			return fmt.Errorf("unsupported %s %q", field.name, field.value)
		}
	}
	if s.Concurrency < 0 {
		return fmt.Errorf("concurrency must be positive")
	}
	return nil
}

func (s Settings) validate() error {
	if err := s.validateValues(); err != nil {
		return err
	}
	switch s.Harness {
	case "codex":
		switch {
		case !oneOf(s.Sandbox, "workspace-write", "read-only"):
			return fmt.Errorf("unsupported Codex sandbox %q", s.Sandbox)
		case s.Effort == "max":
			return fmt.Errorf("unsupported Codex effort %q", s.Effort)
		}
	case "claude", "opencode":
		for _, field := range []struct{ name, value string }{
			{"account", s.Account}, {"native_profile", s.NativeProfile}, {"speed", s.Speed},
		} {
			if field.value != "" {
				return fmt.Errorf("%s does not support %s", s.Harness, field.name)
			}
		}
		if s.Mode != "interactive" {
			return fmt.Errorf("%s does not support mode %q", s.Harness, s.Mode)
		}
		if s.Harness == "claude" {
			if s.Sandbox != "" && !oneOf(s.Sandbox, "default", "acceptEdits", "plan", "dontAsk") {
				return fmt.Errorf("unsupported Claude permission mode %q", s.Sandbox)
			}
			if s.Effort != "" && !oneOf(s.Effort, "low", "medium", "high", "xhigh", "max") {
				return fmt.Errorf("unsupported Claude effort %q", s.Effort)
			}
		} else if s.Effort != "" || s.Sandbox != "" {
			return fmt.Errorf("opencode does not support effort or sandbox")
		}
	}
	return nil
}

func oneOf(value string, allowed ...string) bool {
	for _, option := range allowed {
		if value == option {
			return true
		}
	}
	return false
}

// Command returns a complete argument vector without a prompt. Claude uses
// the working directory supplied by the launcher.
func Command(s Settings, dir, report string) ([]string, error) {
	s = s.withHarnessDefaults()
	if err := s.validate(); err != nil {
		return nil, err
	}
	dir, err := launchPath("working directory", dir)
	if err != nil {
		return nil, err
	}
	if s.Mode == "exec" {
		report, err = launchPath("report", report)
		if err != nil {
			return nil, err
		}
	}
	var home string
	if s.Account != "" {
		user, err := readUserConfig()
		if err != nil {
			return nil, err
		}
		home, err = user.accountHome(s.Account)
		if err != nil {
			return nil, err
		}
	}
	binary, err := exec.LookPath(s.Harness)
	if err != nil {
		return nil, fmt.Errorf("locate %s: %w", s.Harness, err)
	}
	if !filepath.IsAbs(binary) {
		return nil, fmt.Errorf("%s executable must resolve to an absolute path", s.Harness)
	}
	argv := []string{binary}
	if home != "" {
		argv = []string{"/usr/bin/env", "CODEX_HOME=" + home, binary}
	}
	switch s.Harness {
	case "codex":
		argv = s.codexArgs(argv, dir, report)
	case "claude":
		argv = appendOption(argv, "--model", s.Model)
		argv = appendOption(argv, "--effort", s.Effort)
		argv = appendOption(argv, "--permission-mode", s.Sandbox)
	case "opencode":
		argv = append(argv, dir)
		if s.Model != "" {
			if err := requireOpenCodeModel(binary); err != nil {
				return nil, err
			}
			argv = append(argv, "--model", s.Model)
		}
	}
	return argv, nil
}

func (s Settings) codexArgs(argv []string, dir, report string) []string {
	if s.Mode == "exec" {
		argv = append(argv, "exec", "-o", report, "--no-subagents")
	}
	argv = append(argv, "-C", dir)
	if s.Sandbox == "workspace-write" {
		argv = append(argv, "--approve-for-me")
	} else {
		argv = append(argv, "--sandbox", s.Sandbox)
	}
	argv = appendOption(argv, "-m", s.Model)
	argv = appendOption(argv, "-p", s.NativeProfile)
	if s.Effort != "" {
		argv = append(argv, "-c", "model_reasoning_effort="+s.Effort)
	}
	if s.Speed == "fast" {
		argv = append(argv, "-c", "service_tier=fast")
	}
	if s.Mode == "exec" {
		argv = append(argv, "--")
	}
	return argv
}

func appendOption(argv []string, option, value string) []string {
	if value == "" {
		return argv
	}
	return append(argv, option, value)
}

func absolutePath(path string) bool {
	return filepath.IsAbs(path) && !strings.ContainsFunc(path, unicode.IsControl)
}

func launchPath(name, path string) (string, error) {
	if path == "" || strings.ContainsFunc(path, unicode.IsControl) {
		return "", fmt.Errorf("invalid %s path", name)
	}
	if filepath.IsAbs(path) {
		return path, nil
	}
	cwd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("resolve %s path: %w", name, err)
	}
	return pathUnder(cwd, path), nil
}

// Keep parent components so filesystem resolution can follow symlinks first.
func pathUnder(dir, path string) string {
	const separator = string(os.PathSeparator)
	return strings.TrimSuffix(dir, separator) + separator + path
}

var modelOption = regexp.MustCompile(`(?m)^[ \t]*(?:-[A-Za-z0-9],?[ \t]+)?--model(?:[ \t=]|$)`)

func requireOpenCodeModel(binary string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "--help")
	cmd.Dir = "/"
	cmd.WaitDelay = time.Second
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("check opencode --help for model support: %w", err)
	}
	if !modelOption.Match(output) {
		return fmt.Errorf("opencode --help does not advertise --model")
	}
	return nil
}
