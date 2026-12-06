package main

import (
	"os"
	"path/filepath"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/sandbox"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/server"
	"github.com/cpave3/legato/internal/service"
)

// pluginsDir is the plugins folder: plugins.dir, else ~/.legato/plugins (or
// $LEGATO_HOME/plugins). Empty when there is no home folder to put it in.
func pluginsDir(cfg *config.Config) string {
	return legatoHomeFolder(cfg, "plugins", config.ResolvePluginsDir)
}

// wirePlugins gives a web server the plugins (LEG-759): Settings › Plugins,
// the buttons of an agent's view, their pages and their actions.
func wirePlugins(srv *server.Server, cfg *config.Config, db *store.Store) {
	srv.SetPluginService(service.NewPluginService(pluginsDir(cfg), db, pluginSandbox(cfg)))
}

// pluginSandbox is what plugin actions run in, whether or not agents run in
// the sandbox: an action never runs outside it.
func pluginSandbox(cfg *config.Config) service.PluginSandbox {
	home, _ := os.UserHomeDir()
	state := []string{}
	for _, account := range cfg.ClaudeAccounts {
		state = append(state, account.ConfigDir)
	}
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME"} {
		if dir := os.Getenv(name); filepath.IsAbs(dir) {
			state = append(state, dir)
		}
	}
	return service.PluginSandbox{
		Backend: sandbox.Bwrap{}, AgentState: state,
		Base: service.SandboxPlanInput{
			Home: home, RuntimeDir: ipc.SocketDir(), ScratchDir: config.ResolveSandboxScratchDir(cfg),
			DataDir: config.ResolveDataDir(cfg), ConfigPath: config.ResolveConfigPath(), XDGConfigHome: os.Getenv("XDG_CONFIG_HOME"),
			SkillsDir: skillsDir(cfg), ManagedHooksDir: managedHooksDir(cfg),
		},
	}
}
