package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

func TestLaunchMessagesAreKeptUntilDelivered(t *testing.T) {
	svc, s, _ := newNativeLaunchService(t, t.TempDir())
	createTask(t, s, "parent-1")
	if err := svc.SpawnAgent(context.Background(), "parent-1", 0, 0, AgentSpawnOptions{
		Role: "conductor", ParentTaskID: "parent-1", Brief: "kick off the swarm",
	}); err != nil {
		t.Fatal(err)
	}
	// The agent tool is still starting: the kickoff waits, kept.
	if kept, _ := s.ListLaunchMessages(context.Background()); len(kept) != 1 || kept[0].Message != briefKickoffMessage {
		t.Fatalf("kept = %+v, want the kickoff", kept)
	}
	commands := bindBridge(t, s, "parent-1")
	awaitBridgeCommand(t, commands)
	awaitLaunchMessagesDelivered(t, s)
	if kept, _ := s.ListLaunchMessages(context.Background()); len(kept) != 0 {
		t.Fatalf("kept after delivery = %+v", kept)
	}
}

// Legato restarts between the launch and the agent tool being ready: the
// Legato that starts next delivers the kickoff, once.
func TestLaunchMessagesAreDeliveredAfterARestart(t *testing.T) {
	before, s, mt := newNativeLaunchService(t, t.TempDir())
	createTask(t, s, "parent-1")
	if err := before.SpawnAgent(context.Background(), "parent-1", 0, 0, AgentSpawnOptions{
		Role: "conductor", ParentTaskID: "parent-1", Brief: "kick off the swarm",
	}); err != nil {
		t.Fatal(err)
	}

	after := NewAgentService(s, mt, t.TempDir(), AgentServiceOptions{Adapter: before.(*agentService).adapter, BriefKickoffDelay: time.Millisecond})
	if n := after.(LaunchMessageResumer).ResumeLaunchMessages(context.Background()); n != 1 {
		t.Fatalf("resumed %d agents, want 1", n)
	}
	commands := bindBridge(t, s, "parent-1")

	if command := awaitBridgeCommand(t, commands); command["text"] != briefKickoffMessage {
		t.Fatalf("command = %v, want the kickoff", command)
	}
	select {
	case again := <-commands:
		t.Fatalf("delivered twice: %v", again)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestLaunchMessagesOfAnAgentThatEndedAreDropped(t *testing.T) {
	before, s, mt := newNativeLaunchService(t, t.TempDir())
	createTask(t, s, "parent-1")
	if err := before.SpawnAgent(context.Background(), "parent-1", 0, 0, AgentSpawnOptions{
		Role: "conductor", ParentTaskID: "parent-1", Brief: "kick off the swarm",
	}); err != nil {
		t.Fatal(err)
	}
	mt.mu.Lock()
	delete(mt.sessions, "legato-parent-1")
	mt.mu.Unlock()

	after := NewAgentService(s, mt, t.TempDir(), AgentServiceOptions{Adapter: before.(*agentService).adapter})
	if n := after.(LaunchMessageResumer).ResumeLaunchMessages(context.Background()); n != 0 {
		t.Fatalf("resumed %d agents, want none", n)
	}
	if kept, _ := s.ListLaunchMessages(context.Background()); len(kept) != 0 {
		t.Fatalf("kept = %+v, want them dropped", kept)
	}
}

func awaitLaunchMessagesDelivered(t *testing.T, s *store.Store) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		kept, err := s.ListLaunchMessages(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(kept) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("launch messages still pending: %+v", kept)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

type unavailableLaunchTmux struct{ *mockTmux }

func (m unavailableLaunchTmux) IsAlive(string) (bool, error) {
	return false, fmt.Errorf("tmux probe failed")
}

func TestLaunchRecoveryKeepsMessagesWhenThePaneCannotBeChecked(t *testing.T) {
	before, s, mt := newNativeLaunchService(t, t.TempDir())
	ctx := context.Background()
	message := store.LaunchMessage{ExecutionID: "ex-kept", TaskID: "task", TmuxSession: "legato-task", Message: "do the task", Owner: "previous-process"}
	if err := s.InsertLaunchMessages(ctx, []store.LaunchMessage{message}); err != nil {
		t.Fatal(err)
	}
	after := NewAgentService(s, unavailableLaunchTmux{mt}, t.TempDir(), AgentServiceOptions{Adapter: before.(*agentService).adapter})
	if n := after.(LaunchMessageResumer).ResumeLaunchMessages(ctx); n != 0 {
		t.Fatalf("resumed=%d", n)
	}
	kept, err := s.ListLaunchMessages(ctx)
	if err != nil || len(kept) != 1 || kept[0].Message != message.Message {
		t.Fatalf("pending after tmux probe failure=%+v, %v", kept, err)
	}
}

// LEG-871: `legato workflow run` from a shell launches an agent and exits
// before the agent tool is ready. The Legato that keeps running adopts the
// launch messages the exited process left and delivers them, once.
func TestARunningLegatoDeliversTheLaunchMessagesOfAProcessThatExited(t *testing.T) {
	cli, s, mt := newNativeLaunchService(t, t.TempDir())
	ctx := context.Background()
	createTask(t, s, "parent-1")
	server := NewAgentService(s, mt, t.TempDir(), AgentServiceOptions{Adapter: cli.(*agentService).adapter, BriefKickoffDelay: time.Millisecond})
	if err := cli.SpawnAgent(ctx, "parent-1", 0, 0, AgentSpawnOptions{
		Role: "conductor", ParentTaskID: "parent-1", Brief: "kick off the swarm",
	}); err != nil {
		t.Fatal(err)
	}
	// While the process that launched the agent is alive, its messages are its own.
	if n := server.(LaunchMessageResumer).AdoptOrphanedLaunchMessages(ctx); n != 0 {
		t.Fatalf("adopted %d agents from a live owner, want none", n)
	}

	// The process exits: it no longer says it is alive.
	exited := cli.(*agentService)
	exited.stopLaunchBeat()
	if err := s.TouchLaunchOwner(ctx, exited.launchOwner, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if n := server.(LaunchMessageResumer).AdoptOrphanedLaunchMessages(ctx); n != 1 {
		t.Fatalf("adopted %d agents, want 1", n)
	}
	commands := bindBridge(t, s, "parent-1")
	if command := awaitBridgeCommand(t, commands); command["text"] != briefKickoffMessage {
		t.Fatalf("command = %v, want the kickoff", command)
	}
	awaitLaunchMessagesDelivered(t, s)
	select {
	case again := <-commands:
		t.Fatalf("delivered twice: %v", again)
	case <-time.After(200 * time.Millisecond):
	}
}

// Rows a process left that never said it was alive (such as one from before
// owners beat) are adopted too, and those of an agent that ended dropped.
func TestOrphanedLaunchMessagesOfAnEndedAgentAreDropped(t *testing.T) {
	svc, s, _ := newNativeLaunchService(t, t.TempDir())
	ctx := context.Background()
	if err := s.InsertLaunchMessages(ctx, []store.LaunchMessage{{ExecutionID: "ex-gone", TaskID: "gone", TmuxSession: "legato-gone", Message: "do it", Owner: "dead-cli"}}); err != nil {
		t.Fatal(err)
	}
	if n := svc.(LaunchMessageResumer).AdoptOrphanedLaunchMessages(ctx); n != 0 {
		t.Fatalf("adopted %d, want none", n)
	}
	if kept, _ := s.ListLaunchMessages(ctx); len(kept) != 0 {
		t.Fatalf("kept = %+v, want them dropped", kept)
	}
}

// A process can exit while the clone it made is still being set up. The
// Legato that adopts the agent's launch messages waits for that setup, as
// the launcher would have, before its wait for the agent's bridge starts.
func TestAdoptedLaunchMessagesWaitForTheClonesSetup(t *testing.T) {
	cli, s, mt := newNativeLaunchService(t, t.TempDir())
	ctx := context.Background()
	createTask(t, s, "parent-1")
	if err := cli.SpawnAgent(ctx, "parent-1", 0, 0, AgentSpawnOptions{
		Role: "conductor", ParentTaskID: "parent-1", Brief: "kick off the swarm",
	}); err != nil {
		t.Fatal(err)
	}
	// The launcher exits with the clone's setup still running: what it
	// left names the file the pane's shell writes when the setup ends.
	exited := cli.(*agentService)
	exited.stopLaunchBeat()
	kept, err := s.ListLaunchMessages(ctx)
	if err != nil || len(kept) != 1 {
		t.Fatalf("kept = %+v, %v", kept, err)
	}
	status := filepath.Join(t.TempDir(), "legato-setup.status")
	left := kept[0]
	left.Owner, left.SetupStatus = "exited-cli", status
	if err := s.DeleteLaunchMessages(ctx, left.ExecutionID); err != nil {
		t.Fatal(err)
	}
	if err := s.InsertLaunchMessages(ctx, []store.LaunchMessage{left}); err != nil {
		t.Fatal(err)
	}

	server := NewAgentService(s, mt, t.TempDir(), AgentServiceOptions{Adapter: exited.adapter, BriefKickoffDelay: time.Millisecond})
	if n := server.(LaunchMessageResumer).AdoptOrphanedLaunchMessages(ctx); n != 1 {
		t.Fatalf("adopted %d, want 1", n)
	}
	commands := bindBridge(t, s, "parent-1")
	select {
	case command := <-commands:
		t.Fatalf("delivered during the setup: %v", command)
	case <-time.After(400 * time.Millisecond):
	}
	if err := os.WriteFile(status, []byte("0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if command := awaitBridgeCommand(t, commands); command["text"] != briefKickoffMessage {
		t.Fatalf("command = %v, want the kickoff", command)
	}
}
