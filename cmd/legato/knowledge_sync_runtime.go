package main

import (
	"context"
	"sync"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// Obsidian Sync run by Legato (LEG-848): the one process of a data folder
// that holds knowledge-sync.lock supervises ob; another tries to take the
// lock over each minute. Stopping the supervisor stops ob and writes
// stopped. Once it holds the lock, the supervisor waits 6 seconds before
// it looks for another sync, so a lock of an earlier Legato's ob is never
// taken for one (LEG-849); it checks this host's Obsidian app
// (service.HostDesktopApps).

// knowledgeSyncClaimRetry is how often a process that does not supervise ob
// tries to take the lock over.
var knowledgeSyncClaimRetry = time.Minute

// knowledgeSyncRunner is what the loop runs: KnowledgeSync is one.
type knowledgeSyncRunner interface{ Run(context.Context) }

// startKnowledgeSync supervises ob from this process while it holds the
// lock. The returned function stops it, and ob with it.
func startKnowledgeSync(cfg *config.Config, db *store.Store) func() {
	sup := service.NewKnowledgeSync(service.KnowledgeSyncOptions{Store: db, Settings: settingsFor(db)})
	return runKnowledgeSync(config.ResolveDataDir(cfg), sup, knowledgeSyncClaimRetry)
}

// runKnowledgeSync runs sup while this process holds dir's
// knowledge-sync.lock, trying to take it every retry.
func runKnowledgeSync(dir string, sup knowledgeSyncRunner, retry time.Duration) func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			release, err := claimDataDirLock(dir, "knowledge-sync.lock")
			if err == nil {
				defer release()
				sup.Run(ctx)
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(retry):
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { cancel(); <-done }) }
}

// registerKnowledgeAttention raises the knowledge_sync alert while Obsidian
// Sync waits for the operator; the sweep reconciles it, as the row is
// written by whichever process supervises ob.
func registerKnowledgeAttention(attention *service.AttentionService, db *store.Store) {
	mustRegister(attention.RegisterProducer(service.NewKnowledgeSyncAttentionAdapter(db)))
}
