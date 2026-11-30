package service

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/hostload"
	"github.com/cpave3/legato/internal/engine/store"
)

// fakeHost is a machine with the load a test gives it.
type fakeHost struct{ reading hostload.Reading }

func (f fakeHost) Read() hostload.Reading { return f.reading }

// loadFixture is a load service over an agent service with a mock tmux.
type loadFixture struct {
	svc AgentService
	db  *store.Store
	now time.Time
}

func newLoadFixture(t *testing.T) *loadFixture {
	t.Helper()
	svc, db, _ := newTestAgentService(t)
	return &loadFixture{svc: svc, db: db, now: time.Now()}
}

func (f *loadFixture) load(t *testing.T, host HostReader) AgentLoad {
	t.Helper()
	load, err := NewAgentLoadService(AgentLoadOptions{Store: f.db, Host: host, Now: func() time.Time { return f.now }}).Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return load
}

// start starts an agent in a slot of a task and, unless it has not reported
// yet, has it report an activity.
func (f *loadFixture) start(t *testing.T, task, slot, activity string, reported bool) {
	t.Helper()
	ctx := context.Background()
	if _, err := f.db.GetTask(ctx, task); err != nil {
		createTask(t, f.db, task)
	}
	if err := f.svc.SpawnAgent(ctx, task, 80, 24, AgentSpawnOptions{Start: StartBoard, Slot: slot}); err != nil {
		t.Fatal(err)
	}
	if !reported {
		return
	}
	session, err := f.db.GetAgentSessionInSlot(ctx, task, slot)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.SetAgentHookState(ctx, session.ID, activity, nil, store.HookSourcePlugin); err != nil {
		t.Fatal(err)
	}
}

func TestTheLoadCountsWorkingAndBackgroundAgentsInEverySlot(t *testing.T) {
	t.Parallel()
	f := newLoadFixture(t)
	f.start(t, "a", "", store.ActivityWorking, true)
	f.start(t, "b", "", store.ActivityBackground, true)
	f.start(t, "c", "", store.ActivityWaiting, true)
	f.start(t, "d", "", "", true) // idle
	f.start(t, "e", "", store.ActivityError, true)
	f.start(t, "a", SlotReviewer, store.ActivityWorking, true)
	f.start(t, "b", SlotReviewer, store.ActivityBackground, true)
	f.start(t, "c", SlotReviewer, "", true)
	f.start(t, "d", SlotBriefer, store.ActivityWorking, true)

	load := f.load(t, fakeHost{})

	if load.Working != 3 || load.Background != 2 || load.Starting != 0 {
		t.Errorf("working %d, background %d, starting %d; want 3, 2 and 0", load.Working, load.Background, load.Starting)
	}
	if load.Reviewers != (AgentLoadCount{Working: 1, Background: 1}) {
		t.Errorf("reviewers %+v; want 1 working and 1 background", load.Reviewers)
	}
}

func TestAnEndedAgentIsNoLoad(t *testing.T) {
	t.Parallel()
	f := newLoadFixture(t)
	f.start(t, "a", "", store.ActivityWorking, true)
	if err := f.svc.KillAgent(context.Background(), "a"); err != nil {
		t.Fatal(err)
	}
	if load := f.load(t, fakeHost{}); load.Working != 0 {
		t.Errorf("working %d, want 0", load.Working)
	}
}

func TestTheReeveIsNoLoad(t *testing.T) {
	t.Parallel()
	f := newLoadFixture(t)
	ctx := context.Background()
	reeve, err := f.db.CreateReeveTask(ctx, "The Reeve")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.InsertAgentSessionReturningID(ctx, store.AgentSession{TaskID: reeve, TmuxSession: "legato-" + reeve, Command: "shell", Status: "running"}); err != nil {
		t.Fatal(err)
	}
	if err := f.db.UpdateAgentActivity(ctx, reeve, store.ActivityWorking); err != nil {
		t.Fatal(err)
	}
	if load := f.load(t, fakeHost{}); load.Working != 0 || load.Starting != 0 {
		t.Errorf("working %d, starting %d; want the Reeve left out", load.Working, load.Starting)
	}
}

func TestAJustStartedAgentCountsUntilItReportsOrAMinuteHasPassed(t *testing.T) {
	t.Parallel()
	f := newLoadFixture(t)
	f.start(t, "quiet", "", "", false)
	f.start(t, "idle", "", "", true)

	if load := f.load(t, fakeHost{}); load.Working != 1 || load.Starting != 1 {
		t.Errorf("working %d, starting %d; want the agent that has not reported counted as working and starting", load.Working, load.Starting)
	}
	// Session starts are kept to the second.
	f.now = time.Now().Add(StartingFor + 2*time.Second)
	if load := f.load(t, fakeHost{}); load.Working != 0 || load.Starting != 0 {
		t.Errorf("a minute on: working %d, starting %d; want 0", load.Working, load.Starting)
	}
}

func TestTheLoadCountsStartsByKindInTheLastHourAndDay(t *testing.T) {
	t.Parallel()
	f := newLoadFixture(t)
	ctx := context.Background()
	started := func(id string, ago time.Duration, kind StartKind) {
		t.Helper()
		if err := f.db.CreateExecution(ctx, store.Execution{ID: id, Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, StartedAt: f.now.Add(-ago), StartKind: string(kind)}); err != nil {
			t.Fatal(err)
		}
	}
	started("1", time.Minute, StartBoard)
	started("2", 59*time.Minute, StartReview)
	started("3", 2*time.Hour, StartReview)
	started("4", 23*time.Hour, StartWorkflow)
	started("5", 25*time.Hour, StartWorkflow)
	started("6", time.Minute, "") // before kinds were recorded
	started("7", 3*time.Hour, StartUnknown)

	starts := f.load(t, fakeHost{}).Starts

	want := func(name string, got AgentStartCount, total int, kinds map[StartKind]int) {
		t.Helper()
		if got.Total != total || !maps.Equal(got.ByKind, kinds) {
			t.Errorf("%s: %d starts, %v; want %d, %v", name, got.Total, got.ByKind, total, kinds)
		}
	}
	want("the last hour", starts.LastHour, 2, map[StartKind]int{StartBoard: 1, StartReview: 1})
	want("the last day", starts.LastDay, 5, map[StartKind]int{StartBoard: 1, StartReview: 2, StartWorkflow: 1, StartUnknown: 1})
}

func TestTheLoadSaysHowTheMachineStands(t *testing.T) {
	t.Parallel()
	f := newLoadFixture(t)
	reading := hostload.Reading{
		Memory: &hostload.Memory{TotalBytes: 64 << 30, AvailableBytes: 3 << 30},
		Load:   &hostload.LoadAverage{One: 17.5, Five: 12, Fifteen: 6}, CPUs: 8,
	}
	load := f.load(t, fakeHost{reading})
	if load.Memory == nil || *load.Memory != *reading.Memory || load.LoadAverage == nil || *load.LoadAverage != *reading.Load || load.CPUs != 8 {
		t.Errorf("machine %+v %+v %d, want %+v", load.Memory, load.LoadAverage, load.CPUs, reading)
	}
}
