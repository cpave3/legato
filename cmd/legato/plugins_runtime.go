package main

import (
	"context"
	"log"
	"os"
	"path/filepath"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/server"
	"github.com/cpave3/legato/internal/service"
	builtinplugins "github.com/cpave3/legato/plugins"
)

// pluginsDir is the plugins folder: plugins.dir, else ~/.legato/plugins (or
// $LEGATO_HOME/plugins). Empty when there is no home folder to put it in.
func pluginsDir(cfg *config.Config) string {
	return legatoHomeFolder(cfg, "plugins", config.ResolvePluginsDir)
}

// wirePlugins gives a web server the plugins (LEG-759, LEG-1042): Settings
// › Plugins, the Plugins menu of an agent's view, their pages, actions,
// records and files, and tells its clients of each record kept.
func wirePlugins(srv *server.Server, cfg *config.Config, db *store.Store) {
	plugins := pluginServiceFor(cfg, db)
	srv.SetPluginService(plugins)
	srv.StartPluginEvents()
	// A kept file outlives its task when the task is deleted. Nothing waits
	// for this, and a failure costs disk space only.
	go func() {
		if err := plugins.RemoveOrphanFiles(context.Background()); err != nil {
			log.Printf("plugins: removing the files of deleted tasks: %v", err)
		}
	}()
}

// pluginFilesDir is where the files plugins' store tools copy are kept.
func pluginFilesDir(cfg *config.Config) string {
	return filepath.Join(config.ResolveDataDir(cfg), "plugin-files")
}

// pluginServiceFor is the plugins of cfg's plugins folder and the built-in
// ones, as every process that serves them sees them: the web server, the
// host broker and a `legato mcp serve` without one. A record kept is told
// to every Legato by IPC.
func pluginServiceFor(cfg *config.Config, db *store.Store) *service.PluginService {
	plugins := service.NewPluginService(pluginsDir(cfg), db, pluginSandbox(cfg))
	if dir, err := service.InstallBuiltinPlugins(builtinplugins.FS(), config.ResolveDataDir(cfg)); err != nil {
		log.Printf("plugins: the built-in plugins are unavailable: %v", err)
	} else {
		plugins.SetBuiltin(dir)
	}
	plugins.SetFilesDir(pluginFilesDir(cfg))
	plugins.OnRecords(func(agentID, plugin string) {
		ipc.Broadcast(ipc.Message{Type: ipcPluginRecordsChanged, TaskID: agentID, Content: plugin})
	})
	return plugins
}

// ipcPluginRecordsChanged: a plugin kept a record; task_id is the agent,
// content the plugin.
const ipcPluginRecordsChanged = "plugin_records_changed"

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
	miseData, miseConfig := service.MiseDirs(home, os.Getenv)
	return service.PluginSandbox{
		Backend: sandboxBackend(cfg), AgentState: state,
		Base: service.SandboxPlanInput{
			Home: home, RuntimeDir: ipc.SocketDir(), ScratchDir: config.ResolveSandboxScratchDir(cfg),
			DataDir: config.ResolveDataDir(cfg), ConfigPath: config.ResolveConfigPath(), XDGConfigHome: os.Getenv("XDG_CONFIG_HOME"),
			SkillsDir: skillsDir(cfg), ManagedHooksDir: managedHooksDir(cfg),
			MiseDataDir: miseData, MiseConfigDir: miseConfig,
		},
	}
}
