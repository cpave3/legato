package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/sandbox"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// sandboxBackend is the backend that builds this machine's sandbox
// (agents.sandbox.backend; auto is Seatbelt on macOS, bwrap elsewhere).
func sandboxBackend(cfg *config.Config) sandbox.Backend {
	if cfg.Agents.Sandbox.ResolvedBackend(runtime.GOOS) == "seatbelt" {
		return sandbox.Seatbelt{}
	}
	return sandbox.Bwrap{}
}

// sandboxClaudeToken reads agents.sandbox.claude_token from its store at
// each spawn, so a token replaced in the store applies to the next agent;
// nil when none is set.
func sandboxClaudeToken(cfg *config.Config, db *store.Store) func(context.Context) (string, error) {
	ref := cfg.Agents.Sandbox.ClaudeToken
	if ref == "" || db == nil {
		return nil
	}
	resolve := settingSecrets(cfg, db)
	return func(ctx context.Context) (string, error) { return resolve(ctx, ref) }
}

// sandboxSettings is Legato's sandbox for the agents a process spawns, or
// nil when agents.sandbox is off.
func sandboxSettings(cfg *config.Config, db *store.Store) *service.SandboxSettings {
	if !cfg.Agents.Sandbox.Enabled {
		return nil
	}
	home, _ := os.UserHomeDir()
	runtimeDir := ipc.SocketDir()
	extra := make([]service.SandboxPath, 0, len(cfg.Agents.Sandbox.Mounts))
	for _, m := range cfg.Agents.Sandbox.Mounts {
		extra = append(extra, service.SandboxPath{Path: m.Path, Access: m.Access})
	}
	// Each agent tool's own installation, read-only, for its own agents: a
	// tool linked from a checkout (pnpm link) lives outside every default
	// mount, and other agents have no business in that checkout.
	installs := map[string][]string{}
	claude, _ := claudeLaunch(cfg)()
	for kind, command := range map[string]string{"claude-code": claude, "codex": "codex", "chimera": "chimera", "antigravity": antigravityCommand(cfg), "pi": piCommand(cfg)} {
		installs[kind] = toolInstallPaths([]string{command})
	}
	installs["quaver"] = installs["pi"]
	miseData, miseConfig := service.MiseDirs(home, os.Getenv)
	return &service.SandboxSettings{
		Workloads:   cfg.Agents.Sandbox.Workloads,
		Backend:     sandboxBackend(cfg),
		ClaudeToken: sandboxClaudeToken(cfg, db),
		Base: service.SandboxPlanInput{
			Home: home, RuntimeDir: runtimeDir, ScratchDir: config.ResolveSandboxScratchDir(cfg),
			DataDir: config.ResolveDataDir(cfg), ConfigPath: config.ResolveConfigPath(), XDGConfigHome: os.Getenv("XDG_CONFIG_HOME"),
			BinaryPath: legatoBinary(), DefaultMounts: cfg.Agents.Sandbox.DefaultMountsOn(), Extra: extra,
			CredentialWrapperDir: filepath.Join(runtimeDir, wrapperDirName), GHConfigDir: ghConfigDir(cfg, runtimeDir),
			GitIdentity: gitIdentity(), KnownHosts: cfg.CredentialChannels.SSHAgent.KnownHosts, ToolInstalls: installs,
			Azure:           service.SandboxAzureFor(cfg.Credentials),
			SkillsDir:       skillsDir(cfg),
			ManagedHooksDir: managedHooksDir(cfg),
			PluginsDir:      pluginsDir(cfg),
			MiseDataDir:     miseData, MiseConfigDir: miseConfig,
		},
		Docker: sandboxDocker(cfg),
	}
}

// sandboxScratch is where sandboxes keep their scratch, also when the
// sandbox is off now: what earlier agents left is still swept.
func sandboxScratch(cfg *config.Config) *service.SandboxScratch {
	return &service.SandboxScratch{Root: config.ResolveSandboxScratchDir(cfg), RuntimeDir: ipc.SocketDir()}
}

// gitIdentity is the person's git name and address, which commits in the
// sandbox need: ~/.gitconfig itself is not mounted, as it can hold
// credential helpers.
func gitIdentity() [2]string {
	read := func(key string) string {
		out, err := exec.Command("git", "config", "--global", key).Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
	return [2]string{read("user.name"), read("user.email")}
}

// launcherPath is an absolute path a launcher script runs: a pnpm or npm
// shim names the script it starts.
var launcherPath = regexp.MustCompile(`(/[A-Za-z0-9._@+/-]+\.(?:c|m)?js)\b`)

// toolInstallPaths finds where each command on PATH is installed: the
// folder a link leads to, or the git checkout a launcher script runs from.
// Commands that are not installed are left out.
func toolInstallPaths(names []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(path string) {
		if path != "" && !seen[path] {
			seen[path] = true
			out = append(out, path)
		}
	}
	for _, name := range names {
		found, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		real, err := filepath.EvalSymlinks(found)
		if err != nil {
			continue
		}
		head := make([]byte, 4096)
		f, err := os.Open(real)
		if err != nil {
			continue
		}
		n, _ := f.Read(head)
		_ = f.Close()
		head = head[:n]
		if strings.HasPrefix(string(head), "#!") {
			// A launcher script: mount the checkout it runs from, or the
			// enclosing node_modules/package directory for symlinked CLIs like pi.
			matched := false
			for _, match := range launcherPath.FindAllStringSubmatch(string(head), -1) {
				target := match[1]
				// "$basedir/../../../../var/home/..." is the absolute path
				// after the dots.
				if i := strings.Index(target, "/../"); i >= 0 {
					target = target[strings.LastIndex(target, "/../")+3:]
				}
				if _, err := os.Stat(target); err == nil {
					add(gitRoot(filepath.Dir(target)))
					matched = true
				}
			}
			if !matched {
				if pkg := packageRoot(filepath.Dir(real)); pkg != "" {
					add(pkg)
				} else if real != found {
					add(filepath.Dir(real))
				}
			}
			continue
		}
		if real != found {
			add(filepath.Dir(real))
		}
	}
	return out
}

// gitRoot is the git checkout that holds dir, or dir itself outside one.
func gitRoot(dir string) string {
	for d := dir; d != "/" && d != "."; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d
		}
	}
	return dir
}

// packageRoot returns the enclosing node_modules folder (preferred so both
// .bin symlinks and sibling dependencies are visible) or package.json root
// for a script installed outside standard system mounts.
func packageRoot(dir string) string {
	var pkgDir string
	for d := dir; d != "/" && d != "."; d = filepath.Dir(d) {
		if filepath.Base(d) == "node_modules" {
			return d
		}
		if pkgDir == "" {
			if _, err := os.Stat(filepath.Join(d, "package.json")); err == nil {
				pkgDir = d
			}
		}
	}
	return pkgDir
}
