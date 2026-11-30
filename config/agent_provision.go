package config

import (
	"fmt"
	"regexp"
	"strings"
)

// How the job clones of a repository get the operator's local files.
const (
	// ProvisionOff: they get none. The mode of a repository agents.provision
	// does not name.
	ProvisionOff = ""
	// ProvisionOn: they get them, and an agent starts whatever could not be
	// given or run.
	ProvisionOn = "on"
	// ProvisionStrict: they get them, and an agent does not start in a clone
	// that did not get everything or whose commands failed.
	ProvisionStrict = "strict"
)

// RepositoryProvision turns on provisioning of one repository's job clones:
// the files its main checkout's .legato.toml or .yggdrasil.toml names, the
// operator's credentials among them, put where agents can read them.
type RepositoryProvision struct {
	// Repo is owner/name on GitHub, or an address of it. Case is ignored.
	Repo string `yaml:"repo" json:"repo"`
	// Mode is on or strict.
	Mode string `yaml:"mode" json:"mode"`
}

// provisionRepo is one GitHub repository. No patterns: provisioning is
// turned on for each repository by name.
var provisionRepo = regexp.MustCompile(`^github\.com/[a-z0-9._-]+/[a-z0-9._-]+$`)

func provisionKey(repo string) (string, bool) {
	name, ok := NormalizeRepository(repo)
	name = strings.ToLower(name)
	return name, ok && provisionRepo.MatchString(name)
}

func normalizeAgentProvision(cfg *Config) error {
	seen := map[string]bool{}
	for i := range cfg.Agents.Provision {
		p := &cfg.Agents.Provision[i]
		p.Repo, p.Mode = strings.TrimSpace(p.Repo), strings.TrimSpace(p.Mode)
		key, ok := provisionKey(p.Repo)
		if !ok {
			return fmt.Errorf("agents.provision[%d].repo: %q names no GitHub repository: give owner/name", i, p.Repo)
		}
		if p.Mode != ProvisionOn && p.Mode != ProvisionStrict {
			return fmt.Errorf("agents.provision[%d].mode must be on or strict, got %q", i, p.Mode)
		}
		if seen[key] {
			return fmt.Errorf("agents.provision: %s is named twice", p.Repo)
		}
		seen[key] = true
	}
	return nil
}

// ProvisionMode is how a repository's job clones are provisioned:
// ProvisionOff unless it was turned on for that repository by name.
func (a AgentsConfig) ProvisionMode(repo string) string {
	key, ok := provisionKey(repo)
	if !ok {
		return ProvisionOff
	}
	for _, p := range a.Provision {
		if k, _ := provisionKey(p.Repo); k == key {
			return p.Mode
		}
	}
	return ProvisionOff
}
