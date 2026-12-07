package cli

import (
	"path/filepath"
	"testing"
)

func TestNativeSessionStorageDirKnowsEachToolAndRefusesOthers(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	for kind, want := range map[string]string{
		"antigravity": filepath.Join(home, ".gemini", "antigravity-cli"),
		"codex":       filepath.Join(home, ".codex"),
		"claude-code": filepath.Join(home, ".claude"),
	} {
		if got, err := nativeSessionStorageDir(kind); err != nil || got != want {
			t.Errorf("%s: %q %v, want %q", kind, got, err, want)
		}
	}
	// Any answer for a tool it does not know would be another tool's folder.
	if got, err := nativeSessionStorageDir("someday"); err == nil {
		t.Errorf("unknown tool: %q", got)
	}
}
