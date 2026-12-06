package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// LaunchMessageResumer delivers the launch messages a restart of Legato
// interrupted (ResumeLaunchMessages, at start), and those a process left
// when it ended before the agent tool was ready (AdoptOrphanedLaunchMessages,
// which a running Legato calls every LaunchOrphanSweep).
type LaunchMessageResumer interface {
	ResumeLaunchMessages(ctx context.Context) int
	AdoptOrphanedLaunchMessages(ctx context.Context) int
}

const (
	// launchOwnerBeat is how often a process that owns launch messages says
	// it is alive (launch_owners).
	launchOwnerBeat = 3 * time.Second
	// launchOwnerStale is how long an owner may go without saying so before
	// another process adopts its messages.
	launchOwnerStale = 15 * time.Second
	// launchOwnerForget is how long an owner that owns nothing is remembered.
	launchOwnerForget = time.Hour
	// LaunchOrphanSweep is how often a running Legato looks for orphaned
	// launch messages.
	LaunchOrphanSweep = 5 * time.Second
)

// launchBeat says, while this process lives, that its launch owner is alive.
// A short-lived process (`legato workflow run` from a shell, LEG-871) stops
// beating when it exits, and a running Legato adopts what it left.
type launchBeat struct {
	once sync.Once
	stop chan struct{}
	halt sync.Once
}

func newLaunchOwner() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// launchWith keeps the messages an agent is launched with, then delivers
// them in the background once it can take them. Kept first, they outlive a
// restart of Legato before the agent tool is ready.
// beatLaunchOwner records that this process is alive, then keeps saying so
// in the background until it exits.
func (a *agentService) beatLaunchOwner(ctx context.Context) {
	a.launchBeat.once.Do(func() {
		a.launchBeat.stop = make(chan struct{})
		if err := a.store.TouchLaunchOwner(ctx, a.launchOwner, time.Now()); err != nil {
			log.Printf("launch owner %s: %v", a.launchOwner, err)
		}
		go func() {
			ticker := time.NewTicker(launchOwnerBeat)
			defer ticker.Stop()
			failing := false
			for {
				select {
				case <-a.launchBeat.stop:
					return
				case <-ticker.C:
				}
				err := a.store.TouchLaunchOwner(context.Background(), a.launchOwner, time.Now())
				if err != nil && !failing {
					// codeeval-ignore lost-errors/log-and-continue: a missed beat only lets another Legato adopt the messages, whose delivery checks ownership before each send; the next beat repairs it
					log.Printf("launch owner %s: %v", a.launchOwner, err)
				}
				failing = err != nil
			}
		}()
	})
}

// stopLaunchBeat stops saying this process is alive, as its exit would.
func (a *agentService) stopLaunchBeat() {
	a.launchBeat.once.Do(func() { a.launchBeat.stop = make(chan struct{}) })
	a.launchBeat.halt.Do(func() { close(a.launchBeat.stop) })
}

func (a *agentService) launchWith(ctx context.Context, executionID, taskID, slot, session, agentKind string, adapter AIToolAdapter, messages []string, promptFile string) {
	kept := make([]store.LaunchMessage, len(messages))
	setup := a.pendingCloneSetup(taskID)
	for i, m := range messages {
		kept[i] = store.LaunchMessage{ExecutionID: executionID, Position: i, TaskID: taskID, Slot: slot, TmuxSession: session,
			AgentKind: agentKind, PromptFile: promptFile, Message: m, Owner: a.launchOwner, SetupStatus: setup}
	}
	// Alive before the messages exist, so none is ever seen orphaned.
	a.beatLaunchOwner(ctx)
	if err := a.store.InsertLaunchMessages(ctx, kept); err != nil {
		log.Printf("keeping launch messages for %s: %v", session, err)
		return
	}
	log.Printf("kept %d launch message(s) for %s (%s), waiting for delivery", len(kept), taskID, executionID)
	a.goDeliverLaunchMessages(WithAgentSlot(context.Background(), slot), executionID, taskID, session, adapter, kept, promptFile)
}

// ResumeLaunchMessages takes over the launch messages not yet delivered:
// those of agents still running are delivered by this process; those of
// agents that ended are dropped. It reports how many agents it resumed.
func (a *agentService) ResumeLaunchMessages(ctx context.Context) int {
	pending, err := a.store.ListLaunchMessages(ctx)
	if err != nil {
		log.Printf("launch messages: %v", err)
		return 0
	}
	return a.adoptLaunchMessages(ctx, pending, "after a restart")
}

// AdoptOrphanedLaunchMessages takes over the launch messages of processes
// that stopped saying they are alive, such as `legato workflow run` from a
// shell, which exits before the agent tool it launched is ready (LEG-871).
// It reports how many agents it resumed.
func (a *agentService) AdoptOrphanedLaunchMessages(ctx context.Context) int {
	now := time.Now()
	pending, err := a.store.ListOrphanedLaunchMessages(ctx, a.launchOwner, now.Add(-launchOwnerStale))
	if err != nil {
		log.Printf("orphaned launch messages: %v", err)
		return 0
	}
	resumed := a.adoptLaunchMessages(ctx, pending, "its launcher exited")
	// codeeval-ignore lost-errors/log-and-continue: forgetting owners only keeps the table small; the next sweep retries
	if err := a.store.PruneLaunchOwners(ctx, now.Add(-launchOwnerForget)); err != nil {
		log.Printf("forgetting launch owners: %v", err)
	}
	return resumed
}

// adoptLaunchMessages takes over pending messages, by execution: those of
// agents still running are delivered by this process, those of agents that
// ended are dropped. why says, in the log, why they were left.
func (a *agentService) adoptLaunchMessages(ctx context.Context, pending []store.LaunchMessage, why string) int {
	byExecution := map[string][]store.LaunchMessage{}
	var order []string
	for _, m := range pending {
		if _, seen := byExecution[m.ExecutionID]; !seen {
			order = append(order, m.ExecutionID)
		}
		byExecution[m.ExecutionID] = append(byExecution[m.ExecutionID], m)
	}
	resumed := 0
	for _, executionID := range order {
		messages := byExecution[executionID]
		first := messages[0]
		alive, err := a.tmux.IsAlive(first.TmuxSession)
		if err != nil {
			log.Printf("launch messages for %s (%s) retained: checking pane: %v", first.TaskID, executionID, err)
			continue
		}
		if !alive {
			if err := a.store.DeleteLaunchMessages(ctx, executionID); err != nil {
				log.Printf("launch messages for %s (%s) retained: removing ended agent's messages: %v", first.TaskID, executionID, err)
			} else {
				log.Printf("launch messages for %s (%s) dropped: agent ended", first.TaskID, executionID)
			}
			continue
		}
		// The adopter must be seen alive before it owns them.
		a.beatLaunchOwner(ctx)
		// Every Legato process resumes at start and sweeps for orphans; the
		// first to adopt an agent's messages delivers them.
		adopted, err := a.store.AdoptLaunchMessages(ctx, executionID, first.Owner, a.launchOwner)
		if err != nil {
			log.Printf("launch messages for %s (%s) retained: adopting delivery: %v", first.TaskID, executionID, err)
			continue
		}
		if !adopted {
			log.Printf("launch messages for %s (%s) skipped: ownership changed", first.TaskID, executionID)
			continue
		}
		for i := range messages {
			messages[i].Owner = a.launchOwner
		}
		if first.SetupStatus != "" {
			// The launcher waited for the clone's setup before the agent's
			// bridge; so does this process, which did not see it start.
			a.waitForCloneSetup(first.TaskID, first.SetupStatus)
		}
		resumed++
		log.Printf("delivering %d launch message(s) to %s: %s", len(messages), first.TmuxSession, why)
		a.goDeliverLaunchMessages(WithAgentSlot(context.Background(), first.Slot), executionID, first.TaskID, first.TmuxSession,
			a.resolveAdapter(first.AgentKind), messages, first.PromptFile)
	}
	return resumed
}

// goDeliverLaunchMessages runs deliverLaunchMessages in the background.
func (a *agentService) goDeliverLaunchMessages(ctx context.Context, executionID, taskID, session string, adapter AIToolAdapter, messages []store.LaunchMessage, promptFile string) {
	a.launchWG.Add(1)
	go func() {
		defer a.launchWG.Done()
		a.deliverLaunchMessages(ctx, executionID, taskID, session, adapter, messages, promptFile)
	}()
}

// waitLaunchDeliveries returns once every launch delivery started so far has
// ended.
func (a *agentService) waitLaunchDeliveries() { a.launchWG.Wait() }
