// Package toolclock says when an agent last called a tool, and since when a
// call runs: what a native bridge tells Legato's progress clock. It reports at
// most once in an interval, and always what the last call came to.
package toolclock

import (
	"sync"
	"time"
)

// Report is when a tool was last called, or a call ended, and since when the
// newest call that runs does, zero for none.
type Report struct {
	At    time.Time
	Since time.Time
}

// Clock follows the tool calls of one agent.
type Clock struct {
	every  time.Duration
	report func(Report)
	after  func(time.Duration, func())

	mu      sync.Mutex
	calls   map[string]time.Time
	last    time.Time
	sent    time.Time
	pending bool
}

// Every is how often a bridge reports its agent's tool calls, at most.
const Every = 30 * time.Second

// New is a clock that gives report at most one report in every, nil for no
// report: a nil clock follows nothing. report may be
// called from another goroutine, never from two at once for one clock's lock
// is held meanwhile: it must not call the clock, nor block.
func New(every time.Duration, report func(Report)) *Clock {
	if report == nil {
		return nil
	}
	return &Clock{every: every, report: report, calls: map[string]time.Time{}, after: func(d time.Duration, fn func()) { time.AfterFunc(d, fn) }}
}

// Start is a tool call that began.
func (c *Clock) Start(id string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls[id] = now
	c.called(now)
}

// End is one that ended.
func (c *Clock) End(id string, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, runs := c.calls[id]; runs {
		delete(c.calls, id)
		c.called(now)
	}
}

// Reset ends every call that still runs: the turn is over.
func (c *Clock) Reset(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.calls) > 0 {
		clear(c.calls)
		c.called(now)
	}
}

func (c *Clock) called(now time.Time) {
	c.last = now
	if c.pending {
		return
	}
	if wait := c.every - now.Sub(c.sent); !c.sent.IsZero() && wait > 0 {
		c.pending = true
		c.after(wait, func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.pending, c.sent = false, c.sent.Add(c.every)
			c.send()
		})
		return
	}
	c.sent = now
	c.send()
}

func (c *Clock) send() {
	r := Report{At: c.last}
	for _, since := range c.calls {
		if since.After(r.Since) {
			r.Since = since
		}
	}
	c.report(r)
}

// Follow tells a clock of the tool calls among a bridge's native events, and
// gives the events back.
func Follow[E ~map[string]any](c *Clock, events []E, now time.Time) []E {
	if c == nil {
		return events
	}
	for _, event := range events {
		id, _ := event["callId"].(string)
		switch event["type"] {
		case "tool_call_start":
			c.Start(id, now)
		case "tool_call_result", "tool_call_error":
			c.End(id, now)
		case "run_finished":
			c.Reset(now)
		}
	}
	return events
}
