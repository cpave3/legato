package handofftest

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// newGroupedRun is a worker whose acme/widget has a stack of two pull
// requests, #21 changing api/ and #22 changing web/, reviewed under a
// preset with the directory-groups Partition (LEG-1099); its loop has
// started pass 1.
func newGroupedRun(t *testing.T) (reviewRun, string) {
	t.Helper()
	spec := service.LegatoV1ReviewPreset()
	spec.Name = "grouped"
	spec.Stages[service.ReviewPartitionStage] = []service.ReviewModuleChoice{{Module: service.ReviewPartitionDirectoryGroups}}
	preset, err := service.BuiltinReviewModules().Resolve(spec)
	if err != nil {
		t.Fatal(err)
	}
	r := newReviewRun(t, ReviewPassOptions{Presets: func(context.Context, string) (service.ResolvedReviewPreset, error) { return preset, nil }})
	r.worker.Checkout.Stat("sha21", "api/a.go", 10, 1, false)
	r.worker.Checkout.Stat("sha22", "web/b.ts", 12, 2, false)
	r.worker.ReviewGitHub.OpenStackedPR(21, "stack/one", "main", "sha21")
	r.worker.ReviewGitHub.OpenStackedPR(22, "stack/two", "stack/one", "sha22")
	view := r.startLoop(t, map[string]string{"repo": "acme/widget", "pr_number": "22"})
	r.tick()
	return r, view.Run.TaskID
}

// lastSpawnIn is the newest agent started in the card's slot.
func (r reviewRun) lastSpawnIn(t *testing.T, card, slot string) Spawn {
	t.Helper()
	spawns := r.worker.Tmux.Spawned()
	for i := len(spawns) - 1; i >= 0; i-- {
		if spawns[i].Name == "legato-"+card+"_"+slot {
			return spawns[i]
		}
	}
	t.Fatalf("nothing started in %s", slot)
	return Spawn{}
}

// passOneEndsWithChanges saves each part's conversation as its bridge
// would, has both parts submit (part 2 with a blocking finding), then
// pushes #22 at head with files and runs the loop on to pass 2.
func (r reviewRun) passOneEndsWithChanges(t *testing.T, task, head string, files ...string) {
	t.Helper()
	ctx := context.Background()
	card := r.cardOf(t, task)
	for _, slot := range []string{"reviewer-1", "reviewer-2"} {
		session := r.partReviewer(t, task, slot)
		cwd := r.lastSpawnIn(t, card, slot).WorkDir
		if _, err := r.worker.Store.RecordTaskNativeSession(ctx, card, session.ID, session.ExecutionID, "codex", "conversation-"+slot, cwd, ""); err != nil {
			t.Fatal(err)
		}
	}
	r.submitPart(t, task, "reviewer-1", service.ReviewSubmission{Summary: "The API is fine."})
	r.submitPart(t, task, "reviewer-2", service.ReviewSubmission{Summary: "The web drops an error.", Findings: []service.SubmittedFinding{blocking22}})
	r.tick()
	r.tick()
	for _, f := range files {
		r.worker.Checkout.Stat(head, f, 3, 1, false)
	}
	r.worker.ReviewGitHub.Push(22, head)
	r.tick()
	r.worker.Clock.Advance(3 * time.Minute)
	r.tick()
	if loop := r.loopPhase(t, task); loop.Pass != 2 || loop.Phase != service.ReviewPhaseReviewing {
		t.Fatalf("loop = %s pass %d %q", loop.Phase, loop.Pass, loop.Reason)
	}
}

func TestADirectoryGroupedPassBriefsEachPartOnItsDirectory(t *testing.T) {
	t.Parallel()
	r, task := newGroupedRun(t)
	parts, err := r.worker.Store.ReviewPassParts(context.Background(), task, 1)
	if err != nil || len(parts) != 2 {
		t.Fatalf("parts = %+v, %v", parts, err)
	}
	for i, want := range []string{"- `api/a.go`", "- `web/b.ts`"} {
		if !strings.Contains(parts[i].Prompt, "## Your part of this review") || !strings.Contains(parts[i].Prompt, want) ||
			!strings.Contains(parts[i].Prompt, "may still read any file") {
			t.Errorf("part %d's brief lacks its files:\n%s", i+1, parts[i].Prompt)
		}
	}
	m := manifestOf(t, r.passRow(t, task, 1))
	if len(m.Parts) != 2 || fmt.Sprint(m.Parts[0].Key) != "[api]" || fmt.Sprint(m.Parts[1].Key) != "[web]" || m.Parts[0].Resumes != 0 || m.Parts[0].Resumed {
		t.Fatalf("manifest parts = %+v", m.Parts)
	}
}

func TestPassTwoWithTheSameGroupsResumesEachPart(t *testing.T) {
	t.Parallel()
	r, task := newGroupedRun(t)
	r.passOneEndsWithChanges(t, task, "sha22b", "web/b.ts")
	card := r.cardOf(t, task)
	for _, slot := range []string{"reviewer-1", "reviewer-2"} {
		env := strings.Join(r.lastSpawnIn(t, card, slot).Env, "\n")
		if !strings.Contains(env, "LEGATO_RESUME_SESSION_ID=conversation-"+slot) {
			t.Errorf("%s did not resume its conversation; env %s", slot, env)
		}
	}
	m := manifestOf(t, r.passRow(t, task, 2))
	if len(m.Parts) != 2 {
		t.Fatalf("manifest parts = %+v", m.Parts)
	}
	for i, p := range m.Parts {
		if p.Resumes != i+1 || !p.Resumed || p.Slot != fmt.Sprintf("reviewer-%d", i+1) {
			t.Errorf("part %d = %+v", i+1, p)
		}
	}
}

func TestPassTwoWithANewDirectoryStartsOnlyItsPartFresh(t *testing.T) {
	t.Parallel()
	r, task := newGroupedRun(t)
	r.passOneEndsWithChanges(t, task, "sha22b", "web/b.ts", "cli/main.go")
	card := r.cardOf(t, task)
	m := manifestOf(t, r.passRow(t, task, 2))
	if len(m.Parts) != 3 {
		t.Fatalf("manifest parts = %+v", m.Parts)
	}
	want := []struct {
		key, slot string
		resumes   int
	}{{"[api]", "reviewer-1", 1}, {"[cli]", "reviewer-3", 0}, {"[web]", "reviewer-2", 2}}
	for i, w := range want {
		p := m.Parts[i]
		if fmt.Sprint(p.Key) != w.key || p.Slot != w.slot || p.Resumes != w.resumes || p.Resumed != (w.resumes > 0) {
			t.Errorf("part %d = %+v, want %+v", i+1, p, w)
		}
	}
	fresh := r.lastSpawnIn(t, card, "reviewer-3")
	if env := strings.Join(fresh.Env, "\n"); strings.Contains(env, "LEGATO_RESUME_SESSION_ID") {
		t.Errorf("the new directory's part resumed a conversation; env %s", env)
	}
	if !strings.Contains(briefOf(t, fresh), "- `cli/main.go`") {
		t.Errorf("the new part's brief lacks its file:\n%s", briefOf(t, fresh))
	}
	if env := strings.Join(r.lastSpawnIn(t, card, "reviewer-2").Env, "\n"); !strings.Contains(env, "LEGATO_RESUME_SESSION_ID=conversation-reviewer-2") {
		t.Errorf("web/'s part did not resume; env %s", env)
	}
}

func (r reviewRun) passRow(t *testing.T, task string, n int) store.HandoffReviewPass {
	t.Helper()
	pass, err := r.worker.Store.GetHandoffReviewPass(context.Background(), task, n)
	if err != nil || pass == nil {
		t.Fatalf("pass %d = %+v, %v", n, pass, err)
	}
	return *pass
}

// partSlotOf is the slot of the part of pass n whose group key is key.
func (r reviewRun) partSlotOf(t *testing.T, task string, n int, key string) string {
	t.Helper()
	for _, p := range manifestOf(t, r.passRow(t, task, n)).Parts {
		if fmt.Sprint(p.Key) == key {
			return p.Slot
		}
	}
	t.Fatalf("pass %d has no part %s", n, key)
	return ""
}

// A pass whose baseline is not the pass before it (here pass 2 was
// discarded, so pass 1 stays the baseline) never resumes a conversation
// that a part of another group left in the slot since: web/'s part
// resumes its own pass-1 conversation, not the cli/ reviewer's.
func TestAPartNeverResumesAnotherGroupsConversation(t *testing.T) {
	t.Parallel()
	r, task := newGroupedRun(t)
	ctx := context.Background()
	card := r.cardOf(t, task)
	r.passOneEndsWithChanges(t, task, "sha22b", "cli/main.go")
	cliSlot := r.partSlotOf(t, task, 2, "[cli]")
	cli := r.partReviewer(t, task, cliSlot)
	if _, err := r.worker.Store.RecordTaskNativeSession(ctx, card, cli.ID, cli.ExecutionID, "codex", "conversation-cli", r.lastSpawnIn(t, card, cliSlot).WorkDir, ""); err != nil {
		t.Fatal(err)
	}

	// #22 moves before pass 2 is posted: it is discarded and pinned again
	// at the new head, with web/ back, against pass 1 still.
	r.worker.Checkout.Stat("sha22c", "cli/main.go", 3, 1, false)
	r.worker.Checkout.Stat("sha22c", "web/b.ts", 3, 1, false)
	r.worker.ReviewGitHub.Push(22, "sha22c")
	r.submitPart(t, task, r.partSlotOf(t, task, 2, "[api]"), service.ReviewSubmission{Summary: "Fine."})
	ruling := service.SubmittedRuling{Finding: r.findings(t, task)[0].ID, Status: "resolved", Reason: "handled"}
	r.submitPart(t, task, cliSlot, service.ReviewSubmission{Summary: "Fine.", Rulings: []service.SubmittedRuling{ruling}})
	r.tick()
	r.tick()
	m := manifestOf(t, r.passRow(t, task, 2))
	if len(m.Parts) != 3 {
		t.Fatalf("pass 2 was not pinned again with web/: %+v", m.Parts)
	}
	webSlot := r.partSlotOf(t, task, 2, "[web]")
	env := strings.Join(r.lastSpawnIn(t, card, webSlot).Env, "\n")
	if strings.Contains(env, "conversation-cli") {
		t.Fatalf("web/'s part resumed the cli/ reviewer's conversation; env %s", env)
	}
	if !strings.Contains(env, "LEGATO_RESUME_SESSION_ID=conversation-reviewer-2") {
		t.Errorf("web/'s part did not resume its own pass-1 conversation; env %s", env)
	}
}

// A resumed part whose reviewer dies is briefed again, fresh; its manifest
// still says it resumed, with the new reviewer's execution.
func TestARebriefKeepsTheRecordThatAPartResumed(t *testing.T) {
	t.Parallel()
	r, task := newGroupedRun(t)
	r.passOneEndsWithChanges(t, task, "sha22b", "web/b.ts")
	_ = r.worker.Tmux.Kill("legato-" + r.cardOf(t, task) + "_reviewer-1")
	r.tick()
	again := r.partReviewer(t, task, "reviewer-1")
	p := manifestOf(t, r.passRow(t, task, 2)).Parts[0]
	if p.Execution != again.ExecutionID || p.Resumes != 1 || !p.Resumed {
		t.Fatalf("part 1 after its re-brief = %+v (reviewer %s)", p, again.ExecutionID)
	}
}
