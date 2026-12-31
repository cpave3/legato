package hooks_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/hooks"
)

func TestPiAdapterCapabilitiesAndLaunchCommand(t *testing.T) {
	t.Parallel()
	a := hooks.NewPiAdapter("/usr/local/bin/legato", "/opt/pi/bin/pi")
	if a.Name() != "pi" {
		t.Fatalf("Name() = %q, want pi", a.Name())
	}
	if !a.BindsNativeEndpoint() || !a.TakesEngram() || !a.ToolCallStream() || !a.NeedsReviewsPrompt() {
		t.Fatal("expected native binding, engram, tool call stream, and reviews prompt capabilities")
	}
	if got := a.PromptsOffArgs(); !slices.Equal(got, []string{"--no-approve"}) {
		t.Fatalf("PromptsOffArgs() = %v, want [--no-approve]", got)
	}
	if got := a.SkillCommand("tdd", "fix auth"); got != "/skill:tdd fix auth" {
		t.Fatalf("SkillCommand = %q, want /skill:tdd fix auth", got)
	}

	a.SetModDir("/data/pi-mod/legato")
	a.SetMCPTools(true)
	a.SetToolsPrompt("## Legato tools")
	a.SetLaunchArgs([]string{"--offline"})
	a.SetTiers(map[string][]string{
		"local": {"--thinking", "high"},
	})
	if a.ToolsPrompt() != "## Legato tools" || !a.KnowledgeInLaunchPrompt() {
		t.Fatal("expected tools and knowledge prompt guidance when MCP enabled")
	}

	env := map[string]string{
		"LEGATO_ROLE_PROMPT_FILE": "/tmp/role.md",
	}
	cmd := a.LaunchCommand(env, "", "citron/Muse Glimmer 1.5 30B INT4 (Q4_K)", "local")
	for _, want := range []string{
		"/usr/local/bin/legato agent pi",
		`--system-prompt-file "$LEGATO_ROLE_PROMPT_FILE"`,
		"--mcp",
		"--extension /data/pi-mod/legato/index.ts",
		"-- /opt/pi/bin/pi --mode rpc",
		"--offline",
		"--model 'citron/Muse Glimmer 1.5 30B INT4 (Q4_K)'",
		"--thinking high",
	} {
		if !strings.Contains(cmd, want) {
			t.Fatalf("fresh LaunchCommand missing %q:\n%s", want, cmd)
		}
	}

	// Resume omits --system-prompt-file so fresh onboarding is not replayed.
	resumeEnv := map[string]string{
		"LEGATO_ROLE_PROMPT_FILE": "/tmp/role.md",
		"LEGATO_SESSION_POLICY":   "resume",
	}
	resumeCmd := a.LaunchCommand(resumeEnv, "", "", "")
	if strings.Contains(resumeCmd, "--system-prompt-file") {
		t.Fatalf("resume LaunchCommand must not pass --system-prompt-file:\n%s", resumeCmd)
	}

	// An explicit spawn model wins over every --model form in the adapter's
	// base launch_args, so a choice made at spawn is the model that starts
	// (the contract the LEG-1131 launch-model work builds on).
	conflict := hooks.NewPiAdapter("/usr/local/bin/legato", "/opt/pi/bin/pi")
	conflict.SetLaunchArgs([]string{"--model", "base/old-model", "-m", "base/flag-model", "--model=base/equals-model", "-m=base/equals-flag-model", "--offline"})
	got := conflict.LaunchCommand(nil, "", "citron/Muse Glimmer 1.5 30B INT4 (Q4_K)", "")
	for _, unwanted := range []string{"base/old-model", "base/flag-model", "base/equals-model", "base/equals-flag-model"} {
		if strings.Contains(got, unwanted) {
			t.Fatalf("explicit model must strip the base launch_args model %q:\n%s", unwanted, got)
		}
	}
	if !strings.Contains(got, "--model 'citron/Muse Glimmer 1.5 30B INT4 (Q4_K)'") {
		t.Fatalf("explicit model missing from LaunchCommand:\n%s", got)
	}
	if !strings.Contains(got, "--offline") {
		t.Fatalf("unrelated launch_args must be kept:\n%s", got)
	}

	// Without an explicit model the base launch_args stand, including their
	// own --model: a tier or the operator's configured default still applies.
	kept := conflict.LaunchCommand(nil, "", "", "")
	for _, want := range []string{"base/old-model", "base/flag-model", "base/equals-model"} {
		if !strings.Contains(kept, want) {
			t.Fatalf("base launch_args model %q must be kept without an explicit model:\n%s", want, kept)
		}
	}
}

func TestPiAdapterSkillsAndHooksBundles(t *testing.T) {
	t.Parallel()
	a := hooks.NewPiAdapter("legato", "pi")
	root := t.TempDir()
	env := map[string]string{}

	skillsDir, err := a.SkillsBundle(root, env)
	if err != nil {
		t.Fatalf("SkillsBundle: %v", err)
	}
	if env[hooks.PiSkillsDirEnv] != skillsDir {
		t.Fatalf("env[%s] = %q, want %q", hooks.PiSkillsDirEnv, env[hooks.PiSkillsDirEnv], skillsDir)
	}
	if info, err := os.Stat(skillsDir); err != nil || !info.IsDir() {
		t.Fatalf("skills dir missing: %v", err)
	}

	hooksDir, err := a.HooksBundle(root, map[string]int{"session_start": 10, "stop": 60}, env)
	if err != nil {
		t.Fatalf("HooksBundle: %v", err)
	}
	if env[hooks.ACPHooksBundleEnv] != hooksDir {
		t.Fatalf("env[%s] = %q, want %q", hooks.ACPHooksBundleEnv, env[hooks.ACPHooksBundleEnv], hooksDir)
	}
	if _, err := a.HooksBundle(root, map[string]int{"pre_tool": 10}, env); err == nil {
		t.Fatal("expected unsupported pre_tool event to fail")
	}
}

func TestInstallPiModWritesAndPreservesUnchangedFile(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dir, err := hooks.InstallPiMod(root)
	if err != nil {
		t.Fatalf("InstallPiMod: %v", err)
	}
	entry := filepath.Join(dir, "index.ts")
	data, err := os.ReadFile(entry)
	if err != nil {
		t.Fatalf("read installed extension: %v", err)
	}
	if !strings.Contains(string(data), "registerMcpServer") || !strings.Contains(string(data), "resources_discover") {
		t.Fatalf("unexpected extension contents:\n%s", data)
	}
	info1, _ := os.Stat(entry)
	dir2, err := hooks.InstallPiMod(root)
	if err != nil || dir2 != dir {
		t.Fatalf("second InstallPiMod: %q, %v", dir2, err)
	}
	info2, _ := os.Stat(entry)
	if !info1.ModTime().Equal(info2.ModTime()) {
		t.Fatal("unchanged extension file was rewritten")
	}
}

func TestPiValidateSessionLaunchRejectsSessionSelectionArgs(t *testing.T) {
	t.Parallel()
	a := hooks.NewPiAdapter("legato", "pi")
	for _, args := range [][]string{
		{"--session", "abc"},
		{"--session=abc"},
		{"-s", "abc"},
		{"--continue"},
		{"--resume"},
		{"--no-session"},
		{"--session-dir", "/tmp/pi-sessions"},
	} {
		a.SetLaunchArgs(args)
		if err := a.ValidateSessionLaunch("resume", ""); err == nil {
			t.Fatalf("launch_args %v: want a session-selection rejection", args)
		}
	}
	a.SetLaunchArgs([]string{"--offline", "--model", "citron/ternary-bonsai"})
	if err := a.ValidateSessionLaunch("resume", ""); err != nil {
		t.Fatalf("unrelated launch_args: %v", err)
	}
	// A tier may not select the session either.
	a.SetLaunchArgs(nil)
	a.SetTiers(map[string][]string{"local": {"--continue"}})
	if err := a.ValidateSessionLaunch("fresh", "local"); err == nil {
		t.Fatal("tier --continue: want a session-selection rejection")
	}
}
