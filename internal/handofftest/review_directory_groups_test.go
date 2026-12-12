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
