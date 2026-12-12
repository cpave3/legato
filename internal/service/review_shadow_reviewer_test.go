package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// The shadow reviewer (LEG-1092): each variant's reviewer runs in its own
// slot, review-shadow-<variant>, on the loop's card, marked shadow, on a
// read-only throwaway checkout at the real pass's pins.

// A shadow reviewer's slot is a valid named slot, one per variant, and is
// never taken for a real pass's reviewer slot (reviewer, reviewer-<n>).
func TestAShadowReviewersSlotIsNoReviewerSlot(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("annotated-scope.", 4)
	slots := map[string]bool{}
	for _, variant := range []string{"annotated", "a.b_c", long, long + "x", "Scoped"} {
		slot := ReviewShadowSlot(variant)
		if !IsShadowReviewerSlot(slot) || IsReviewerSlot(slot) || !slotName.MatchString(slot) || slot == store.SlotMain {
			t.Errorf("variant %q: slot %q (shadow %v, reviewer %v)", variant, slot, IsShadowReviewerSlot(slot), IsReviewerSlot(slot))
		}
		if slots[slot] {
			t.Errorf("variant %q shares slot %q", variant, slot)
		}
		slots[slot] = true
	}
	if got := ReviewShadowSlot("annotated"); got != "review-shadow-annotated" {
		t.Errorf("slot = %q", got)
	}
	for _, slot := range []string{SlotReviewer, "reviewer-2", "", store.SlotMain, "review-shadow-"} {
		if IsShadowReviewerSlot(slot) {
			t.Errorf("%q is taken for a shadow reviewer's slot", slot)
		}
	}
}

// fakeShadowAgents records what a shadow reviewer asks of the agent
// service.
type fakeShadowAgents struct {
	spawns  []string
	options []AgentSpawnOptions
	killed  []string
	saved   *TaskResumeSession
	asked   int
	running map[string]bool
}

func (f *fakeShadowAgents) SpawnAgent(_ context.Context, taskID string, _, _ int, opts ...AgentSpawnOptions) error {
	f.spawns = append(f.spawns, taskID)
	f.options = append(f.options, opts[0])
	if f.running == nil {
		f.running = map[string]bool{}
	}
	f.running[opts[0].Slot] = true
	return nil
}

func (f *fakeShadowAgents) GetAgentSessionInSlot(_ context.Context, taskID, slot string) (*store.AgentSession, error) {
	if !f.running[slot] {
		return nil, store.ErrNotFound
	}
	return &store.AgentSession{TaskID: taskID, Slot: slot, ExecutionID: "ex-" + slot}, nil
}

func (f *fakeShadowAgents) GetTaskResumeSessionInSlot(_ context.Context, _, slot, _ string) (*TaskResumeSession, error) {
	f.asked++
	if f.saved == nil || slot != ReviewShadowSlot("annotated") {
		return nil, store.ErrNotFound
	}
	return f.saved, nil
}

func (f *fakeShadowAgents) KillAgentInSlot(_ context.Context, _, slot string) error {
	f.killed = append(f.killed, slot)
	delete(f.running, slot)
	return nil
}

func shadowPassRun(pass, baseline int) ShadowPassRun {
	return ShadowPassRun{Pass: store.ReviewShadowPass{ID: "rsp-1", Pass: pass, BaselinePass: baseline, VariantName: "annotated"},
		TaskID: "host-1", Card: "card-1", Repo: "acme/widget", Dir: "/clones/widget",
		Settings: ReviewPassSettings{Agent: "claude-code", Model: "opus"}, Prompt: "Review #7."}
}

// A shadow pass's reviewer starts fresh on its prompt, in its variant's
// slot on the loop's card: unattended, read-only, thrown away and marked
// shadow, its tokens counted to no run.
func TestAShadowReviewerStartsMarkedShadowInItsVariantsSlot(t *testing.T) {
	t.Parallel()
	agents := &fakeShadowAgents{saved: &TaskResumeSession{ID: "shadow-conversation"}}
	execution, err := NewShadowReviewer(agents).StartShadowPass(context.Background(), shadowPassRun(1, 0))
	if err != nil {
		t.Fatal(err)
	}
	slot := ReviewShadowSlot("annotated")
	if execution != "ex-"+slot || len(agents.options) != 1 || agents.spawns[0] != "card-1" {
		t.Fatalf("execution %q, spawns %v", execution, agents.spawns)
	}
	o := agents.options[0]
	if o.Slot != slot || o.EvalMark != store.ExecutionEvalShadow || !o.Unattended || !o.ReadOnlyCheckout || !o.ThrowawayCheckout ||
		o.WorkingDir != "/clones/widget" || o.Assignment != "Review #7." || o.AgentKind != "claude-code" || o.Model != "opus" ||
		o.SessionPolicy == "resume" || o.Start != StartReview {
		t.Fatalf("options %+v", o)
	}
	if o.Usage == nil || o.Usage.RunID != "" || o.Usage.Role != store.UsageRoleReviewer || o.Usage.TaskID != "card-1" {
		t.Fatalf("usage %+v; want the reviewer's, on no run", o.Usage)
	}
}

// Pass N+1 of a shadow review that captured pass N resumes the variant's
// pass-N conversation, as the real reviewer does; after a skip (a full
// review, baseline 0) it starts fresh, whatever its slot saved.
func TestAShadowReviewerResumesOnlyAfterAPassItReviewed(t *testing.T) {
	t.Parallel()
	saved := &TaskResumeSession{ID: "shadow-conversation", StorageDir: "/store"}
	agents := &fakeShadowAgents{saved: saved}
	reviewer := NewShadowReviewer(agents)
	if _, err := reviewer.StartShadowPass(context.Background(), shadowPassRun(2, 1)); err != nil {
		t.Fatal(err)
	}
	o := agents.options[0]
	if o.SessionPolicy != "resume" || o.ResumeSessionID != "shadow-conversation" || o.ResumeStorageDir != "/store" ||
		o.Prompt != "Review #7." || o.Assignment != "" || o.EvalMark != store.ExecutionEvalShadow {
		t.Fatalf("pass 2 = %+v; want the pass-1 conversation resumed", o)
	}

	agents = &fakeShadowAgents{saved: saved}
	if _, err := NewShadowReviewer(agents).StartShadowPass(context.Background(), shadowPassRun(3, 0)); err != nil {
		t.Fatal(err)
	}
	if o := agents.options[0]; o.SessionPolicy == "resume" || o.ResumeSessionID != "" || o.Assignment != "Review #7." || agents.asked != 0 {
		t.Fatalf("pass 3 after a skip = %+v (asked %d); want a fresh reviewer", o, agents.asked)
	}
}

// A shadow reviewer left in its slot (one whose pass ended without its
// submission) is stopped before the next starts: the slot holds one.
func TestAShadowReviewerLeftInItsSlotIsStoppedFirst(t *testing.T) {
	t.Parallel()
	slot := ReviewShadowSlot("annotated")
	agents := &fakeShadowAgents{running: map[string]bool{slot: true}}
	if _, err := NewShadowReviewer(agents).StartShadowPass(context.Background(), shadowPassRun(1, 0)); err != nil {
		t.Fatal(err)
	}
	if len(agents.killed) != 1 || agents.killed[0] != slot {
		t.Fatalf("killed %v", agents.killed)
	}
}

// A shadow reviewer whose start leaves no agent in its slot is an error:
// its pass fails start_failed rather than reviewing with no reviewer.
func TestAShadowReviewerThatDidNotStartIsAnError(t *testing.T) {
	t.Parallel()
	agents := &noSessionAgents{}
	if _, err := NewShadowReviewer(agents).StartShadowPass(context.Background(), shadowPassRun(1, 0)); err == nil {
		t.Fatal("a reviewer that never ran was started")
	}
}

type noSessionAgents struct{ fakeShadowAgents }

func (*noSessionAgents) GetAgentSessionInSlot(context.Context, string, string) (*store.AgentSession, error) {
	return nil, errors.New("no session")
}

// A shadow's agent never resumes a conversation, except a shadow reviewer
// in its own slot, which resumes the conversation that slot saved.
func TestOnlyAShadowReviewerResumesAsAShadow(t *testing.T) {
	t.Parallel()
	a := &agentService{sandbox: &SandboxSettings{}}
	resumed := func(slot string) error {
		opts := shadowOptions(t.TempDir())
		opts.Slot, opts.SessionPolicy, opts.ResumeSessionID = slot, "resume", "conversation"
		return (&agentSpawn{a: a, opt: opts}).checkTrial()
	}
	if err := resumed(ReviewShadowSlot("annotated")); err != nil {
		t.Fatalf("a shadow reviewer's resume: %v", err)
	}
	for _, slot := range []string{"", SlotReviewer, "triage"} {
		if err := resumed(slot); err == nil {
			t.Errorf("a shadow in slot %q resumed", slot)
		}
	}
}

// A shadow reviewer runs on the real loop's card but is no thread of its
// work item: its marked execution is linked to no card, while the real
// reviewer beside it is.
func TestAShadowReviewerIsNoThreadOfTheCard(t *testing.T) {
	t.Parallel()
	e := newEvalEnv(t)
	ctx := context.Background()
	e.task(t, "card", "")
	for _, a := range []struct{ slot, execution, mark string }{
		{SlotReviewer, "ex-real", ""},
		{ReviewShadowSlot("annotated"), "ex-shadow", store.ExecutionEvalShadow},
	} {
		id, err := e.db.InsertAgentSessionReturningID(ctx, store.AgentSession{TaskID: "card", Slot: a.slot, TmuxSession: AgentTmuxSession("card", a.slot), Status: "running"})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.db.CreateExecution(ctx, store.Execution{ID: a.execution, Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, TaskID: "card",
			ExecutionTaskID: "card", AgentSessionID: &id, StartedAt: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
		if a.mark != "" {
			if err := e.db.SetExecutionEvalMark(ctx, a.execution, a.mark); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := NewWorkLinks(e.db, nil).Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if link, err := e.db.GetWorkLink(ctx, store.WorkLinkAgent, "ex-real"); err != nil || link == nil || link.TaskID != "card" {
		t.Fatalf("the real reviewer's link = %+v, %v", link, err)
	}
	if link, err := e.db.GetWorkLink(ctx, store.WorkLinkAgent, "ex-shadow"); err == nil && link != nil {
		t.Fatalf("the shadow reviewer is a thread of %+v", link)
	}
}
