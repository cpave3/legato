package service

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/storetest"
)

// What the health route found of ob is kept a minute, and forgotten when a
// tool changes.
func TestTheKnowledgeHealthLooksForObAgainAfterAMinuteOrAToolChange(t *testing.T) {
	t.Parallel()
	fake := newFakeOb(t)
	var clock atomic.Pointer[time.Time]
	now := knowledgeNow
	clock.Store(&now)
	settings := &knowledgeSettings{cfg: config.KnowledgeConfig{Driver: "obsidian", Obsidian: config.KnowledgeObsidianConfig{RunSync: true}}}
	svc := NewKnowledgeService(storetest.New(t), settings, KnowledgeOptions{
		DataDir: t.TempDir(),
		Now:     func() time.Time { return *clock.Load() },
		Ob:      NewObsidianHeadless(ObOptions{Path: fake.path()}),
	})
	ctx := context.Background()
	found := func() bool {
		t.Helper()
		r, err := svc.HealthReport(ctx)
		if err != nil || r.Ob == nil {
			t.Fatalf("report %+v, %v", r, err)
		}
		return r.Ob.Found
	}
	advance := func(d time.Duration) { later := clock.Load().Add(d); clock.Store(&later) }

	if found() {
		t.Fatal("ob found before it was installed")
	}
	fake.install(ObsidianHeadlessTested)
	if found() {
		t.Fatal("ob looked for again within the minute")
	}
	advance(time.Minute)
	if !found() {
		t.Fatal("ob not looked for again after a minute")
	}

	bus := events.New()
	listening, stop := context.WithCancel(ctx)
	t.Cleanup(stop)
	svc.ForgetObOnToolChanges(listening, bus)
	if err := os.Remove(filepath.Join(fake.prefix, "bin", "ob")); err != nil {
		t.Fatal(err)
	}
	bus.Publish(events.Event{Type: events.EventToolsChanged, At: *clock.Load()})
	eventually(t, "ob to be looked for again", func() bool { return !found() })
}
