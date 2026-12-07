// Package testenv provides process-level filesystem isolation for test suites
// that exercise Legato's CLI and runtime path discovery.
package testenv

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Run creates a unique, short-lived environment root, points all supported
// user and runtime path variables into it, runs the test suite, and cleans up.
func Run(run func() int) int {
	root, err := os.MkdirTemp("/tmp", "legato-test-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create isolated test environment: %v\n", err)
		return 1
	}
	defer removeAll(root)
	keepGoCaches()

	env := map[string]string{
		"HOME":            filepath.Join(root, "home"),
		"XDG_CONFIG_HOME": filepath.Join(root, "config"),
		"XDG_DATA_HOME":   filepath.Join(root, "data"),
		"XDG_RUNTIME_DIR": filepath.Join(root, "run"),
		"TMUX_TMPDIR":     filepath.Join(root, "tmux"),
		"LEGATO_HOME":     filepath.Join(root, "legato"),
	}
	for key, value := range env {
		if err := os.MkdirAll(value, 0o700); err != nil {
			fmt.Fprintf(os.Stderr, "create isolated %s: %v\n", key, err)
			return 1
		}
		if err := os.Setenv(key, value); err != nil {
			fmt.Fprintf(os.Stderr, "set isolated %s: %v\n", key, err)
			return 1
		}
	}
	// A fresh home otherwise opens zsh-newuser-install instead of the shell
	// the PTY/tmux fixtures are exercising.
	if err := os.WriteFile(filepath.Join(env["HOME"], ".zshrc"), nil, 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "prepare isolated shell startup: %v\n", err)
		return 1
	}
	if err := shadowDesktopTools(filepath.Join(root, "bin")); err != nil {
		fmt.Fprintf(os.Stderr, "shadow desktop tools: %v\n", err)
		return 1
	}
	os.Unsetenv("LEGATO_CONFIG")
	// A suite run from inside an agent session must not act as that session
	// or reach the Legato that runs it.
	for _, key := range sessionVars {
		os.Unsetenv(key)
	}

	return run()
}

// keepGoCaches pins Go's settings file and its module and build caches to
// where they are before HOME and XDG_CONFIG_HOME move, so a suite that runs go
// keeps using them instead of filling fresh caches in the test root on every
// run.
func keepGoCaches() {
	if os.Getenv("GOENV") == "" {
		if config, err := os.UserConfigDir(); err == nil {
			os.Setenv("GOENV", filepath.Join(config, "go", "env"))
		}
	}
	if os.Getenv("GOPATH") == "" {
		if home, err := os.UserHomeDir(); err == nil {
			os.Setenv("GOPATH", filepath.Join(home, "go"))
		}
	}
	if os.Getenv("GOCACHE") == "" {
		if cache, err := os.UserCacheDir(); err == nil {
			os.Setenv("GOCACHE", filepath.Join(cache, "go-build"))
		}
	}
}

// desktopTools are the programs Legato runs to reach the operator's desktop:
// the clipboard tools and the URL openers.
var desktopTools = []string{"wl-copy", "xclip", "xsel", "pbcopy", "xdg-open", "open"}

// shadowDesktopTools puts a no-op of each desktop tool, and a security that
// finds nothing, first on PATH, so a test that copies or opens a link or
// reads a secret reaches nothing outside the test root.
// wl-copy would otherwise stay alive to serve pastes, holding whatever the
// suite had open (such as a shared lock) long after it ends.
func shadowDesktopTools(bin string) error {
	if err := os.MkdirAll(bin, 0o700); err != nil {
		return err
	}
	for _, name := range desktopTools {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\ncat >/dev/null\n"), 0o700); err != nil {
			return err
		}
	}
	// macOS's Keychain tool, run against a test home with no keychain,
	// makes macOS ask the operator where theirs went. This one finds and
	// stores nothing, as security does for a missing item (exit 44).
	keychain := "#!/bin/sh\necho 'security: The specified item could not be found in the keychain.' >&2\nexit 44\n"
	if err := os.WriteFile(filepath.Join(bin, "security"), []byte(keychain), 0o700); err != nil {
		return err
	}
	return os.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// removeAll removes the test root even where a suite left folders read-only,
// as Go does with its module cache.
func removeAll(root string) {
	if os.RemoveAll(root) == nil {
		return
	}
	filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			os.Chmod(path, 0o700)
		}
		return nil
	})
	os.RemoveAll(root)
}

// sessionVars are what Legato gives an agent session that ties a process to
// that session and to the running Legato.
var sessionVars = []string{
	"LEGATO_TASK_ID", "LEGATO_EXECUTION_ID", "LEGATO_SOCKET", "LEGATO_BIN",
	"LEGATO_BROKER_SOCKET", "LEGATO_BROKER_TOKEN", "LEGATO_SANDBOXED", "LEGATO_SANDBOX_BACKEND",
	"CHIMERA_MOD_DIRS", "CHIMERA_SERVER_SECRET", "CLAUDE_CODE_PLUGIN_DIRS",
	"BASH_ENV", "ZDOTDIR", "LEGATO_USER_BASH_ENV", "LEGATO_USER_ZDOTDIR", "TMUX",
	"LEGATO_GITHUB_API_URL", "LEGATO_GITHUB_TOKEN", "LEGATO_GH_REAL", "GH_TOKEN", "GH_CONFIG_DIR",
	// A Claude Code session's own account folder, which an agent running
	// the suite has set: the tests' Claude Code reads the isolated home.
	"CLAUDE_CONFIG_DIR",
}
