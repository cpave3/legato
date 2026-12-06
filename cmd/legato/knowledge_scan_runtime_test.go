package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/service"
)

// fakeScanner counts its scans and answers each with the next error given
// (nil once they run out).
type fakeScanner struct {
	configured atomic.Bool
	scans      atomic.Int32
	mu         sync.Mutex
	errs       []error
}

func (f *fakeScanner) Configured(context.Context) bool { return f.configured.Load() }

func (f *fakeScanner) Scan(context.Context) (service.ScanStats, error) {
	f.scans.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.errs) == 0 {
		return service.ScanStats{}, nil
	}
	err := f.errs[0]
	f.errs = f.errs[1:]
	return service.ScanStats{}, err
}

func newFakeScanner(errs ...error) *fakeScanner {
	f := &fakeScanner{errs: errs}
	f.configured.Store(true)
	return f
}

// lines collects what a loop logs.
type lines struct {
	mu  sync.Mutex
	got []string
}

func (l *lines) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.got = append(l.got, fmt.Sprintf(format, args...))
}

func (l *lines) count(part string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, line := range l.got {
		if strings.Contains(line, part) {
			n++
		}
	}
	return n
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestOneProcessScansTheKnowledgeBaseAndAnotherTakesOverWhenItEnds(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	var log lines
	first, second := newFakeScanner(), newFakeScanner()
	stopFirst := runKnowledgeScan(dir, first, 20*time.Millisecond, 10*time.Millisecond, log.logf)
	waitFor(t, "the first to scan", func() bool { return first.scans.Load() > 0 })
	stopSecond := runKnowledgeScan(dir, second, 20*time.Millisecond, 10*time.Millisecond, log.logf)
	defer stopSecond()
	time.Sleep(100 * time.Millisecond)
	if n := second.scans.Load(); n != 0 {
		t.Fatalf("the second scanned %d times while the first held the lock", n)
	}
	stopFirst()
	waitFor(t, "the second to take over", func() bool { return second.scans.Load() > 0 })
}

func TestAScanErrorIsLoggedAndTheLoopGoesOn(t *testing.T) {
	t.Parallel()
	var log lines
	unavailable := &service.KnowledgeError{Code: service.KnowledgeUnavailable, Message: "the folder is missing"}
	k := newFakeScanner(errors.New("disk on fire"), unavailable, unavailable, unavailable)
	stop := runKnowledgeScan(t.TempDir(), k, 20*time.Millisecond, 10*time.Millisecond, log.logf)
	defer stop()
	waitFor(t, "scans after the errors", func() bool { return k.scans.Load() >= 6 })
	stop()
	if log.count("disk on fire") != 1 {
		t.Fatalf("logged %v", log.got)
	}
	// Unavailable is logged when it starts and when it ends, not on each tick.
	if log.count("the folder is missing") != 1 || log.count("can be scanned again") != 1 {
		t.Fatalf("logged %v", log.got)
	}
}

func TestWithNoKnowledgeBaseTheLoopScansAndLogsNothing(t *testing.T) {
	t.Parallel()
	var log lines
	k := newFakeScanner()
	k.configured.Store(false)
	stop := runKnowledgeScan(t.TempDir(), k, 20*time.Millisecond, 10*time.Millisecond, log.logf)
	time.Sleep(80 * time.Millisecond)
	stop()
	if k.scans.Load() != 0 || len(log.got) != 0 {
		t.Fatalf("%d scans, logged %v", k.scans.Load(), log.got)
	}
}
