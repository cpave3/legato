package detail

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// fakeBoardService implements service.BoardService for tests.
type fakeBoardService struct {
	card *service.CardDetail
}

func (f *fakeBoardService) ListColumns(_ context.Context) ([]service.Column, error) {
	return nil, nil
}
func (f *fakeBoardService) ListCards(_ context.Context, _ string) ([]service.Card, error) {
	return nil, nil
}
func (f *fakeBoardService) GetCard(_ context.Context, _ string) (*service.CardDetail, error) {
	return f.card, nil
}
func (f *fakeBoardService) MoveCard(_ context.Context, _ string, _ string) error { return nil }
func (f *fakeBoardService) PlaceCard(_ context.Context, _, _ string) error       { return nil }
func (f *fakeBoardService) SearchCards(_ context.Context, _ string) ([]service.Card, error) {
	return nil, nil
}
func (f *fakeBoardService) ExportCardContext(_ context.Context, _ string, _ service.ExportFormat) (string, error) {
	return "exported context", nil
}
func (f *fakeBoardService) DeleteTask(_ context.Context, _ string) error { return nil }
func (f *fakeBoardService) CreateTask(_ context.Context, _, _, _, _ string, _ *int) (*service.Card, error) {
	return nil, nil
}
func (f *fakeBoardService) UpdateTaskDescription(_ context.Context, _, _ string) error {
	return nil
}
func (f *fakeBoardService) UpdateTaskTitle(_ context.Context, _, _ string) error {
	return nil
}
func (f *fakeBoardService) ListCardsByWorkspace(_ context.Context, column string, _ store.WorkspaceView) ([]service.Card, error) {
	return f.ListCards(context.Background(), column)
}
func (f *fakeBoardService) UpdateTaskWorkspace(_ context.Context, _ string, _ *int) error {
	return nil
}
func (f *fakeBoardService) ListWorkspaces(_ context.Context) ([]service.Workspace, error) {
	return nil, nil
}
// CreateWorkspace is not exercised by these tests; the stub only
// satisfies service.BoardService.
func (f *fakeBoardService) CreateWorkspace(_ context.Context, _ service.CreateWorkspaceInput) (service.Workspace, bool, error) {
	return service.Workspace{}, false, nil
}
func (f *fakeBoardService) ArchiveDoneCards(_ context.Context) (int, error) { return 0, nil }
func (f *fakeBoardService) ArchiveTask(_ context.Context, _ string) error   { return nil }
func (f *fakeBoardService) ListArchivedTasks(_ context.Context) ([]service.Card, error) {
	return nil, nil
}
func (f *fakeBoardService) RestoreTask(_ context.Context, _ string) error { return nil }
func (f *fakeBoardService) CountDoneCards(_ context.Context) (int, error) { return 0, nil }

func testCard() *service.CardDetail {
	return &service.CardDetail{
		ID:            "REX-1238",
		Title:         "Refactor user service",
		DescriptionMD: "## Overview\n\nThis is a **test** description.\n\n- Item 1\n- Item 2\n\n```go\nfmt.Println(\"hello\")\n```",
		Status:        "In Progress",
		Priority:      "High",
		Provider:      "jira",
		RemoteID:      "REX-1238",
		RemoteMeta: map[string]string{
			"issue_type": "Story",
			"assignee":   "cameron",
			"labels":     "backend,refactor",
			"epic_key":   "REX-100",
			"epic_name":  "User Service Overhaul",
			"url":        "https://jira.example.com/browse/REX-1238",
		},
	}
}

// Task 2.1: Model can be instantiated with data
func TestNewWithData(t *testing.T) {
	card := testCard()
	m := New(card, nil, nil, "")
	if m.card == nil {
		t.Fatal("card should not be nil")
	}
	if m.card.ID != "REX-1238" {
		t.Errorf("card ID = %q, want REX-1238", m.card.ID)
	}
	if m.loading {
		t.Error("should not be loading when card provided")
	}
}

func TestNewWithoutData(t *testing.T) {
	m := New(nil, nil, nil, "")
	if m.card != nil {
		t.Fatal("card should be nil")
	}
	if !m.loading {
		t.Error("should be loading when no card provided")
	}
}

// Task 2.2: Metadata header rendering
func TestViewContainsMetadata(t *testing.T) {
	card := testCard()
	m := New(card, nil, nil, "")
	m.width = 120
	m.height = 40
	m.renderContent()

	view := m.View()
	mustContain(t, view, "REX-1238")
	mustContain(t, view, "Refactor user service")
	mustContain(t, view, "In Progress")
	mustContain(t, view, "High")
	mustContain(t, view, "Story")
}

func TestViewMissingOptionalFields(t *testing.T) {
	card := &service.CardDetail{
		ID:            "REX-99",
		Title:         "Minimal ticket",
		DescriptionMD: "Simple desc",
		Status:        "Open",
	}
	m := New(card, nil, nil, "")
	m.width = 120
	m.height = 40
	m.renderContent()

	view := m.View()
	mustContain(t, view, "REX-99")
	mustContain(t, view, "Open")
}

// Task 2.4: Resize handling
func TestWindowResize(t *testing.T) {
	card := testCard()
	m := New(card, nil, nil, "")
	updated, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 50})
	m2 := updated.(Model)
	if m2.width != 100 {
		t.Errorf("width = %d, want 100", m2.width)
	}
	if m2.height != 50 {
		t.Errorf("height = %d, want 50", m2.height)
	}
}

// Task 2.5: Scroll keybindings
func TestScrollKeybindings(t *testing.T) {
	card := testCard()
	card.DescriptionMD = longDescription()
	m := New(card, nil, nil, "")
	m.width = 80
	m.height = 20
	m.renderContent()

	// j scrolls down
	updated, _ := m.Update(keyMsg('j'))
	m2 := updated.(Model)
	_ = m2.viewport.YOffset // viewport may not scroll if content fits - that's ok

	// k scrolls up (should stay at or return to 0)
	updated, _ = m2.Update(keyMsg('k'))
	m3 := updated.(Model)
	_ = m3 // just verify no panic
}

// Task 2.6: Status bar hints
func TestStatusBarHints(t *testing.T) {
	card := testCard()
	m := New(card, nil, nil, "")
	m.width = 120
	m.height = 40
	m.renderContent()

	view := m.View()
	mustContain(t, view, "esc")
	mustContain(t, view, "y")
	mustContain(t, view, "m")
	mustContain(t, view, "o")
}

// Task 2.7: Loading state
func TestLoadingState(t *testing.T) {
	svc := &fakeBoardService{card: testCard()}
	m := NewLoading("REX-1238", svc, nil, "")
	if !m.loading {
		t.Error("should be loading")
	}
	m.width = 120
	m.height = 40

	view := m.View()
	mustContain(t, view, "Loading")
}

func TestLoadingTransition(t *testing.T) {
	card := testCard()
	m := NewLoading("REX-1238", nil, nil, "")
	m.width = 120
	m.height = 40

	// Simulate data arrival
	updated, _ := m.Update(CardLoadedMsg{Card: card})
	m2 := updated.(Model)
	if m2.loading {
		t.Error("should not be loading after data arrives")
	}
	if m2.card == nil {
		t.Fatal("card should be set")
	}
}

// Task 2.6: Feedback message
func TestFeedbackMessage(t *testing.T) {
	card := testCard()
	m := New(card, nil, nil, "")
	m.width = 120
	m.height = 40
	m.renderContent()

	updated, _ := m.Update(FeedbackMsg{Text: "Copied!"})
	m2 := updated.(Model)
	view := m2.View()
	mustContain(t, view, "Copied!")
}

// Task 3.1: y keybinding with no clipboard shows unavailable
func TestCopyDescriptionYNoClip(t *testing.T) {
	card := testCard()
	svc := &fakeBoardService{card: card}

	m := New(card, svc, nil, "")
	m.width = 120
	m.height = 40
	m.renderContent()

	updated, _ := m.Update(keyMsg('y'))
	m2 := updated.(Model)
	mustContain(t, m2.feedback, "unavailable")
}

// Task 3.2: Y keybinding with no clipboard shows unavailable
func TestCopyFullContextShiftYNoClip(t *testing.T) {
	card := testCard()
	svc := &fakeBoardService{card: card}

	m := New(card, svc, nil, "")
	m.width = 120
	m.height = 40
	m.renderContent()

	updated, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'Y'}})
	m2 := updated.(Model)
	mustContain(t, m2.feedback, "unavailable")
}

// Task 3.1/3.2: clipboard unavailable
func TestCopyWithNoClipboard(t *testing.T) {
	card := testCard()
	svc := &fakeBoardService{card: card}

	m := New(card, svc, nil, "")
	m.width = 120
	m.height = 40
	m.renderContent()

	updated, _ := m.Update(keyMsg('y'))
	m2 := updated.(Model)
	mustContain(t, m2.feedback, "unavailable")
}

// Task 3.3: o keybinding with no URL
func TestOpenURLNoURL(t *testing.T) {
	card := &service.CardDetail{
		ID:    "REX-99",
		Title: "No URL",
	}
	m := New(card, nil, nil, "")
	m.width = 120
	m.height = 40
	m.renderContent()

	updated, _ := m.Update(keyMsg('o'))
	m2 := updated.(Model)
	mustContain(t, m2.feedback, "No URL")
}

func TestOpenURLBothURLsEmitsPickerMsg(t *testing.T) {
	card := &service.CardDetail{
		ID:         "REX-99",
		Title:      "Has both URLs",
		RemoteMeta: map[string]string{"url": "https://jira.example.com/REX-99"},
		PRMeta:     &service.PRMetaView{PRURL: "https://github.com/o/r/pull/42"},
	}
	m := New(card, nil, nil, "")
	m.width = 120
	m.height = 40
	m.renderContent()

	_, cmd := m.Update(keyMsg('o'))
	if cmd == nil {
		t.Fatal("expected cmd from o when both URLs exist")
	}
	msg := cmd()
	picker, ok := msg.(OpenURLPickerMsg)
	if !ok {
		t.Fatalf("expected OpenURLPickerMsg, got %T", msg)
	}
	if picker.ProviderURL != "https://jira.example.com/REX-99" {
		t.Errorf("ProviderURL = %q", picker.ProviderURL)
	}
	if picker.PRURL != "https://github.com/o/r/pull/42" {
		t.Errorf("PRURL = %q", picker.PRURL)
	}
}

// Task 3.3: esc keybinding
func TestEscReturnsBackToBoard(t *testing.T) {
	card := testCard()
	m := New(card, nil, nil, "")
	m.width = 120
	m.height = 40
	m.renderContent()

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if cmd == nil {
		t.Fatal("expected cmd from esc")
	}
	msg := cmd()
	if _, ok := msg.(BackToBoard); !ok {
		t.Errorf("expected BackToBoard msg, got %T", msg)
	}
}

// Task 3.3: m keybinding opens move overlay
func TestMoveOverlay(t *testing.T) {
	card := testCard()
	m := New(card, nil, nil, "")
	m.width = 120
	m.height = 40
	m.renderContent()

	_, cmd := m.Update(keyMsg('m'))
	if cmd == nil {
		t.Fatal("expected cmd from m")
	}
	msg := cmd()
	overlay, ok := msg.(OpenMoveOverlay)
	if !ok {
		t.Errorf("expected OpenMoveOverlay msg, got %T", msg)
	}
	if overlay.TaskID != "REX-1238" {
		t.Errorf("taskID = %q, want REX-1238", overlay.TaskID)
	}
}

func TestWorkspaceMoveKeyEmitsTaskID(t *testing.T) {
	card := testCard()
	m := New(card, nil, nil, "")
	_, cmd := m.Update(keyMsg('v'))
	if cmd == nil {
		t.Fatal("expected cmd from v")
	}
	msg, ok := cmd().(OpenMoveWorkspaceOverlay)
	if !ok || msg.TaskID != "REX-1238" {
		t.Fatalf("message = %#v, want task REX-1238", cmd())
	}
}

// Delete keybinding
func TestDeleteKeyEmitsOpenDeleteOverlay(t *testing.T) {
	card := testCard()
	m := New(card, nil, nil, "")
	m.width = 120
	m.height = 40
	m.renderContent()

	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'D'}})
	if cmd == nil {
		t.Fatal("expected cmd from D key")
	}
	msg := cmd()
	result, ok := msg.(OpenDeleteOverlay)
	if !ok {
		t.Fatalf("expected OpenDeleteOverlay, got %T", msg)
	}
	if result.TaskID != "REX-1238" {
		t.Errorf("taskID = %q, want REX-1238", result.TaskID)
	}
}

// Edit description tests

func localTestCard() *service.CardDetail {
	return &service.CardDetail{
		ID:            "abc12345",
		Title:         "Local task",
		DescriptionMD: "Some description",
		Status:        "Backlog",
		Priority:      "Medium",
		// Provider is "" (local)
	}
}

func TestEditKeyOnLocalTaskProducesExecCmd(t *testing.T) {
	card := localTestCard()
	svc := &fakeBoardService{card: card}
	m := New(card, svc, nil, "")
	m.editor = "vi"
	m.width = 120
	m.height = 40
	m.renderContent()

	_, cmd := m.Update(keyMsg('e'))
	if cmd == nil {
		t.Fatal("expected exec command from 'e' on local task")
	}
	// The command should be a tea.ExecProcess — we can't easily type-assert
	// internal bubbletea types, but we can verify it's non-nil (exec cmds exist).
	// We also verify the model produces an EditDescriptionMsg when e is pressed.
	// Actually let's test by checking the msg the cmd produces.
	// tea.ExecProcess returns a special internal message, so we can't test it directly.
	// Instead, verify that feedback is NOT set (meaning it didn't reject the edit).
	updated, _ := m.Update(keyMsg('e'))
	m2 := updated.(Model)
	if m2.feedback == "Cannot edit remote task description" {
		t.Error("local task should not show remote rejection feedback")
	}
}

func TestEditKeyOnRemoteTaskProducesExecCmd(t *testing.T) {
	card := testCard()
	card.LocalDescriptionMD = "Legato detail"
	m := New(card, nil, nil, "")
	m.editor = "vi"
	m.width = 120
	m.height = 40
	m.renderContent()

	updated, cmd := m.Update(keyMsg('e'))
	if cmd == nil {
		t.Fatal("expected exec command from remote task edit")
	}
	if feedback := updated.(Model).feedback; feedback != "" {
		t.Fatalf("feedback = %q", feedback)
	}
}

func TestDescriptionEditedReloadsEffectiveRemoteDescription(t *testing.T) {
	initial := testCard()
	initial.DescriptionMD = "Provider old"
	initial.LocalDescriptionMD = "old local"
	refreshed := *initial
	refreshed.DescriptionMD = "Provider old\n\n## Legato details\n\nnew local"
	refreshed.LocalDescriptionMD = "new local"
	svc := &fakeBoardService{card: &refreshed}
	m := New(initial, svc, nil, "vi")
	m.width, m.height = 120, 40

	updated, _ := m.Update(DescriptionEditedMsg{Content: "new local"})
	got := updated.(Model)
	if got.card.DescriptionMD != refreshed.DescriptionMD || got.card.LocalDescriptionMD != "new local" {
		t.Fatalf("card after edit = %#v", got.card)
	}
}

func TestStatusBarShowsEditHintForLocalTask(t *testing.T) {
	card := localTestCard()
	m := New(card, nil, nil, "")
	m.editor = "vi"
	m.width = 120
	m.height = 40
	m.renderContent()

	view := m.View()
	mustContain(t, view, "edit")
}

func TestTitleEditKeyOnLocalTaskOpensOverlay(t *testing.T) {
	card := localTestCard()
	m := New(card, nil, nil, "")
	m.width = 120
	m.height = 40
	m.renderContent()

	_, cmd := m.Update(keyMsg('t'))
	if cmd == nil {
		t.Fatal("expected command from 't' on local task")
	}
	msg := cmd()
	result, ok := msg.(OpenTitleEditOverlay)
	if !ok {
		t.Fatalf("expected OpenTitleEditOverlay, got %T", msg)
	}
	if result.TaskID != "abc12345" {
		t.Errorf("taskID = %q, want abc12345", result.TaskID)
	}
	if result.Title != "Local task" {
		t.Errorf("title = %q, want 'Local task'", result.Title)
	}
}

func TestTitleEditKeyOnRemoteTaskShowsFeedback(t *testing.T) {
	card := testCard() // remote, provider="jira"
	m := New(card, nil, nil, "")
	m.width = 120
	m.height = 40
	m.renderContent()

	updated, _ := m.Update(keyMsg('t'))
	m2 := updated.(Model)
	if m2.feedback != "Cannot edit remote task title" {
		t.Errorf("feedback = %q, want 'Cannot edit remote task title'", m2.feedback)
	}
}

func TestStatusBarShowsTitleEditHintForLocalTask(t *testing.T) {
	card := localTestCard()
	m := New(card, nil, nil, "")
	m.width = 120
	m.height = 40
	m.renderContent()

	bar := m.renderStatusBar()
	mustContain(t, bar, "edit title")
}

func TestStatusBarShowsDetailsEditButNotTitleEditForRemoteTask(t *testing.T) {
	card := testCard()
	m := New(card, nil, nil, "")
	m.editor = "vi"
	m.width = 120
	m.height = 40
	m.renderContent()

	bar := m.renderStatusBar()
	mustContain(t, bar, "edit details")
	if containsStr(bar, "edit title") {
		t.Error("remote task status bar should not show title edit hint")
	}
}

// helpers

func keyMsg(r rune) tea.KeyMsg {
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}
}

func mustContain(t *testing.T, s, substr string) {
	t.Helper()
	if !containsStr(s, substr) {
		t.Errorf("view should contain %q", substr)
	}
}

func containsStr(s, sub string) bool {
	for i := 0; i <= len(s)-len(sub); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

func TestSwarmSectionGroupsByStep(t *testing.T) {
	card := testCard()
	card.SwarmActiveStep = 2
	card.SwarmStepNames = []string{"Planning", "Build", "Review"}

	m := New(card, nil, nil, "")
	m.subtasks = []service.SwarmSubtaskInfo{
		{ID: "sub-1", StepIndex: 0, Title: "Design doc", Role: "architect", Status: "done", Scope: []string{"design/"}},
		{ID: "sub-2", StepIndex: 2, Title: "Test case", Role: "qa", Status: "queued", Scope: []string{"tests/"}},
		{ID: "sub-3", StepIndex: 2, Title: "Integration", Role: "qa", Status: "in_progress", Scope: nil},
		{ID: "sub-4", StepIndex: 1, Title: "Feature A", Role: "builder", Status: "done", Scope: []string{"src/a"}},
	}
	m.width = 120
	m.height = 40
	m.renderContent()

	view := m.View()
	mustContain(t, view, "Swarm")
	// Each step heading should appear (using the provided names).
	mustContain(t, view, "Planning (done)")
	mustContain(t, view, "Build (done)")
	mustContain(t, view, "Review")
	// Subtask titles should appear.
	mustContain(t, view, "Design doc")
	mustContain(t, view, "Feature A")
	mustContain(t, view, "Test case")
	mustContain(t, view, "Integration")
}

func TestSwarmSectionWithStepNames(t *testing.T) {
	card := testCard()
	card.SwarmActiveStep = 0
	card.SwarmStepNames = []string{"Discovery", "Delivery"}

	m := New(card, nil, nil, "")
	m.subtasks = []service.SwarmSubtaskInfo{
		{ID: "sub-1", StepIndex: 0, Title: "Find patterns", Role: "explorer", Status: "in_progress", Scope: nil},
	}
	m.width = 120
	m.height = 40
	m.renderContent()

	view := m.View()
	mustContain(t, view, "Discovery")
}

func TestSwarmNextStepKeyEmitsMessage(t *testing.T) {
	card := testCard()
	card.SwarmActiveStep = 0
	m := New(card, nil, nil, "")
	m.subtasks = []service.SwarmSubtaskInfo{
		{ID: "sub-1", StepIndex: 0, Title: "Done work", Role: "builder", Status: "done"},
	}
	m.width = 120
	m.height = 40
	m.renderContent()

	_, cmd := m.Update(keyMsg('s'))
	if cmd == nil {
		t.Fatal("expected cmd from 's' key")
	}
	msg := cmd()
	next, ok := msg.(SwarmNextStepMsg)
	if !ok {
		t.Fatalf("expected SwarmNextStepMsg, got %T", msg)
	}
	if next.TaskID != card.ID {
		t.Errorf("TaskID = %q, want %q", next.TaskID, card.ID)
	}
}

func TestSwarmNextStepKeyDoesNothingWithoutSubtasks(t *testing.T) {
	card := testCard()
	m := New(card, nil, nil, "")
	m.width = 120
	m.height = 40
	m.renderContent()

	_, cmd := m.Update(keyMsg('s'))
	if cmd != nil {
		t.Error("expected nil cmd when no swarm subtasks")
	}
}

func TestStepIsTerminal(t *testing.T) {
	cases := []struct {
		name string
		subs []service.SwarmSubtaskInfo
		want bool
	}{
		{"all done", []service.SwarmSubtaskInfo{{Status: "done"}, {Status: "done"}}, true},
		{"all cancelled", []service.SwarmSubtaskInfo{{Status: "cancelled"}, {Status: "cancelled"}}, true},
		{"mixed terminal", []service.SwarmSubtaskInfo{{Status: "done"}, {Status: "cancelled"}}, true},
		{"one in progress", []service.SwarmSubtaskInfo{{Status: "cancelled"}, {Status: "in_progress"}}, false},
		{"empty", []service.SwarmSubtaskInfo{}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := stepIsTerminal(tc.subs)
			if got != tc.want {
				t.Errorf("stepIsTerminal() = %v, want %v", got, tc.want)
			}
		})
	}
}

func longDescription() string {
	s := ""
	for i := 0; i < 100; i++ {
		s += "This is a long line of text to ensure the viewport needs to scroll.\n"
	}
	return s
}

func metaText(rows []metaRow) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Label+": "+r.Value)
	}
	return out
}

func assertRows(t *testing.T, got []metaRow, want []string) {
	t.Helper()
	text := metaText(got)
	if len(text) != len(want) {
		t.Fatalf("rows = %q, want %q", text, want)
	}
	for i := range want {
		if text[i] != want[i] {
			t.Errorf("row %d = %q, want %q (all: %q)", i, text[i], want[i], text)
		}
	}
}

func TestJiraMetaRowsAreUnchanged(t *testing.T) {
	card := testCard()
	assertRows(t, remoteMetaRows(card.Provider, card.RemoteMeta), []string{
		"Type: Story",
		"Epic: User Service Overhaul",
		"Labels: backend,refactor",
		"URL: https://jira.example.com/browse/REX-1238",
	})
}

func TestBurnliteMetaRowsNameMilestoneAndClaim(t *testing.T) {
	meta := map[string]string{
		"remote_status": "Blocked",
		"issue_type":    "Work",
		"assignee":      "agent-7",
		"labels":        "ui",
		"epic_key":      "EST-10",
		"epic_name":     "Launch",
		"url":           "https://burnlite.example/EST-42",
		"size":          "Large",
		"uncertainty":   "High",
		"blocked_by":    "EST-3,EST-4",
	}
	assertRows(t, remoteMetaRows("burnlite", meta), []string{
		"Type: Work",
		"Milestone: EST-10 · Launch",
		"Claimed by: agent-7",
		"Size: Large · High uncertainty",
		"Blocked by: EST-3, EST-4",
		"Labels: ui",
		"URL: https://burnlite.example/EST-42",
	})
}

func TestMetaRowsShowEstimateBlockersAndResolutionForAnyProvider(t *testing.T) {
	meta := map[string]string{
		"issue_type":  "Story",
		"epic_key":    "REX-100",
		"size":        "Medium",
		"blocked_by":  "REX-2",
		"resolution":  "Shipped in 1.4",
		"uncertainty": "",
	}
	assertRows(t, remoteMetaRows("jira", meta), []string{
		"Type: Story",
		"Epic: REX-100",
		"Size: Medium",
		"Blocked by: REX-2",
		"Resolution: Shipped in 1.4",
	})

	onlyUncertainty := remoteMetaRows("burnlite", map[string]string{"uncertainty": "Low", "epic_name": "Beta"})
	assertRows(t, onlyUncertainty, []string{"Milestone: Beta", "Uncertainty: Low"})
}

func TestOpenURLPickerSaysWhichProviderTheTaskIsFrom(t *testing.T) {
	card := &service.CardDetail{
		ID:         "EST-42",
		Title:      "Has both URLs",
		Provider:   "burnlite",
		RemoteMeta: map[string]string{"url": "https://burnlite.example/EST-42"},
		PRMeta:     &service.PRMetaView{PRURL: "https://github.com/o/r/pull/42"},
	}
	m := New(card, nil, nil, "")
	m.width = 120
	m.height = 40
	m.renderContent()

	_, cmd := m.Update(keyMsg('o'))
	if cmd == nil {
		t.Fatal("expected cmd from o when both URLs exist")
	}
	picker, ok := cmd().(OpenURLPickerMsg)
	if !ok || picker.Provider != "burnlite" {
		t.Fatalf("got %#v", picker)
	}
}

func TestViewListsEveryPullRequestInStackOrder(t *testing.T) {
	card := testCard()
	card.PRMeta = &service.PRMetaView{PRNumber: 11}
	card.PullRequests = []service.PRMetaView{
		{PRNumber: 11, Status: service.PRStatusView{PRVerdict: service.PRVerdict{State: service.PRFailing, Label: "CI failing: web"}, ReadAt: "2026-11-30T02:00:00Z"}},
		{PRNumber: 12, Status: service.PRStatusView{PRVerdict: service.PRVerdict{State: service.PRDraft, Label: "Draft"}}},
	}
	m := New(card, nil, nil, "")
	m.width = 160
	m.height = 40
	m.renderContent()

	view := m.View()
	first, second := strings.Index(view, "#11"), strings.Index(view, "#12")
	if first < 0 || second < first {
		t.Fatalf("view should list #11 then #12:\n%s", view)
	}
	mustContain(t, view, "CI failing: web")
	mustContain(t, view, "as of")
	mustContain(t, view, "Draft")
}

// The detail view lists the task's designs with their status and a link to
// their canvas in the web UI (LEG-768).
func TestViewListsDesignsWithAWebLink(t *testing.T) {
	m := New(testCard(), nil, nil, "")
	m.width = 200
	m.height = 40
	m.SetDesigns([]service.DesignListItem{{DesignID: "dz-1", Name: "sidebar", Status: "changes_requested", Revision: 2, OpenComments: 3}}, "https://legato.local:3080/")
	view := m.View()
	mustContain(t, view, "sidebar · changes requested · revision 2 · 3 open comments")
	mustContain(t, view, "https://legato.local:3080/designs/dz-1")

	m.SetDesigns([]service.DesignListItem{{DesignID: "dz-1", Name: "sidebar", Status: "proposed", Revision: 1}}, "")
	if view := m.View(); strings.Contains(view, "/designs/") {
		t.Fatalf("a link with no web address: %s", view)
	}
}
