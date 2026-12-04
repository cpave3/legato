package config

import (
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// What a repository's job clone does when its clone hook fails.
const (
	// CloneHookWarn notes the failure on the task and starts the agent
	// anyway. The default.
	CloneHookWarn = "warn"
	// CloneHookRefuse notes the failure and does not start the agent.
	CloneHookRefuse = "refuse"
)

// CloneHook is a shell script the operator gives one repository: Legato runs
// it on the host, outside the sandbox and as the operator, after it makes a
// job clone of the repository and before the agent starts. The script writes
// files to the empty folder $LEGATO_HOOK_OUT, and Legato puts them into the
// clone. It lives in Legato's settings only, never in a file of the
// repository, so no branch can choose or change what runs on the host.
type CloneHook struct {
	// Repo is owner/name on GitHub, or an address of it. Case is ignored;
	// no patterns.
	Repo string `yaml:"repo" json:"repo"`
	// Run is the script, run with sh -c.
	Run string `yaml:"run" json:"run"`
	// OnFailure is CloneHookWarn (the default) or CloneHookRefuse.
	OnFailure string `yaml:"on_failure,omitempty" json:"on_failure,omitempty"`
}

// cloneHookRepo is one GitHub repository: hooks are set for each repository
// by name.
var cloneHookRepo = regexp.MustCompile(`^github\.com/[a-z0-9._-]+/[a-z0-9._-]+$`)

func cloneHookKey(repo string) (string, bool) {
	name, ok := NormalizeRepository(repo)
	return name, ok && cloneHookRepo.MatchString(name)
}

func normalizeCloneHooks(cfg *Config) error {
	seen := map[string]bool{}
	for i := range cfg.Agents.CloneHooks {
		h := &cfg.Agents.CloneHooks[i]
		h.Repo, h.OnFailure = strings.TrimSpace(h.Repo), strings.TrimSpace(h.OnFailure)
		key, ok := cloneHookKey(h.Repo)
		if !ok {
			return fmt.Errorf("agents.clone_hooks[%d].repo: %q names no GitHub repository: give owner/name", i, h.Repo)
		}
		if strings.TrimSpace(h.Run) == "" {
			return fmt.Errorf("agents.clone_hooks[%d].run: the hook of %s has no script", i, h.Repo)
		}
		if h.OnFailure == "" {
			h.OnFailure = CloneHookWarn
		}
		if h.OnFailure != CloneHookWarn && h.OnFailure != CloneHookRefuse {
			return fmt.Errorf("agents.clone_hooks[%d].on_failure must be warn or refuse, got %q", i, h.OnFailure)
		}
		if seen[key] {
			return fmt.Errorf("agents.clone_hooks: %s is named twice", h.Repo)
		}
		seen[key] = true
	}
	return nil
}

// CloneHook is the hook of a repository's job clones, if the operator set
// one for that repository by name.
func (a AgentsConfig) CloneHook(repo string) (CloneHook, bool) {
	key, ok := cloneHookKey(repo)
	if !ok {
		return CloneHook{}, false
	}
	for _, h := range a.CloneHooks {
		if k, _ := cloneHookKey(h.Repo); k == key {
			if h.OnFailure == "" {
				h.OnFailure = CloneHookWarn
			}
			return h, true
		}
	}
	return CloneHook{}, false
}

// extractCloneHooksRaw reads agents.clone_hooks from a config.yaml as it is
// written, before its $VARs are expanded.
func extractCloneHooksRaw(data []byte) ([]CloneHook, error) {
	var raw struct {
		Agents struct {
			CloneHooks []CloneHook `yaml:"clone_hooks"`
		} `yaml:"agents"`
	}
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	return raw.Agents.CloneHooks, nil
}
