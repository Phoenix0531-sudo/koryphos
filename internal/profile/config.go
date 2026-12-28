// Package profile resolves Koryphos worker settings and builds harness arguments.
package profile

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"syscall"

	"github.com/BurntSushi/toml"
)

// Settings holds the options for a worker. Empty strings and zero concurrency
// in overrides inherit values from the lower-priority layers.
type Settings struct {
	Harness       string `json:"harness" toml:"harness"`
	Model         string `json:"model" toml:"model"`
	Effort        string `json:"effort" toml:"effort"`
	Speed         string `json:"speed" toml:"speed"`
	Account       string `json:"account" toml:"account"`
	Sandbox       string `json:"sandbox" toml:"sandbox"`
	Skill         string `json:"skill" toml:"skill"`
	Workflow      string `json:"workflow" toml:"workflow"`
	Mode          string `json:"mode" toml:"mode"`
	Placement     string `json:"placement" toml:"placement"`
	NativeProfile string `json:"native_profile" toml:"native_profile"`
	Concurrency   int    `json:"concurrency" toml:"concurrency"`
}

// Example is a user configuration using the built-in profile name.
const Example = `concurrency = 4
placement = "tab"

[profiles.default]
harness = "codex"
mode = "interactive"
sandbox = "workspace-write"

# Accounts and their absolute CODEX_HOME paths belong in the user config.
# [accounts]
# work = "/Users/example/.codex-work"
`

type config struct {
	Concurrency int                 `toml:"concurrency"`
	Placement   string              `toml:"placement"`
	Profiles    map[string]Settings `toml:"profiles"`
	Accounts    map[string]string   `toml:"accounts"`
}

const defaultName = "default"

var identifier = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]*$`)

// Resolve overlays the named profile from each file and then applies invocation
// and worker settings, in increasing order of priority.
func Resolve(root, name string, invocation, worker Settings) (Settings, error) {
	if name == "" {
		name = defaultName
	}
	if !identifier.MatchString(name) {
		return Settings{}, fmt.Errorf("invalid profile name %q", name)
	}
	user, project, err := readConfigs(root)
	if err != nil {
		return Settings{}, err
	}
	userSettings, inUser := user.Profiles[name]
	projectSettings, inProject := project.Profiles[name]
	if name != defaultName && !inUser && !inProject {
		return Settings{}, fmt.Errorf("unknown profile %q", name)
	}
	if oneOf(userSettings.Sandbox, "read-only", "plan") &&
		projectSettings.Sandbox != "" && projectSettings.Sandbox != userSettings.Sandbox {
		return Settings{}, fmt.Errorf("project profile %q weakens the user sandbox setting", name)
	}
	s := Settings{Placement: "tab", Concurrency: 4}
	for _, layer := range []Settings{
		{Concurrency: user.Concurrency, Placement: user.Placement},
		userSettings,
		{Concurrency: project.Concurrency, Placement: project.Placement},
		projectSettings,
		invocation,
		worker,
	} {
		s.overlay(layer)
	}
	s = s.withHarnessDefaults()
	if err := s.validate(); err != nil {
		return Settings{}, fmt.Errorf("profile %q: %w", name, err)
	}
	if _, err := user.accountHome(s.Account); err != nil {
		return Settings{}, err
	}
	return s, nil
}

// List returns the sorted union of configured names and the built-in default.
func List(root string) ([]string, error) {
	user, project, err := readConfigs(root)
	if err != nil {
		return nil, err
	}
	names := map[string]struct{}{defaultName: {}}
	for _, cfg := range []config{user, project} {
		for name := range cfg.Profiles {
			names[name] = struct{}{}
		}
	}
	list := make([]string, 0, len(names))
	for name := range names {
		list = append(list, name)
	}
	sort.Strings(list)
	return list, nil
}

func (s *Settings) overlay(v Settings) {
	for _, field := range []struct {
		dst *string
		src string
	}{
		{&s.Harness, v.Harness}, {&s.Model, v.Model}, {&s.Effort, v.Effort},
		{&s.Speed, v.Speed}, {&s.Account, v.Account}, {&s.Sandbox, v.Sandbox},
		{&s.Skill, v.Skill}, {&s.Workflow, v.Workflow}, {&s.Mode, v.Mode},
		{&s.Placement, v.Placement}, {&s.NativeProfile, v.NativeProfile},
	} {
		if field.src != "" {
			*field.dst = field.src
		}
	}
	if v.Concurrency != 0 {
		s.Concurrency = v.Concurrency
	}
}

func readConfigs(root string) (config, config, error) {
	user, err := readUserConfig()
	if err != nil || root == "" {
		return user, config{}, err
	}
	project, err := readConfig(filepath.Join(root, ".koryphos.toml"), true)
	return user, project, err
}

func readUserConfig() (config, error) {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return config{}, err
		}
		dir = filepath.Join(home, ".config")
	}
	if !filepath.IsAbs(dir) {
		return config{}, fmt.Errorf("XDG_CONFIG_HOME must be absolute")
	}
	return readConfig(filepath.Join(dir, "koryphos", "config.toml"), false)
}

func readConfig(path string, project bool) (config, error) {
	const maxConfigSize = 1 << 20
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return config{}, nil
	}
	if err != nil {
		return config{}, err
	}
	if !info.Mode().IsRegular() {
		return config{}, fmt.Errorf("%s: config must be a regular file", path)
	}

	// A replacement FIFO must not block open between Stat and OpenFile.
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if os.IsNotExist(err) {
		return config{}, nil
	}
	if err != nil {
		return config{}, err
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil {
		return config{}, err
	}
	if !info.Mode().IsRegular() {
		return config{}, fmt.Errorf("%s: config must be a regular file", path)
	}
	data, err := io.ReadAll(io.LimitReader(file, maxConfigSize+1))
	if err != nil {
		return config{}, err
	}
	if len(data) > maxConfigSize {
		return config{}, fmt.Errorf("%s: config exceeds %d bytes", path, maxConfigSize)
	}
	var cfg config
	meta, err := toml.Decode(string(data), &cfg)
	if err != nil {
		return config{}, fmt.Errorf("%s: %w", path, err)
	}
	if err := cfg.validateKeys(meta, project); err != nil {
		return config{}, fmt.Errorf("%s: %w", path, err)
	}
	return cfg, nil
}

func (cfg config) validateKeys(meta toml.MetaData, project bool) error {
	if keys := meta.Undecoded(); len(keys) != 0 {
		return fmt.Errorf("unknown setting %s", keys[0])
	}
	for _, key := range meta.Keys() {
		switch {
		case len(key) == 1 && key[0] == "concurrency":
			if cfg.Concurrency < 1 {
				return fmt.Errorf("concurrency must be positive")
			}
		case len(key) == 1 && key[0] == "placement":
			if !oneOf(cfg.Placement, "tab", "right", "down") {
				return fmt.Errorf("invalid placement %q", cfg.Placement)
			}
		case key[0] == "accounts":
			if project {
				return fmt.Errorf("accounts are user-only")
			}
			if len(key) == 2 && (!identifier.MatchString(key[1]) || !absolutePath(cfg.Accounts[key[1]])) {
				return fmt.Errorf("account %q requires an identifier and an absolute CODEX_HOME", key[1])
			}
		case key[0] == "profiles":
			if len(key) >= 2 && !identifier.MatchString(key[1]) {
				return fmt.Errorf("invalid profile name %q", key[1])
			}
			if len(key) == 3 {
				if err := cfg.Profiles[key[1]].validateKey(key[2], meta.Type(key...)); err != nil {
					return fmt.Errorf("profile %q: %w", key[1], err)
				}
				if project {
					switch key[2] {
					case "account", "native_profile":
						return fmt.Errorf("profile setting %s is user-only in config files", key[2])
					case "sandbox":
						if !oneOf(cfg.Profiles[key[1]].Sandbox, "workspace-write", "read-only", "default", "plan") {
							return fmt.Errorf("unsafe project sandbox in profile %q", key[1])
						}
					}
				}
			}
		default:
			return fmt.Errorf("unknown setting %s", key)
		}
	}
	// Check profile values independently of inheritance so a higher layer cannot
	// hide malformed or unknown values in a file.
	for name, s := range cfg.Profiles {
		if err := s.validateValues(); err != nil {
			return fmt.Errorf("profile %q: %w", name, err)
		}
		if _, err := cfg.accountHome(s.Account); err != nil {
			return fmt.Errorf("profile %q: %w", name, err)
		}
	}
	return nil
}

func (s Settings) validateKey(key, kind string) error {
	var value string
	switch key {
	case "harness":
		value = s.Harness
	case "model":
		value = s.Model
	case "effort":
		value = s.Effort
	case "speed":
		value = s.Speed
	case "account":
		value = s.Account
	case "sandbox":
		value = s.Sandbox
	case "skill":
		value = s.Skill
	case "workflow":
		value = s.Workflow
	case "mode":
		value = s.Mode
	case "placement":
		value = s.Placement
	case "native_profile":
		value = s.NativeProfile
	case "concurrency":
		if kind != "Integer" || s.Concurrency < 1 {
			return fmt.Errorf("concurrency must be a positive integer")
		}
		return nil
	default:
		return fmt.Errorf("unknown setting %s", key)
	}
	if kind != "String" || value == "" {
		return fmt.Errorf("%s must be a nonempty string", key)
	}
	return nil
}

func (cfg config) accountHome(alias string) (string, error) {
	if alias == "" {
		return "", nil
	}
	path, ok := cfg.Accounts[alias]
	if !ok {
		return "", fmt.Errorf("unknown account alias %q", alias)
	}
	return path, nil
}
