package review

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	gitpkg "github.com/cpave3/legato/internal/engine/git"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/storetest"
	"github.com/cpave3/legato/internal/tui/hotkey"
)

func newFixture(t *testing.T) (*service.ReviewService, *store.Store) {
	t.Helper()
	s, err := storetest.Open(t, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })

	repo := t.TempDir()
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git("init", "-b", "main")
	git("config", "user.email", "t@example.com")
	git("config", "user.name", "T")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-m", "initial")
	git("checkout", "-b", "feature")

	ctx := context.Background()
	if err := s.CreateTask(ctx, store.Task{ID: "task-1", Title: "Review me", Status: "Doing",
		CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTaskWorktree(ctx, "task-1", &store.TaskWorktree{
		PrimaryDir: repo, Path: repo, Branch: "feature", BaseBranch: "main"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "-A")
	git("commit", "-m", "add a\n\nbecause reasons")

	svc := service.NewReviewService(s, nil, nil)
	tour, err := svc.EnsureReviewTour(ctx, "task-1", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Ready(ctx, tour.ID, "done"); err != nil {
		t.Fatal(err)
	}
	return svc, s
}

func key(s string) tea.KeyMsg {
	if len(s) == 1 {
		return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
	}
	switch s {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "space":
		return tea.KeyMsg{Type: tea.KeySpace}
	}
	panic("unknown key " + s)
}

// drive runs a cmd (possibly a batch) and feeds every produced message back
// into the model, returning the settled model.
func drive(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	if cmd == nil {
		return m
	}
	msg := cmd()
	if msg == nil {
		return m
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			m = drive(t, m, c)
		}
		return m
	}
	var next tea.Cmd
	m, next = m.Update(msg)
	return drive(t, m, next)
}

func TestQueueLoadsAndOpensTour(t *testing.T) {
	svc, _ := newFixture(t)
	m := New(svc)
	m.SetSize(120, 40)

	m = drive(t, m, m.Init())
	if len(m.queue) != 1 || m.queue[0].TaskID != "task-1" {
		t.Fatalf("queue = %+v", m.queue)
	}
	if m.mode != modeQueue {
		t.Fatalf("mode = %v, want queue", m.mode)
	}

	var cmd tea.Cmd
	m, cmd = m.Update(key("enter"))
	m = drive(t, m, cmd)
	if m.mode != modeTour {
		t.Fatalf("mode = %v, want tour", m.mode)
	}
	if m.view == nil || len(m.view.Steps) != 1 {
		t.Fatalf("view = %+v", m.view)
	}
	// The focused step's diff loads automatically.
	if len(m.diff) != 1 || m.diff[0].NewPath != "a.go" {
		t.Fatalf("diff = %+v", m.diff)
	}
}

func TestQueueDeleteRequiresConfirmation(t *testing.T) {
	svc, s := newFixture(t)
	m := New(svc)
	m.SetSize(120, 40)
	m = drive(t, m, m.Init())

	m, cmd := m.Update(key("x"))
	if cmd != nil {
		t.Fatal("first x must not delete the review")
	}
	if !strings.Contains(m.View(), "Delete review for rt-task-1?") {
		t.Fatalf("delete confirmation prompt missing:\n%s", m.View())
	}
	if _, err := s.GetReviewTour(context.Background(), "rt-task-1"); err != nil {
		t.Fatalf("first x deleted review: %v", err)
	}

	m, cmd = m.Update(key("y"))
	m = drive(t, m, cmd)
	if len(m.queue) != 0 {
		t.Fatalf("queue after delete = %+v, want empty", m.queue)
	}
	if !strings.Contains(m.View(), "review deleted") {
		t.Fatalf("delete info missing:\n%s", m.View())
	}
	if _, err := s.GetReviewTour(context.Background(), "rt-task-1"); err == nil {
		t.Fatal("y should delete the review")
	}
}

func TestTourDeleteCanBeCancelledThenConfirmed(t *testing.T) {
	svc, s := newFixture(t)
	m := New(svc)
	m.SetSize(120, 40)
	m = drive(t, m, m.Init())
	m, cmd := m.Update(key("enter"))
	m = drive(t, m, cmd)

	m, _ = m.Update(key("x"))
	m, _ = m.Update(key("n"))
	if m.mode != modeTour || strings.Contains(m.View(), "Delete review for") {
		t.Fatalf("n should cancel and keep the tour open:\n%s", m.View())
	}
	if _, err := s.GetReviewTour(context.Background(), "rt-task-1"); err != nil {
		t.Fatalf("cancel deleted review: %v", err)
	}

	m, _ = m.Update(key("x"))
	m, cmd = m.Update(key("y"))
	m = drive(t, m, cmd)
	if m.mode != modeQueue || len(m.queue) != 0 {
		t.Fatalf("confirmed tour delete should return to empty queue: mode=%v queue=%+v", m.mode, m.queue)
	}
}

func TestTourToggleReviewedAndComplete(t *testing.T) {
	svc, s := newFixture(t)
	m := New(svc)
	m.SetSize(120, 40)
	m = drive(t, m, m.Init())
	var cmd tea.Cmd
	m, cmd = m.Update(key("enter"))
	m = drive(t, m, cmd)

	// Space toggles reviewed on the focused step.
	m, cmd = m.Update(key("space"))
	m = drive(t, m, cmd)
	steps, _ := s.ListReviewSteps(context.Background(), "rt-task-1")
	if steps[0].ReviewedAt == nil {
		t.Fatal("space should mark the step reviewed")
	}

	// c completes the review.
	m, cmd = m.Update(key("c"))
	m = drive(t, m, cmd)
	tour, _ := s.GetReviewTour(context.Background(), "rt-task-1")
	if tour.Status != "reviewed" {
		t.Fatalf("tour status = %q, want reviewed", tour.Status)
	}
}

func TestTourQuestionInput(t *testing.T) {
	svc, s := newFixture(t)
	m := New(svc)
	m.SetSize(120, 40)
	m = drive(t, m, m.Init())
	var cmd tea.Cmd
	m, cmd = m.Update(key("enter"))
	m = drive(t, m, cmd)

	// 'a' opens the question input; typed text accumulates; enter submits.
	m, _ = m.Update(key("a"))
	if !m.asking {
		t.Fatal("a should open the question input")
	}
	for _, r := range "why?" {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	// While typing, j/k must edit text, not navigate steps.
	if m.input != "why?" {
		t.Fatalf("input = %q", m.input)
	}
	m, cmd = m.Update(key("enter"))
	m = drive(t, m, cmd)
	if m.asking {
		t.Fatal("enter should close the question input")
	}
	msgs, _ := s.ListReviewMessages(context.Background(), "rt-task-1")
	if len(msgs) != 1 || msgs[0].Body != "why?" {
		t.Fatalf("transcript = %+v", msgs)
	}
}

func TestTourEscReturnsToQueueThenBoard(t *testing.T) {
	svc, _ := newFixture(t)
	m := New(svc)
	m.SetSize(120, 40)
	m = drive(t, m, m.Init())
	var cmd tea.Cmd
	m, cmd = m.Update(key("enter"))
	m = drive(t, m, cmd)

	m, cmd = m.Update(key("esc"))
	m = drive(t, m, cmd)
	if m.mode != modeQueue {
		t.Fatalf("esc from tour should return to queue, mode = %v", m.mode)
	}

	m, cmd = m.Update(key("esc"))
	if cmd == nil {
		t.Fatal("esc from queue should emit ReturnToBoardMsg")
	}
	if _, ok := cmd().(ReturnToBoardMsg); !ok {
		t.Fatal("expected ReturnToBoardMsg")
	}
	_ = m
}

func TestRenderDiffPlacesMatchedHunkNoteImmediatelyBeforeHunk(t *testing.T) {
	files := []gitpkg.FileDiff{{
		NewPath: "a.go",
		Status:  gitpkg.FileModified,
		Hunks: []gitpkg.Hunk{{
			Header: "@@ -1 +1 @@",
			Anchor: "anchor-1",
			Lines:  []gitpkg.Line{{Kind: gitpkg.LineAdded, Text: "new line"}},
		}},
	}}
	notes := []store.ReviewHunkNote{{
		StepID: "step-1", FilePath: "a.go", HunkAnchor: "anchor-1", Body: "Check this edge case.",
	}}

	out, unmatched := renderDiff(files, notes, 80)
	fileAt := strings.Index(out, "── a.go")
	noteAt := strings.Index(out, "Check this edge case.")
	hunkAt := strings.Index(out, "@@ -1 +1 @@")
	if fileAt < 0 || noteAt < fileAt || hunkAt < noteAt {
		t.Fatalf("matched note should render immediately before its hunk:\n%s", out)
	}
	if len(unmatched) != 0 {
		t.Fatalf("unmatched = %+v, want none", unmatched)
	}
}

func TestRenderDiffPlacesLineRangeNoteBeforeFirstLineAndMarksRange(t *testing.T) {
	start, end := 1, 2
	files := []gitpkg.FileDiff{{NewPath: "a.go", Status: gitpkg.FileModified, Hunks: []gitpkg.Hunk{{
		Header: "@@ -1,2 +1,2 @@", Anchor: "anchor-1", Lines: []gitpkg.Line{
			{Kind: gitpkg.LineAdded, Text: "first"}, {Kind: gitpkg.LineAdded, Text: "second"},
		},
	}}}}
	notes := []store.ReviewHunkNote{{
		ID: "note-1", StepID: "step-1", FilePath: "a.go", HunkAnchor: "anchor-1",
		LineStart: &start, LineEnd: &end, Body: "These lines move together.",
	}}

	out, unmatched := renderDiff(files, notes, 80)
	noteAt := strings.Index(out, "These lines move together.")
	firstAt := strings.Index(out, "+first")
	if noteAt < 0 || firstAt < noteAt || !strings.Contains(out, "Lines 1-2") {
		t.Fatalf("line note should render before its range:\n%s", out)
	}
	if len(unmatched) != 0 {
		t.Fatalf("unmatched = %+v, want none", unmatched)
	}
}

func TestViewportRendersUnmatchedNotesForSelectedStepWhenDiffIsEmpty(t *testing.T) {
	m := New(nil)
	m.SetSize(120, 40)
	m.mode = modeTour
	m.view = &service.ReviewTourView{
		Steps: []store.ReviewStep{{ID: "selected", Title: "Selected step"}},
		HunkNotes: []store.ReviewHunkNote{
			{StepID: "selected", FilePath: "gone.go", HunkAnchor: "old", Body: "Still needs attention."},
			{StepID: "other", FilePath: "other.go", HunkAnchor: "other", Body: "Wrong step note."},
		},
	}

	m.refreshViewport()
	out := m.viewport.View()
	if !strings.Contains(out, "UNMATCHED HUNK NOTES") || !strings.Contains(out, "Still needs attention.") {
		t.Fatalf("selected step's unmatched note should be visible:\n%s", out)
	}
	if strings.Contains(out, "Wrong step note.") {
		t.Fatalf("note from another step should not render:\n%s", out)
	}
}

func TestTourLayoutKeepsSelectedStepVisibleWithLongThread(t *testing.T) {
	m := New(nil)
	m.SetSize(90, 24)
	m.mode = modeTour
	m.stepIdx = 7
	steps := make([]store.ReviewStep, 8)
	for i := range steps {
		steps[i] = store.ReviewStep{ID: fmt.Sprintf("step-%d", i), Title: fmt.Sprintf("Review step %d", i), Risk: "high"}
	}
	messages := make([]store.ReviewMessage, 10)
	for i := range messages {
		messages[i] = store.ReviewMessage{StepID: "step-7", Kind: "answer", Body: strings.Repeat("thread text ", 8)}
	}
	m.view = &service.ReviewTourView{Steps: steps, Messages: messages}
	m.refreshViewport()

	out := m.View()
	if lipgloss.Height(out) > 24 {
		t.Fatalf("tour height = %d, want <= 24:\n%s", lipgloss.Height(out), out)
	}
	if !strings.Contains(out, "Review step 7") {
		t.Fatalf("selected step was clipped by thread:\n%s", out)
	}
}

func TestStepCardsKeepRiskVisibleForLongTitles(t *testing.T) {
	m := New(nil)
	m.SetSize(80, 24)
	m.mode = modeTour
	m.view = &service.ReviewTourView{Steps: []store.ReviewStep{{
		ID: "step-1", Title: strings.Repeat("A very long review title ", 8), Risk: "high",
	}}}
	m.refreshViewport()

	out := m.View()
	if !strings.Contains(out, "!high") {
		t.Fatalf("risk indicator missing from long-title card:\n%s", out)
	}
	if !strings.Contains(out, "A very long review") {
		t.Fatalf("step card missing title:\n%s", out)
	}
}

func TestQuestionInputAcceptsPrintableShortcutKeys(t *testing.T) {
	m := New(nil)
	m.mode = modeTour
	m.asking = true
	for _, r := range "x?" {
		m, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if m.input != "x?" {
		t.Fatalf("input = %q, want printable shortcut keys", m.input)
	}
	if m.confirmingDelete {
		t.Fatal("x in question input must not initiate delete")
	}
}

func TestViewRendersWithoutPanic(t *testing.T) {
	svc, _ := newFixture(t)
	m := New(svc)
	m.SetSize(120, 40)
	m = drive(t, m, m.Init())
	if !strings.Contains(m.View(), "task-1") && !strings.Contains(m.View(), "Review me") {
		t.Fatalf("queue view missing task:\n%s", m.View())
	}
	var cmd tea.Cmd
	m, cmd = m.Update(key("enter"))
	m = drive(t, m, cmd)
	out := m.View()
	if !strings.Contains(out, "add a") {
		t.Fatalf("tour view missing step title:\n%s", out)
	}
}

// A tour whose task has a review brief lists it above the steps: how many
// items need the operator, each item's kind, title and why; resolved ones
// are left out.
func TestATourListsItsReviewBriefAboveTheSteps(t *testing.T) {
	svc, s := newFixture(t)
	ctx := context.Background()
	brief, err := s.InsertReviewBrief(ctx, store.ReviewBrief{LoopID: "rl-1", RunID: "wr-1", AttemptID: "a-1", HostTask: "host", TaskID: "task-1", State: store.ReviewBriefBriefing})
	if err != nil {
		t.Fatal(err)
	}
	m := New(svc)
	m.SetSize(120, 40)
	m = drive(t, m, m.Init())
	var cmd tea.Cmd
	m, cmd = m.Update(key("enter"))
	m = drive(t, m, cmd)
	if lines := m.BriefLines(); len(lines) != 1 || lines[0] != "BRIEF  the briefer is writing it" {
		t.Fatalf("while briefing: %q", lines)
	}
	if err := s.ReplaceReviewBriefItems(ctx, brief.ID, []store.ReviewBriefItem{
		{ID: "bi-1", Key: "a", Kind: service.BriefKindDecision, Severity: "high", Title: "Closed loops", WhyHuman: "Only you know.", Change: service.BriefChangeNew},
		{ID: "bi-2", Key: "b", Kind: service.BriefKindUnverified, Severity: "low", Title: "Gone", WhyHuman: "x", Change: service.BriefChangeResolved},
	}, false, ""); err != nil {
		t.Fatal(err)
	}
	view, err := svc.Tour(ctx, m.view.Tour.ID)
	if err != nil {
		t.Fatal(err)
	}
	m.view = view
	lines := m.BriefLines()
	if len(lines) != 2 || lines[0] != "BRIEF  1 thing needs you · act on them in the web UI" || lines[1] != "• Decision made for you: Closed loops — Only you know." {
		t.Fatalf("brief lines %q", lines)
	}
	if !strings.Contains(m.View(), "Closed loops") {
		t.Fatal("the tour does not draw the brief")
	}
}

// A review loop's brief with no ready tour is a queue row of its own: Enter
// opens the brief with its loop's changes, x removes it from the queue.
func TestABriefQueueRowOpensTheBriefAndIsRemoved(t *testing.T) {
	svc, s := newFixture(t)
	ctx := context.Background()
	if err := svc.Delete(ctx, "rt-task-1"); err != nil { // no ready tour: agents.reviews off
		t.Fatal(err)
	}
	if err := s.CreateTask(ctx, store.Task{ID: "host-1", Title: "Review loop", Status: "Doing", CreatedAt: "2026-01-01T00:00:00Z", UpdatedAt: "2026-01-01T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	loop, _, err := s.OpenReviewLoop(ctx, store.ReviewLoopOpen{Loop: store.ReviewLoop{OwnerKind: store.ReviewLoopOwnerRun, RunID: "wr-1", StepPath: "review/open",
		AttemptID: "a-1", HostTask: "host-1", Repo: "acme/widget", Scope: "stack", Brief: true}, PRs: []store.ReviewLoopPR{{Number: 12, Branch: "feature", Base: "main"}}})
	if err != nil {
		t.Fatal(err)
	}
	brief, err := s.InsertReviewBrief(ctx, store.ReviewBrief{LoopID: loop.ID, RunID: "wr-1", AttemptID: "a-2", HostTask: "host-1", TaskID: "task-1", State: store.ReviewBriefBriefing})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceReviewBriefItems(ctx, brief.ID, []store.ReviewBriefItem{{ID: "bi-1", Key: "a", Kind: service.BriefKindDecision, Severity: "high",
		Title: "Closed loops", WhyHuman: "Only you know.", Change: service.BriefChangeNew}}, false, ""); err != nil {
		t.Fatal(err)
	}

	m := New(svc)
	m.SetSize(120, 40)
	m = drive(t, m, m.Init())
	if len(m.queue) != 1 || m.queue[0].Kind != service.ReviewQueueBrief || !strings.Contains(m.View(), "BRIEF PR #12: 1 thing needs you") {
		t.Fatalf("queue %+v\n%s", m.queue, m.View())
	}
	var cmd tea.Cmd
	m, cmd = m.Update(key("enter"))
	m = drive(t, m, cmd)
	if m.mode != modeBrief || m.HotkeyMode() != hotkey.ModeBrief || m.brief == nil || m.brief.LoopID != loop.ID {
		t.Fatalf("mode %v, brief %+v, err %v", m.mode, m.brief, m.err)
	}
	if lines := m.BriefEntryLines(); len(lines) != 2 || !strings.Contains(lines[1], "Closed loops") {
		t.Fatalf("brief lines %q", lines)
	}
	// The loop has no clone here: the changes say why instead.
	if m.briefDiffErr == "" || !strings.Contains(m.View(), "REVIEW BRIEF") {
		t.Fatalf("diff error %q\n%s", m.briefDiffErr, m.View())
	}
	// Completing it with an open item asks first; n changes nothing.
	m, cmd = m.Update(key("c"))
	if cmd != nil || !strings.Contains(m.View(), "Acknowledge the 1 open item and complete?") {
		t.Fatalf("c must ask first:\n%s", m.View())
	}
	m, cmd = m.Update(key("n"))
	if items, _ := s.ListReviewBriefItems(ctx, brief.ID); cmd != nil || m.mode != modeBrief || items[0].Outcome != "" {
		t.Fatalf("n changed something: mode %v, items %+v", m.mode, items)
	}
	confirmed, _ := m.Update(key("c"))
	m, cmd = m.Update(key("x"))
	if cmd != nil || !strings.Contains(m.View(), "Remove this brief from the review queue?") {
		t.Fatalf("x must ask first:\n%s", m.View())
	}
	m, cmd = m.Update(key("y"))
	m = drive(t, m, cmd)
	if m.mode != modeQueue || len(m.queue) != 0 {
		t.Fatalf("after remove: mode %v, queue %+v", m.mode, m.queue)
	}
	if got, _ := s.GetReviewBrief(ctx, brief.ID); got.QueueDoneAt == "" {
		t.Fatalf("brief not marked out of the queue: %+v", got)
	}
	// A brief that replaces it while the question is open is not
	// acknowledged unseen: y still names the brief the operator read.
	newer, err := s.InsertReviewBrief(ctx, store.ReviewBrief{LoopID: loop.ID, RunID: "wr-1", AttemptID: "a-3", HostTask: "host-1", TaskID: "task-1", State: store.ReviewBriefBriefing})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceReviewBriefItems(ctx, newer.ID, []store.ReviewBriefItem{{ID: "bi-9", Key: "z", Kind: service.BriefKindDecision, Severity: "high",
		Title: "Unseen", WhyHuman: "Only you know.", Change: service.BriefChangeNew}}, false, ""); err != nil {
		t.Fatal(err)
	}
	stale := drive(t, confirmed, (&confirmed).loadBrief(loop.ID))
	stale, cmd = stale.Update(key("y"))
	stale = drive(t, stale, cmd)
	if items, _ := s.ListReviewBriefItems(ctx, newer.ID); items[0].Outcome != "" || stale.mode != modeQueue {
		t.Fatalf("the unseen brief: items %+v, mode %v", items, stale.mode)
	}
	if _, err := s.UpdateReviewBrief(ctx, newer.ID, func(b *store.ReviewBrief) error { b.State = store.ReviewBriefFailed; return nil }); err != nil {
		t.Fatal(err)
	}
	// y acknowledges the item and completes.
	confirmed, cmd = confirmed.Update(key("y"))
	confirmed = drive(t, confirmed, cmd)
	if items, _ := s.ListReviewBriefItems(ctx, brief.ID); confirmed.mode != modeQueue || items[0].Outcome != service.BriefAcknowledged {
		t.Fatalf("y: mode %v, items %+v, err %v", confirmed.mode, items, confirmed.err)
	}
}
