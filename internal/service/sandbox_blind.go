package service

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/cpave3/legato/internal/engine/sandbox"
	"github.com/cpave3/legato/internal/engine/transcript"
	"github.com/pelletier/go-toml/v2"
)

// A blind session (LEG-762) sees only what it is given: a goldfish critic of
// the refine workflow, which must judge an artifact with no other context.
// Its isolation is enforced, never asked of it in a prompt:
//
//   - its sandbox is forced, and a spawn without one is refused
//     (ErrBlindNeedsSandbox);
//   - its working folder holds only the artifact, and it sees no
//     resources, sandbox mounts, pasted images, skills or managed hooks;
//   - of its tool's own state it sees only the login and settings (an
//     allow-list, blindToolState), and of its transcripts only its own
//     project folder, so it reads no other session's conversation;
//   - it sees Legato's repository cache only for the one repository it is
//     given (repo_access), read-only;
//   - the broker serves it only what its tool and its workflow step need,
//     Legato's MCP server offers it only the show tools, and its peers
//     never see it.
//
// Chimera runs blind with its own state folders shared (blindSharedState):
// Legato does not know where Chimera keeps its conversations, a known gap.
// A tool with no recipe at all is refused (ErrBlindUnsupported).

// ErrBlindNeedsSandbox refuses a blind session where Legato's sandbox is
// off: its isolation is the sandbox's.
var ErrBlindNeedsSandbox = errors.New("a blind agent runs only in Legato's sandbox, which is off here (agents.sandbox.enabled)")

// ErrBlindUnsupported refuses a blind session of a tool whose conversations
// Legato cannot hide from it.
var ErrBlindUnsupported = errors.New("Legato cannot start this agent tool blind: it does not know where the tool keeps its conversations, so it cannot hide them")

// SandboxBlind is what a blind session's sandbox is given beyond its
// working folder.
type SandboxBlind struct {
	// ClaudeProject is the host folder Claude Code keeps this session's
	// transcript in (<config>/projects/<the working folder's name>): the one
	// project folder it sees, read-write, so its transcript still reaches
	// Legato's token usage capture.
	ClaudeProject string
	// ClaudeJSONCopy is a copy of Claude Code's global settings file without
	// its record of projects, mounted read-write at ClaudeJSONAt.
	ClaudeJSONCopy string
	ClaudeJSONAt   string
	// CodexConfigCopy is a copy of Codex's config.toml without its MCP
	// servers, mounted read-only at CodexConfigAt.
	CodexConfigCopy string
	CodexConfigAt   string
	// Repository is the bare clone in Legato's repository cache the session
	// may read (repo_access), or "".
	Repository string
	// toolRoot is the folder the tool keeps its state in, settled before the
	// tool's other state folders are dropped from the plan's input.
	toolRoot string
}

// withoutWhatBlindDoesNotSee is a blind session's plan input without what
// it never sees (LEG-762): the operator's mounts and resources, the task's
// pasted images, skills and managed hooks, credential channels and its
// tool's other state folders. Any other session's is returned as it is.
func withoutWhatBlindDoesNotSee(in SandboxPlanInput) (SandboxPlanInput, error) {
	if in.Blind == nil {
		return in, nil
	}
	if !BlindSupported(in.AgentKind) {
		return in, fmt.Errorf("%s: %w", orUnknown(in.AgentKind), ErrBlindUnsupported)
	}
	blind := *in.Blind
	blind.toolRoot = blindToolRoot(in)
	in.Blind = &blind
	in.Extra, in.ToolState = nil, nil
	in.PastedImagesDir, in.CapabilitiesDir, in.CredentialWrapperDir, in.GHConfigDir = "", "", "", ""
	in.SSHSocket, in.DockerSocket = "", ""
	in.GH, in.Az = SandboxWrapper{}, SandboxWrapper{}
	return in, nil
}

type blindEntry struct {
	rel  string
	kind sandbox.Kind
}

// blindToolState is what a blind session sees of its tool's own folder
// (~/.claude, CLAUDE_CONFIG_DIR, ~/.codex or CODEX_HOME): its login and its
// settings (Codex's config.toml as a copy without its MCP servers,
// CodexConfigCopy). Everything else the tool writes lands in the session's
// own throwaway home. Not its plugins, skills, commands, agents or memory file
// either: any of them could carry context in.
var blindToolState = map[string][]blindEntry{
	"claude-code": {{".credentials.json", sandbox.ReadWrite}, {"settings.json", sandbox.ReadOnly}},
	"codex":       {{"auth.json", sandbox.ReadWrite}},
}

// blindHomeState is what a blind session sees of its tool elsewhere in the
// home: its installation.
var blindHomeState = map[string][]blindEntry{
	"claude-code": {{".local/share/claude", sandbox.ReadOnly}},
}

// blindSharedState are the tools that run blind with their own state
// folders shared as for any agent of theirs: Legato does not know where
// they keep their conversations, so a blind agent of theirs could read
// another's. A known gap the operator accepted for Chimera (LEG-762), to
// be closed once Chimera's layout is known; every other wall stands.
var blindSharedState = map[string]bool{"chimera": true}

// BlindSupported says whether Legato can start an agent of this tool blind.
func BlindSupported(agentKind string) bool {
	_, ok := blindToolState[agentKind]
	return ok || blindSharedState[agentKind]
}

// blindToolRoot is the folder the tool keeps its state in.
func blindToolRoot(in SandboxPlanInput) string {
	if in.Blind != nil && in.Blind.toolRoot != "" {
		return in.Blind.toolRoot
	}
	switch in.AgentKind {
	case "claude-code":
		if usesClaudeAccount(in) {
			return in.ClaudeConfigDir
		}
		return filepath.Join(in.Home, ".claude")
	case "codex":
		if len(in.ToolState) > 0 {
			return in.ToolState[0]
		}
		return filepath.Join(in.Home, ".codex")
	}
	return ""
}

// blindStateMounts adds a blind session's tool state in place of the whole
// of it.
func blindStateMounts(in SandboxPlanInput, add func(string, sandbox.Kind), check func(string) error, mounts *[]sandbox.Mount) error {
	if blindSharedState[in.AgentKind] {
		for _, rel := range agentState[in.AgentKind] {
			add(filepath.Join(in.Home, rel), sandbox.ReadWrite)
		}
		// Its state, not the skills, commands and agents kept in it.
		for _, rel := range blindSkillDirs(in.AgentKind) {
			if path := filepath.Join(in.Home, rel); in.FS.Probe(path).Exists {
				*mounts = append(*mounts, sandbox.Mount{Kind: sandbox.HideDir, Path: path})
			}
		}
		return nil
	}
	root := blindToolRoot(in)
	if root == "" || !BlindSupported(in.AgentKind) {
		return fmt.Errorf("%s: %w", orUnknown(in.AgentKind), ErrBlindUnsupported)
	}
	root = filepath.Clean(root)
	for _, entry := range blindToolState[in.AgentKind] {
		path := filepath.Join(root, entry.rel)
		if err := check(path); err != nil {
			return err
		}
		add(path, entry.kind)
	}
	for _, entry := range blindHomeState[in.AgentKind] {
		add(filepath.Join(in.Home, entry.rel), entry.kind)
	}
	if project := in.Blind.ClaudeProject; project != "" {
		project = filepath.Clean(project)
		if in.AgentKind != "claude-code" || !within(project, filepath.Join(root, "projects")) || project == filepath.Join(root, "projects") {
			return fmt.Errorf("%s is not one of Claude Code's project folders", project)
		}
		add(project, sandbox.ReadWrite)
	}
	if in.Blind.ClaudeJSONCopy != "" && in.Blind.ClaudeJSONAt != "" {
		*mounts = append(*mounts, sandbox.Mount{Kind: sandbox.ReadWrite, Path: in.Blind.ClaudeJSONCopy, Dest: filepath.Clean(in.Blind.ClaudeJSONAt)})
	}
	if in.Blind.CodexConfigCopy != "" && in.Blind.CodexConfigAt != "" {
		*mounts = append(*mounts, sandbox.Mount{Kind: sandbox.ReadOnly, Path: in.Blind.CodexConfigCopy, Dest: filepath.Clean(in.Blind.CodexConfigAt)})
	}
	return nil
}

// repositoryCacheMount adds Legato's repository cache, read-only: the whole
// of it, or for a blind session only the one repository it is given.
func repositoryCacheMount(in SandboxPlanInput, add func(string, sandbox.Kind)) error {
	cache := filepath.Join(in.DataDir, "repos")
	if in.Blind == nil {
		add(cache, sandbox.ReadOnly)
		return nil
	}
	repo := in.Blind.Repository
	if repo == "" {
		return nil
	}
	repo = filepath.Clean(repo)
	if in.DataDir == "" || !within(repo, cache) || repo == cache {
		return fmt.Errorf("%s is not a repository of Legato's repository cache", repo)
	}
	add(repo, sandbox.ReadOnly)
	return nil
}

// resolved is the blind session's paths where they really are; nil for a
// session that is not blind.
func (b *SandboxBlind) resolved(real func(string) string) *SandboxBlind {
	if b == nil {
		return nil
	}
	out := *b
	out.ClaudeProject, out.ClaudeJSONCopy, out.ClaudeJSONAt = real(b.ClaudeProject), real(b.ClaudeJSONCopy), real(b.ClaudeJSONAt)
	out.Repository, out.toolRoot = real(b.Repository), real(b.toolRoot)
	out.CodexConfigCopy, out.CodexConfigAt = real(b.CodexConfigCopy), real(b.CodexConfigAt)
	return &out
}

// prepareBlind makes, on the host, what a blind session's sandbox mounts:
// for Claude Code, its own project folder (named for its working folder, so
// new and empty) and a copy of the global settings file without what tells
// of other work or reaches it (its MCP servers); for Codex, a copy of its
// config.toml without its MCP servers.
func prepareBlind(in SandboxPlanInput, blind SandboxBlind) (SandboxBlind, error) {
	switch in.AgentKind {
	case "claude-code":
		root := blindToolRoot(in)
		blind.ClaudeProject = filepath.Join(root, "projects", transcript.ClaudeProjectFolder(in.WorkDir))
		if err := os.MkdirAll(blind.ClaudeProject, 0o700); err != nil {
			return SandboxBlind{}, err
		}
		at := filepath.Join(in.Home, ".claude.json")
		if in.ClaudeConfigExplicit {
			at = filepath.Join(in.ClaudeConfigDir, ".claude.json")
		}
		copied, err := blindCopy(in, at, "blind", "claude.json", stripClaudeJSON)
		if copied != "" {
			blind.ClaudeJSONCopy, blind.ClaudeJSONAt = copied, at
		}
		return blind, err
	case "codex":
		at := filepath.Join(blindToolRoot(in), "config.toml")
		copied, err := blindCopy(in, at, "blind", "config.toml", stripCodexConfig)
		if copied != "" {
			blind.CodexConfigCopy, blind.CodexConfigAt = copied, at
		}
		return blind, err
	}
	return blind, nil
}

// blindCopy writes a stripped copy of a file of the tool's into a folder
// (sub) of the execution's scratch folder, and says where; "" when the
// file is not there.
func blindCopy(in SandboxPlanInput, from, sub, name string, strip func([]byte) ([]byte, error)) (string, error) {
	raw, err := os.ReadFile(from)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	stripped, err := strip(raw)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", from, err)
	}
	dir := filepath.Join(scratchFor(in).Dir(in.ExecutionID), sub)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	copied := filepath.Join(dir, name)
	return copied, os.WriteFile(copied, stripped, 0o600)
}

// stripCodexConfig is Codex's config.toml without its MCP servers.
func stripCodexConfig(raw []byte) ([]byte, error) {
	var config map[string]any
	if err := toml.Unmarshal(raw, &config); err != nil {
		return nil, err
	}
	delete(config, "mcp_servers")
	return toml.Marshal(config)
}

// claudeJSONContext are the keys of Claude Code's global settings file that
// tell of other work or reach it: each project's record (its last prompts
// among them), where each repository is checked out, and the operator's
// own MCP servers, which Claude Code loads in every project.
var claudeJSONContext = []string{"projects", "githubRepoPaths", "mcpServers"}

// stripClaudeJSON is Claude Code's global settings file without what tells
// of other work; its login and onboarding stay.
func stripClaudeJSON(raw []byte) ([]byte, error) {
	var settings map[string]json.RawMessage
	if err := json.Unmarshal(raw, &settings); err != nil {
		return nil, err
	}
	for _, key := range claudeJSONContext {
		delete(settings, key)
	}
	return json.Marshal(settings)
}

// blindSkillDirs are the folders of skills, commands and agents a blind
// session of this tool never sees, nor what their links lead to: all of
// the tool's skillDirs but its mods, which it needs to run.
func blindSkillDirs(agentKind string) []string {
	var out []string
	for _, rel := range skillDirs[agentKind] {
		if filepath.Base(rel) != "mods" {
			out = append(out, rel)
		}
	}
	return out
}
