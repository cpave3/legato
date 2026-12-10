package main

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/codeevalrelease"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/server"
	"github.com/cpave3/legato/internal/service"
)

// codeEvalUpdatesKey is the setting of how CodeEval takes new releases.
const codeEvalUpdatesKey = "codeeval.updates"

// codeEvalFolder is CodeEval's shared install folder, the one its hook and
// plugin manifests name: ~/.local/share/codeeval (not XDG_DATA_HOME, which
// those manifests do not follow).
func codeEvalFolder() codeevalrelease.Folder {
	home, err := os.UserHomeDir()
	if err != nil {
		home = os.Getenv("HOME")
	}
	return codeevalrelease.Folder{Root: filepath.Join(home, ".local", "share", "codeeval")}
}

// newCodeEvalService is this Legato's CodeEval keeper. db may be nil, which
// reads codeeval.updates from cfg alone; bus may be nil.
func newCodeEvalService(cfg *config.Config, db *store.Store, bus *events.Bus) *service.CodeEvalService {
	folder := codeEvalFolder()
	opts := service.CodeEvalOptions{
		Folder:   folder,
		Releases: codeevalrelease.Client{},
		HooksDir: managedHooksDir(cfg), PluginsDir: pluginsDir(cfg), SkillsDir: skillsDir(cfg),
		InUse:           service.CodeEvalVersionsInUse(filepath.Join(config.ResolveDataDir(cfg), "capabilities"), folder.Root),
		FirstCheckAfter: 30 * time.Second, CheckEvery: time.Hour,
	}
	if db != nil {
		settings := service.StringSetting{Settings: settingsFor(db)}
		opts.Mode = func(ctx context.Context) string {
			mode, _ := settings.GetInstanceValue(ctx, codeEvalUpdatesKey)
			return mode
		}
	} else {
		opts.Mode = func(context.Context) string { return cfg.CodeEval.Updates }
	}
	if bus != nil {
		opts.OnChange = func() { bus.Publish(events.Event{Type: events.EventUpdateChanged, At: time.Now()}) }
	}
	return service.NewCodeEvalService(opts)
}

// ipcCodeEvalChanged tells running Legatos that legato codeeval changed the
// install, so their Settings and Attention read it again. It is not
// tools_changed, which has them check every other tool again.
const ipcCodeEvalChanged = "codeeval_changed"

// wireCodeEval serves CodeEval's install and updates and starts its checks.
func wireCodeEval(srv *server.Server, codeeval *service.CodeEvalService) {
	srv.SetCodeEvalService(codeeval)
	go codeeval.Run(context.Background())
}
