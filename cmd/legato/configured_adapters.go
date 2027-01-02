package main

import (
	"log"
	"path/filepath"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/hooks"
	"github.com/cpave3/legato/internal/service"
)

// chimeraMCPConfigProbe, when set, replaces how the Chimera adapter learns
// whether the installed Chimera accepts --mcp-config. Tests set it so they
// do not depend on a Chimera being installed.
var chimeraMCPConfigProbe func() bool

func configuredAdapters(cfg *config.Config, legatoBin string) (service.AIToolAdapter, map[string]service.AIToolAdapter) {
	claude := hooks.NewClaudeCodeAdapter(legatoBin)
	chimera := hooks.NewChimeraAdapter(legatoBin)
	codex := hooks.NewCodexAdapter(legatoBin)
	antigravity := hooks.NewAntigravityAdapter(legatoBin, antigravityCommand(cfg))
	pi := hooks.NewPiAdapter(legatoBin, piCommand(cfg))
	claude.SetReviews(cfg.Agents.Reviews)
	antigravity.SetReviews(cfg.Agents.Reviews)
	pi.SetReviews(cfg.Agents.Reviews)
	// Every Claude Code agent, whatever its account, launches the claude
	// Legato keeps (or the operator's own, updates.claude.command).
	claude.SetCommand(claudeLaunch(cfg))
	chimera.SetReviews(cfg.Agents.Reviews)
	codex.SetReviews(cfg.Agents.Reviews)

	// swarm.prompts is read at each launch from the live settings, so a
	// role prompt changed in Settings reaches the next agent (LEG-1106).
	claude.SetRoleOverrideSource(liveRoleOverrides(cfg, claude.Name()))
	chimera.SetRoleOverrideSource(liveRoleOverrides(cfg, chimera.Name()))
	codex.SetRoleOverrideSource(liveRoleOverrides(cfg, codex.Name()))
	antigravity.SetRoleOverrideSource(liveRoleOverrides(cfg, antigravity.Name()))
	claude.SetModelsSource(liveAdapterModels(cfg, claude.Name()))
	chimera.SetModelsSource(liveAdapterModels(cfg, chimera.Name()))
	codex.SetModelsSource(liveAdapterModels(cfg, codex.Name()))
	antigravity.SetModelsSource(liveAdapterModels(cfg, antigravity.Name()))
	pi.SetModelsSource(liveAdapterModels(cfg, pi.Name()))
	pi.SetRoleOverrideSource(liveRoleOverrides(cfg, pi.Name()))
	if configured, ok := cfg.Adapters[antigravity.Name()]; ok {
		antigravity.SetLaunchArgs(configured.LaunchArgs)
		antigravity.SetTiers(adapterTierLaunchArgs(configured))
	}
	if configured, ok := cfg.Adapters[pi.Name()]; ok {
		pi.SetLaunchArgs(configured.LaunchArgs)
		pi.SetTiers(adapterTierLaunchArgs(configured))
	}
	if configured, ok := cfg.Adapters[claude.Name()]; ok {
		claude.SetLaunchArgs(configured.LaunchArgs)
		claude.SetTiers(adapterTierLaunchArgs(configured))
	}
	mods := installAgentMods(cfg, legatoBin)
	if mods.claudeState != "" {
		claude.SetStateModDir(mods.claudeState)
	}
	if mods.claudeBridge != "" {
		claude.SetModDir(mods.claudeBridge)
	}
	if mods.claudeUsage != "" {
		claude.SetUsageReporting(mods.claudeUsage, cfg.Manticore.URL, cfg.Manticore.APIKey)
	}
	if configured, ok := cfg.Adapters[chimera.Name()]; ok {
		chimera.SetLaunchArgs(configured.LaunchArgs)
		if configured.Modes != nil {
			chimera.SetModes(configured.Modes)
		}
		chimera.SetTiers(adapterTierLaunchArgs(configured))
	}
	if mods.chimera != "" {
		chimera.SetModDir(mods.chimera)
	}
	if mods.pi != "" {
		pi.SetModDir(mods.pi)
	}
	if configured, ok := cfg.Adapters[codex.Name()]; ok {
		codex.SetLaunchArgs(configured.LaunchArgs)
		codex.SetTiers(adapterTierLaunchArgs(configured))
	}
	codex.SetNativeBridge(nativeBridgeEnabled(cfg, codex.Name()))
	if cfg.Agents.MCP.Enabled {
		// Every session gets Legato's own tools through `legato mcp serve`,
		// added for that session only: nothing is written to the agent
		// tool's own configuration. Each tool is run without asking.
		//
		if mods.claudeTools != "" {
			claude.SetToolsModDir(mods.claudeTools)
		}
		codex.SetMCPTools(true)
		antigravity.SetMCPTools(true)
		pi.SetMCPTools(true)
		chimera.SetMCPTools(true, cli.MCPToolNames())
		// Mod-enabled Chimera receives the server's instructions itself.
		// Keep credential/branch guidance separate so it still reaches the
		// launch prompt without repeating the MCP tools instructions.
		toolsPrompt := "## Legato tools\n\n" + cli.MCPGuidance + credentialPromptGuidance(cfg, hostStackSupport(), service.SessionBranches{})
		codex.SetToolsPrompt(toolsPrompt)
		antigravity.SetToolsPrompt(toolsPrompt)
		pi.SetToolsPrompt(toolsPrompt)
		chimera.SetToolsPrompt("## Legato tools\n\n" + cli.MCPGuidance)
		chimera.SetCredentialPrompt(credentialPromptGuidance(cfg, hostStackSupport(), service.SessionBranches{}), func(base, given string, granted bool) string {
			return credentialPromptGuidance(cfg, hostStackSupport(), service.SessionBranches{Base: base, Given: given, Granted: granted})
		})
		// A handed-off task's session names its branches after the main's
		// task (see docs/ai/credentials.md § Handed-off sessions).
		toolsPromptFor := func(base, given string, granted bool) string {
			return "## Legato tools\n\n" + cli.MCPGuidance + credentialPromptGuidance(cfg, hostStackSupport(), service.SessionBranches{Base: base, Given: given, Granted: granted})
		}
		codex.SetToolsPromptFor(toolsPromptFor)
		antigravity.SetToolsPromptFor(toolsPromptFor)
		pi.SetToolsPromptFor(toolsPromptFor)
		if chimeraMCPConfigProbe != nil {
			chimera.SetMCPConfigProbe(chimeraMCPConfigProbe)
		}
	}

	adapters := map[string]service.AIToolAdapter{
		claude.Name():  claude,
		chimera.Name(): chimera,
		codex.Name():   codex,
		// Registered whether or not agy is installed, as the others are:
		// `legato doctor` says when it is missing.
		antigravity.Name(): antigravity,
		pi.Name():          pi,
		"quaver":           pi.Quaver(mods.quaver),
	}
	defaultAdapter := service.AIToolAdapter(claude)
	if configured := adapters[cfg.DefaultAgentTool()]; configured != nil {
		defaultAdapter = configured
	}
	return defaultAdapter, adapters
}

// claudeNativeBridgeEnabled reports whether Claude Code sessions load the
// Legato mod. It is on unless adapters.claude-code.native_bridge says false.
func claudeNativeBridgeEnabled(cfg *config.Config) bool {
	return nativeBridgeEnabled(cfg, "claude-code")
}

// nativeBridgeEnabled reports whether an adapter's sessions are connected to
// Legato beyond their terminal. It is on unless adapters.<name>.native_bridge
// says false.
func nativeBridgeEnabled(cfg *config.Config, adapter string) bool {
	configured, ok := cfg.Adapters[adapter]
	return !ok || configured.NativeBridge == nil || *configured.NativeBridge
}

// credentialPromptGuidance names the configured credentials and vaults and
// how agents use them, for the launch prompt. Credentials the broker refuses
// are left out; a host Legato logs why.
//
// With stacks (the host's st can move a stack between clones), it also says
// how to build and push a stack with Staccato. branches is what a
// handed-off task's session is told of its branches; zero for any other.
func credentialPromptGuidance(cfg *config.Config, stacks bool, branches service.SessionBranches) string {
	if len(cfg.Credentials) == 0 && len(cfg.CredentialSources) == 0 {
		return cli.GuidanceFor(nil, nil, stacks, branches)
	}
	summaries, sources, err := service.DescribeCredentials(cfg.Credentials, cfg.CredentialSources, credentialProfileDirs(), jiraDefaults(cfg))
	if err != nil {
		return cli.GuidanceFor(nil, nil, stacks, branches)
	}
	return cli.GuidanceFor(summaries, sources, stacks, branches)
}

// agentMods are the folders of the mods and hook plugins installed for the
// agent tools; a folder is empty when its install failed or is not wanted.
type agentMods struct {
	claudeState, claudeBridge, claudeUsage, claudeTools string
	chimera                                             string
	pi, quaver                                          string
}

// installAgentMods writes every agent tool's mod and hook files for this
// binary into the data folder, each only where its content changed. Serve
// and the TUI call it first, before anything can start, resume or relaunch
// an agent session, so a session never loads the files of the binary
// before a restart (LEG-689); configuredAdapters calls it again, which then
// writes nothing.
func installAgentMods(cfg *config.Config, legatoBin string) agentMods {
	var mods agentMods
	claudeRoot := filepath.Join(config.ResolveDataDir(cfg), "claude-mod")
	// Every Claude Code session reports its state through the state plugin,
	// written afresh at each start so its hooks match this binary. A failed
	// install leaves the state to hook scripts installed by hand, if any.
	if dir, err := hooks.InstallClaudeStateMod(claudeRoot); err != nil {
		log.Printf("claude-code state plugin unavailable: %v", err)
	} else {
		mods.claudeState = dir
	}
	if claudeNativeBridgeEnabled(cfg) {
		// A failed install leaves Claude Code sessions tmux-only, as they
		// were before the mod existed.
		if dir, err := hooks.InstallClaudeMod(claudeRoot); err != nil {
			log.Printf("claude-code native bridge unavailable: %v", err)
		} else {
			mods.claudeBridge = dir
		}
	}
	if cfg.Manticore.URL != "" {
		// A failed install leaves Claude Code sessions unreported; nothing
		// else about them changes.
		if dir, err := hooks.InstallClaudeUsageMod(claudeRoot); err != nil {
			log.Printf("claude-code usage reporting unavailable: %v", err)
		} else {
			mods.claudeUsage = dir
		}
	}
	if nativeBridgeEnabled(cfg, "chimera") {
		root := filepath.Join(config.ResolveDataDir(cfg), "chimera-mod")
		var dir string
		var err error
		if cfg.Agents.MCP.Enabled {
			dir, err = hooks.InstallChimeraModWithTools(root, legatoBin, cli.MCPToolNames())
		} else {
			dir, err = hooks.InstallChimeraMod(root)
		}
		if err != nil {
			log.Printf("chimera native mod unavailable: %v", err)
		} else {
			mods.chimera = dir
		}
	}
	if cfg.Agents.MCP.Enabled {
		// A failed install leaves Claude Code sessions without the tools;
		// nothing else about them changes.
		if dir, err := hooks.InstallClaudeToolsMod(claudeRoot); err != nil {
			log.Printf("claude-code Legato tools unavailable: %v", err)
		} else {
			mods.claudeTools = dir
		}
	}
	if dir, err := hooks.InstallPiMod(filepath.Join(config.ResolveDataDir(cfg), "pi-mod")); err != nil {
		log.Printf("pi extension unavailable: %v", err)
	} else {
		mods.pi = dir
	}
	if dir, err := hooks.InstallQuaverMod(filepath.Join(config.ResolveDataDir(cfg), "pi-mod")); err != nil {
		log.Printf("Quaver extension unavailable: %v", err)
	} else {
		mods.quaver = dir
	}
	return mods
}

// bareAdapters are the agent adapters by name, as bare as they come, for
// callers that read only what each declares (TranscriptToolCalls for the
// transcript import, Judge for the eval judge check and picker) or only
// their names (the agent tools an eval variant may name), so none of their
// mods is installed for them: configuredAdapters installs mods. It holds
// every adapter configuredAdapters registers.
func bareAdapters() map[string]service.AIToolAdapter {
	adapters := map[string]service.AIToolAdapter{}
	for _, adapter := range []service.AIToolAdapter{hooks.NewClaudeCodeAdapter("legato"), hooks.NewChimeraAdapter("legato"), hooks.NewCodexAdapter("legato"), hooks.NewAntigravityAdapter("legato", ""), hooks.NewPiAdapter("legato", ""), hooks.NewPiAdapter("legato", "").Quaver("")} {
		adapters[adapter.Name()] = adapter
	}
	return adapters
}

// liveRoleOverrides is an adapter's role prompt overrides as the settings
// have them now (liveConfig), else as cfg has them.
func liveRoleOverrides(cfg *config.Config, adapterName string) hooks.RolePromptSource {
	return func() hooks.RolePromptOverrides {
		return buildAdapterRoleOverrides(liveConfig(cfg), adapterName)
	}
}

// liveAdapterModels reads adapters.<name>.models from the live settings,
// falling back to cfg, so added model choices reach the next launch.
func liveAdapterModels(cfg *config.Config, adapterName string) func() []string {
	return func() []string {
		current := liveConfig(cfg)
		if current == nil {
			return nil
		}
		if configured, ok := current.Adapters[adapterName]; ok {
			return configured.Models
		}
		return nil
	}
}
