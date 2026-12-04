package main

import (
	"context"
	"encoding/json"
	"log"
	"os"
	"sync/atomic"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// Whether the operator is on Mission Control, in any process of this Legato:
// the web server they look at may not be the process that tells the Reeve.

// processMission is what this process knows of it.
var processMission = service.NewMissionPresence(nil)

// ipcMissionPresence tells the other processes; Content is missionTold.
const ipcMissionPresence = "mission_presence"

type missionTold struct {
	Instance string `json:"instance"`
	On       bool   `json:"on"`
}

// missionTeller keeps what this process's web server says in presence, and
// tells the others: each change, and every so often while it holds. Sending
// waits for nobody.
func missionTeller(ctx context.Context, db *store.Store, presence *service.MissionPresence, every time.Duration, send func(context.Context, ipc.Message)) func(on bool) {
	viewed := &missionViewed{wake: make(chan struct{}, 1)}
	go func() {
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for viewed.wait(ctx, ticker.C) {
			on := viewed.on.Load()
			presence.Set(os.Getpid(), on)
			tellMission(ctx, db, on, send)
		}
	}()
	return viewed.set
}

// missionViewed is whether this process's web server is viewed there.
type missionViewed struct {
	on   atomic.Bool
	wake chan struct{}
}

func (v *missionViewed) set(on bool) {
	v.on.Store(on)
	select {
	case v.wake <- struct{}{}:
	default:
	}
}

// wait returns when there is something to tell: a change, or a tick while it
// is viewed; false once ctx ends.
func (v *missionViewed) wait(ctx context.Context, tick <-chan time.Time) bool {
	for {
		select {
		case <-ctx.Done():
			return false
		case <-v.wake:
			return true
		case <-tick:
		}
		if v.on.Load() {
			return true
		}
	}
}

func tellMission(ctx context.Context, db *store.Store, on bool, send func(context.Context, ipc.Message)) {
	instance, err := service.InstanceID(ctx, db)
	if err != nil {
		log.Printf("mission control: other processes are not told who is on it: %v", err)
		return
	}
	if raw, err := json.Marshal(missionTold{Instance: instance, On: on}); err == nil {
		send(ctx, ipc.Message{Type: ipcMissionPresence, Content: string(raw), PID: os.Getpid()})
	}
}

// workHearer takes what the other processes say of the work items and of who
// is on Mission Control, and says whether a message was of these.
func workHearer(db *store.Store, bus *events.Bus) func(ipc.Message) bool {
	items, mission := workItemsHearer(db, bus), missionHearer(db, processMission)
	return func(msg ipc.Message) bool { return items(msg) || mission(msg) }
}

// missionHearer takes what the other processes of this Legato say. It says
// whether a message was one of them.
func missionHearer(db *store.Store, presence *service.MissionPresence) func(ipc.Message) bool {
	instance, err := service.InstanceID(context.Background(), db)
	// codeeval-ignore lost-errors/log-and-continue: without this Legato's instance ID no message can be told as its own, so the hearer below (which checks err) hears none, the safe side
	if err != nil {
		log.Printf("mission control: other processes are not heard: %v", err)
	}
	return func(msg ipc.Message) bool {
		if msg.Type != ipcMissionPresence {
			return false
		}
		var told missionTold
		if err == nil && json.Unmarshal([]byte(msg.Content), &told) == nil && told.Instance == instance && msg.PID != os.Getpid() {
			presence.Set(msg.PID, told.On)
		}
		return true
	}
}
