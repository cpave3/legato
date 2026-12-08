package config

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// KnowledgeDriverObsidian is the only knowledge driver: pages in a folder
// of an Obsidian vault.
const KnowledgeDriverObsidian = "obsidian"

// KnowledgeConfig is the knowledge base agents and workflows read and
// write. See docs/ai/knowledge.md.
type KnowledgeConfig struct {
	// Driver is "" (no knowledge base) or obsidian.
	Driver   string                  `yaml:"driver"`
	Obsidian KnowledgeObsidianConfig `yaml:"obsidian"`
}

// KnowledgeObsidianConfig names the vault and the folder in it that hold
// the pages.
type KnowledgeObsidianConfig struct {
	// Vault is the vault's folder: absolute, or starting with ~/, which is
	// expanded when it is used.
	Vault string `yaml:"vault"`
	// Folder is a relative path inside the vault; empty is the vault.
	Folder string `yaml:"folder"`
	// RunSync has Legato run Obsidian Headless's `ob sync --continuous` for
	// the vault (LEG-848): for a host with no Obsidian app.
	RunSync bool `yaml:"run_sync"`
	// DesktopConfirmed is the vault, as typed in Vault, for which the
	// operator confirmed that the Obsidian app on this machine does not sync
	// it too (LEG-849). It counts only while it equals Vault.
	DesktopConfirmed string `yaml:"desktop_confirmed"`
}

// ValidateKnowledgeConfig refuses a knowledge setting no Legato could use:
// an unknown driver, a vault path that is not absolute or ~/…, or a folder
// that leaves the vault.
func ValidateKnowledgeConfig(cfg *Config) error {
	if cfg == nil {
		return nil
	}
	k := cfg.Knowledge
	if k.Driver != "" && k.Driver != KnowledgeDriverObsidian {
		return fmt.Errorf("knowledge.driver must be empty or obsidian, got %q", k.Driver)
	}
	if err := checkKnowledgeVault(k.Obsidian.Vault); err != nil {
		return fmt.Errorf("knowledge.obsidian.vault: %w", err)
	}
	if err := checkKnowledgeFolder(k.Obsidian.Folder); err != nil {
		return fmt.Errorf("knowledge.obsidian.folder: %w", err)
	}
	return nil
}

// checkKnowledgeVault takes an absolute path or one starting with ~/.
func checkKnowledgeVault(v any) error {
	s := v.(string)
	if s == "" || filepath.IsAbs(s) || strings.HasPrefix(s, "~/") {
		return nil
	}
	return errors.New("must be an absolute path, or one starting with ~/")
}

// checkKnowledgeFolder takes a relative path that stays inside the vault.
func checkKnowledgeFolder(v any) error {
	s := v.(string)
	if s == "" {
		return nil
	}
	if strings.HasPrefix(s, "/") {
		return errors.New("must be relative to the vault, with no leading /")
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return errors.New("must stay inside the vault: no ..")
		}
	}
	return nil
}
