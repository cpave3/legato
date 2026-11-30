package main

import (
	"context"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// brokerOwnerPoll is how soon a process that has just taken the broker's
// socket starts what it owes.
const brokerOwnerPoll = time.Second

// startWorkLinks keeps the links of every thread to its work item while this
// process serves the broker: all of them at start and every
// WorkLinkSweepEvery, and what an event names as it happens.
func startWorkLinks(ctx context.Context, cfg *config.Config, db *store.Store, bus *events.Bus, owner func() bool) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	links := service.NewWorkLinks(db, cfg.GitHub.AppLogins)
	links.Watch(ctx, bus, owner)
	go func() {
		started, begun := context.WithCancel(ctx)
		whileBrokerOwner(started, owner, brokerOwnerPoll, func(ctx context.Context) {
			links.SweepNow(ctx)
			begun()
		})
		begun()
		whileBrokerOwner(ctx, owner, service.WorkLinkSweepEvery, links.SweepNow)
	}()
	return cancel
}
