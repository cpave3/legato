package toolclock

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 11, 30, 5, 0, 0, 0, time.UTC)

// fixture is a clock whose later reports wait for run.
type fixture struct {
	clock   *Clock
	reports []Report
	later   []func()
}

func newFixture() *fixture {
	f := &fixture{}
	f.clock = New(30*time.Second, func(r Report) { f.reports = append(f.reports, r) })
	f.clock.after = func(_ time.Duration, fn func()) { f.later = append(f.later, fn) }
	return f
}

func (f *fixture) run() {
	later := f.later
	f.later = nil
	for _, fn := range later {
		fn()
	}
}

// Calls are reported at most once in 30 seconds, and what the last of them
// came to always is.
func TestCallsAreReportedAtMostOncePerInterval(t *testing.T) {
	t.Parallel()
	f := newFixture()
	f.clock.Start("a", t0)
	f.clock.End("a", t0.Add(time.Second))
	f.clock.Start("b", t0.Add(2*time.Second))
	if len(f.reports) != 1 || !f.reports[0].At.Equal(t0) || !f.reports[0].Since.Equal(t0) {
		t.Fatalf("reports %+v, want the first call at once and no other", f.reports)
	}
	if len(f.later) != 1 {
		t.Fatalf("%d later reports, want one", len(f.later))
	}
	f.run()
	if len(f.reports) != 2 || !f.reports[1].At.Equal(t0.Add(2*time.Second)) || !f.reports[1].Since.Equal(t0.Add(2*time.Second)) {
		t.Fatalf("reports %+v, want b, which runs", f.reports)
	}
}

// The newest call that runs says since when; with none left there is none.
func TestTheNewestRunningCallIsSinceWhen(t *testing.T) {
	t.Parallel()
	f := newFixture()
	f.clock.Start("long", t0)
	f.clock.Start("short", t0.Add(time.Minute))
	f.clock.End("short", t0.Add(2*time.Minute))
	last := f.reports[len(f.reports)-1]
	if !last.Since.Equal(t0) || !last.At.Equal(t0.Add(2*time.Minute)) {
		t.Fatalf("%+v, want the long call's start", last)
	}
	f.clock.Reset(t0.Add(3 * time.Minute))
	if last = f.reports[len(f.reports)-1]; !last.Since.IsZero() {
		t.Fatalf("%+v after the turn ended, want none", last)
	}
}
