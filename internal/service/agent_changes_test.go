package service

import (
	"context"
	"errors"
	"fmt"
	"github.com/cpave3/legato/internal/engine/gitrepo"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// changesCheckout is briefingCheckout with its work committed and one file
// changed since: README.md, in the commit and in the working tree.
func changesCheckout(t *testing.T) string {
	t.Helper()
	dir := briefingCheckout(t)
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\nworld\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-m", "login")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hello\nworld\nagain\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestAgentChangesCountsAFileOnceAndNamesThePullRequest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newBriefingStore(t)
	dir := changesCheckout(t)
	if err := s.CreateTask(ctx, store.Task{ID: "task1", Title: "Login", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	if err := s.UpdatePRMeta(ctx, "task1", strPtr(`{"repo":"o/r","pr_number":31,"pr_url":"https://github.com/o/r/pull/31"}`)); err != nil {
		t.Fatal(err)
	}
	runningAgentIn(t, s, "task1", dir)

	got, err := NewAgentChangesService(s).Changes(ctx, "task1", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Unavailable != nil || got.From != ChangesFromBase || got.BaseRef != "main" || got.Branch != "feat/login" {
		t.Fatalf("got %+v", got)
	}
	if got.Committed.Files != 3 || got.Uncommitted.Files != 1 || got.Totals != (ChangesTotals{Files: 3, Added: 4, Removed: 0}) {
		t.Errorf("committed %+v, uncommitted %+v, totals %+v", got.Committed.ChangesTotals, got.Uncommitted.ChangesTotals, got.Totals)
	}
	if len(got.Commits) != 1 || got.Commits[0].Subject != "login" {
		t.Errorf("commits %+v", got.Commits)
	}
	if got.PullRequest == nil || got.PullRequest.Number != 31 {
		t.Errorf("pull request %+v", got.PullRequest)
	}
}

func TestAgentChangesSaysWhatItCannotRead(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newBriefingStore(t)
	changes := NewAgentChangesService(s)
	for _, id := range []string{"away", "plain", "nostart"} {
		if err := s.CreateTask(ctx, store.Task{ID: id, Title: id, Status: "Doing"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.InsertAwayTask(ctx, store.AwayTask{HandoffID: "ho-1", TaskID: "away", WorkerInstanceID: "srv-1", WorkerTaskID: "w-1",
		State: store.AwayAway, Purpose: HandoffMakeChange, Kind: "local", CreatedAt: "2026-11-12T00:00:00Z", UpdatedAt: "2026-11-12T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	runningAgentIn(t, s, "plain", t.TempDir())
	runningAgentIn(t, s, "nostart", changesCheckout(t))
	runningAgentIn(t, s, "gone", filepath.Join(t.TempDir(), "removed"))
	for _, tc := range []struct {
		task   string
		from   ChangesFrom
		reason string
	}{
		{"away", ChangesFromBase, ChangesAway},
		{"plain", ChangesFromBase, ChangesNoCheckout},
		{"gone", ChangesFromBase, ChangesNoCheckout},
		{"unknown", ChangesFromBase, ChangesNoCheckout},
		{"nostart", ChangesFromStart, ChangesNoStart},
	} {
		got, err := changes.Changes(ctx, tc.task, tc.from)
		if err != nil || got.Unavailable == nil || got.Unavailable.Reason != tc.reason || got.Unavailable.Message == "" {
			t.Errorf("%s from %s: %+v, %v", tc.task, tc.from, got, err)
		}
	}
	if _, err := changes.Changes(ctx, "plain", "HEAD"); !errors.Is(err, ErrBadChangesFrom) {
		t.Errorf("from HEAD: %v", err)
	}
}

func TestAgentChangesSinceTheCommitTheAgentStartedOn(t *testing.T) {
	t.Parallel()
	svc, db, _ := newTestAgentService(t)
	ctx := context.Background()
	dir := changesCheckout(t)
	started := gitIn(t, dir, "rev-parse", "HEAD")
	if err := db.CreateTask(ctx, store.Task{ID: "task1", Title: "Login", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SpawnAgent(ctx, "task1", 80, 24, AgentSpawnOptions{WorkingDir: dir, Start: StartBoard}); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "commit", "-am", "after the start")
	got, err := NewAgentChangesService(db).Changes(ctx, "task1", ChangesFromStart)
	if err != nil {
		t.Fatal(err)
	}
	if got.Start != started || got.Base != started || got.Committed.Files != 1 || len(got.Commits) != 1 || got.Commits[0].Subject != "after the start" {
		t.Errorf("got %+v", got)
	}
}

// A named slot's agent is asked for by its agent ID, which is no task: its
// checkout is its own, never its task's author's.
func TestAgentChangesOfANamedSlotsAgent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s := newBriefingStore(t)
	if err := s.CreateTask(ctx, store.Task{ID: "task1", Title: "Login", Status: "Doing"}); err != nil {
		t.Fatal(err)
	}
	runningAgentIn(t, s, "task1", t.TempDir())
	dir := changesCheckout(t)
	id, err := s.InsertAgentSessionReturningID(ctx, store.AgentSession{TaskID: "task1", Slot: SlotReviewer, AgentKind: "claude-code", TmuxSession: AgentTmuxSession("task1", SlotReviewer), Status: "running"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.CreateExecution(ctx, store.Execution{ID: "ex-reviewer", Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, TaskID: "task1", ExecutionTaskID: "task1", AgentKind: "claude-code", AgentSessionID: &id, WorkingDir: dir, StartedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	agentID := AgentSlotKey("task1", SlotReviewer)
	got, err := NewAgentChangesService(s).Changes(ctx, agentID, "")
	if err != nil || got.Unavailable != nil || got.Branch != "feat/login" || got.TaskID != agentID {
		t.Errorf("%+v, %v", got, err)
	}
	place, err := agentPlaceOf(ctx, s, agentID)
	if err != nil || place.TaskID != "task1" || place.Dir != dir {
		t.Errorf("place %+v, %v", place, err)
	}
	// Its task away on a worker is away for it too.
	if err := s.InsertAwayTask(ctx, store.AwayTask{HandoffID: "ho-1", TaskID: "task1", WorkerInstanceID: "srv-1", WorkerTaskID: "w-1",
		State: store.AwayAway, Purpose: HandoffMakeChange, Kind: "local", CreatedAt: "2026-11-12T00:00:00Z", UpdatedAt: "2026-11-12T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	if got, err := NewAgentChangesService(s).Changes(ctx, agentID, ""); err != nil || got.Unavailable == nil || got.Unavailable.Reason != ChangesAway {
		t.Errorf("away: %+v, %v", got, err)
	}
}

func TestAgentChangesNamesTheTimeLimit(t *testing.T) {
	t.Parallel()
	got := unreadable(fmt.Errorf("git diff: %w", gitrepo.ErrTimeLimit), ChangesFromBase)
	if got == nil || got.Reason != ChangesTimeLimit || got.Message == "" {
		t.Errorf("%+v", got)
	}
}
