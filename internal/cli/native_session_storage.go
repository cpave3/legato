package cli

import (
	"fmt"
	"os"
	"path/filepath"
)

// Pin the provider's storage root so a later launch does not select another
// configuration directory when the parent process's environment changes.
func nativeSessionStorageDir(kind string) (string, error) {
	if tool, ok := ACPTools[kind]; ok {
		return tool.StorageDir()
	}
	var key, directory string
	switch kind {
	case "claude-code":
		key, directory = "CLAUDE_CONFIG_DIR", ".claude"
	case "codex":
		key, directory = "CODEX_HOME", ".codex"
	case "pi", "quaver":
		key, directory = "PI_CODING_AGENT_DIR", filepath.Join(".pi", "agent")
	default:
		// Any other answer would be another tool's folder.
		return "", fmt.Errorf("no session storage is known for agent tool %q", kind)
	}
	if path := os.Getenv(key); path != "" {
		return filepath.Abs(path)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Abs(filepath.Join(home, directory))
}
