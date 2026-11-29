package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strconv"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/logfile"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/engine/version"
	"github.com/cpave3/legato/internal/server"
	"github.com/cpave3/legato/internal/service"
)

// newReeveService is the Reeve of this instance, its sessions started with
// the agent service and the reeve.* settings, read when each starts.
func newReeveService(db *store.Store, agents service.AgentService, srv *server.Server, approvals *service.ApprovalService) *service.ReeveService {
	if agents == nil {
		return nil
	}
	// The Reeve starts as its own engram, through the agent service's
	// engram steps.
	giveAgentsEngrams(agents, db)
	folder := service.ReeveFolder(os.Getenv)
	opts := service.ReeveServiceOptions{
		Store: db, Agents: agents, Folder: folder,
		Defaults: func() service.ReeveDefaults {
			cfg, err := settingsFor(db).Effective(context.Background())
			if err != nil || cfg == nil {
				return service.ReeveDefaults{}
			}
			return reeveDefaults(cfg)
		},
		// The usage profile for new work with no repository: the Reeve
		// works in its own folder, never a repository.
		NewWorkDefaults: func(ctx context.Context) (service.NewWorkDefaults, error) {
			return usageNewWorkDefaults(db)(ctx, "")
		},
		Snapshot: func(ctx context.Context) string { return reeveSnapshot(ctx, db) },
		Engram: func(ctx context.Context) (service.ReeveEngram, error) {
			return reeveEngram(ctx, db, folder)
		},
		Changed: func(string) {
			if srv != nil {
				srv.NotifyAgentsChanged()
			}
		},
	}
	if approvals != nil {
		opts.Approvals = approvals
	}
	return service.NewReeveService(opts)
}

// reeveEngram is this instance's Reeve engram, or why it has none: with
// engram.enabled off the Reeve starts without one, and no Attention item
// says so.
func reeveEngram(ctx context.Context, db *store.Store, folder string) (service.ReeveEngram, error) {
	if cfg, err := settingsFor(db).Effective(ctx); err == nil && cfg != nil && cfg.Engram.Enabled == config.EngramOff {
		return service.ReeveEngram{}, service.ErrEngramsOff
	}
	id, err := service.InstanceID(ctx, db)
	if err != nil {
		return service.ReeveEngram{}, fmt.Errorf("reading this instance's ID: %w", err)
	}
	return service.ReeveEngramFor(id, folder), nil
}

// reeveNameFor reads the Reeve's name (reeve.name) from the effective
// settings each time, so a change in Settings shows without a restart.
func reeveNameFor(db *store.Store) service.ReeveNameSource {
	return func(ctx context.Context) service.ReeveName {
		cfg, err := settingsFor(db).Effective(ctx)
		if err != nil {
			return ""
		}
		return service.ReeveNameOf(cfg)
	}
}

// engramAttention is the engram Attention producer, which names the Reeve.
func engramAttention(db *store.Store) *service.EngramAttentionAdapter {
	a := service.NewEngramAttentionAdapter(db)
	a.SetReeveName(reeveNameFor(db))
	return a
}

func reeveDefaults(cfg *config.Config) service.ReeveDefaults {
	return service.ReeveDefaults{Agent: cfg.Reeve.Agent, Account: cfg.Reeve.Account, Model: cfg.Reeve.Model, LaunchArgs: cfg.Reeve.LaunchArgs, Voice: cfg.Reeve.Voice.Enabled, Name: service.ReeveNameOf(cfg)}
}

// wireReeve serves the Reeve on a web server, and suspends its idle
// sessions.
func wireReeve(srv *server.Server, db *store.Store, agents service.AgentService, bus *events.Bus, approvals *service.ApprovalService) *service.ReeveService {
	srv.SetReeveName(reeveNameFor(db))
	reeve := newReeveService(db, agents, srv, approvals)
	if reeve != nil {
		srv.SetReeveService(reeve)
		addInterruptedResumeRoute(agents, reeve.ResumeInterrupted)
		go runReeveIdle(context.Background(), reeve, db, bus)
	}
	return reeve
}

// reeveSnapshot is this instance's snapshot, for the Reeve's launch prompt
// and its instance_status tool.
func reeveSnapshot(ctx context.Context, db *store.Store) string {
	cfg, _ := settingsFor(db).Effective(ctx)
	src := service.ReeveSnapshotSource{Store: db, Version: version.String(), Runs: howThisRuns()}
	if cfg != nil {
		src.LogPath = logfile.Path(config.ResolveDataDir(cfg))
		src.UpdateMode = cfg.Updates.Mode
		src.Reeve = &cfg.Reeve
	}
	return service.ReeveSnapshot(ctx, src)
}

// howThisRuns says how this Legato process runs.
func howThisRuns() string {
	how := "the TUI"
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		how = "legato serve"
	}
	switch {
	case os.Getenv(hotReloadChildEnv) != "":
		how += ", under the hot-reload supervisor"
	case os.Getenv("SYSTEMD_EXEC_PID") == strconv.Itoa(os.Getpid()):
		how += ", as a systemd service"
	}
	return how
}

// reeveTools is what the Reeve's own MCP tools need, in the host process.
func reeveTools(cfg *config.Config, db *store.Store) *cli.MCPReeve {
	tools := &cli.MCPReeve{
		WorkflowNames: func(context.Context) []string {
			var names []string
			for _, definition := range workflowDiscoveryProvider(cfg, db)().Definitions {
				names = append(names, definition.Name)
			}
			return names
		},
		Snapshot: func(ctx context.Context) string { return reeveSnapshot(ctx, db) },
		LogPath:  logfile.Path(config.ResolveDataDir(cfg)),
	}
	if processChangeSets != nil {
		tools.ChangeSets = processChangeSets
	}
	if processSecrets != nil {
		tools.Secrets = processSecrets
	}
	if processSpeech != nil {
		tools.Speech = processSpeech
	}
	tools.Legato = legatoCommands{}
	tools.Peers = newReevePeers(cfg, db, nil, nil, nil)
	tools.HostOperations = func(ctx context.Context) bool {
		effective, err := settingsFor(db).Effective(ctx)
		return err == nil && effective.Reeve.HostOperationsOn()
	}
	if cfg.Web.Enabled || (len(os.Args) > 1 && os.Args[1] == "serve") {
		scheme := "http"
		if tlsEnabled(cfg) {
			scheme = "https"
		}
		tools.APIBase = scheme + "://127.0.0.1:" + cfg.Web.Port
	}
	return tools
}

// runReeveIdle suspends the Reeve's session once it has been idle for
// reeve.idle_timeout, checking every minute, and counts an agent's activity
// as the session's.
func runReeveIdle(ctx context.Context, reeve *service.ReeveService, db *store.Store, bus *events.Bus) {
	if reeve == nil {
		return
	}
	activity := bus.Subscribe(events.EventAgentActivityChanged)
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-activity:
			if p, ok := ev.Payload.(events.AgentActivityChangedPayload); ok && service.IsReeveTask(ctx, db, p.TaskID) {
				reeve.Touch(ctx, p.TaskID)
			}
		case now := <-ticker.C:
			cfg, err := settingsFor(db).Effective(ctx)
			if err != nil {
				continue
			}
			if _, err := reeve.SuspendIdle(ctx, now.UTC(), cfg.Reeve.ReeveIdleTimeout()); err != nil {
				log.Printf("reeve: suspending an idle session: %v", err)
			}
		}
	}
}

// reeveRules puts changes to the Reeve's own rules to signed approvals.
func reeveRules(db *store.Store, approvals *service.ApprovalService) *service.ReeveRules {
	rules := &service.ReeveRules{Settings: settingsFor(db), Approvals: approvals, Store: db}
	rules.Register()
	return rules
}

// wireReeveEngram serves the Reeve's engram in Settings, and writes a seed
// the person signed.
func wireReeveEngram(srv *server.Server, db *store.Store, approvals *service.ApprovalService) {
	folder := service.ReeveFolder(os.Getenv)
	e := service.NewReeveEngramService(service.ReeveEngramOptions{
		Engram:  func(ctx context.Context) (service.ReeveEngram, error) { return reeveEngram(ctx, db, folder) },
		Engrams: engramsFor(db), Approvals: approvals, Store: db,
	})
	e.Register()
	srv.SetReeveEngram(e)
}
