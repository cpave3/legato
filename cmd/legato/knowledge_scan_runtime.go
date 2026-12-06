package main

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// The knowledge base's rescan loop (LEG-842): the one process of a data
// folder that holds knowledge.lock scans the knowledge root every 30
// seconds; another tries to take the lock over each minute. Reads and
// searches index what they find in any process, with compare-and-set.

// How often a process that does not scan tries to take knowledge.lock
// over, and how often the holder scans.
var (
	knowledgeScanClaimRetry = time.Minute
	knowledgeScanEvery      = 30 * time.Second
)

// knowledgeScanner is what the loop asks: KnowledgeService is one.
type knowledgeScanner interface {
	Configured(context.Context) bool
	Scan(context.Context) (service.ScanStats, error)
}

// startKnowledgeScan runs the rescan loop over this process's knowledge
// service (knowledgeFor), so the loop and every search share its scan
// mutex. The returned function stops it.
func startKnowledgeScan(cfg *config.Config, db *store.Store) func() {
	return runKnowledgeScan(config.ResolveDataDir(cfg), knowledgeFor(cfg, db), knowledgeScanClaimRetry, knowledgeScanEvery, log.Printf)
}

// runKnowledgeScan scans with k while this process holds dir's
// knowledge.lock, trying to take it every retry, scanning at once and then
// every interval.
func runKnowledgeScan(dir string, k knowledgeScanner, retry, every time.Duration, logf func(string, ...any)) func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			release, err := claimDataDirLock(dir, "knowledge.lock")
			if err == nil {
				defer release()
				scanKnowledgeEvery(ctx, k, every, logf)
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

// scanKnowledgeEvery scans until ctx ends. Settings are read on each tick,
// so a root changed in another process is scanned within one interval.
// With no knowledge base it does and logs nothing. An unavailable root is
// logged when it becomes so and when it comes back; any other error on
// each tick it happens.
func scanKnowledgeEvery(ctx context.Context, k knowledgeScanner, every time.Duration, logf func(string, ...any)) {
	unavailable := false
	tick := func() {
		if !k.Configured(ctx) {
			return
		}
		_, err := k.Scan(ctx)
		var kerr *service.KnowledgeError
		isKnowledge := errors.As(err, &kerr)
		switch {
		case ctx.Err() != nil:
		case isKnowledge && kerr.Code == service.KnowledgeOff:
		case isKnowledge && kerr.Code == service.KnowledgeUnavailable:
			if !unavailable {
				logf("knowledge: the knowledge base cannot be scanned: %v", err)
			}
			unavailable = true
		case err != nil:
			logf("knowledge: scan: %v", err)
		case unavailable:
			logf("knowledge: the knowledge base can be scanned again")
			unavailable = false
		}
	}
	tick()
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			tick()
		}
	}
}
