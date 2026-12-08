package acpbridge

import (
	"context"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// gate is a StopGate a test scripts: each call takes the next decision, or
// waits for release when the test holds it.
type gate struct {
	mu        sync.Mutex
	stops     []Stop
	decisions []StopDecision
	hold      chan StopDecision
	started   chan struct{}
	cancelled chan struct{}
}

func newGate(decisions ...StopDecision) *gate {
	return &gate{decisions: decisions, started: make(chan struct{}, 16), cancelled: make(chan struct{}, 16)}
}

func (g *gate) holding() *gate {
	g.hold = make(chan StopDecision)
	return g
}

func (g *gate) run(ctx context.Context, stop Stop) StopDecision {
	g.mu.Lock()
	g.stops = append(g.stops, stop)
	var decision StopDecision
	if len(g.decisions) > 0 {
		decision, g.decisions = g.decisions[0], g.decisions[1:]
	}
	hold := g.hold
	g.mu.Unlock()
	g.started <- struct{}{}
	if hold == nil {
		return decision
	}
	select {
	case decision = <-hold:
		return decision
	case <-ctx.Done():
		g.cancelled <- struct{}{}
		return StopDecision{Block: true, Reason: "[legato hook late] ignored"}
	}
}

func (g *gate) calls() []Stop {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]Stop(nil), g.stops...)
}

func (g *gate) waitStarted(t *testing.T) {
	t.Helper()
	select {
	case <-g.started:
	case <-time.After(3 * time.Second):
		t.Fatal("the stop gate was never asked")
	}
}

func (h *harness) count(kind string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for _, event := range h.events {
		if event["type"] == kind {
			n++
		}
	}
	return n
}

func TestAPassingStopGateEndsTheTurnOnceItAnswers(t *testing.T) {
	t.Parallel()
	g := newGate(StopDecision{}).holding()
	h := newHarness(t, func(o *Options) { o.StopGate = g.run })
	h.agent.holdPrompts()
	h.start()
	h.bridge.Send("do it")
	id := h.agent.turn()
	h.agent.update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": text("Done.")})
	h.event("assistant_text_delta", nil)
	h.agent.endTurn(id, "end_turn")
	g.waitStarted(t)

	h.mu.Lock()
	activities := append([]string(nil), h.activities...)
	h.mu.Unlock()
	if !reflect.DeepEqual(activities, []string{ActivityWorking}) {
		t.Errorf("activities while the gate runs = %v, want working only", activities)
	}
	if n := h.count("run_finished"); n != 0 {
		t.Errorf("run_finished before the gate answered: %d", n)
	}
	if snap := h.snapshot(); snap.Status == "idle" {
		t.Error("the session is idle while its stop gate runs")
	}

	g.hold <- StopDecision{}
	h.event("run_finished", func(e map[string]any) bool { return e["reason"] == "stop" })
	h.waitFor("idle", func() bool { return h.lastActivity() == ActivityIdle })
	want := []Stop{{SessionID: "sess-1", CWD: "/work", Seq: 1, LastAssistantMessage: "Done."}}
	if got := g.calls(); !reflect.DeepEqual(got, want) {
		t.Errorf("stops = %+v, want %+v", got, want)
	}
	if n := h.agent.count("session/prompt"); n != 1 {
		t.Errorf("prompts = %d, want 1", n)
	}
}

func TestABlockingStopGateSendsItsReasonAndTheTurnGoesOn(t *testing.T) {
	t.Parallel()
	reason := "[legato hook codeeval] fix the lint"
	g := newGate(StopDecision{Block: true, Reason: reason}, StopDecision{})
	h := newHarness(t, func(o *Options) { o.StopGate = g.run })
	h.agent.holdPrompts()
	h.start()
	h.bridge.Send("do it")
	h.agent.endTurn(h.agent.turn(), "end_turn")
	second := h.agent.turn()
	if got := promptTexts(h.agent.called("session/prompt").Params); !reflect.DeepEqual(got, []string{reason}) {
		t.Errorf("continuation prompt = %v", got)
	}
	h.event("user_message", func(e map[string]any) bool { return e["content"] == reason })
	h.agent.endTurn(second, "end_turn")
	h.event("run_finished", nil)
	h.waitFor("idle", func() bool { return h.lastActivity() == ActivityIdle })

	if n := h.count("session_started"); n != 1 {
		t.Errorf("session_started = %d, want 1 (one turn)", n)
	}
	if n := h.count("run_finished"); n != 1 {
		t.Errorf("run_finished = %d, want 1", n)
	}
	stops := g.calls()
	if len(stops) != 2 || stops[0].ContinuationActive || stops[0].Seq != 1 || !stops[1].ContinuationActive || stops[1].Seq != 2 {
		t.Errorf("stops = %+v", stops)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !reflect.DeepEqual(h.activities, []string{ActivityWorking, ActivityIdle}) {
		t.Errorf("activities = %v", h.activities)
	}
	if len(h.operator) != 1 {
		t.Errorf("a hook's reason is not the operator's turn: %v", h.operator)
	}
}

func TestTheStopGateIsNotAskedAboutATurnThatDidNotEndCleanly(t *testing.T) {
	t.Parallel()
	for _, stopReason := range []string{"cancelled", "max_tokens", "refusal"} {
		t.Run(stopReason, func(t *testing.T) {
			t.Parallel()
			g := newGate()
			h := newHarness(t, func(o *Options) { o.StopGate = g.run })
			h.agent.holdPrompts()
			h.start()
			h.bridge.Send("go")
			h.agent.endTurn(h.agent.turn(), stopReason)
			h.event("run_finished", nil)
			if len(g.calls()) != 0 {
				t.Errorf("the gate was asked about a %s turn", stopReason)
			}
		})
	}
	t.Run("rpc error", func(t *testing.T) {
		t.Parallel()
		g := newGate()
		h := newHarness(t, func(o *Options) { o.StopGate = g.run })
		h.agent.on("session/prompt", func(map[string]any) (any, *RPCError) { return nil, &RPCError{Code: -32603, Message: "boom"} })
		h.start()
		h.bridge.Send("go")
		h.event("run_finished", nil)
		if len(g.calls()) != 0 {
			t.Error("the gate was asked about a failed turn")
		}
	})
}

func TestACompactionTurnIsNotGated(t *testing.T) {
	t.Parallel()
	g := newGate()
	h := newHarness(t, func(o *Options) {
		o.StopGate = g.run
		o.Profile.CompactCommand = "/compact"
	})
	h.start()
	h.bridge.Send("hello")
	h.event("run_finished", nil)
	g.waitStarted(t)
	if resp := h.post("/compact", map[string]any{}); resp.StatusCode != 202 {
		t.Fatalf("compact = %d", resp.StatusCode)
	}
	h.event("compaction_finished", nil)
	if n := len(g.calls()); n != 1 {
		t.Errorf("gate calls = %d, want 1 (not the compaction)", n)
	}
}

func TestAnInterruptDuringTheStopGateCancelsItAndEndsTheTurn(t *testing.T) {
	t.Parallel()
	g := newGate().holding()
	h := newHarness(t, func(o *Options) { o.StopGate = g.run })
	h.agent.holdPrompts()
	h.start()
	h.bridge.Send("go")
	h.agent.endTurn(h.agent.turn(), "end_turn")
	g.waitStarted(t)
	if err := h.bridge.Interrupt(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-g.cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("the gate's context was not cancelled")
	}
	h.event("run_finished", func(e map[string]any) bool { return e["reason"] == "interrupted" })
	h.waitFor("ended", func() bool { return len(h.ended) == 1 && h.ended[0] == "interrupted" })
	if n := h.agent.count("session/prompt"); n != 1 {
		t.Errorf("prompts = %d: an interrupted gate sends no continuation", n)
	}
	if n := h.agent.count("session/cancel"); n != 0 {
		t.Errorf("session/cancel sent with no prompt running: %d", n)
	}
}

func TestAMessageSentDuringAPassingGateStartsTheNextTurn(t *testing.T) {
	t.Parallel()
	g := newGate().holding()
	var turns atomic.Int32
	h := newHarness(t, func(o *Options) {
		o.StopGate = g.run
		o.Profile.SteerWhileBusy = true
		o.OnTurnStart = func() { turns.Add(1) }
	})
	h.agent.holdPrompts()
	h.start()
	h.bridge.Send("go")
	h.agent.endTurn(h.agent.turn(), "end_turn")
	g.waitStarted(t)
	h.bridge.Send("and then this")
	if n := h.agent.count("session/prompt"); n != 1 {
		t.Fatalf("a message during the gate was sent at once: %d prompts", n)
	}
	g.hold <- StopDecision{}
	next := h.agent.turn()
	if got := promptTexts(h.agent.called("session/prompt").Params); !reflect.DeepEqual(got, []string{"and then this"}) {
		t.Errorf("next prompt = %v", got)
	}
	h.agent.endTurn(next, "cancelled")
	h.waitFor("two runs", func() bool { return len(h.ended) == 1 })
	if n := h.count("session_started"); n != 2 {
		t.Errorf("session_started = %d, want 2", n)
	}
	if turns.Load() != 2 {
		t.Errorf("OnTurnStart = %d, want 2", turns.Load())
	}
}

func TestAMessageSentDuringABlockingGateGoesWithTheReason(t *testing.T) {
	t.Parallel()
	g := newGate().holding()
	var turns atomic.Int32
	h := newHarness(t, func(o *Options) {
		o.StopGate = g.run
		o.OnTurnStart = func() { turns.Add(1) }
	})
	h.agent.holdPrompts()
	h.start()
	h.bridge.Send("go")
	h.agent.endTurn(h.agent.turn(), "end_turn")
	g.waitStarted(t)
	h.bridge.Send("also this")
	g.hold <- StopDecision{Block: true, Reason: "[legato hook gate] no"}
	h.agent.turn()
	want := []string{"[legato hook gate] no", "also this"}
	if got := promptTexts(h.agent.called("session/prompt").Params); !reflect.DeepEqual(got, want) {
		t.Errorf("continuation = %v, want %v", got, want)
	}
	if turns.Load() != 1 {
		t.Errorf("OnTurnStart = %d: a continuation is the same turn", turns.Load())
	}
}

func TestOnSessionOpenRunsBeforeTheFirstPromptAndItsContextLeadsIt(t *testing.T) {
	t.Parallel()
	var opened []bool
	h := newHarness(t, func(o *Options) {
		o.Prompt = "Brief."
		o.OnSessionOpen = func(_ context.Context, open Opened) string {
			if open.SessionID != "sess-1" || open.CWD != "/work" {
				t.Errorf("opened = %+v", open)
			}
			opened = append(opened, open.Resumed)
			return "From a hook."
		}
	})
	h.start()
	if got := promptTexts(h.agent.called("session/prompt").Params); !reflect.DeepEqual(got, []string{"From a hook.", "Brief."}) {
		t.Errorf("first prompt = %v", got)
	}
	if !reflect.DeepEqual(opened, []bool{false}) {
		t.Errorf("OnSessionOpen = %v", opened)
	}
}

func TestOnSessionOpenIsToldOfAResumedSession(t *testing.T) {
	t.Parallel()
	var opened []bool
	h := newHarness(t, func(o *Options) {
		o.ResumeSessionID = "sess-1"
		o.OnSessionOpen = func(_ context.Context, open Opened) string {
			opened = append(opened, open.Resumed)
			return ""
		}
	})
	h.agent.on("session/load", func(map[string]any) (any, *RPCError) { return map[string]any{}, nil })
	h.start()
	if !reflect.DeepEqual(opened, []bool{true}) {
		t.Errorf("OnSessionOpen = %v", opened)
	}
}
