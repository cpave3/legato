package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// SandboxWorkload grants Linux resources to trusted checkouts of one repository.
type SandboxWorkload struct {
	Checkout string   `yaml:"checkout"`
	Repo     string   `yaml:"repo"`
	Flatpaks []string `yaml:"flatpaks"`
	AMDPCI   string   `yaml:"amd_pci"`
	Gate     string   `yaml:"gate"`
}

var (
	deploymentRef = regexp.MustCompile(`^(user|system)/(app|runtime)/[A-Za-z_][A-Za-z0-9_-]*(\.[A-Za-z_][A-Za-z0-9_-]*){2,}/x86_64/[A-Za-z0-9][A-Za-z0-9._-]*$`)
	pciAddress    = regexp.MustCompile(`^[0-9a-f]{4}:[0-9a-f]{2}:[01][0-9a-f]\.[0-7]$`)
	gateName      = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
)

func normalizeWorkloads(list []SandboxWorkload) error {
	paths := map[string]bool{}
	seen := map[string]bool{}
	for i := range list {
		w := &list[i]
		key := fmt.Sprintf("agents.sandbox.workloads[%d]", i)
		repo, ok := NormalizeRepository(w.Repo)
		if !ok || seen[repo] {
			return fmt.Errorf("%s.repo: invalid or repeated repository %q", key, w.Repo)
		}
		w.Repo = repo
		seen[repo] = true
		if w.Checkout != "" {
			path, err := filepath.EvalSymlinks(w.Checkout)
			if err != nil || !filepath.IsAbs(path) || path == "/" || paths[path] {
				return fmt.Errorf("%s.checkout: want a unique existing absolute checkout directory, got %q", key, w.Checkout)
			}
			if info, err := os.Stat(path); err != nil || !info.IsDir() {
				return fmt.Errorf("%s.checkout: expected directory", key)
			}
			paths[path] = true
			w.Checkout = path
		}
		if w.Gate != "" && !gateName.MatchString(w.Gate) {
			return fmt.Errorf("%s.gate: invalid name", key)
		}
		if w.AMDPCI != "" && !pciAddress.MatchString(w.AMDPCI) {
			return fmt.Errorf("%s.amd_pci: expected a PCI address like 0000:03:00.0", key)
		}
		apps, refs := map[string]bool{}, map[string]bool{}
		for _, ref := range w.Flatpaks {
			_, deployment, _ := strings.Cut(ref, "/")
			if !deploymentRef.MatchString(ref) || refs[deployment] {
				return fmt.Errorf("%s.flatpaks: invalid or repeated deployment %q", key, ref)
			}
			refs[deployment] = true
			parts := strings.Split(ref, "/")
			if parts[1] == "app" {
				if apps[parts[2]] {
					return fmt.Errorf("%s.flatpaks: multiple deployments of %s", key, parts[2])
				}
				apps[parts[2]] = true
			}
		}
		if len(w.Flatpaks) > 0 && len(apps) == 0 {
			return fmt.Errorf("%s.flatpaks: name at least one app", key)
		}
		if len(apps) == 0 && w.Gate == "" && w.AMDPCI == "" {
			return fmt.Errorf("%s: no grants", key)
		}
	}
	return nil
}
