package main

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/manticore"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// claimTokenUsage is the per-data-directory lock of the one process that
// reads agents' transcripts for their token usage.
func claimTokenUsage(dataDir string) (func(), error) {
	return claimDataDirLock(dataDir, "token-usage.lock")
}

// claudeUsageRoots are the Claude Code folders agents' sessions are in: the
// default login's and each named account's.
func claudeUsageRoots(cfg *config.Config, getenv func(string) string, home string) []string {
	var roots []string
	if home != "" {
		roots = append(roots, filepath.Join(home, ".claude"))
	}
	if dir := getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		roots = append(roots, dir)
	}
	for _, account := range cfg.ClaudeAccounts {
		roots = append(roots, account.ConfigDir)
	}
	return roots
}

// tokenUsageCapture reads the token usage of the agents in db.
func tokenUsageCapture(cfg *config.Config, db *store.Store) *service.TokenUsageCapture {
	home, _ := os.UserHomeDir()
	opts := service.TokenUsageCaptureOptions{
		Store: db, Price: cfg.Usage.Price, Roots: claudeUsageRoots(cfg, os.Getenv, home),
		EventDays: cfg.Usage.Retention.Events(), RollupDays: cfg.Usage.Retention.Rollups(),
	}
	if cfg.Manticore.URL != "" {
		opts.Upstreams = manticore.New(cfg.Manticore.URL)
	}
	return service.NewTokenUsageCapture(opts)
}

// tokenUsageClaimRetry is how often a process that does not capture tries to
// take the lock over.
var tokenUsageClaimRetry = time.Minute

// startTokenUsageCapture captures token usage in the one process of the data
// folder that holds token-usage.lock; another takes it over when it ends.
func startTokenUsageCapture(cfg *config.Config, db *store.Store) func() {
	dir := config.ResolveDataDir(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			release, err := claimTokenUsage(dir)
			if err == nil {
				defer release()
				tokenUsageCapture(cfg, db).Run(ctx)
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(tokenUsageClaimRetry):
			}
		}
	}()
	var once sync.Once
	return func() { once.Do(func() { cancel(); <-done }) }
}

// transcriptRoots are the folders the agent tools keep their transcripts
// in, as the token usage capture reads them: what a transcript import
// (legato eval import-tool-calls) matches executions in.
func transcriptRoots(cfg *config.Config, home string) []string {
	return claudeUsageRoots(cfg, os.Getenv, home)
}
