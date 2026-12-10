package main

import (
	"context"
	"log"
	"os"
	"sync"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/server"
	"github.com/cpave3/legato/internal/service"
)

// Knowledge rooms (LEG-1048). Every process that serves the web UI or runs
// agents' tools adds to rooms through the database; each change is
// published on this process's bus and sent to the others by IPC
// knowledge_room_changed, so every room socket hears it. The one process
// holding rooms.lock saves rooms and takes in changes made outside them,
// every second; another tries to take the lock over each minute.

// ipcKnowledgeRoomChanged: a knowledge room changed; content is its ID.
const ipcKnowledgeRoomChanged = "knowledge_room_changed"

var (
	knowledgeRoomsClaimRetry = time.Minute
	knowledgeRoomsTickEvery  = time.Second
)

// processRooms holds this process's room service for each store.
var processRooms sync.Map

// knowledgeRoomsFor is this process's room service over db. Its changes
// go on bus (nil for none) and to every other Legato by IPC.
func knowledgeRoomsFor(cfg *config.Config, db *store.Store, bus *events.Bus) *service.KnowledgeRooms {
	if r, ok := processRooms.Load(db); ok {
		return r.(*service.KnowledgeRooms)
	}
	pid := os.Getpid()
	rooms := service.NewKnowledgeRooms(db, knowledgeFor(cfg, db), service.KnowledgeRoomOptions{
		Changed: func(id string) {
			if bus == nil {
				// No bus here (the broker's host or legato mcp serve): this
				// process's own web server, if any, hears it by IPC too.
				go ipc.Broadcast(ipc.Message{Type: ipcKnowledgeRoomChanged, Content: id})
				return
			}
			bus.Publish(roomChanged(id))
			go ipc.Broadcast(ipc.Message{Type: ipcKnowledgeRoomChanged, Content: id, PID: pid})
		},
	})
	actual, _ := processRooms.LoadOrStore(db, rooms)
	return actual.(*service.KnowledgeRooms)
}

func roomChanged(id string) events.Event {
	return events.Event{Type: events.EventKnowledgeRoomChanged, At: time.Now(), Payload: events.KnowledgeRoomChangedPayload{RoomID: id}}
}

// wireKnowledgeRooms serves the rooms on a web server, lets them message
// agents through agents, and starts the save loop. The returned function
// stops it.
func wireKnowledgeRooms(srv *server.Server, cfg *config.Config, db *store.Store, bus *events.Bus, agents service.AgentService) func() {
	rooms := knowledgeRoomsFor(cfg, db, bus)
	if queuer, ok := agents.(service.AgentMessageQueuer); ok && agents != nil {
		rooms.SetMessenger(queuer)
	}
	srv.SetKnowledgeRooms(rooms, knowledgeFor(cfg, db))
	srv.StartKnowledgeRoomEvents()
	return startKnowledgeRooms(cfg, rooms)
}

// roomTicker is what the save loop asks: KnowledgeRooms is one.
type roomTicker interface {
	Tick(context.Context) error
}

// startKnowledgeRooms runs the rooms' save loop while this process holds
// the data folder's rooms.lock. The returned function stops it.
func startKnowledgeRooms(cfg *config.Config, rooms roomTicker) func() {
	return runKnowledgeRooms(config.ResolveDataDir(cfg), rooms, knowledgeRoomsClaimRetry, knowledgeRoomsTickEvery, log.Printf)
}

func runKnowledgeRooms(dir string, rooms roomTicker, retry, every time.Duration, logf func(string, ...any)) func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			release, err := claimDataDirLock(dir, "rooms.lock")
			if err == nil {
				defer release()
				tickRooms(ctx, rooms, every, logf)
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

// tickRooms ticks until ctx ends, logging an error when it differs from
// the last one, so a vault that stays missing is logged once.
func tickRooms(ctx context.Context, rooms roomTicker, every time.Duration, logf func(string, ...any)) {
	t := time.NewTicker(every)
	defer t.Stop()
	last := ""
	for {
		err := rooms.Tick(ctx)
		switch {
		case err != nil && err.Error() != last:
			last = err.Error()
			logf("knowledge rooms: %v", err)
		case err == nil:
			last = ""
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
