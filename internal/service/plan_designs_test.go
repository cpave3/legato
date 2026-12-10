package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

const embedPlan = "# Sidebar plan\n\n```design\nname: sidebar\nframes: [phone]\n```\n"

// newPlanDesignFixture is a task with the design sidebar (revision 1:
// desktop and phone) and a plan service and bundle beside it.
func newPlanDesignFixture(t *testing.T) (*store.Store, *PlanService, *DesignService, string) {
	t.Helper()
	s, designs, _ := newDesignFixture(t)
	if _, err := designs.Submit(context.Background(), DesignSubmitInput{TaskID: "task-1", BundleDir: sidebarBundle(t)}); err != nil {
		t.Fatal(err)
	}
	return s, NewPlanService(s, nil, nil), designs, t.TempDir()
}

func writePlan(t *testing.T, bundle, markdown string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(bundle, "plan.md"), []byte(markdown), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPlanRevisionPinsTheDesignItEmbeds(t *testing.T) {
	t.Parallel()
	_, plans, _, bundle := newPlanDesignFixture(t)
	writePlan(t, bundle, embedPlan)
	view, err := plans.Submit(context.Background(), "task-1", "", bundle)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Designs) != 1 {
		t.Fatalf("designs = %+v", view.Designs)
	}
	got := view.Designs[0]
	if got.Name != "sidebar" || got.Title != "Sidebar" || got.Revision != 1 || got.LatestRevision != 1 || got.Missing || got.DesignID == "" {
		t.Fatalf("design = %+v", got)
	}
	// Every frame of the pinned revision, so the page shows those the block
	// names and Open in Designs reaches the rest.
	if len(got.Frames) != 2 || got.Frames[1].ID != "phone" || !strings.HasPrefix(got.Frames[1].URL, "/r/dr-") || got.Frames[1].Width != 390 {
		t.Fatalf("frames = %+v", got.Frames)
	}
}

func TestOlderPlanRevisionShowsTheDesignAsItWasThen(t *testing.T) {
	t.Parallel()
	_, plans, designs, bundle := newPlanDesignFixture(t)
	writePlan(t, bundle, embedPlan)
	first, err := plans.Submit(context.Background(), "task-1", "", bundle)
	if err != nil {
		t.Fatal(err)
	}
	// The design's second revision adds a tablet frame.
	tablet := strings.Replace(twoFrames, `"height": 844}`, `"height": 844},
    {"id": "tablet", "name": "Tablet", "entry": "desktop.html", "width": 820, "height": 1180}`, 1)
	second := writeDesignBundle(t, filepath.Join(t.TempDir(), "sidebar"), map[string]string{
		"design.json": tablet, "desktop.html": "<h1>2</h1>", "phone/index.html": "<h1>2</h1>", "thumbs/desktop.png": designPNGSignature + "2",
	})
	if _, err := designs.Submit(context.Background(), DesignSubmitInput{TaskID: "task-1", BundleDir: second}); err != nil {
		t.Fatal(err)
	}

	// Plan revision 1 still shows design revision 1, and says a newer one is there.
	old, err := plans.PlanAt(context.Background(), first.Plan.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if d := old.Designs[0]; d.Revision != 1 || d.LatestRevision != 2 || len(d.Frames) != 2 {
		t.Fatalf("plan revision 1's design = %+v", d)
	}

	// A plan revision that names the new frame pins design revision 2.
	writePlan(t, bundle, strings.Replace(embedPlan, "[phone]", "[phone, tablet]", 1))
	if _, err := plans.Submit(context.Background(), "task-1", "", bundle); err != nil {
		t.Fatal(err)
	}
	latest, err := plans.PlanAt(context.Background(), first.Plan.ID, 2)
	if err != nil {
		t.Fatal(err)
	}
	if d := latest.Designs[0]; d.Revision != 2 || d.LatestRevision != 2 || len(d.Frames) != 3 {
		t.Fatalf("plan revision 2's design = %+v", d)
	}
	old, err = plans.PlanAt(context.Background(), first.Plan.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if old.Designs[0].Revision != 1 || old.Designs[0].Frames[0].URL == latest.Designs[0].Frames[0].URL {
		t.Fatalf("plan revision 1 moved with the design: %+v", old.Designs[0])
	}
}

func TestSubmitRefusesAnEmbedOfAMissingDesignOrFrame(t *testing.T) {
	t.Parallel()
	cases := map[string]struct{ markdown, want string }{
		"design": {"# P\n\n```design\nname: nav\n```\n", `plan.md:3: design block 1: the task has no design named "nav"`},
		"frame":  {"# P\n\ntext\n\n```design\nname: sidebar\nframes: [phone, watch]\n```\n", `plan.md:5: design block 1: design "sidebar" revision 1 has no frame "watch" (its frames: desktop, phone)`},
	}
	for label, c := range cases {
		t.Run(label, func(t *testing.T) {
			t.Parallel()
			_, plans, _, bundle := newPlanDesignFixture(t)
			writePlan(t, bundle, c.markdown)
			_, err := plans.Submit(context.Background(), "task-1", "embed", bundle)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("error = %v, want %q", err, c.want)
			}
			if _, err := plans.Resolve(context.Background(), "task-1", "embed"); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("plan stored after a refused embed: %v", err)
			}
		})
	}
}

func TestEmbedNamesOnlyTheTasksOwnDesigns(t *testing.T) {
	t.Parallel()
	s, plans, _, bundle := newPlanDesignFixture(t)
	createTask(t, s, "task-2")
	writePlan(t, bundle, embedPlan)
	if _, err := plans.Submit(context.Background(), "task-2", "", bundle); err == nil || !strings.Contains(err.Error(), `no design named "sidebar"`) {
		t.Fatalf("error = %v", err)
	}
}

func TestPlanDesignProblemsChecksWithoutStoring(t *testing.T) {
	t.Parallel()
	s, _, _, _ := newPlanDesignFixture(t)
	problems, err := PlanDesignProblems(context.Background(), s, "task-1", []byte(embedPlan))
	if err != nil || len(problems) != 0 {
		t.Fatalf("problems = %+v, err = %v", problems, err)
	}
	problems, err = PlanDesignProblems(context.Background(), s, "task-1", []byte("```design\nname: nav\n```\n\n```design\nframes: x\n```\n"))
	if err != nil || len(problems) != 2 || problems[0].Line != 1 || problems[1].Line != 5 {
		t.Fatalf("problems = %+v, err = %v", problems, err)
	}
}

func TestWithdrawnDesignStaysNamedInThePlan(t *testing.T) {
	t.Parallel()
	_, plans, designs, bundle := newPlanDesignFixture(t)
	writePlan(t, bundle, embedPlan)
	view, err := plans.Submit(context.Background(), "task-1", "", bundle)
	if err != nil {
		t.Fatal(err)
	}
	if err := designs.Withdraw(context.Background(), view.Designs[0].DesignID); err != nil {
		t.Fatal(err)
	}
	read, err := plans.Plan(context.Background(), view.Plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if d := read.Designs[0]; d.Name != "sidebar" || !d.Missing || d.Revision != 1 || len(d.Frames) != 0 {
		t.Fatalf("design = %+v", d)
	}
}

func TestPublishedPlanPinsItsDesignsToo(t *testing.T) {
	t.Parallel()
	_, plans, _, bundle := newPlanDesignFixture(t)
	path := filepath.Join(bundle, "spec.md")
	if err := os.WriteFile(path, []byte(embedPlan), 0o644); err != nil {
		t.Fatal(err)
	}
	published, err := plans.Publish(context.Background(), PlanPublishInput{TaskID: "task-1", Name: "spec", Path: path, Kind: store.PlanKindSpec, Approval: store.PlanApprovalNone})
	if err != nil {
		t.Fatal(err)
	}
	read, err := plans.Plan(context.Background(), published.View.Plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(read.Designs) != 1 || read.Designs[0].Revision != 1 {
		t.Fatalf("designs = %+v", read.Designs)
	}
}

func TestPlanMarkdownForTerminalNamesEachEmbed(t *testing.T) {
	t.Parallel()
	markdown := "# Plan\n\nBefore.\n\n```design\nname: sidebar\nframes: [phone, tablet]\n```\n\nBetween.\n\n```design\nname: nav\n```\n\nAfter.\n"
	designs := []PlanDesign{
		{Name: "sidebar", DesignID: "dz-1", Title: "Sidebar", Revision: 1, LatestRevision: 2},
		{Name: "nav", DesignID: "dz-2", Revision: 3, Missing: true},
	}
	got := PlanMarkdownForTerminal(markdown, designs, "http://localhost:3080")
	for _, want := range []string{
		"Before.\n\n> Design **sidebar** (Sidebar), revision 1 (revision 2 is newer), frames phone, tablet: http://localhost:3080/designs/dz-1?revision=1\n\nBetween.",
		"> Design **nav**, revision 3: withdrawn since, so its frames no longer show\n\nAfter.",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("got %q\nwant it to contain %q", got, want)
		}
	}
	if strings.Contains(got, "```design") {
		t.Fatalf("a fence is left: %q", got)
	}
	noWeb := PlanMarkdownForTerminal(markdown, designs[:1], "")
	if !strings.Contains(noWeb, "frames phone, tablet: open it on the web UI's Designs page") || !strings.Contains(noWeb, "> Design **nav**: not pinned to this plan revision") {
		t.Fatalf("without a web address: %q", noWeb)
	}
}
