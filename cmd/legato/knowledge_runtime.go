package main

import (
	"context"
	"log"
	"sync"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// processKnowledge holds this process's knowledge service for each store:
// one per process, which reads the live settings on every call.
var processKnowledge sync.Map

// knowledgeFor is this process's knowledge service over db (LEG-836). Its
// instance ID is read once, here; when it cannot be, pages are written
// without one and the log says why.
func knowledgeFor(cfg *config.Config, db *store.Store) *service.KnowledgeService {
	if k, ok := processKnowledge.Load(db); ok {
		return k.(*service.KnowledgeService)
	}
	instance, err := service.InstanceID(context.Background(), db)
	if err != nil {
		log.Printf("knowledge: this Legato's instance ID cannot be read, so its pages will not name it: %v", err)
		instance = ""
	}
	k := service.NewKnowledgeService(db, settingsFor(db), service.KnowledgeOptions{
		DataDir: config.ResolveDataDir(cfg), InstanceID: instance,
		// The health names the vaults the Obsidian app here knows (LEG-849).
		DesktopApps: service.HostDesktopApps,
	})
	actual, _ := processKnowledge.LoadOrStore(db, k)
	return actual.(*service.KnowledgeService)
}

// knowledgeGuidance is what a spawn adds to the launch prompt of an agent
// tool that takes it (LEG-841): the knowledge guidance while a knowledge
// base is configured, read at each spawn, else "".
func knowledgeGuidance(k *service.KnowledgeService) func(context.Context) string {
	return func(ctx context.Context) string { return cli.KnowledgeGuidanceFor(ctx, k) }
}

// knowledgeListening holds the knowledge services already told of tool
// changes, so each subscribes once.
var knowledgeListening sync.Map

// knowledgeOnBus is knowledgeFor whose health route looks for ob again
// whenever a tool changes on bus (an update applied, legato tools).
func knowledgeOnBus(cfg *config.Config, db *store.Store, bus *events.Bus) *service.KnowledgeService {
	k := knowledgeFor(cfg, db)
	if bus != nil {
		if _, seen := knowledgeListening.LoadOrStore(k, true); !seen {
			k.ForgetObOnToolChanges(context.Background(), bus)
		}
	}
	return k
}

// newObTool is ob as a managed tool: kept on the tested version only when
// the operator asks, and raising an Attention item only while Legato runs
// Obsidian Sync, read from the live settings at each ask. db may be nil
// (legato tools without a store), which reads run_sync from cfg.
func newObTool(cfg *config.Config, db *store.Store) *service.ObsidianHeadless {
	runSync := func() bool { return cfg.Knowledge.Obsidian.RunSync }
	if db != nil {
		settings := settingsFor(db)
		runSync = func() bool {
			effective, err := settings.Effective(context.Background())
			// codeeval-ignore lost-errors/error-to-success: run_sync as Legato started is the fallback; Settings reports a settings read that fails on its own.
			if err != nil {
				return cfg.Knowledge.Obsidian.RunSync
			}
			return effective.Knowledge.Obsidian.RunSync
		}
	}
	return service.NewObsidianHeadless(service.ObOptions{RunSync: runSync})
}
