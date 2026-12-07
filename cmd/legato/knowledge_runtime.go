package main

import (
	"context"
	"log"
	"sync"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/cli"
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
