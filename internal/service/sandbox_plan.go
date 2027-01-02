package service

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/cpave3/legato/internal/engine/sandbox"
)

// What an agent in Legato's sandbox sees. The rule: the system, its own
// work, its agent tool's own state, the person's toolchains, and Legato's
// sockets for it; never a credential of the person's, Legato's database or
// configuration, or a socket that gives the host away (Docker, Podman, the
// session bus). See docs/ai/sandbox.md.

// PathInfo is what the plan needs to know of a host path.
type PathInfo struct {
	Exists bool
	Dir    bool
	// Link is a symbolic link's target, "" when the path is not one.
	Link string
}

// FSProbe answers questions about host paths.
type FSProbe interface{ Probe(path string) PathInfo }

// HostFS probes the real filesystem.
type HostFS struct{}

// Real resolves symbolic links in a path that exists: /home/me is
// /var/home/me on a host whose /home is a link.
func (HostFS) Real(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	// A path that does not exist yet: resolve the part that does.
	dir, base := filepath.Split(filepath.Clean(path))
	if dir == "" || dir == path {
		return path
	}
	if real, err := filepath.EvalSymlinks(filepath.Clean(dir)); err == nil {
		return filepath.Join(real, base)
	}
	return path
}

func (HostFS) Probe(path string) PathInfo {
	info, err := os.Lstat(path)
	if err != nil {
		return PathInfo{}
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, _ := os.Readlink(path)
		return PathInfo{Exists: true, Link: target}
	}
	return PathInfo{Exists: true, Dir: info.IsDir()}
}

// SandboxPath is a path a sandbox is given, "read" or "write".
type SandboxPath struct {
	Path   string
	Access string
}

// SandboxWrapper puts one of Legato's wrappers (gh, az) in the place of
// every real command of its name: a login shell reorders PATH, so the
// wrapper cannot rely on coming first in it.
type SandboxWrapper struct {
	Wrapper   string   // the wrapper script
	Real      string   // the real command, which the wrapper runs
	RealMount string   // where the real command is mounted inside; LEGATO_GH_REAL, LEGATO_AZ_REAL
	Overlays  []string // the real paths of every command of its name on the host's PATH
}

// SandboxPlanInput is everything a sandbox's plan is made from.
type SandboxPlanInput struct {
	Home, WorkDir       string
	ExecutionID, TaskID string
	AgentKind           string
	RuntimeDir          string // <runtime>/legato
	// ScratchDir holds each execution's /tmp, home and throwaway layers, on
	// disk (agents.sandbox.scratch_dir); <DataDir>/sandbox when empty.
	ScratchDir          string
	DataDir, ConfigPath string
	// XDGConfigHome is $XDG_CONFIG_HOME as Legato's own process has it,
	// raw: forbidden() ignores it unless it is absolute.
	XDGConfigHome string
	BinaryPath    string
	BrokerSocket  string
	SSHSocket     string // the execution's own, when it has one
	// DockerSocket is the execution's own Docker API socket, filtered by
	// Legato's proxy (agents.sandbox.docker); its folder is mounted and
	// DOCKER_HOST names it.
	DockerSocket    string
	PastedImagesDir string
	AgentFilesDir   string // ~/.legato/agents/<task>: role prompt and brief
	// CapabilitiesDir is the execution's own copy of what it is given (its
	// skills and its managed hooks' bundle),
	// <data_dir>/capabilities/<execution>: read-only.
	CapabilitiesDir string
	// SkillsDir is the operator's skills folder (skills.dir), which no
	// agent may write: never shown, an agent gets its copy of a skill.
	SkillsDir string
	// ManagedHooksDir is the operator's managed-hooks folder
	// (managed_hooks.dir), which no agent may change or read: never shown,
	// an agent's hooks run from the copies in its bundle, read-only in
	// CapabilitiesDir.
	ManagedHooksDir string
	// PluginsDir is the plugins folder (plugins.dir), which no agent may
	// change or read: its pages are drawn for the operator. Never shown.
	PluginsDir       string
	ChimeraSecretDir string // host bootstrap material, hidden even during clone setup
	GitCommonDir     string // a worktree's main .git, written by commits
	// JobDir is the job clone Legato made for the session's task, in its
	// data folder: the one part of that folder the sandbox may see.
	JobDir string
	// ReadOnlyCheckout mounts the working directory and its git folder
	// read-only, for an agent that may look but not change (a find-out
	// delegation).
	ReadOnlyCheckout bool
	// ThrowawayCheckout, with ReadOnlyCheckout, shows the checkout and its
	// git folder beneath a throwaway layer instead (a reviewer's): builds
	// and tests can write, and none of it reaches the host. Only for a
	// backend with overlays.
	ThrowawayCheckout bool
	// Action is the sandbox of a plugin's action: no network, and nothing of
	// Legato's data folder but RepoCache, the cached repository a job
	// clone borrows objects from.
	Action    bool
	RepoCache string
	// AgentState are the agent tools' state folders, with their logins,
	// where they really are: an action sees none, whatever it requires.
	AgentState    []string
	GitIdentity   [2]string
	DefaultMounts bool
	// MiseDataDir and MiseConfigDir are mise's folders where Legato's own
	// process finds them (MiseDirs); empty for the defaults under Home.
	MiseDataDir, MiseConfigDir string
	Extra                      []SandboxPath // agents.sandbox.mounts and resources
	CredentialWrapperDir       string        // the gh wrapper
	GHConfigDir                string        // the empty gh configuration
	SSHConfigDir               string        // where the copies of the system ssh configuration are
	SSHConfig                  []SSHConfigCopy
	KnownHosts                 string // the known_hosts file the SSH agent names hosts by
	// ToolInstalls are each agent tool's installation, by agent kind; a
	// sandbox sees only its own tool's, read-only.
	ToolInstalls map[string][]string
	// ToolState are state folders of the agent's tool beyond the usual ones
	// (CLAUDE_CONFIG_DIR, CODEX_HOME, a resumed session's), read-write.
	ToolState               []string
	ClaudeConfigDir         string
	ClaudeConfigExplicit    bool
	ProtectedClaudeAccounts []string
	GH                      SandboxWrapper
	// Azure is the credential az signs in with (the azure profile's first);
	// with one, Az puts Legato's az wrapper over every real az.
	Azure SandboxAzure
	Az    SandboxWrapper
	// Engram is the engram an agent started as runs: its binary and its
	// store. Zero for a session with no engram.
	Engram SandboxEngram
	// SessionEnv is the variables Legato sets for the session itself, with
	// their values (a credential's placeholder, its base URL). secretVars
	// guard against what the pane inherits: one of those names that is here
	// is set to Legato's value instead of unset, since the pane's shell
	// startup may have put the operator's own back over it. A jira
	// credential's JIRA_API_TOKEN reaches the agent, the operator's own
	// does not. Only for options read from a file, never a command line.
	SessionEnv map[string]string
	// Blind, for a blind session (LEG-762), shows it only what it was
	// given: see sandbox_blind.go. nil for any other session.
	Blind *SandboxBlind
	// EvalTrial, for a trial's agent (an eval mark), holds the copies of
	// its tool's MCP configuration without the operator's servers: see
	// sandbox_eval_trial.go. nil for any other session.
	EvalTrial *SandboxEvalTrial
	FS        FSProbe
}

// SandboxEngram is what an engram session needs inside the sandbox: the
// real engram binary from `engram where` (never a shim), bound read-only
// at BinMount (an empty file made first, in a folder that goes first on
// the session's PATH), and the whole store, read-write. It does not depend
// on default_mounts.
type SandboxEngram struct {
	Binary   string
	BinMount string
	Store    string
}

// linkDirs are the folders of commands where a tool is often a link to a
// file elsewhere (st in ~/.local/bin, linked to its checkout). The targets of
// their links are mounted read-only, when the folder is.
// mise's shims folder is one too (linkTargetMounts follows it wherever
// mise keeps it).
var linkDirs = []string{".local/bin", "go/bin", ".cargo/bin", ".asdf/shims", ".bun/bin", ".deno/bin", ".volta/bin"}

// skillDirs are an agent tool's folders of skills, commands, agents and mods,
// whose entries are often links to a shared folder (~/.agents/skills) that
// links on again (a registry's checkout). Only the agent's own tool's.
var skillDirs = map[string][]string{
	"claude-code":   {".claude/skills", ".claude/commands", ".claude/agents"},
	"codex":         {".codex/skills", ".codex/prompts"},
	"chimera":       {".chimera/skills", ".chimera/commands", ".chimera/agents", ".chimera/mods"},
	"pi":            {".pi/agent/skills", ".agents/skills"},
	quaverAgentKind: {".pi/agent/skills", ".agents/skills"},
}

// linkStep is one link of a chain: the link at Path (its folder resolved)
// and its target as written.
type linkStep struct{ Path, Target string }

// linkChain is where a link leads: each link on the way, and the real file
// or folder at its end.
type linkChain struct {
	Steps []linkStep
	Real  string
	Dir   bool
}

// linkLister reads links; HostFS is one.
type linkLister interface {
	// Links lists the links directly in dir.
	Links(dir string) []string
	// Chain follows a link to the file or folder it ends at.
	Chain(link string) (linkChain, bool)
}

func (HostFS) Links(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 {
			out = append(out, filepath.Join(dir, entry.Name()))
		}
	}
	return out
}

// CheckHookTree rejects aliases in executable global hooks, including linked
// event directories. A read-only link does not protect its writable target
// or intermediate aliases. Mod entries have their separate target mounts.
func (HostFS) CheckHookTree(dir string) error {
	return filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if os.IsNotExist(err) && path == dir {
			return nil
		}
		if err != nil {
			return fmt.Errorf("inspecting Chimera hooks at %s: %w", path, err)
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("cannot sandbox Chimera: hook %s is a symlink; replace it with a real file or directory so its executable code cannot be changed through another path", path)
		}
		return nil
	})
}

func (HostFS) Chain(link string) (linkChain, bool) {
	var chain linkChain
	path := link
	for range 40 {
		parent, err := filepath.EvalSymlinks(filepath.Dir(path))
		if err != nil {
			return linkChain{}, false
		}
		at := filepath.Join(parent, filepath.Base(path))
		info, err := os.Lstat(at)
		if err != nil {
			return linkChain{}, false
		}
		if info.Mode()&os.ModeSymlink == 0 {
			chain.Real, chain.Dir = at, info.IsDir()
			return chain, info.IsDir() || info.Mode().IsRegular()
		}
		target, err := os.Readlink(at)
		if err != nil {
			return linkChain{}, false
		}
		chain.Steps = append(chain.Steps, linkStep{Path: at, Target: target})
		if !filepath.IsAbs(target) {
			target = filepath.Join(parent, target)
		}
		path = filepath.Clean(target)
	}
	return linkChain{}, false
}

// systemPaths are the host's system, read-only. A path that is a symbolic
// link on the host (/bin -> usr/bin) is the same link inside.
var systemPaths = []string{"/usr", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/etc", "/opt", "/home", "/run/systemd/resolve", "/var/lib/alternatives"}

// toolchains are the person's tools, read-only, and their package and build
// caches, read-write. None holds a credential. ~/.dotnet is not one: the
// sandbox's home gives each execution a writable one of its own, and the
// host's can hold global tools (~/.dotnet/tools) that the host runs.
// ~/.local/share/codeeval is CodeEval's shared install, which the
// repository's Claude Code hooks look for (LEG-707).
var toolchainsRO = []string{".local/bin", ".local/share/mise", ".config/mise", "go/bin", ".cargo/bin", ".rustup", ".bun", ".deno", ".volta", ".asdf", ".nvm", ".pyenv", ".local/share/codeeval"}
var toolchainsRW = []string{"go/pkg/mod", ".cache/go-build", ".npm", ".cache/pnpm", ".local/share/pnpm", ".cache/pip", ".cache/uv", ".cargo/registry", ".cache/sccache", ".cache/ms-playwright", ".cache/node", ".nuget/packages", ".bun/install/cache",
	".local/state/pnpm", ".cache/yarn", ".yarn/berry/cache", ".cache/composer", ".gradle/caches", ".gradle/wrapper", ".m2/repository",
	".cache/deno", ".cache/pypoetry", ".cargo/git", ".cache/bun", ".cache/typescript", ".cache/prisma"}
var systemToolchains = []string{"/home/linuxbrew/.linuxbrew"}

// agentState is each agent tool's own state, read-write: its login and its
// sessions.
var agentState = map[string][]string{
	"claude-code": {".claude", ".claude.json", ".cache/claude", ".local/share/claude", ".local/state/claude"},
	"codex":       {".codex"},
	"chimera":     {".chimera", ".config/chimera", ".local/share/chimera"},
	// agy's conversations and file-stored login (~/.gemini/antigravity-cli),
	// its settings (~/.gemini/config) and its plugins' secrets. ~/.gemini is
	// shared with Gemini CLI, whose login there is then seen too.
	"antigravity": {".gemini", ".config/antigravity"},
	// Pi keeps auth, models.json, settings, extensions and sessions under ~/.pi.
	"pi":            {".pi"},
	quaverAgentKind: {".pi"},
}

// secretVars are left out of a sandbox's environment whatever the pane holds.
var secretVars = []string{
	"OP_SERVICE_ACCOUNT_TOKEN", "LEGATO_SECRETS_PASSPHRASE", "LEGATO_CONFIG", "GITHUB_TOKEN", "GITLAB_TOKEN",
	"LEGATO_JIRA_TOKEN", "JIRA_API_TOKEN", "LEGATO_GITHUB_PAT", "DBUS_SESSION_BUS_ADDRESS", "DOCKER_HOST",
	"CONTAINER_HOST", "TMUX", "TMUX_PANE", "TMUX_TMPDIR", "GNOME_KEYRING_CONTROL", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY",
	"AWS_SESSION_TOKEN", "NPM_TOKEN", "NODE_AUTH_TOKEN",
	// Obsidian Headless's login, which ob reads in place of its auth_token.
	"OBSIDIAN_AUTH_TOKEN",
}

// forbidden are host paths a sandbox never sees: the person's credentials,
// Legato's own state, and sockets that hand out the host.
func forbidden(in SandboxPlanInput) []string {
	home := in.Home
	paths := []string{
		// The configuration file itself: its folder may be the person's home.
		in.DataDir, in.ConfigPath,
		// The skills folder: agents get copies, and must not change the
		// skills every later agent is given.
		in.SkillsDir,
		// The managed-hooks folder, likewise: an agent must not change the
		// hooks later agents run.
		in.ManagedHooksDir,
		// The plugins folder, likewise.
		in.PluginsDir,
		filepath.Join(home, ".ssh"), filepath.Join(home, ".config/gh"), filepath.Join(home, ".gitconfig"),
		filepath.Join(home, ".git-credentials"), filepath.Join(home, ".config/git/credentials"), filepath.Join(home, ".netrc"),
		filepath.Join(home, ".1password"), filepath.Join(home, ".config/op"), filepath.Join(home, ".config/legato"),
		filepath.Join(home, ".local/share/legato"), filepath.Join(home, ".docker"), filepath.Join(home, ".aws"), filepath.Join(home, ".azure"),
		filepath.Join(home, ".kube"), filepath.Join(home, ".gnupg"), filepath.Join(home, ".password-store"),
		filepath.Join(home, ".local/share/keyrings"), filepath.Join(home, ".config/containers/auth.json"),
		filepath.Join(home, ".pypirc"), filepath.Join(home, ".npmrc"),
		// Package managers' registry logins; their caches are mounted.
		filepath.Join(home, ".yarnrc"), filepath.Join(home, ".yarnrc.yml"), filepath.Join(home, ".gradle/gradle.properties"),
		filepath.Join(home, ".m2/settings.xml"), filepath.Join(home, ".config/composer/auth.json"), filepath.Join(home, ".composer/auth.json"),
		// Obsidian Headless's login and its vaults' keys: Linux, then macOS.
		filepath.Join(home, ".config/obsidian-headless"), filepath.Join(home, ".obsidian-headless"),
		"/var/run/docker.sock", "/run/docker.sock", "/run/podman",
	}
	for _, rel := range platformForbidden {
		paths = append(paths, filepath.Join(home, rel))
	}
	// ob puts its folder under $XDG_CONFIG_HOME when that is absolute; the
	// XDG spec ignores a relative one, and ~/.config is listed above.
	if xdg := filepath.Clean(in.XDGConfigHome); filepath.IsAbs(xdg) && xdg != filepath.Join(home, ".config") {
		paths = append(paths, filepath.Join(xdg, "obsidian-headless"))
	}
	paths = append(paths, in.ProtectedClaudeAccounts...)
	paths = append(paths, in.AgentState...)
	// Every execution's /tmp and home: a sandbox sees its own only where
	// they are bound, never through the scratch folder.
	if root := scratchFor(in).Root; root != "" {
		paths = append(paths, root)
	}
	if in.RuntimeDir != "" {
		// The runtime folder holds every Legato's IPC socket, and the
		// person's (the session bus, Podman); only the broker's folder and
		// the session's own SSH socket are mounted. Without
		// XDG_RUNTIME_DIR it is /tmp/legato-<uid>, and /tmp is not forbidden.
		runtimeRoot := filepath.Dir(in.RuntimeDir)
		if runtimeRoot == "/tmp" {
			runtimeRoot = in.RuntimeDir
		}
		paths = append(paths, runtimeRoot)
	}
	out := paths[:0]
	for _, p := range paths {
		if p != "" && p != "." && p != "/" {
			out = append(out, filepath.Clean(p))
		}
	}
	return out
}

func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
}

// mountDepth is how many folders down a mount lands inside the sandbox.
func mountDepth(m sandbox.Mount) int {
	dest := m.Dest
	if dest == "" {
		dest = m.Path
	}
	dest = filepath.Clean(dest)
	if dest == "/" {
		return 0
	}
	return strings.Count(dest, "/")
}

// inOthersScratch says whether path is at or inside the scratch folder and
// not this execution's own runtime folder: what the sandbox must not see
// whatever else allows it, as it holds every execution's /tmp and home.
func inOthersScratch(in SandboxPlanInput, root, path string) bool {
	if root == "" || !within(path, root) {
		return false
	}
	if in.RuntimeDir != "" && in.ExecutionID != "" && within(path, filepath.Join(in.RuntimeDir, "sandbox", in.ExecutionID)) {
		return false
	}
	return true
}

// claudeToolDir is Legato's own Claude Code (ClaudeCodeTool), which
// claude-code agents launch; "" without a data folder.
func claudeToolDir(in SandboxPlanInput) string {
	if in.DataDir == "" {
		return ""
	}
	return filepath.Join(in.DataDir, ClaudeToolFolder)
}

// allowedInside are mounts that may sit inside a forbidden folder: the parts
// of Legato's runtime and data folders a session needs.
func allowedInside(in SandboxPlanInput, path string) bool {
	for _, ok := range []string{filepath.Dir(in.BrokerSocket), sshSocketMount(in), in.CredentialWrapperDir, in.GHConfigDir, in.JobDir, in.CapabilitiesDir, workflowScratchDir(in), evalEngramCopyDir(in),
		filepath.Join(in.DataDir, "claude-mod"), filepath.Join(in.DataDir, "chimera-mod"), filepath.Join(in.DataDir, "pi-mod"), filepath.Join(in.DataDir, "repos"), claudeToolDir(in), filepath.Join(in.RuntimeDir, "sandbox", in.ExecutionID)} {
		if ok != "" && ok != "." && within(path, ok) {
			return true
		}
	}
	return false
}

// evalEngramCopyDir is the engram store when it is a trial's engram copy
// (<data_dir>/eval-engrams/<trial>, LEG-922), else "": the session sees its
// own copy, and neither the others nor the folder of them all.
func evalEngramCopyDir(in SandboxPlanInput) string {
	if in.DataDir == "" || in.Engram.Store == "" {
		return ""
	}
	store := filepath.Clean(in.Engram.Store)
	if filepath.Dir(store) != filepath.Join(in.DataDir, EvalEngramCopiesFolder) {
		return ""
	}
	return store
}

// workflowScratchDir is the working directory when it is a workflow step's
// scratch folder (<data_dir>/workflow-scratch/<attempt>) or a pure trial's
// files fixture (<data_dir>/eval-scratch/<trial>, LEG-926), else "": the
// session sees its own, and neither the others nor the folder of them all.
func workflowScratchDir(in SandboxPlanInput) string {
	if in.DataDir == "" || in.WorkDir == "" {
		return ""
	}
	switch filepath.Dir(filepath.Clean(in.WorkDir)) {
	case filepath.Join(in.DataDir, WorkflowScratchFolder), filepath.Join(in.DataDir, EvalScratchFolder):
		return in.WorkDir
	}
	return ""
}

func chimeraProtectedDirs(in SandboxPlanInput) []string {
	if in.AgentKind != "chimera" {
		return nil
	}
	return []string{filepath.Join(in.Home, ".chimera/mods"), filepath.Join(in.Home, ".chimera/hooks")}
}

func checkProtectedDir(fs FSProbe, path string) error {
	// A link can be replaced through the writable parent even when its
	// target is read-only. The protected directory must be a mount point.
	if fs.Probe(path).Link != "" {
		return fmt.Errorf("cannot sandbox Chimera: %s is a symlink; replace it with a real directory (individual mod entries may be symlinks)", path)
	}
	return nil
}

// BuildSandboxPlan makes the plan of one agent's sandbox. It refuses a
// working directory or a mount that is, or is inside, a forbidden path, and
// hides each forbidden path that falls inside a mount.
func BuildSandboxPlan(in SandboxPlanInput) (sandbox.Plan, error) {
	if in.FS == nil {
		in.FS = HostFS{}
	}
	in, err := withoutWhatBlindDoesNotSee(in)
	if err != nil {
		return sandbox.Plan{}, err
	}
	if err := checkChimeraProtectedDirs(in); err != nil {
		return sandbox.Plan{}, err
	}
	b := newPlanBuilder(withRealPaths(in))
	b.systemMounts()
	for _, step := range []func() error{b.stateMounts, b.toolMounts, b.dataMounts, b.extraMounts, b.checkoutMounts} {
		if err := step(); err != nil {
			return sandbox.Plan{}, err
		}
	}
	b.sessionMounts()
	b.wrapperMounts()
	if err := b.engramMounts(); err != nil {
		return sandbox.Plan{}, err
	}
	b.mounts = append(b.mounts, linkTargetMounts(b.in, b.mounts, b.no)...)
	b.dropOthersScratch()
	b.order(b.hides())
	b.setEnv()
	// For a backend that starts from the host's own files (Seatbelt).
	b.plan.Forbidden = append([]string{}, b.no...)
	return b.plan, nil
}

// checkChimeraProtectedDirs refuses a Chimera sandbox whose mods or hooks
// folder could be replaced from inside.
func checkChimeraProtectedDirs(in SandboxPlanInput) error {
	for _, path := range chimeraProtectedDirs(in) {
		if err := checkProtectedDir(in.FS, path); err != nil {
			return err
		}
	}
	if in.AgentKind != "chimera" {
		return nil
	}
	if tree, ok := in.FS.(interface{ CheckHookTree(string) error }); ok {
		return tree.CheckHookTree(filepath.Join(in.Home, ".chimera/hooks"))
	}
	return nil
}

// withRealPaths is in with every path where it really is, so a link (a
// /home that is var/home) can neither hide a credential from the check nor
// clash with the system's own links. An FS that cannot say leaves in as it
// is.
func withRealPaths(in SandboxPlanInput) SandboxPlanInput {
	resolver, ok := in.FS.(interface{ Real(string) string })
	if !ok {
		return in
	}
	real := func(p string) string {
		if p == "" {
			return p
		}
		return resolver.Real(p)
	}
	in.Home, in.WorkDir, in.DataDir, in.ConfigPath = real(in.Home), real(in.WorkDir), real(in.DataDir), real(in.ConfigPath)
	if filepath.IsAbs(in.XDGConfigHome) {
		in.XDGConfigHome = real(in.XDGConfigHome)
	}
	in.ScratchDir = real(in.ScratchDir)
	in.JobDir = real(in.JobDir)
	in.BinaryPath, in.GitCommonDir, in.AgentFilesDir, in.PastedImagesDir = real(in.BinaryPath), real(in.GitCommonDir), real(in.AgentFilesDir), real(in.PastedImagesDir)
	in.ChimeraSecretDir = real(in.ChimeraSecretDir)
	in.CapabilitiesDir, in.SkillsDir, in.ManagedHooksDir, in.PluginsDir = real(in.CapabilitiesDir), real(in.SkillsDir), real(in.ManagedHooksDir), real(in.PluginsDir)
	in.RepoCache = real(in.RepoCache)
	in.CredentialWrapperDir, in.GHConfigDir = real(in.CredentialWrapperDir), real(in.GHConfigDir)
	in.SSHConfigDir, in.KnownHosts = real(in.SSHConfigDir), real(in.KnownHosts)
	in.MiseDataDir, in.MiseConfigDir = real(in.MiseDataDir), real(in.MiseConfigDir)
	installs := make(map[string][]string, len(in.ToolInstalls))
	for kind, paths := range in.ToolInstalls {
		for _, p := range paths {
			installs[kind] = append(installs[kind], real(p))
		}
	}
	in.ToolInstalls = installs
	in.ToolState = realPaths(in.ToolState, real)
	in.ClaudeConfigDir = real(in.ClaudeConfigDir)
	in.ProtectedClaudeAccounts = realPaths(in.ProtectedClaudeAccounts, real)
	in.GH.Wrapper, in.GH.Real, in.GH.RealMount = real(in.GH.Wrapper), real(in.GH.Real), real(in.GH.RealMount)
	in.GH.Overlays = realPaths(in.GH.Overlays, real)
	in.Engram.Binary, in.Engram.Store = real(in.Engram.Binary), real(in.Engram.Store)
	in.Blind = in.Blind.resolved(real)
	in.EvalTrial = in.EvalTrial.resolved(real)
	extra := make([]SandboxPath, len(in.Extra))
	for i, e := range in.Extra {
		extra[i] = SandboxPath{Path: real(e.Path), Access: e.Access}
	}
	in.Extra = extra
	return in
}

// planBuilder makes one sandbox's plan: its mounts in the order they are
// added, then the covers over what they hold that the sandbox must not see.
type planBuilder struct {
	in      SandboxPlanInput // every path where it really is
	no      []string         // the forbidden paths
	scratch SandboxScratch
	plan    sandbox.Plan
	mounts  []sandbox.Mount
}

func newPlanBuilder(in SandboxPlanInput) *planBuilder {
	b := &planBuilder{in: in, no: forbidden(in), scratch: scratchFor(in)}
	b.plan = sandbox.Plan{Home: in.Home, Chdir: in.WorkDir, Setenv: map[string]string{
		"LEGATO_SANDBOXED": "1", "TMPDIR": "/tmp", "DOTNET_CLI_TELEMETRY_OPTOUT": "1", "DOTNET_NOLOGO": "1",
		// Claude Code's temporary folder follows this, not TMPDIR; the
		// operator's own value would name a folder the sandbox cannot write.
		"CLAUDE_CODE_TMPDIR": "/tmp",
	}}
	if b.scratch.Root != "" {
		b.plan.HomeSource = b.scratch.Home(in.ExecutionID)
	}
	b.plan.NoNetwork = in.Action
	return b
}

// add mounts path as kind, or as the link it is, when it exists.
func (b *planBuilder) add(path string, kind sandbox.Kind) {
	info := b.in.FS.Probe(path)
	if !info.Exists {
		return
	}
	if info.Link != "" {
		b.mounts = append(b.mounts, sandbox.Mount{Kind: sandbox.Symlink, Path: path, Target: info.Link})
		return
	}
	b.mounts = append(b.mounts, sandbox.Mount{Kind: kind, Path: path})
}

// check refuses a path the sandbox must not see.
func (b *planBuilder) check(path string) error {
	in := b.in
	if err := inProtectedClaudeAccount(in.ProtectedClaudeAccounts, path); err != nil {
		return err
	}
	// The scratch folder before the exemptions: one inside the repository
	// cache is no less private.
	if inOthersScratch(in, b.scratch.Root, path) {
		return fmt.Errorf("%s is in the sandboxes' scratch folder, which holds other agents' /tmp and home", path)
	}
	if allowedInside(in, path) {
		return nil
	}
	for _, f := range b.no {
		if within(path, f) {
			return fmt.Errorf("%s holds credentials or Legato's own state, which an agent in the sandbox must not see", path)
		}
	}
	return nil
}

// checkAdd mounts path as kind once check allows it.
func (b *planBuilder) checkAdd(path string, kind sandbox.Kind) error {
	if err := b.check(path); err != nil {
		return err
	}
	b.add(path, kind)
	return nil
}

// systemMounts are the system's folders, the ssh configuration, the
// execution's own /tmp and, with the default mounts, the toolchains.
func (b *planBuilder) systemMounts() {
	in := b.in
	for _, p := range systemPaths {
		// The home folder starts empty. A /home that holds it is made again
		// as the link it is on a host where it is one (var/home); a /home
		// that is a folder is not mounted, or the whole home would show.
		if within(in.Home, p) && in.FS.Probe(p).Link == "" {
			continue
		}
		b.add(p, sandbox.ReadOnly)
	}
	b.mounts = append(b.mounts, sshConfigMounts(in)...)
	// /tmp is the execution's own, on the host's disk, so the host can read
	// what an agent writes there (a screenshot it shows), and none of it is
	// held in memory.
	b.mounts = append(b.mounts, sandbox.Mount{Kind: sandbox.ReadWrite, Path: b.scratch.Tmp(in.ExecutionID), Dest: "/tmp"})
	if !in.DefaultMounts {
		return
	}
	for _, p := range systemToolchains {
		b.add(p, sandbox.ReadOnly)
	}
	for _, path := range toolchainMounts(in) {
		// mise's folders may be anywhere its variables name.
		if b.check(path) == nil {
			b.add(path, sandbox.ReadOnly)
		}
	}
	for _, rel := range toolchainsRW {
		b.add(filepath.Join(in.Home, rel), sandbox.ReadWrite)
	}
	for _, rel := range platformToolchainsRW {
		b.add(filepath.Join(in.Home, rel), sandbox.ReadWrite)
	}
	if nuget, ok := nugetPackagesEnv(in.Home, b.mounts); ok {
		b.plan.Setenv["NUGET_PACKAGES"] = nuget
	}
}

// stateMounts are the agent tool's state: a blind session's login and
// settings, a Claude account's, or the tool's usual folders; then Chimera's
// mods and hooks, read-only.
func (b *planBuilder) stateMounts() error {
	in := b.in
	statePaths := agentState[in.AgentKind]
	if in.Blind != nil {
		// Its login and settings only, never the whole of the tool's state.
		if err := blindStateMounts(in, b.add, b.check, &b.mounts); err != nil {
			return err
		}
		statePaths = nil
	} else if usesClaudeAccount(in) {
		if err := claudeAccountStateMounts(in, b.add, b.check); err != nil {
			return err
		}
		statePaths = nil
	}
	for _, rel := range statePaths {
		b.add(filepath.Join(in.Home, rel), sandbox.ReadWrite)
	}
	for _, path := range chimeraProtectedDirs(in) {
		b.add(path, sandbox.ReadOnly)
	}
	b.evalTrialMounts()
	return nil
}

// toolMounts are the tool's state beyond its usual folders, read-write, and
// its own installation, read-only.
func (b *planBuilder) toolMounts() error {
	in := b.in
	for _, path := range in.ToolState {
		path = filepath.Clean(path)
		if b.usualToolState(path) {
			continue
		}
		if err := b.checkAdd(path, sandbox.ReadWrite); err != nil {
			return err
		}
	}
	for _, path := range in.ToolInstalls[in.AgentKind] {
		if err := b.checkAdd(filepath.Clean(path), sandbox.ReadOnly); err != nil {
			return err
		}
	}
	return nil
}

// usualToolState says whether path is a state folder stateMounts handles.
func (b *planBuilder) usualToolState(path string) bool {
	if path == b.in.ClaudeConfigDir {
		return true
	}
	for _, rel := range agentState[b.in.AgentKind] {
		if path == filepath.Join(b.in.Home, rel) {
			return true
		}
	}
	return false
}

// dataMounts are the parts of Legato's data folder a session sees.
func (b *planBuilder) dataMounts() error {
	for _, path := range dataFolderMounts(b.in) {
		b.add(path, sandbox.ReadOnly)
	}
	if b.in.Action || b.in.DataDir == "" {
		return nil
	}
	return repositoryCacheMount(b.in, b.add)
}

// extraMounts are the configured mounts and resources.
func (b *planBuilder) extraMounts() error {
	for _, extra := range b.in.Extra {
		kind := sandbox.ReadOnly
		if extra.Access == "write" {
			kind = sandbox.ReadWrite
		}
		if err := b.checkAdd(filepath.Clean(extra.Path), kind); err != nil {
			return err
		}
	}
	return nil
}

// checkoutMounts are the working directory and its git folder, writable
// unless the checkout is read-only or thrown away.
func (b *planBuilder) checkoutMounts() error {
	in := b.in
	if err := b.check(filepath.Clean(in.WorkDir)); err != nil {
		return err
	}
	// A linked worktree's files often link into its main checkout (an
	// untracked settings file), so the main checkout is seen read-only,
	// mounted first so the worktree and the main .git stay writable on top.
	if main := mainCheckout(in); main != "" && !within(in.GitCommonDir, in.WorkDir) && b.check(main) == nil {
		b.add(main, sandbox.ReadOnly)
	}
	checkout := sandbox.ReadWrite
	if in.ReadOnlyCheckout {
		checkout = sandbox.ReadOnly
		if in.ThrowawayCheckout {
			checkout = sandbox.Overlay
		}
	}
	b.add(in.WorkDir, checkout)
	if in.GitCommonDir == "" || within(in.GitCommonDir, in.WorkDir) {
		return nil
	}
	return b.checkAdd(in.GitCommonDir, checkout)
}

// sessionMounts are the session's own files and sockets, read-only.
func (b *planBuilder) sessionMounts() {
	in := b.in
	for _, p := range []string{in.AgentFilesDir, in.PastedImagesDir, in.CapabilitiesDir, in.CredentialWrapperDir, in.GHConfigDir, in.BinaryPath} {
		if p != "" {
			b.add(p, sandbox.ReadOnly)
		}
	}
	if in.BrokerSocket != "" {
		b.mounts = append(b.mounts, sandbox.Mount{Kind: sandbox.ReadOnly, Path: filepath.Dir(in.BrokerSocket)})
	}
	if in.SSHSocket != "" {
		b.mounts = append(b.mounts, sandbox.Mount{Kind: sandbox.ReadOnly, Path: sshSocketMount(in)})
	}
	if in.DockerSocket != "" {
		// The folder, so a socket made again by another serving process is
		// seen without a reload.
		b.mounts = append(b.mounts, sandbox.Mount{Kind: sandbox.ReadOnly, Path: filepath.Dir(in.DockerSocket)})
		b.plan.Setenv["DOCKER_HOST"] = "unix://" + in.DockerSocket
	}
}

// wrapperMounts put Legato's gh and az wrappers over every real command of
// their name, with the real one where the wrapper finds it.
func (b *planBuilder) wrapperMounts() {
	for _, w := range []struct {
		SandboxWrapper
		env string
	}{{b.in.GH, "LEGATO_GH_REAL"}, {b.in.Az, "LEGATO_AZ_REAL"}} {
		if w.Wrapper == "" || w.Real == "" || w.RealMount == "" || !b.in.FS.Probe(w.Wrapper).Exists || !b.in.FS.Probe(w.Real).Exists {
			continue
		}
		// The real command first, before its own path is covered by the wrapper.
		b.mounts = append(b.mounts, sandbox.Mount{Kind: sandbox.ReadOnly, Path: w.Real, Dest: w.RealMount})
		for _, path := range w.Overlays {
			if b.in.FS.Probe(path).Exists {
				b.mounts = append(b.mounts, sandbox.Mount{Kind: sandbox.ReadOnly, Path: w.Wrapper, Dest: path})
			}
		}
		b.plan.Setenv[w.env] = w.RealMount
		if w.env == "LEGATO_AZ_REAL" {
			// az keeps its account in the sandbox's own ~/.azure.
			b.plan.Unsetenv = append(b.plan.Unsetenv, "AZURE_CONFIG_DIR")
		}
	}
}

// engramMounts are an engram session's whole store, read-write, and its
// binary, read-only.
func (b *planBuilder) engramMounts() error {
	in := b.in
	if in.Engram.Store == "" {
		return nil
	}
	store := filepath.Clean(in.Engram.Store)
	if !in.FS.Probe(store).Exists {
		return fmt.Errorf("engram's store %s is missing", store)
	}
	if err := b.check(store); err != nil {
		return err
	}
	b.mounts = append(b.mounts, sandbox.Mount{Kind: sandbox.ReadWrite, Path: store})
	if in.Engram.Binary != "" && in.Engram.BinMount != "" && in.FS.Probe(in.Engram.Binary).Exists {
		b.mounts = append(b.mounts, sandbox.Mount{Kind: sandbox.ReadOnly, Path: in.Engram.Binary, Dest: in.Engram.BinMount})
	}
	return nil
}

// dropOthersScratch: nothing at or inside the scratch folder is mounted by
// its path but this execution's own: a default mount that is the scratch
// folder (a cache, /opt) would show every execution the others' /tmp and
// home.
func (b *planBuilder) dropOthersScratch() {
	root := b.scratch.Root
	if root == "" {
		return
	}
	kept := b.mounts[:0]
	for _, m := range b.mounts {
		if m.Dest == "" && inOthersScratch(b.in, root, m.Path) {
			continue
		}
		kept = append(kept, m)
	}
	b.mounts = kept
}

// hides cover each forbidden path that a mount holds, and Chimera's secret
// folder.
func (b *planBuilder) hides() []sandbox.Mount {
	var hides []sandbox.Mount
	seen := map[string]bool{}
	for _, f := range b.no {
		info := b.in.FS.Probe(f)
		// The scratch folder is covered even inside an exempt mount (the
		// repository cache).
		if !info.Exists || (allowedInside(b.in, f) && !coveredInsideExemptMounts(b.in, b.scratch.Root, f)) || seen[f] {
			continue
		}
		seen[f] = true
		if b.heldByAMount(f) {
			kind := sandbox.Hide
			if info.Dir {
				kind = sandbox.HideDir
			}
			hides = append(hides, sandbox.Mount{Kind: kind, Path: f})
		}
	}
	if b.in.ChimeraSecretDir != "" {
		hides = append(hides, sandbox.Mount{Kind: sandbox.HideDir, Path: b.in.ChimeraSecretDir})
	}
	return hides
}

// heldByAMount says whether a mount binds a folder that holds path.
func (b *planBuilder) heldByAMount(path string) bool {
	for _, m := range b.mounts {
		if binds(m.Kind) && m.Dest == "" && within(path, m.Path) && path != m.Path {
			return true
		}
	}
	return false
}

// order puts the mounts, then hides, in the plan in the order bwrap needs,
// each overlay with its throwaway layer.
func (b *planBuilder) order(hides []sandbox.Mount) {
	// bwrap mounts in order and a later mount covers an earlier one, so
	// every mount and cover goes after everything that holds it: ordered by
	// the depth of its path inside, the order above kept between equals. A
	// cover then lands on top of every mount that holds what it hides,
	// however deep those are put back (the repository cache inside the
	// data folder, inside a mounted home), and before any mount inside it
	// (the job clone, Legato's mod and its repository cache are in the data
	// folder), which it would otherwise cover in turn.
	b.plan.Mounts = append(b.mounts, hides...)
	sort.SliceStable(b.plan.Mounts, func(i, j int) bool {
		return mountDepth(b.plan.Mounts[i]) < mountDepth(b.plan.Mounts[j])
	})
	if b.scratch.Root == "" {
		return
	}
	// A throwaway layer is on disk too, one folder per overlay.
	n := 0
	for i := range b.plan.Mounts {
		if b.plan.Mounts[i].Kind == sandbox.Overlay {
			b.plan.Mounts[i].Upper, b.plan.Mounts[i].Work = b.scratch.overlay(b.in.ExecutionID, n)
			n++
		}
	}
}

// setEnv sets the git identity and the session's own secrets, and unsets
// those the pane inherits.
func (b *planBuilder) setEnv() {
	in, plan := b.in, &b.plan
	b.setToolchainEnv()
	if in.GitIdentity[0] != "" {
		plan.Setenv["GIT_AUTHOR_NAME"], plan.Setenv["GIT_COMMITTER_NAME"] = in.GitIdentity[0], in.GitIdentity[0]
	}
	if in.GitIdentity[1] != "" {
		plan.Setenv["GIT_AUTHOR_EMAIL"], plan.Setenv["GIT_COMMITTER_EMAIL"] = in.GitIdentity[1], in.GitIdentity[1]
	}
	var inherited []string
	for _, name := range secretVars {
		if value := in.SessionEnv[name]; value != "" {
			plan.Setenv[name] = value
		} else {
			inherited = append(inherited, name)
		}
	}
	plan.Unsetenv = append(inherited, plan.Unsetenv...)
	if in.DockerSocket != "" {
		// The execution's own socket stays; what points the docker command
		// at another daemon, or at the person's contexts, goes.
		plan.Unsetenv = slices.DeleteFunc(plan.Unsetenv, func(name string) bool { return name == "DOCKER_HOST" })
		plan.Unsetenv = append(plan.Unsetenv, "DOCKER_CONTEXT", "DOCKER_TLS_VERIFY", "DOCKER_CERT_PATH", "DOCKER_CONFIG")
	}
}

// realPaths is each of paths where it really is, in the same order.
func realPaths(paths []string, real func(string) string) []string {
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = real(p)
	}
	return out
}

// inProtectedClaudeAccount refuses a path at or inside another Claude
// account's folder. It comes before every other check, so neither the
// scratch folder's words nor an exemption decide such a path.
func inProtectedClaudeAccount(protected []string, path string) error {
	for _, root := range protected {
		if within(path, root) {
			return fmt.Errorf("%s is another Claude account's private state", path)
		}
	}
	return nil
}

// usesClaudeAccount says whether the agent is Claude Code started on a
// Claude account (its CLAUDE_CONFIG_DIR), whose state replaces Claude
// Code's usual state in the home.
func usesClaudeAccount(in SandboxPlanInput) bool {
	return in.AgentKind == "claude-code" && in.ClaudeConfigDir != ""
}

// claudeAccountStateMounts adds Claude Code's state for its account: the
// account's folder, checked like any mount, read-write; for the default
// account (not named explicitly) the home's other Claude files read-write
// too; and the installation in ~/.local/share/claude read-only.
func claudeAccountStateMounts(in SandboxPlanInput, add func(string, sandbox.Kind), check func(string) error) error {
	if err := check(in.ClaudeConfigDir); err != nil {
		return err
	}
	add(in.ClaudeConfigDir, sandbox.ReadWrite)
	if !in.ClaudeConfigExplicit {
		for _, rel := range []string{".claude.json", ".cache/claude", ".local/state/claude"} {
			add(filepath.Join(in.Home, rel), sandbox.ReadWrite)
		}
	}
	add(filepath.Join(in.Home, ".local/share/claude"), sandbox.ReadOnly)
	return nil
}

// nugetPackagesEnv is the value of NUGET_PACKAGES when NuGet's package
// cache is mounted read-write at its own path. The cache follows
// DOTNET_CLI_HOME unless NUGET_PACKAGES names it, and an agent that moves
// DOTNET_CLI_HOME would restore from the feeds instead of the shared cache.
func nugetPackagesEnv(home string, mounts []sandbox.Mount) (string, bool) {
	nuget := filepath.Join(home, ".nuget/packages")
	for _, m := range mounts {
		if m.Kind == sandbox.ReadWrite && m.Path == nuget && m.Dest == "" {
			return nuget, true
		}
	}
	return "", false
}

// coveredInsideExemptMounts are the forbidden paths covered even inside a
// mount that may sit in a forbidden folder (the repository cache): the
// scratch folder, and another Claude account's folder.
func coveredInsideExemptMounts(in SandboxPlanInput, scratchRoot, path string) bool {
	return path == scratchRoot || slices.Contains(in.ProtectedClaudeAccounts, path)
}

// sshSocketMount is what the sandbox binds for the session's SSH agent: the
// socket's own folder when it has one (SSHSocketName), so the socket made
// again there after a restart is seen (LEG-720); the socket itself for an
// older flat path, whose folder holds every execution's.
func sshSocketMount(in SandboxPlanInput) string {
	if in.SSHSocket == "" {
		return ""
	}
	if filepath.Base(in.SSHSocket) == SSHSocketName {
		return filepath.Dir(in.SSHSocket)
	}
	return in.SSHSocket
}

// sshConfigMounts put the copies of the system ssh configuration over the
// originals, which the sandbox's user namespace shows as owned by nobody, so
// ssh would refuse them. The known_hosts file is mounted where the copies
// name it.
func sshConfigMounts(in SandboxPlanInput) []sandbox.Mount {
	if in.SSHConfigDir == "" || len(in.SSHConfig) == 0 {
		return nil
	}
	mounts := []sandbox.Mount{{Kind: sandbox.ReadOnly, Path: in.SSHConfigDir}}
	for _, c := range in.SSHConfig {
		if in.FS.Probe(c.Original).Exists {
			mounts = append(mounts, sandbox.Mount{Kind: sandbox.ReadOnly, Path: c.Copy, Dest: c.Original})
		}
	}
	if in.KnownHosts != "" && in.FS.Probe(in.KnownHosts).Exists {
		mounts = append(mounts, sandbox.Mount{Kind: sandbox.ReadOnly, Path: in.KnownHosts, Dest: filepath.Join(in.SSHConfigDir, "known_hosts")})
	}
	return mounts
}

// linkTargetMounts makes the links in the mounted command folders, and in the
// agent tool's folders of skills, work inside: each link on the way that no
// mount holds is made again, and the file or folder at the end is mounted
// read-only (a command folder's links count only when they end at a file).
// A chain that passes through a forbidden path is left out.
func linkTargetMounts(in SandboxPlanInput, mounts []sandbox.Mount, forbiddenPaths []string) []sandbox.Mount {
	lister, ok := in.FS.(linkLister)
	if !ok {
		return nil
	}
	var out []sandbox.Mount
	covered := func(path string) bool {
		for _, m := range append(mounts, out...) {
			if binds(m.Kind) && m.Dest == "" && within(path, m.Path) {
				return true
			}
			if m.Kind == sandbox.Symlink && m.Path == path {
				return true
			}
		}
		return false
	}
	refused := func(path string) bool {
		for _, f := range forbiddenPaths {
			if within(path, f) {
				return true
			}
		}
		return false
	}
	follow := func(dir string, folders bool) {
		if !covered(dir) {
			return
		}
		for _, link := range lister.Links(dir) {
			chain, ok := lister.Chain(link)
			if !ok || (chain.Dir && !folders) || refused(chain.Real) {
				continue
			}
			bad := false
			for _, step := range chain.Steps {
				bad = bad || refused(step.Path)
			}
			if bad {
				continue
			}
			for _, step := range chain.Steps {
				if !covered(step.Path) {
					out = append(out, sandbox.Mount{Kind: sandbox.Symlink, Path: step.Path, Target: step.Target})
				}
			}
			// Mod code must stay read-only even when its source is inside the
			// writable checkout; protecting only the link leaves that alias open.
			protectMod := in.AgentKind == "chimera" && dir == filepath.Join(in.Home, ".chimera/mods")
			if !covered(chain.Real) || protectMod {
				out = append(out, sandbox.Mount{Kind: sandbox.ReadOnly, Path: chain.Real})
			}
		}
	}
	for _, rel := range linkDirs {
		follow(filepath.Join(in.Home, rel), false)
	}
	miseData, _ := in.miseDirs()
	follow(filepath.Join(miseData, "shims"), false)
	for _, rel := range skillDirs[in.AgentKind] {
		if in.Blind != nil && slices.Contains(blindSkillDirs(in.AgentKind), rel) {
			continue
		}
		if in.AgentKind == "claude-code" && in.ClaudeConfigDir != "" {
			follow(filepath.Join(in.ClaudeConfigDir, filepath.Base(rel)), true)
		} else {
			follow(filepath.Join(in.Home, rel), true)
		}
	}
	return out
}

// mainCheckout is the working tree a worktree's common .git belongs to, or
// "" for a bare repository.
// binds says whether a mount shows a host folder's contents, which may hold
// what must be hidden or links to follow.
func binds(kind sandbox.Kind) bool {
	return kind == sandbox.ReadOnly || kind == sandbox.ReadWrite || kind == sandbox.Overlay
}

func mainCheckout(in SandboxPlanInput) string {
	if in.Action || in.GitCommonDir == "" || filepath.Base(in.GitCommonDir) != ".git" {
		return ""
	}
	return filepath.Dir(in.GitCommonDir)
}

// dataFolderMounts are the parts of Legato's data folder a sandbox sees: of
// an action's, the one cached repository its job clone borrows from.
func dataFolderMounts(in SandboxPlanInput) []string {
	if in.Action {
		return []string{in.RepoCache}
	}
	if in.DataDir == "" {
		return nil
	}
	// The repository cache is repositoryCacheMount's: a blind session sees
	// only its own repository there.
	paths := []string{filepath.Join(in.DataDir, "claude-mod"), filepath.Join(in.DataDir, "chimera-mod"), filepath.Join(in.DataDir, "pi-mod")}
	if in.AgentKind == "claude-code" {
		paths = append(paths, claudeToolDir(in))
	}
	return paths
}
