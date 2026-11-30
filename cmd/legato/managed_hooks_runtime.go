package main

import (
	"context"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// managedHooksDir is the managed-hooks folder: managed_hooks.dir, else
// ~/.legato/managed-hooks (or $LEGATO_HOME/managed-hooks). Empty when there
// is no home folder to put it in.
func managedHooksDir(cfg *config.Config) string {
	return legatoHomeFolder(cfg, "managed hooks", config.ResolveManagedHooksDir)
}

// managedHookService is Legato's managed hooks, which the web server lists
// in Settings › Managed hooks and every agent service asks at each spawn
// (the HookSource), recording each execution's hooks. Claude Code agents
// get theirs in a legato-hooks plugin (LEG-696); other tools skip them. A
// hook's resources are found among the resources agents are given: the
// configuration's and the saved ones (LEG-697).
func managedHookService(cfg *config.Config, db *store.Store) *service.ManagedHookService {
	hooks := service.NewManagedHookService(managedHooksDir(cfg), db)
	hooks.SetResources(configuredResourceService(cfg, db))
	return hooks
}

// managedHookAttention is the managed_hooks Attention producer, which asks
// the hooks again whether a launch warning still stands.
func managedHookAttention(cfg *config.Config, db *store.Store) *service.ManagedHookAttentionAdapter {
	adapter := service.NewManagedHookAttentionAdapter(db)
	if cfg != nil {
		adapter.SetHooks(managedHookService(cfg, db))
	}
	return adapter
}

// The managed-hooks backstop (LEG-701): one process of a data folder, the
// one holding managed-hooks.lock, settles each held stop whose runner never
// answered by its deadline (cli.SweepPendingStops). A process that cannot
// take the lock tries again every managedHooksClaimRetry, so the backstop
// goes on when the holder ends.

var (
	managedHooksClaimRetry = time.Minute
	managedHooksSweepEvery = 5 * time.Second
)

// managedHooksBackstop is one process's backstop; holding says whether it
// holds the lock and sweeps.
type managedHooksBackstop struct {
	dataDir      string
	db           *store.Store
	push, os     service.Notifier
	every, retry time.Duration
	holding      atomic.Bool
}

// startManagedHooksBackstop runs the backstop for cfg's data folder until
// the returned func is called.
func startManagedHooksBackstop(cfg *config.Config, db *store.Store) func() {
	b := &managedHooksBackstop{dataDir: config.ResolveDataDir(cfg), db: db, push: agentPushNotifier(cfg), os: agentOSNotifier(cfg),
		every: managedHooksSweepEvery, retry: managedHooksClaimRetry}
	return b.start()
}

func (b *managedHooksBackstop) start() func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		release := b.claim(ctx)
		if release == nil {
			return
		}
		defer release()
		b.holding.Store(true)
		defer b.holding.Store(false)
		ticker := time.NewTicker(b.every)
		defer ticker.Stop()
		for {
			if _, err := cli.SweepPendingStops(ctx, b.db, time.Now(), b.push, b.os); err != nil && ctx.Err() == nil {
				log.Printf("managed hooks: the backstop: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { cancel(); <-done }) }
}

// claim takes managed-hooks.lock, trying again every retry; nil when ctx
// ends first.
func (b *managedHooksBackstop) claim(ctx context.Context) func() {
	for {
		if release, err := claimDataDirLock(b.dataDir, "managed-hooks.lock"); err == nil {
			return release
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(b.retry):
		}
	}
}
