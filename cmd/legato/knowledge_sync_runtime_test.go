package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// fakeKnowledgeSync stands for the supervisor: it counts its runs and
// whether one is running.
type fakeKnowledgeSync struct{ runs, running atomic.Int32 }

func (f *fakeKnowledgeSync) Run(ctx context.Context) {
	f.runs.Add(1)
	f.running.Add(1)
	<-ctx.Done()
	f.running.Add(-1)
}

func TestOnlyTheHolderOfKnowledgeSyncLockRunsObAndAnotherTakesOver(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	// The rescan's lock is another one: holding it does not stop the sync.
	releaseScan, err := claimDataDirLock(dir, "knowledge.lock")
	if err != nil {
		t.Fatal(err)
	}
	defer releaseScan()
	first, second := &fakeKnowledgeSync{}, &fakeKnowledgeSync{}
	stopFirst := runKnowledgeSync(dir, first, 20*time.Millisecond)
	waitFor(t, "the first to run", func() bool { return first.running.Load() == 1 })
	stopSecond := runKnowledgeSync(dir, second, 20*time.Millisecond)
	defer stopSecond()
	time.Sleep(100 * time.Millisecond)
	if n := second.runs.Load(); n != 0 {
		t.Fatalf("the second ran %d times while the first held the lock", n)
	}
	stopFirst()
	if first.running.Load() != 0 {
		t.Fatal("stopping did not wait for the supervisor to end")
	}
	waitFor(t, "the second to take over", func() bool { return second.running.Load() == 1 })
}
