package main

import (
	"context"
	"encoding/json"
	"os"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// brokerOwnerPoll is how soon a process that has just taken the broker's
// socket starts what it owes.
const brokerOwnerPoll = time.Second

// ipcWorkItemsChanged tells the other Legato processes of the state
// engine's writes and sweeps; Content is the event's payload as JSON.
const ipcWorkItemsChanged = "work_items_changed"

// startWork keeps the links of every thread to its work item, and the state
// of every work item, while this process serves the broker: all of them at
// start and every WorkLinkSweepEvery, and what an event names as it happens.
// The engine it returns serves what is kept in any process.
func startWork(ctx context.Context, cfg *config.Config, db *store.Store, bus *events.Bus, owner func() bool, send func(ipc.Message)) (engine *service.WorkEngine, stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	links := service.NewWorkLinks(db, cfg.GitHub.AppLogins)
	engine = service.NewWorkEngine(db, service.WorkEngineOptions{Bus: bus, Tell: workItemsTeller(send), ReeveWakes: cfg.Reeve.Watch.Wake,
		Untied: links.Untied, Load: service.NewAgentLoadService(service.AgentLoadOptions{Store: db}).Load})
	links.After = engine.Linked
	if bus != nil {
		engine.Watch(ctx, bus)
	}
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
	return engine, cancel
}

// workItemsTeller tells the other processes what the engine wrote. The
// message names this process, which ignores it.
func workItemsTeller(send func(ipc.Message)) func(events.WorkItemsChangedPayload) {
	if send == nil {
		return nil
	}
	pid := os.Getpid()
	return func(p events.WorkItemsChangedPayload) {
		raw, err := json.Marshal(p)
		if err != nil {
			return
		}
		go send(ipc.Message{Type: ipcWorkItemsChanged, Content: string(raw), PID: pid})
	}
}

// publishWorkItemsChanged puts on the bus what another process's engine
// wrote: not this process's own message, nor one that cannot be read.
func publishWorkItemsChanged(msg ipc.Message, bus *events.Bus) {
	var p events.WorkItemsChangedPayload
	if msg.PID != os.Getpid() && json.Unmarshal([]byte(msg.Content), &p) == nil {
		bus.Publish(events.Event{Type: events.EventWorkItemsChanged, At: time.Now(), Payload: p})
	}
}
