package service

import (
	"errors"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/sandbox"
)

// blindInput is a goldfish critic's sandbox (LEG-762): its working folder is
// a workflow step's scratch folder that holds only the artifact.
func blindInput(kind string) SandboxPlanInput {
	in := baseInput()
	fs := hostFS()
	for path, what := range map[string]string{
		"/var/home/me/.claude/.credentials.json": "file", "/var/home/me/.claude/settings.json": "file",
		"/var/home/me/.claude/projects": "dir", "/var/home/me/.claude/projects/-other-session": "dir",
		"/var/home/me/.claude/history.jsonl": "file", "/var/home/me/.claude/plugins": "dir", "/var/home/me/.claude/CLAUDE.md": "file",
		"/var/home/me/.claude/projects/-var-home-me--local-share-legato-workflow-scratch-wa-1": "dir",
		"/var/home/me/.local/share/claude": "dir",
		"/var/home/me/.codex/auth.json":    "file", "/var/home/me/.codex/config.toml": "file", "/var/home/me/.codex/sessions": "dir",
		"/var/home/me/.local/share/legato/workflow-scratch/wa-1":          "dir",
		"/var/home/me/.local/share/legato/repos":                          "dir",
		"/var/home/me/.local/share/legato/repos/acme/app.git":             "dir",
		"/var/home/me/.local/share/legato/sandbox/ex-1/blind/claude.json": "file",
		"/var/home/me/notes":        "dir",
		"/var/home/me/pasted":       "dir",
		"/var/home/me/capabilities": "dir",
	} {
		fs[path] = what
	}
	in.FS, in.AgentKind = fs, kind
	in.WorkDir = "/var/home/me/.local/share/legato/workflow-scratch/wa-1"
	in.Extra = []SandboxPath{{Path: "/var/home/me/notes", Access: "read"}}
	in.PastedImagesDir, in.CapabilitiesDir = "/var/home/me/pasted", "/var/home/me/capabilities"
	in.Blind = &SandboxBlind{
		ClaudeProject:  "/var/home/me/.claude/projects/-var-home-me--local-share-legato-workflow-scratch-wa-1",
		ClaudeJSONCopy: "/var/home/me/.local/share/legato/sandbox/ex-1/blind/claude.json",
		ClaudeJSONAt:   "/var/home/me/.claude.json",
	}
	return in
}

func TestABlindClaudeSessionSeesOnlyItsLoginAndItsOwnTranscripts(t *testing.T) {
	t.Parallel()
	plan, err := BuildSandboxPlan(blindInput("claude-code"))
	if err != nil {
		t.Fatal(err)
	}
	m := mounted(plan)
	want := map[string]sandbox.Kind{
		"/var/home/me/.local/share/legato/workflow-scratch/wa-1":                               sandbox.ReadWrite,
		"/var/home/me/.claude/.credentials.json":                                               sandbox.ReadWrite,
		"/var/home/me/.claude/settings.json":                                                   sandbox.ReadOnly,
		"/var/home/me/.claude/projects/-var-home-me--local-share-legato-workflow-scratch-wa-1": sandbox.ReadWrite,
		"/var/home/me/.claude.json":                                                            sandbox.ReadWrite,
		"/var/home/me/.local/share/claude":                                                     sandbox.ReadOnly,
		"/var/home/me/.local/share/legato/claude-mod":                                          sandbox.ReadOnly,
	}
	for path, kind := range want {
		if got, ok := m[path]; !ok || got.Kind != kind {
			t.Errorf("%s: %+v, want kind %v", path, got, kind)
		}
	}
	// The global settings file is a copy, without its record of projects.
	if got := m["/var/home/me/.claude.json"].Path; got != "/var/home/me/.local/share/legato/sandbox/ex-1/blind/claude.json" {
		t.Errorf("~/.claude.json comes from %q, want the blind copy", got)
	}
	for _, never := range []string{
		"/var/home/me/.claude", "/var/home/me/.claude/projects", "/var/home/me/.claude/projects/-other-session",
		"/var/home/me/.claude/history.jsonl", "/var/home/me/.claude/plugins", "/var/home/me/.claude/CLAUDE.md",
		"/var/home/me/.local/share/legato/repos", "/var/home/me/notes", "/var/home/me/pasted", "/var/home/me/capabilities",
	} {
		if _, ok := m[never]; ok {
			t.Errorf("a blind session sees %s", never)
		}
	}
}

func TestABlindSessionReadsTheRepositoryOnlyWhenGivenIt(t *testing.T) {
	t.Parallel()
	in := blindInput("claude-code")
	in.Blind.Repository = "/var/home/me/.local/share/legato/repos/acme/app.git"
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	m := mounted(plan)
	if got := m[in.Blind.Repository]; got.Kind != sandbox.ReadOnly {
		t.Fatalf("the repository = %+v, want read-only", got)
	}
	if _, ok := m["/var/home/me/.local/share/legato/repos"]; ok {
		t.Fatal("a blind session sees every repository of the cache")
	}
	in.Blind.Repository = "/var/home/me/.local/share/legato/jobs/ex-2/gadget"
	if _, err := BuildSandboxPlan(in); err == nil || !strings.Contains(err.Error(), "repository cache") {
		t.Fatalf("a folder outside the repository cache was shown as the repository: %v", err)
	}
}

func TestABlindCodexSessionSeesOnlyItsLogin(t *testing.T) {
	t.Parallel()
	in := blindInput("codex")
	in.Blind = &SandboxBlind{CodexConfigCopy: "/var/home/me/.local/share/legato/sandbox/ex-1/blind/config.toml", CodexConfigAt: "/var/home/me/.codex/config.toml"}
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	m := mounted(plan)
	config := m["/var/home/me/.codex/config.toml"]
	if m["/var/home/me/.codex/auth.json"].Kind != sandbox.ReadWrite || config.Kind != sandbox.ReadOnly || config.Path != in.Blind.CodexConfigCopy {
		t.Fatalf("auth %+v config %+v: want the config's copy, read-only", m["/var/home/me/.codex/auth.json"], config)
	}
	for _, never := range []string{"/var/home/me/.codex", "/var/home/me/.codex/sessions", "/var/home/me/.claude"} {
		if _, ok := m[never]; ok {
			t.Errorf("a blind codex session sees %s", never)
		}
	}
}

func TestABlindSessionOfAToolWithoutARecipeIsRefused(t *testing.T) {
	t.Parallel()
	in := blindInput("aider")
	in.Blind = &SandboxBlind{}
	if _, err := BuildSandboxPlan(in); !errors.Is(err, ErrBlindUnsupported) {
		t.Fatalf("a blind session of a tool Legato knows nothing of: %v", err)
	}
}

// A blind Chimera session is a known gap the operator accepted: its own
// state folders are shared as for any Chimera agent, since Legato does not
// know where Chimera keeps its conversations; everything else is blind.
func TestABlindChimeraSessionSharesItsOwnStateAndNothingElse(t *testing.T) {
	t.Parallel()
	in := blindInput("chimera")
	in.FS.(fakeFS)["/var/home/me/.chimera"] = "dir"
	in.Blind = &SandboxBlind{}
	plan, err := BuildSandboxPlan(in)
	if err != nil {
		t.Fatal(err)
	}
	m := mounted(plan)
	if m["/var/home/me/.chimera"].Kind != sandbox.ReadWrite {
		t.Fatalf("~/.chimera = %+v", m["/var/home/me/.chimera"])
	}
	for _, never := range []string{"/var/home/me/notes", "/var/home/me/pasted", "/var/home/me/capabilities", "/var/home/me/.local/share/legato/repos", "/var/home/me/.claude"} {
		if _, ok := m[never]; ok {
			t.Errorf("a blind chimera session sees %s", never)
		}
	}
}
