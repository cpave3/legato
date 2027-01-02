package tui

import (
	"context"
	"errors"
	"fmt"
	"github.com/cpave3/legato/config"
	"os/exec"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/cpave3/legato/internal/engine/analytics"
	"github.com/cpave3/legato/internal/engine/events"
	gitpkg "github.com/cpave3/legato/internal/engine/git"
	"github.com/cpave3/legato/internal/engine/github"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/engine/swarm"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/tui/agents"
	"github.com/cpave3/legato/internal/tui/attention"
	"github.com/cpave3/legato/internal/tui/board"
	"github.com/cpave3/legato/internal/tui/detail"
	"github.com/cpave3/legato/internal/tui/overlay"
	"github.com/cpave3/legato/internal/tui/report"
	"github.com/cpave3/legato/internal/tui/review"
	"github.com/cpave3/legato/internal/tui/statusbar"
	"github.com/cpave3/legato/internal/tui/theme"
)

type fakeTargetedPRService struct {
	refreshed    string
	rediscovered string
	status       *store.PRMeta
	err          error
}

func (f *fakeTargetedPRService) LinkBranch(context.Context, string, string, string) error { return nil }
func (f *fakeTargetedPRService) LinkPR(context.Context, string, string, string, int) error {
	return nil
}
func (f *fakeTargetedPRService) UnlinkBranch(context.Context, string) error { return nil }
func (f *fakeTargetedPRService) PollOnce(context.Context) error             { return nil }
func (f *fakeTargetedPRService) PollAll(context.Context) error              { return nil }
func (f *fakeTargetedPRService) StartPolling(context.Context) func()        { return func() {} }
func (f *fakeTargetedPRService) GetPRStatus(context.Context, string) (*store.PRMeta, error) {
	return f.status, f.err
}
func (f *fakeTargetedPRService) DetectRepo() (string, string, error) { return "", "", nil }
func (f *fakeTargetedPRService) FetchPRByNumber(string, string, int) (*github.PRStatus, error) {
	return nil, nil
}

func (f *fakeTargetedPRService) RefreshPR(_ context.Context, taskID string) error {
	f.refreshed = taskID
	return f.err
}
func (f *fakeTargetedPRService) RediscoverPR(_ context.Context, taskID string) error {
	f.rediscovered = taskID
	return f.err
}
func (f *fakeTargetedPRService) SetCodeContext(context.Context, string, *store.CodeContext) error {
	return nil
}
func (f *fakeTargetedPRService) GetCodeContext(context.Context, string) (*store.CodeContext, error) {
	return nil, nil
}

type fakeBoardService struct {
	imported       []service.Card
	hasWorktree    bool
	codeContext    *service.CodeContextView
	cardError      error
	workspaceTask  string
	workspaceID    *int
	workspaceError error
	pullRequests   []service.PRMetaView
}

func (f *fakeBoardService) ListColumns(_ context.Context) ([]service.Column, error) {
	return []service.Column{
		{Name: "Backlog", SortOrder: 0},
		{Name: "Doing", SortOrder: 1},
	}, nil
}

func (f *fakeBoardService) ListCards(_ context.Context, column string) ([]service.Card, error) {
	if column == "Backlog" {
		cards := []service.Card{
			{ID: "REX-1", Title: "Test", Priority: "High", IssueType: "Bug", Status: "Backlog", HasWorktree: f.hasWorktree},
		}
		return append(cards, f.imported...), nil
	}
	return nil, nil
}

func (f *fakeBoardService) GetCard(_ context.Context, id string) (*service.CardDetail, error) {
	if f.cardError != nil {
		return nil, f.cardError
	}
	return &service.CardDetail{
		ID:            id,
		Title:         "Test ticket",
		DescriptionMD: "Test description",
		Status:        "Backlog",
		Priority:      "High",
		CodeContext:   f.codeContext,
		PullRequests:  f.pullRequests,
		CreatedAt:     time.Now(),
		UpdatedAt:     time.Now(),
	}, nil
}
func (f *fakeBoardService) MoveCard(_ context.Context, _ string, _ string) error { return nil }
func (f *fakeBoardService) PlaceCard(_ context.Context, _, _ string) error       { return nil }
func (f *fakeBoardService) SearchCards(_ context.Context, query string) ([]service.Card, error) {
	// Simple filter for testing
	all := []service.Card{
		{ID: "REX-1", Title: "Refactor auth", Status: "Backlog"},
		{ID: "REX-2", Title: "Fix login bug", Status: "Doing"},
	}
	if query == "" {
		return nil, nil
	}
	var results []service.Card
	for _, c := range all {
		if strings.Contains(strings.ToLower(c.ID+c.Title), strings.ToLower(query)) {
			results = append(results, c)
		}
	}
	return results, nil
}
func (f *fakeBoardService) ExportCardContext(_ context.Context, _ string, _ service.ExportFormat) (string, error) {
	return "", nil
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
func (f *fakeBoardService) UpdateTaskWorkspace(_ context.Context, taskID string, workspaceID *int) error {
	f.workspaceTask = taskID
	f.workspaceID = workspaceID
	return f.workspaceError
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

type fakeWorktreeService struct {
	createStarted chan string
	createRelease chan struct{}
	createErr     error
	path          string
	pathErr       error
}

func (f *fakeWorktreeService) Create(_ context.Context, taskID, primaryDir, branch, baseBranch string) (*store.TaskWorktree, error) {
	if f.createStarted != nil {
		f.createStarted <- taskID
	}
	if f.createRelease != nil {
		<-f.createRelease
	}
	if f.createErr != nil {
		return nil, f.createErr
	}
	return &store.TaskWorktree{PrimaryDir: primaryDir, Path: primaryDir + "/" + branch, Branch: branch, BaseBranch: baseBranch}, nil
}

func (f *fakeWorktreeService) Path(context.Context, string) (string, error) {
	return f.path, f.pathErr
}

func (f *fakeWorktreeService) Remove(context.Context, string) error { return nil }

type fakeSyncService struct {
	importStarted chan string
	importRelease chan struct{}
	importErr     error
	board         *fakeBoardService
	movedTaskID   string
	movedTo       string
}

func (f *fakeSyncService) Sync(_ context.Context) (*service.SyncResult, error) { return nil, nil }
func (f *fakeSyncService) Status() service.SyncStatus                          { return service.SyncStatus{} }
func (f *fakeSyncService) Subscribe() <-chan service.SyncEvent                 { return nil }
func (f *fakeSyncService) StartScheduler(_ context.Context) func()             { return func() {} }
func (f *fakeSyncService) SearchRemote(_ context.Context, _ string) ([]service.RemoteSearchResult, error) {
	return nil, nil
}
func (f *fakeSyncService) ImportRemoteTask(_ context.Context, _ string, id string, _ service.ImportRemoteTaskOptions) (*service.Card, error) {
	if f.importStarted != nil {
		f.importStarted <- id
	}
	if f.importRelease != nil {
		<-f.importRelease
	}
	if f.importErr != nil {
		return nil, f.importErr
	}
	card := service.Card{ID: id, Title: "Imported", Status: "Backlog"}
	if f.board != nil {
		f.board.imported = append(f.board.imported, card)
	}
	return &card, nil
}
func (f *fakeSyncService) PushMove(_ context.Context, taskID, targetColumn string) error {
	f.movedTaskID = taskID
	f.movedTo = targetColumn
	return nil
}

func TestMoveSelectedUsesSyncAwareMove(t *testing.T) {
	syncSvc := &fakeSyncService{}
	app := NewApp(AppOptions{Board: &fakeBoardService{}, Sync: syncSvc, Icons: theme.NewIcons("unicode")})

	_, _ = app.handleMoveSelected(overlay.MoveSelectedMsg{TaskID: "REX-1", TargetColumn: "Triage"})

	if syncSvc.movedTaskID != "REX-1" || syncSvc.movedTo != "Triage" {
		t.Fatalf("sync move = (%q, %q)", syncSvc.movedTaskID, syncSvc.movedTo)
	}
}

func TestCardMovedEventReloadsBoard(t *testing.T) {
	bus := events.New()
	boardSvc := &fakeBoardService{}
	app := NewApp(AppOptions{Board: boardSvc, Icons: theme.NewIcons("unicode"), Events: bus})

	if app.cardMoveSub == nil {
		t.Fatal("card move subscription not configured")
	}
	bus.Publish(events.Event{Type: events.EventCardMoved})
	msg := app.listenCardMoves()()
	if _, ok := msg.(cardUpdateMsg); !ok {
		t.Fatalf("message = %T, want cardUpdateMsg", msg)
	}

	model, cmd := app.Update(msg)
	updated := model.(App)
	if cmd == nil {
		t.Fatal("card move did not schedule board reload")
	}
	if updated.cardMoveSub == nil {
		t.Fatal("card move listener was not retained")
	}
}

type fakeReportService struct{}

func (f *fakeReportService) GenerateReport(_ context.Context, period analytics.TimeRange) (*service.Report, error) {
	return &service.Report{Period: period}, nil
}

type swarmCall struct {
	method string
	id     string
	text   string
}

type fakeSwarmService struct {
	calls []swarmCall
}

func (f *fakeSwarmService) ListSubtasks(_ context.Context, _ string) ([]store.Subtask, error) {
	return nil, nil
}
func (f *fakeSwarmService) GetSubtask(_ context.Context, _ string) (*store.Subtask, error) {
	return nil, nil
}
func (f *fakeSwarmService) ListSubtaskInfos(_ context.Context, _ string) ([]service.SwarmSubtaskInfo, error) {
	return nil, nil
}
func (f *fakeSwarmService) Snapshot(_ context.Context, _ string) ([]byte, error) { return nil, nil }
func (f *fakeSwarmService) LatestSnapshot(_ string) *service.SwarmSnapshot       { return nil }
func (f *fakeSwarmService) FetchInbox(_ context.Context, _ string) ([]service.InboxEntry, error) {
	return nil, nil
}
func (f *fakeSwarmService) PeekInbox(_ context.Context, _ string) ([]service.InboxEntry, error) {
	return nil, nil
}
func (f *fakeSwarmService) LoadPlan(_ string) (*service.SwarmPlan, error)            { return nil, nil }
func (f *fakeSwarmService) StartSwarm(_ context.Context, _, _ string) error          { return nil }
func (f *fakeSwarmService) CreateAdhocSwarm(_ context.Context, _, _, _ string) error { return nil }
func (f *fakeSwarmService) ApplyApprovedPlan(_ context.Context, _ *swarm.Plan) error { return nil }
func (f *fakeSwarmService) CancelSwarm(_ context.Context, id string) error {
	f.calls = append(f.calls, swarmCall{method: "CancelSwarm", id: id})
	return nil
}
func (f *fakeSwarmService) ExtendApprovedPlan(_ context.Context, _ *swarm.Plan) error {
	f.calls = append(f.calls, swarmCall{method: "ExtendApprovedPlan"})
	return nil
}
func (f *fakeSwarmService) Dispatch(_ context.Context, _ string) error { return nil }
func (f *fakeSwarmService) NextStep(_ context.Context, _ string) error { return nil }
func (f *fakeSwarmService) Message(_ context.Context, id, text string, _ bool) error {
	f.calls = append(f.calls, swarmCall{method: "Message", id: id, text: text})
	return nil
}
func (f *fakeSwarmService) MessageParent(_ context.Context, parentID, text string, _ bool) error {
	f.calls = append(f.calls, swarmCall{method: "MessageParent", id: parentID, text: text})
	return nil
}
func (f *fakeSwarmService) Broadcast(_ context.Context, _, _ string, _ bool) (int, error) {
	return 0, nil
}
func (f *fakeSwarmService) Close(_ context.Context, id string) error {
	f.calls = append(f.calls, swarmCall{method: "Close", id: id})
	return nil
}
func (f *fakeSwarmService) Finish(_ context.Context, parentID, summary string) error {
	f.calls = append(f.calls, swarmCall{method: "Finish", id: parentID, text: summary})
	return nil
}
func (f *fakeSwarmService) Progress(_ context.Context, _, _ string) error             { return nil }
func (f *fakeSwarmService) Question(_ context.Context, _, _ string) error             { return nil }
func (f *fakeSwarmService) Built(_ context.Context, _ string) error                   { return nil }
func (f *fakeSwarmService) InsertPendingPlan(_ context.Context, _, _, _ string) error { return nil }
func (f *fakeSwarmService) GetPendingPlan(_ context.Context, _ string) (*store.PendingPlanEntry, error) {
	return nil, nil
}
func (f *fakeSwarmService) ListAllPendingPlans(_ context.Context) ([]store.PendingPlanEntry, error) {
	return nil, nil
}
func (f *fakeSwarmService) DeletePendingPlan(_ context.Context, _ string) error { return nil }
func (f *fakeSwarmService) HandleAgentDied(_ context.Context, _, _, _ string)   {}
func (f *fakeSwarmService) StartEventLoop(_ context.Context) func()             { return func() {} }

func newTestApp() App {
	return NewApp(AppOptions{Board: &fakeBoardService{}, Reports: &fakeReportService{}, Icons: theme.NewIcons("unicode")})
}

func newTestAppWithBoardService(svc *fakeBoardService) App {
	return NewApp(AppOptions{Board: svc, Reports: &fakeReportService{}, Icons: theme.NewIcons("unicode")})
}

func newTestAppWithSwarm() App {
	return NewApp(AppOptions{Board: &fakeBoardService{}, Reports: &fakeReportService{}, Icons: theme.NewIcons("unicode"), Swarm: &fakeSwarmService{}})
}

func newTestAppWithRecordingSwarm() (App, *fakeSwarmService) {
	svc := &fakeSwarmService{}
	return NewApp(AppOptions{Board: &fakeBoardService{}, Reports: &fakeReportService{}, Icons: theme.NewIcons("unicode"), Swarm: svc}), svc
}

func updateApp(a App, msg tea.Msg) (App, tea.Cmd) {
	m, cmd := a.Update(msg)
	return m.(App), cmd
}

type fakeReviewService struct {
	queue []service.ReviewQueueItem
}

func (f *fakeReviewService) Queue(context.Context) ([]service.ReviewQueueItem, error) {
	return f.queue, nil
}
func (f *fakeReviewService) Tour(context.Context, string) (*service.ReviewTourView, error) {
	return nil, nil
}
func (f *fakeReviewService) StepDiff(context.Context, string, string) ([]gitpkg.FileDiff, error) {
	return nil, nil
}
func (f *fakeReviewService) SetReviewed(context.Context, string, string, bool) error { return nil }
func (f *fakeReviewService) AskQuestion(context.Context, string, string, service.ReviewQuestion) error {
	return nil
}
func (f *fakeReviewService) Complete(context.Context, string) error { return nil }
func (f *fakeReviewService) Delete(context.Context, string) error   { return nil }
func (f *fakeReviewService) BriefEntry(context.Context, string) (*service.ReviewBriefEntryView, error) {
	return nil, store.ErrNotFound
}
func (f *fakeReviewService) BriefDiff(context.Context, string) ([]service.ReviewBriefLayerDiff, error) {
	return nil, nil
}
func (f *fakeReviewService) CompleteBrief(context.Context, string, string) error         { return nil }
func (f *fakeReviewService) RemoveBriefs(context.Context, []string) (int, error) { return 0, nil }
func (f *fakeReviewService) ReviewBadgeStates(context.Context) (map[string]service.ReviewBadgeState, error) {
	return map[string]service.ReviewBadgeState{}, nil
}

func TestCreateOverlayPrefersConfiguredWorkspaceDefault(t *testing.T) {
	workID, personalID := 1, 2
	app := NewApp(AppOptions{Board: &fakeBoardService{}, Icons: theme.NewIcons("unicode"), Workspaces: []service.Workspace{
		{ID: workID, Name: "Work"},
		{ID: personalID, Name: "Personal"},
	}})
	app.SetWorkspaceDefaults(&personalID, &workID)

	model, _ := app.openCreateOverlay()
	app = model.(App)
	create := app.activeOverlay.(overlay.CreateOverlay)
	for _, r := range "New task" {
		updated, _ := create.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		create = updated.(overlay.CreateOverlay)
	}
	_, cmd := create.Update(tea.KeyMsg{Type: tea.KeyEnter})
	msg := cmd().(overlay.CreateTaskMsg)
	if msg.WorkspaceID == nil || *msg.WorkspaceID != personalID {
		t.Fatalf("WorkspaceID = %v, want %d", msg.WorkspaceID, personalID)
	}
}

func TestImportOverlayPrefillsConfiguredImportWorkspace(t *testing.T) {
	workID, personalID := 1, 2
	app := NewApp(AppOptions{Board: &fakeBoardService{}, Sync: &fakeSyncService{}, Icons: theme.NewIcons("unicode"), Workspaces: []service.Workspace{
		{ID: workID, Name: "Work"},
		{ID: personalID, Name: "Personal"},
	}})
	app.SetWorkspaceDefaults(&personalID, &workID)

	model, _ := app.openImportOverlay()
	app = model.(App)
	importOverlay := app.activeOverlay.(overlay.ImportOverlay).SetResults([]service.RemoteSearchResult{{ID: "JIRA-1", Summary: "Ticket"}})
	_, cmd := importOverlay.Update(tea.KeyMsg{Type: tea.KeyEnter})
	msg := cmd().(overlay.ImportSelectedMsg)
	if msg.WorkspaceID == nil || *msg.WorkspaceID != workID {
		t.Fatalf("WorkspaceID = %v, want %d", msg.WorkspaceID, workID)
	}
}

func TestReviewViewOpensLoadsAndReturnsToBoard(t *testing.T) {
	reviews := &fakeReviewService{queue: []service.ReviewQueueItem{{TaskID: "REX-1", Title: "Test", Unreviewed: 2, Status: "ready"}}}
	app := newTestApp()
	app.SetReviewService(reviews)
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})

	app, cmd := updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'V'}})
	if cmd == nil {
		t.Fatal("V should load the review queue")
	}
	app, _ = updateApp(app, cmd())
	view := app.View()
	if !strings.Contains(view, "REVIEW QUEUE") || !strings.Contains(view, "2 unreviewed") {
		t.Fatalf("review queue not rendered:\n%s", view)
	}
	if !strings.Contains(view, "open") || !strings.Contains(view, "back") {
		t.Fatalf("review status hints not rendered:\n%s", view)
	}

	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	if strings.Contains(app.View(), "REVIEW QUEUE") {
		t.Fatal("q should return from review queue to board")
	}
}

func TestReviewQuestionInputTakesGlobalHelpKey(t *testing.T) {
	app := newTestApp()
	app.active = viewReview
	app.reviewView = review.New(nil)
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})
	app, _ = updateApp(app, review.TourLoadedMsg{View: &service.ReviewTourView{
		Tour:  store.ReviewTour{TaskID: "task-1"},
		Steps: []store.ReviewStep{{ID: "step-1", Title: "Test step"}},
	}})
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
	if app.overlayType != overlayNone {
		t.Fatal("question mark should type into review question, not open global help")
	}
	if !app.reviewView.InputFocused() || !strings.Contains(app.View(), "Question: ?") {
		t.Fatalf("question input did not receive ?: %s", app.View())
	}
}

func TestTargetedPRActionClearsProgressOnError(t *testing.T) {
	prSvc := &fakeTargetedPRService{err: errors.New("GitHub API: rate_limit")}
	app := NewApp(AppOptions{Board: &fakeBoardService{}, PRs: prSvc, Reports: &fakeReportService{}, Icons: theme.NewIcons("unicode")})
	model, cmd := app.runTargetedPRAction("REX-1", true)
	app = model.(App)
	updated, expiryCmd := app.Update(cmd())
	app = updated.(App)
	if expiryCmd == nil {
		t.Fatal("targeted PR failure should schedule status expiry")
	}
	app.statusBar, _ = app.statusBar.Update(tea.WindowSizeMsg{Width: 160})
	view := app.statusBar.View()
	if strings.Contains(view, "rediscovering") || !strings.Contains(view, "rate_limit") {
		t.Fatalf("status = %q", view)
	}
}

func TestTargetedPRActionClearsProgressAndShowsOutcome(t *testing.T) {
	for _, test := range []struct {
		name string
		meta *store.PRMeta
		want string
	}{
		{name: "linked", meta: &store.PRMeta{PRNumber: 42, SyncOutcome: "linked"}, want: "PR #42 linked"},
		{name: "no match", meta: &store.PRMeta{SyncOutcome: "no_match"}, want: "no matching PR found"},
		{name: "ambiguous", meta: &store.PRMeta{SyncOutcome: "ambiguous"}, want: "multiple matching PRs found"},
	} {
		t.Run(test.name, func(t *testing.T) {
			prSvc := &fakeTargetedPRService{status: test.meta}
			app := NewApp(AppOptions{Board: &fakeBoardService{}, PRs: prSvc, Reports: &fakeReportService{}, Icons: theme.NewIcons("unicode")})
			model, cmd := app.runTargetedPRAction("REX-1", true)
			app = model.(App)
			if !strings.Contains(app.statusBar.View(), "rediscovering") {
				app.statusBar, _ = app.statusBar.Update(tea.WindowSizeMsg{Width: 160})
			}
			msg := cmd()
			updated, expiryCmd := app.Update(msg)
			app = updated.(App)
			if expiryCmd == nil {
				t.Fatal("targeted PR outcome should schedule status expiry")
			}
			app.statusBar, _ = app.statusBar.Update(tea.WindowSizeMsg{Width: 160})
			view := app.statusBar.View()
			if strings.Contains(view, "rediscovering") || !strings.Contains(view, test.want) {
				t.Fatalf("status = %q, want outcome %q with progress cleared", view, test.want)
			}
		})
	}
}

func TestAppRoutesControlPRShortcutsWithoutOverridingReports(t *testing.T) {
	prSvc := &fakeTargetedPRService{}
	app := NewApp(AppOptions{Board: &fakeBoardService{}, PRs: prSvc, Reports: &fakeReportService{}, Icons: theme.NewIcons("unicode")})
	load := app.board.Init()
	loaded, _ := app.Update(load())
	app = loaded.(App)

	updated, cmd := app.Update(tea.KeyMsg{Type: tea.KeyCtrlR})
	app = updated.(App)
	msg := cmd()
	updated, actionCmd := app.Update(msg)
	app = updated.(App)
	_ = actionCmd()
	if prSvc.refreshed != "REX-1" {
		t.Fatalf("refreshed = %q", prSvc.refreshed)
	}

	updated, cmd = app.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
	app = updated.(App)
	msg = cmd()
	_, actionCmd = app.Update(msg)
	_ = actionCmd()
	if prSvc.rediscovered != "REX-1" {
		t.Fatalf("rediscovered = %q", prSvc.rediscovered)
	}

	updated, _ = app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("T")})
	if updated.(App).active != viewReport {
		t.Fatal("T no longer opens reporting")
	}
}

func TestQuitOnQ(t *testing.T) {
	app := newTestApp()
	_, cmd := app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	if cmd == nil {
		t.Fatal("q should return a command")
	}
	msg := cmd()
	if _, ok := msg.(tea.QuitMsg); !ok {
		t.Errorf("q should return tea.Quit, got %T", msg)
	}
}

func TestWindowResizePropagation(t *testing.T) {
	app := newTestApp()
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})
	if app.width != 100 {
		t.Errorf("width = %d, want 100", app.width)
	}
	if app.height != 30 {
		t.Errorf("height = %d, want 30", app.height)
	}
}

func TestViewComposition(t *testing.T) {
	app := newTestApp()
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})
	view := app.View()
	if view == "" {
		t.Error("view should not be empty")
	}
	lines := strings.Split(view, "\n")
	if len(lines) < 2 {
		t.Errorf("view should have multiple lines, got %d", len(lines))
	}
}

func TestNavigationDelegatedToBoard(t *testing.T) {
	app := newTestApp()
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})
	for _, key := range []rune{'h', 'j', 'k', 'l'} {
		_, cmd := app.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{key}})
		if cmd != nil {
			msg := cmd()
			if _, ok := msg.(tea.QuitMsg); ok {
				t.Errorf("key %c should not quit", key)
			}
		}
	}
}

func initTestApp() App {
	app := newTestApp()
	// Simulate Init loading data
	cmd := app.Init()
	if cmd != nil {
		msg := cmd()
		app, _ = updateApp(app, msg)
	}
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})
	return app
}

func TestEnterOpensDetail(t *testing.T) {
	app := initTestApp()
	if app.active != viewBoard {
		t.Fatalf("should start at viewBoard, got %d", app.active)
	}

	// Press enter — board returns OpenDetailMsg
	app, cmd := updateApp(app, tea.KeyMsg{Type: tea.KeyEnter})
	// The board should return a command that yields OpenDetailMsg
	if cmd != nil {
		msg := cmd()
		if openMsg, ok := msg.(board.OpenDetailMsg); ok {
			// Now the app should handle this message and switch to detail
			app, _ = updateApp(app, openMsg)
		}
	}
	// After handling OpenDetailMsg, check that we're in detail view
	if app.active != viewDetail {
		t.Errorf("should be in viewDetail, got %d", app.active)
	}
}

func TestEscReturnsToBoard(t *testing.T) {
	app := initTestApp()

	// Navigate to detail via OpenDetailMsg
	app, _ = updateApp(app, board.OpenDetailMsg{CardKey: "REX-1"})
	if app.active != viewDetail {
		t.Fatalf("should be in viewDetail, got %d", app.active)
	}

	// Handle CardLoadedMsg
	card := &service.CardDetail{
		ID: "REX-1", Title: "Test", DescriptionMD: "desc", Status: "Backlog",
	}
	app, _ = updateApp(app, detail.CardLoadedMsg{Card: card})

	// Press esc — detail returns BackToBoard cmd
	app, cmd := updateApp(app, tea.KeyMsg{Type: tea.KeyEsc})
	if cmd != nil {
		msg := cmd()
		if _, ok := msg.(detail.BackToBoard); ok {
			app, _ = updateApp(app, msg)
		}
	}
	if app.active != viewBoard {
		t.Errorf("should be in viewBoard after esc, got %d", app.active)
	}
}

func TestClipboardWarningWhenUnavailable(t *testing.T) {
	// Create app with a nil clipboard to simulate unavailable
	app := newTestApp()
	app.clip = nil // no clipboard
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})

	// Check that the init returns a clipboard warning cmd
	// The actual warning is handled via Init in the real app
	// For this test we just verify the app handles it gracefully
}

func TestDirectWorkspaceMoveMessagesOpenExistingPicker(t *testing.T) {
	for _, msg := range []tea.Msg{
		board.OpenMoveWorkspaceMsg{CardKey: "REX-1"},
		detail.OpenMoveWorkspaceOverlay{TaskID: "REX-1"},
	} {
		app := initTestApp()
		updated, _ := updateApp(app, msg)
		if updated.overlayType != overlayMoveWorkspace {
			t.Fatalf("message %T opened overlay %v, want workspace picker", msg, updated.overlayType)
		}
		if _, ok := updated.activeOverlay.(overlay.MoveWorkspaceOverlay); !ok {
			t.Fatalf("message %T opened %T, want MoveWorkspaceOverlay", msg, updated.activeOverlay)
		}
	}
}

func TestWorkspaceAssignmentUsesServiceAndRefreshesBoard(t *testing.T) {
	svc := &fakeBoardService{}
	app := newTestAppWithBoardService(svc)
	workspaceID := 7
	updated, cmd := updateApp(app, overlay.WorkspaceAssignedMsg{TaskID: "REX-1", WorkspaceID: &workspaceID})
	if svc.workspaceTask != "REX-1" || svc.workspaceID == nil || *svc.workspaceID != workspaceID {
		t.Fatalf("workspace update = %q %v", svc.workspaceTask, svc.workspaceID)
	}
	if cmd == nil {
		t.Fatal("successful assignment did not refresh board")
	}
	if _, ok := cmd().(board.DataLoadedMsg); !ok {
		t.Fatalf("refresh command returned %T", cmd())
	}
	if updated.overlayType != overlayNone {
		t.Fatal("successful assignment did not close overlay")
	}
}

func TestWorkspaceAssignmentErrorReachesStatusBar(t *testing.T) {
	svc := &fakeBoardService{workspaceError: errors.New("denied")}
	app := newTestAppWithBoardService(svc)
	_, cmd := updateApp(app, overlay.WorkspaceAssignedMsg{TaskID: "REX-1"})
	if cmd == nil {
		t.Fatal("failed assignment returned no feedback")
	}
	msg, ok := cmd().(statusbar.ErrorMsg)
	if !ok || msg.Text != "workspace: denied" {
		t.Fatalf("feedback = %#v", cmd())
	}
}

func TestMoveOverlayRoutesKeysAndReturnsResult(t *testing.T) {
	app := initTestApp()
	// Open move overlay via board.OpenMoveMsg
	app, _ = updateApp(app, board.OpenMoveMsg{CardKey: "REX-1"})
	if app.overlayType == overlayNone {
		t.Fatal("overlay should be active after OpenMoveMsg")
	}
	// Keys should route to overlay — press j then enter to select column
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	app, cmd := updateApp(app, tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("enter in move overlay should produce a command")
	}
	msg := cmd()
	selected, ok := msg.(overlay.MoveSelectedMsg)
	if !ok {
		t.Fatalf("expected MoveSelectedMsg, got %T", msg)
	}
	if selected.TaskID != "REX-1" {
		t.Errorf("taskID = %q, want REX-1", selected.TaskID)
	}
	// Handle the move — overlay should close
	app, _ = updateApp(app, selected)
	if app.overlayType != overlayNone {
		t.Error("overlay should be closed after move completes")
	}
}

func TestOverlayEscDismisses(t *testing.T) {
	app := initTestApp()
	app, _ = updateApp(app, board.OpenMoveMsg{CardKey: "REX-1"})
	if app.overlayType == overlayNone {
		t.Fatal("overlay should be active")
	}
	// Press esc — should produce MoveCancelledMsg
	app, cmd := updateApp(app, tea.KeyMsg{Type: tea.KeyEsc})
	if cmd != nil {
		msg := cmd()
		app, _ = updateApp(app, msg)
	}
	if app.overlayType != overlayNone {
		t.Error("overlay should be dismissed after esc")
	}
}

func TestSlashOpensSearchOverlay(t *testing.T) {
	app := initTestApp()
	// Press / to open search
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	if app.overlayType != overlaySearch {
		t.Fatalf("overlayType = %d, want overlaySearch (%d)", app.overlayType, overlaySearch)
	}
}

func TestSearchSelectionOpensArchivedCardDetail(t *testing.T) {
	app := initTestApp()
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})

	app, cmd := updateApp(app, overlay.SearchSelectedMsg{CardID: "ARCHIVED-1"})
	if cmd == nil {
		t.Fatal("search selection did not produce a detail command")
	}
	app, _ = updateApp(app, cmd())

	if app.active != viewDetail {
		t.Fatalf("active view = %d, want detail view", app.active)
	}
	if app.detail.TaskID() != "ARCHIVED-1" {
		t.Fatalf("detail task = %q, want ARCHIVED-1", app.detail.TaskID())
	}
	if app.overlayType != overlayNone {
		t.Fatalf("overlay type = %d, want none", app.overlayType)
	}
}

func TestSearchQueryTriggersServiceCall(t *testing.T) {
	app := initTestApp()
	// Open search
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	// Type 'R' — this should produce a SearchQueryChangedMsg
	app, cmd := updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'R'}})
	if cmd == nil {
		t.Fatal("typing in search should produce a command")
	}
	// Execute the command chain — SearchQueryChangedMsg triggers search
	msg := cmd()
	if qMsg, ok := msg.(overlay.SearchQueryChangedMsg); ok {
		app, cmd = updateApp(app, qMsg)
		// Should produce SearchResultsMsg
		if cmd != nil {
			msg = cmd()
			if rMsg, ok := msg.(SearchResultsMsg); ok {
				_, _ = updateApp(app, rMsg)
			}
		}
	}
}

func TestNKeyOpensCreateOverlay(t *testing.T) {
	app := initTestApp()
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if app.overlayType != overlayCreate {
		t.Fatalf("overlayType = %d, want overlayCreate (%d)", app.overlayType, overlayCreate)
	}
}

func TestCreateTaskMsgCreatesAndClosesOverlay(t *testing.T) {
	app := initTestApp()
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if app.overlayType != overlayCreate {
		t.Fatal("create overlay should be open")
	}
	// Send CreateTaskMsg directly
	app, _ = updateApp(app, overlay.CreateTaskMsg{Title: "New task", Column: "Backlog", Priority: "High"})
	if app.overlayType != overlayNone {
		t.Error("overlay should be closed after create")
	}
}

func TestCreateCancelledMsgClosesOverlay(t *testing.T) {
	app := initTestApp()
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'n'}})
	if app.overlayType != overlayCreate {
		t.Fatal("create overlay should be open")
	}
	app, _ = updateApp(app, overlay.CreateCancelledMsg{})
	if app.overlayType != overlayNone {
		t.Error("overlay should be closed after cancel")
	}
}

func TestSearchEscDismisses(t *testing.T) {
	app := initTestApp()
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	if app.overlayType != overlaySearch {
		t.Fatal("search should be open")
	}
	// Press esc
	app, cmd := updateApp(app, tea.KeyMsg{Type: tea.KeyEsc})
	if cmd != nil {
		msg := cmd()
		app, _ = updateApp(app, msg)
	}
	if app.overlayType != overlayNone {
		t.Error("search should be dismissed after esc")
	}
}

func TestQuestionMarkOpensHelp(t *testing.T) {
	app := initTestApp()
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
	if app.overlayType != overlayHelp {
		t.Fatalf("overlayType = %d, want overlayHelp (%d)", app.overlayType, overlayHelp)
	}
}

func TestQuestionMarkFromDetailOpensHelp(t *testing.T) {
	app := initTestApp()
	app, _ = updateApp(app, board.OpenDetailMsg{CardKey: "REX-1"})
	if app.active != viewDetail {
		t.Fatal("should be in detail")
	}
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
	if app.overlayType != overlayHelp {
		t.Error("? should open help from detail view")
	}
}

func TestQuestionMarkReplacesActiveOverlay(t *testing.T) {
	app := initTestApp()
	// Open move overlay first
	app, _ = updateApp(app, board.OpenMoveMsg{CardKey: "REX-1"})
	if app.overlayType != overlayMove {
		t.Fatal("should have move overlay")
	}
	// ? should replace it with help
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
	if app.overlayType != overlayHelp {
		t.Errorf("overlayType = %d, want overlayHelp", app.overlayType)
	}
}

func TestHelpEscDismisses(t *testing.T) {
	app := initTestApp()
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'?'}})
	// esc in help overlay
	app, cmd := updateApp(app, tea.KeyMsg{Type: tea.KeyEsc})
	if cmd != nil {
		msg := cmd()
		app, _ = updateApp(app, msg)
	}
	if app.overlayType != overlayNone {
		t.Error("help should be dismissed after esc")
	}
}

func TestShiftAOpensAgentView(t *testing.T) {
	app := initTestApp()
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'A'}})
	if app.active != viewAgents {
		t.Errorf("active = %d, want viewAgents (%d)", app.active, viewAgents)
	}
}

func TestAgentViewEscReturnsToBoard(t *testing.T) {
	app := initTestApp()
	// Switch to agent view
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'A'}})
	if app.active != viewAgents {
		t.Fatalf("active = %d, want viewAgents", app.active)
	}
	// esc from agent view produces ReturnToBoardMsg
	app, cmd := updateApp(app, tea.KeyMsg{Type: tea.KeyEsc})
	if cmd != nil {
		msg := cmd()
		app, _ = updateApp(app, msg)
	}
	if app.active != viewBoard {
		t.Errorf("active = %d, want viewBoard after esc", app.active)
	}
}

func TestAgentViewQReturnsToBoard(t *testing.T) {
	app := initTestApp()
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'A'}})
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'q'}})
	if app.active != viewBoard {
		t.Errorf("active = %d, want viewBoard after q", app.active)
	}
}

func TestAgentViewRendering(t *testing.T) {
	app := initTestApp()
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'A'}})
	view := app.View()
	if view == "" {
		t.Error("agent view should not be empty")
	}
}

func TestDeleteFromBoardOpensOverlay(t *testing.T) {
	app := initTestApp()
	// Board sends OpenDeleteMsg (from 'd' key on selected card)
	app, _ = updateApp(app, board.OpenDeleteMsg{CardKey: "REX-1"})
	if app.overlayType != overlayDelete {
		t.Fatalf("overlayType = %d, want overlayDelete (%d)", app.overlayType, overlayDelete)
	}
}

func TestDeleteFromDetailOpensOverlay(t *testing.T) {
	app := initTestApp()
	app, _ = updateApp(app, board.OpenDetailMsg{CardKey: "REX-1"})
	// Detail sends OpenDeleteOverlay (from 'D' key)
	app, _ = updateApp(app, detail.OpenDeleteOverlay{TaskID: "REX-1"})
	if app.overlayType != overlayDelete {
		t.Fatalf("overlayType = %d, want overlayDelete (%d)", app.overlayType, overlayDelete)
	}
}

func TestDeleteConfirmedClosesOverlayAndRefreshes(t *testing.T) {
	app := initTestApp()
	app, _ = updateApp(app, board.OpenDeleteMsg{CardKey: "REX-1"})
	// Confirm deletion
	app, cmd := updateApp(app, overlay.DeleteConfirmedMsg{TaskID: "REX-1"})
	if app.overlayType != overlayNone {
		t.Error("overlay should be closed after delete confirmed")
	}
	// Should produce a board refresh command
	if cmd == nil {
		t.Error("expected a board refresh command after delete")
	}
}

func TestDeleteConfirmedFromDetailReturnsToBoard(t *testing.T) {
	app := initTestApp()
	app, _ = updateApp(app, board.OpenDetailMsg{CardKey: "REX-1"})
	app, _ = updateApp(app, detail.OpenDeleteOverlay{TaskID: "REX-1"})
	// Confirm deletion while in detail view
	app, _ = updateApp(app, overlay.DeleteConfirmedMsg{TaskID: "REX-1"})
	if app.active != viewBoard {
		t.Errorf("should return to board after deleting from detail, got %d", app.active)
	}
}

func TestDeleteCancelledClosesOverlay(t *testing.T) {
	app := initTestApp()
	app, _ = updateApp(app, board.OpenDeleteMsg{CardKey: "REX-1"})
	app, _ = updateApp(app, overlay.DeleteCancelledMsg{})
	if app.overlayType != overlayNone {
		t.Error("overlay should be closed after cancel")
	}
}

// Import overlay tests

func TestWorktreeSubmitShowsProgressWhileCreationIsPending(t *testing.T) {
	worktrees := &fakeWorktreeService{
		createStarted: make(chan string, 1),
		createRelease: make(chan struct{}),
	}
	app := initTestApp()
	app.SetWorktreeService(worktrees)
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})

	app, cmd := updateApp(app, overlay.WorktreeSubmitMsg{TaskID: "REX-1", PrimaryDir: "/repo", Branch: "rex-1", BaseBranch: "main"})
	if !strings.Contains(app.View(), "creating worktree for REX-1...") {
		t.Fatalf("pending worktree status not rendered: %s", app.View())
	}

	result := make(chan tea.Msg, 1)
	go func() { result <- cmd() }()
	if got := <-worktrees.createStarted; got != "REX-1" {
		t.Fatalf("worktree started for %q, want REX-1", got)
	}
	select {
	case <-result:
		t.Fatal("worktree completed before creation was released")
	default:
	}
	if !strings.Contains(app.View(), "creating worktree for REX-1...") {
		t.Fatal("pending worktree status disappeared while creation was blocked")
	}
	close(worktrees.createRelease)
	<-result
}

func TestWorktreeCreationCompletionReloadsBoardAndClearsProgress(t *testing.T) {
	app := initTestApp()
	app.SetWorktreeService(&fakeWorktreeService{})
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})

	app, cmd := updateApp(app, overlay.WorktreeSubmitMsg{TaskID: "REX-1", PrimaryDir: "/repo", Branch: "rex-1", BaseBranch: "main"})
	app, refreshCmd := updateApp(app, cmd())
	if refreshCmd == nil {
		t.Fatal("successful creation should reload the board")
	}
	view := app.View()
	if strings.Contains(view, "creating worktree for REX-1...") {
		t.Fatal("creation progress should clear when yg exits")
	}
	if !strings.Contains(view, "worktree created") {
		t.Fatalf("success message not rendered: %s", view)
	}
}

func TestWorktreeCreationFailureClearsProgressAndShowsError(t *testing.T) {
	app := initTestApp()
	app.SetWorktreeService(&fakeWorktreeService{createErr: errors.New("hook failed")})
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})

	app, cmd := updateApp(app, overlay.WorktreeSubmitMsg{TaskID: "REX-1", PrimaryDir: "/repo", Branch: "rex-1", BaseBranch: "main"})
	app, refreshCmd := updateApp(app, cmd())
	if refreshCmd != nil {
		t.Fatal("failed creation should not reload the board")
	}
	view := app.View()
	if strings.Contains(view, "creating worktree for REX-1...") {
		t.Fatal("creation progress should clear after failure")
	}
	if !strings.Contains(view, "worktree failed: hook failed") {
		t.Fatalf("worktree error not rendered: %s", view)
	}
}

func TestWorktreeHookRefreshShowsIconWithoutClearingPendingProgress(t *testing.T) {
	boardSvc := &fakeBoardService{}
	worktrees := &fakeWorktreeService{
		createStarted: make(chan string, 1),
		createRelease: make(chan struct{}),
	}
	app := NewApp(AppOptions{Board: boardSvc, Icons: theme.NewIcons("unicode")})
	app.SetWorktreeService(worktrees)
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})
	app, _ = updateApp(app, app.board.Init()())

	app, createCmd := updateApp(app, overlay.WorktreeSubmitMsg{TaskID: "REX-1", PrimaryDir: "/repo", Branch: "rex-1", BaseBranch: "main"})
	result := make(chan tea.Msg, 1)
	go func() { result <- createCmd() }()
	<-worktrees.createStarted

	boardSvc.hasWorktree = true // the delayed yg hook persisted metadata
	app, refreshCmd := updateApp(app, cardUpdateMsg{})
	if refreshCmd == nil {
		t.Fatal("worktree change notification should reload the board")
	}
	app, _ = updateApp(app, app.board.Init()())
	view := app.View()
	if !strings.Contains(view, theme.NewIcons("unicode").Worktree) {
		t.Fatalf("hook refresh did not reveal worktree icon: %s", view)
	}
	if !strings.Contains(view, "creating worktree for REX-1...") {
		t.Fatalf("hook refresh cleared pending creation status: %s", view)
	}

	close(worktrees.createRelease)
	<-result
}

func TestImportKeyOpensOverlayWhenSyncAvailable(t *testing.T) {
	app := NewApp(AppOptions{Board: &fakeBoardService{}, Sync: &fakeSyncService{}, Icons: theme.NewIcons("unicode")})
	cmd := app.Init()
	if cmd != nil {
		msg := cmd()
		app, _ = updateApp(app, msg)
	}
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})

	app, _ = updateApp(app, board.OpenImportMsg{})
	if app.overlayType != overlayImport {
		t.Fatalf("overlayType = %d, want overlayImport (%d)", app.overlayType, overlayImport)
	}
}

func TestImportKeyNoOpWithoutSync(t *testing.T) {
	app := initTestApp() // no syncSvc
	app, _ = updateApp(app, board.OpenImportMsg{})
	if app.overlayType != overlayNone {
		t.Error("import overlay should not open without sync service")
	}
}

func TestImportSelectedShowsProgressWhileRequestIsPending(t *testing.T) {
	boardSvc := &fakeBoardService{}
	syncSvc := &fakeSyncService{
		importStarted: make(chan string, 1),
		importRelease: make(chan struct{}),
		board:         boardSvc,
	}
	app := NewApp(AppOptions{Board: boardSvc, Sync: syncSvc, Icons: theme.NewIcons("unicode")})
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})
	app, _ = updateApp(app, board.OpenImportMsg{})

	app, cmd := updateApp(app, overlay.ImportSelectedMsg{TicketID: "REX-42"})
	if app.overlayType != overlayNone {
		t.Error("overlay should close when import starts")
	}
	if !strings.Contains(app.View(), "importing REX-42...") {
		t.Fatalf("pending import status not rendered: %s", app.View())
	}

	result := make(chan tea.Msg, 1)
	go func() { result <- cmd() }()
	if got := <-syncSvc.importStarted; got != "REX-42" {
		t.Fatalf("import started for %q, want REX-42", got)
	}
	select {
	case <-result:
		t.Fatal("import completed before the remote request was released")
	default:
	}
	if !strings.Contains(app.View(), "importing REX-42...") {
		t.Fatal("pending import status disappeared while request was blocked")
	}
	close(syncSvc.importRelease)
	<-result
}

func TestImportSuccessKeepsProgressUntilTicketAppearsOnBoard(t *testing.T) {
	boardSvc := &fakeBoardService{}
	syncSvc := &fakeSyncService{board: boardSvc}
	app := NewApp(AppOptions{Board: boardSvc, Sync: syncSvc, Icons: theme.NewIcons("unicode")})
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})
	app, _ = updateApp(app, board.OpenImportMsg{})

	app, cmd := updateApp(app, overlay.ImportSelectedMsg{TicketID: "REX-42"})
	app, refreshCmd := updateApp(app, cmd())
	if refreshCmd == nil {
		t.Fatal("successful import should reload the board")
	}
	if !strings.Contains(app.View(), "importing REX-42...") {
		t.Fatal("progress should remain visible until the board reload completes")
	}

	app, _ = updateApp(app, refreshCmd())
	if strings.Contains(app.View(), "importing REX-42...") {
		t.Fatal("progress should clear once the imported ticket is visible")
	}
	selected := app.board.SelectedCard()
	if selected == nil || selected.Key != "REX-42" {
		t.Fatalf("selected card = %+v, want imported REX-42", selected)
	}
}

func TestImportFailureClearsProgressAndShowsError(t *testing.T) {
	boardSvc := &fakeBoardService{}
	syncSvc := &fakeSyncService{importErr: errors.New("jira timed out")}
	app := NewApp(AppOptions{Board: boardSvc, Sync: syncSvc, Icons: theme.NewIcons("unicode")})
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})
	app, _ = updateApp(app, board.OpenImportMsg{})

	app, cmd := updateApp(app, overlay.ImportSelectedMsg{TicketID: "REX-42"})
	app, next := updateApp(app, cmd())
	if next != nil {
		t.Fatal("failed import should not reload the board")
	}
	view := app.View()
	if strings.Contains(view, "importing REX-42...") {
		t.Fatal("progress should clear after an import failure")
	}
	if !strings.Contains(view, "import failed: jira timed out") {
		t.Fatalf("import error not rendered: %s", view)
	}
}

func TestImportCancelledClosesOverlay(t *testing.T) {
	app := NewApp(AppOptions{Board: &fakeBoardService{}, Sync: &fakeSyncService{}, Icons: theme.NewIcons("unicode")})
	cmd := app.Init()
	if cmd != nil {
		msg := cmd()
		app, _ = updateApp(app, msg)
	}
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})
	app, _ = updateApp(app, board.OpenImportMsg{})
	app, _ = updateApp(app, overlay.ImportCancelledMsg{})
	if app.overlayType != overlayNone {
		t.Error("overlay should close after cancel")
	}
}

func TestTitleEditOverlayOpenAndClose(t *testing.T) {
	app := initTestApp()
	app, _ = updateApp(app, detail.OpenTitleEditOverlay{TaskID: "REX-1", Title: "Test"})
	if app.overlayType != overlayTitleEdit {
		t.Fatalf("overlayType = %d, want overlayTitleEdit", app.overlayType)
	}
	// Cancel
	app, cmd := updateApp(app, tea.KeyMsg{Type: tea.KeyEsc})
	if cmd != nil {
		msg := cmd()
		app, _ = updateApp(app, msg)
	}
	if app.overlayType != overlayNone {
		t.Error("overlay should be closed after cancel")
	}
}

func TestTitleEditSubmitClosesOverlayAndRefreshes(t *testing.T) {
	app := initTestApp()
	app, _ = updateApp(app, detail.OpenTitleEditOverlay{TaskID: "REX-1", Title: "Test"})
	// Submit
	app, cmd := updateApp(app, overlay.TitleEditSubmitMsg{TaskID: "REX-1", Title: "New Title"})
	if app.overlayType != overlayNone {
		t.Error("overlay should be closed after submit")
	}
	if cmd == nil {
		t.Error("expected board refresh command")
	}
}

type fakeAgentService struct {
	killed         []string
	agents         []service.AgentSession
	durations      map[string]service.DurationData
	captureErr     bool // when true, CaptureOutput returns an error (agent not running)
	lastSpawnOpts  *service.AgentSpawnOptions
	resumeSession  *service.TaskResumeSession
	resumeErr      error
	defaultAdapter string
	lookupKind     string
	lookupTask     string
	lookupCalls    int
	groupTaskID    string
	group          *string
	sent           []string // task:message, from SendMessage
}

func (f *fakeAgentService) SpawnAgent(_ context.Context, _ string, _, _ int, opts ...service.AgentSpawnOptions) error {
	if len(opts) > 0 {
		f.lastSpawnOpts = &opts[0]
	}
	return nil
}
func (f *fakeAgentService) KillAgent(_ context.Context, taskID string) error {
	f.killed = append(f.killed, taskID)
	return nil
}
func (f *fakeAgentService) SetTaskGroup(_ context.Context, taskID string, group *string) error {
	f.groupTaskID, f.group = taskID, group
	return nil
}
func (f *fakeAgentService) ListAgents(_ context.Context) ([]service.AgentSession, error) {
	return f.agents, nil
}
func (f *fakeAgentService) ListAgentsByParent(_ context.Context, _ string) ([]service.AgentSession, error) {
	return nil, nil
}
func (f *fakeAgentService) ReconcileSessions(_ context.Context) error { return nil }
func (f *fakeAgentService) CaptureOutput(_ context.Context, _ string) (string, error) {
	if f.captureErr {
		return "", errors.New("not running")
	}
	return "", nil
}
func (f *fakeAgentService) AttachCmd(_ context.Context, _ string) (*exec.Cmd, error) {
	return nil, nil
}
func (f *fakeAgentService) GetTaskDurations(_ context.Context, _ []string) (map[string]service.DurationData, error) {
	if f.durations != nil {
		return f.durations, nil
	}
	return map[string]service.DurationData{}, nil
}
func (f *fakeAgentService) GetAgentDurations(ctx context.Context, ids []string) (map[string]service.DurationData, error) {
	return f.GetTaskDurations(ctx, ids)
}
func (f *fakeAgentService) GetAgentSummary(_ context.Context, _ string) (int, int, int, int, error) {
	return 0, 0, 0, 0, nil
}
func (f *fakeAgentService) SetAgentActivity(_ context.Context, _, _, _ string) error { return nil }
func (f *fakeAgentService) SpawnEphemeralAgent(_ context.Context, _ string, _, _ int, opts ...service.AgentSpawnOptions) error {
	if len(opts) > 0 {
		f.lastSpawnOpts = &opts[0]
	}
	return nil
}
func (f *fakeAgentService) LastSpawnConflicts() []service.AgentSpawnConflict { return nil }
func (f *fakeAgentService) RegisteredAdapters() []string                     { return nil }
func (f *fakeAgentService) NewWorkDefaults(context.Context, string) (service.NewWorkDefaults, error) {
	return service.NewWorkDefaults{Agent: f.DefaultAdapter()}, nil
}
func (f *fakeAgentService) NewWorkDefaultsFor(ctx context.Context, _ string, _ service.AgentSpawnOptions) (service.NewWorkDefaults, error) {
	return f.NewWorkDefaults(ctx, "")
}
func (f *fakeAgentService) DefaultAdapter() string                       { return f.defaultAdapter }
func (f *fakeAgentService) AdapterFor(kind string) service.AIToolAdapter { return nil }
func (f *fakeAgentService) GetStateTimeline(_ context.Context, _ string, _ time.Duration, _ int) ([]string, error) {
	return nil, nil
}
func (f *fakeAgentService) SetTaskNotifyEnabled(_ context.Context, _ string, _ bool) error {
	return nil
}
func (f *fakeAgentService) GetTaskNotifyEnabled(_ context.Context, _ string) (bool, error) {
	return false, nil
}
func (f *fakeAgentService) DiscoverChimera(context.Context, string) error { return nil }
func (f *fakeAgentService) GetTaskResumeSession(_ context.Context, taskID, agentKind string) (*service.TaskResumeSession, error) {
	f.lookupTask, f.lookupKind = taskID, agentKind
	f.lookupCalls++
	return f.resumeSession, f.resumeErr
}
func (f *fakeAgentService) ListPeers(context.Context, string, string, string) ([]service.AgentPeer, error) {
	return nil, nil
}
func (f *fakeAgentService) SendPeerMessage(context.Context, string, string, string) error { return nil }
func (f *fakeAgentService) BroadcastToPeers(context.Context, string, string, string, string) (service.AgentBroadcastResult, error) {
	return service.AgentBroadcastResult{}, nil
}
func (f *fakeAgentService) SendMessage(_ context.Context, taskID string, message string) error {
	f.sent = append(f.sent, taskID+":"+message)
	return nil
}
func (f *fakeAgentService) InterruptAgent(_ context.Context, _ string) error {
	return nil
}
func (f *fakeAgentService) ResolvePermission(_ context.Context, _ string, _ string, _ service.PermissionAction) error {
	return nil
}
func (f *fakeAgentService) AnswerQuestion(_ context.Context, _ string, _ string, _ service.QuestionAnswer) error {
	return nil
}
func (f *fakeAgentService) HasChimeraEndpoint(_ context.Context, _ string) bool {
	return false
}
func (f *fakeAgentService) GetAgentSession(_ context.Context, _ string) (*store.AgentSession, error) {
	return nil, fmt.Errorf("not found")
}

func TestBoardLoadProjectsRelatedAgentOntoAttributedCard(t *testing.T) {
	app := newTestApp()
	app.agentSvc = &fakeAgentService{agents: []service.AgentSession{{
		TaskID: "workflow-task", AttributionTaskID: "REX-1", Status: "running", Activity: "working",
	}}}
	msg := app.board.Init()()

	model, _ := app.Update(msg)
	updated := model.(App)
	card := updated.board.SelectedCard()
	if card == nil || card.Key != "REX-1" || !card.AgentActive || card.AgentState != "working" {
		t.Fatalf("related agent card = %#v", card)
	}
}

func TestAgentGroupSelectionPersistsAndRefreshes(t *testing.T) {
	agentSvc := &fakeAgentService{agents: []service.AgentSession{{TaskID: "TASK-1", Group: "backend"}}}
	app := newTestApp()
	app.agentSvc = agentSvc
	app.agentView.SetAgents(agentSvc.agents)
	app.SetGroupDefaults([]string{"frontend", "backend"})
	app.width, app.height = 100, 40

	model, _ := app.Update(agents.OpenGroupMsg{TaskID: "TASK-1", Group: "backend"})
	app = model.(App)
	if app.overlayType != overlayGroup {
		t.Fatalf("overlayType = %v, want group", app.overlayType)
	}

	model, cmd := app.Update(overlay.GroupSelectedMsg{TaskID: "TASK-1", Group: nil})
	app = model.(App)
	if cmd == nil {
		t.Fatal("expected persist command")
	}
	msg := cmd()
	if _, ok := msg.(agents.AgentsRefreshedMsg); !ok {
		t.Fatalf("message = %T, want AgentsRefreshedMsg", msg)
	}
	if agentSvc.groupTaskID != "TASK-1" || agentSvc.group != nil {
		t.Fatalf("persisted task/group = %q/%v", agentSvc.groupTaskID, agentSvc.group)
	}
}

func TestAgentGroupSelectionTellsOtherProcesses(t *testing.T) {
	agentSvc := &fakeAgentService{agents: []service.AgentSession{{TaskID: "TASK-1"}}}
	app := newTestApp()
	app.agentSvc = agentSvc
	var told []string
	app.SetTaskChangedNotifier(func(taskID string) { told = append(told, taskID) })

	group := "Autopilot"
	_, cmd := app.Update(overlay.GroupSelectedMsg{TaskID: "TASK-1", Group: &group})
	cmd()

	if len(told) != 1 || told[0] != "TASK-1" {
		t.Fatalf("told other processes of %v, want [TASK-1]", told)
	}
}

func runSpawnCommand(t *testing.T, cmd tea.Cmd) tea.Msg {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected spawn command")
	}
	batch, ok := cmd().(tea.BatchMsg)
	if !ok || len(batch) == 0 {
		t.Fatal("expected spawn batch")
	}
	return batch[0]()
}

func TestAgentSpawnWithStoredSessionPromptsAndResumes(t *testing.T) {
	for _, kind := range []string{"chimera", "claude-code", "codex"} {
		for _, selected := range []string{kind, ""} {
			for _, dir := range []string{"", "/selected"} {
				t.Run(kind+"/"+selected+"/"+dir, func(t *testing.T) {
					agentSvc := &fakeAgentService{resumeSession: &service.TaskResumeSession{AgentKind: kind, ID: "old-session", CWD: "/saved"}, defaultAdapter: "switched-profile"}
					app := newTestApp()
					app.agentSvc = agentSvc
					app.width, app.height = 100, 40
					model, _ := app.Update(overlay.AgentSpawnSubmitMsg{TaskID: "TASK-1", AgentKind: selected, WorkingDir: dir})
					app = model.(App)
					if app.overlayType != overlayAgentSession || agentSvc.lookupKind != selected || agentSvc.lookupTask != "TASK-1" {
						t.Fatalf("overlay/lookup = %v/%s/%s", app.overlayType, agentSvc.lookupKind, agentSvc.lookupTask)
					}
					label := map[string]string{"chimera": "Chimera", "claude-code": "Claude Code", "codex": "Codex"}[kind]
					if !strings.Contains(app.activeOverlay.View(), label) {
						t.Fatal("missing tool label")
					}
					_, choice := app.activeOverlay.Update(tea.KeyMsg{Type: tea.KeyEnter})
					_, cmd := app.Update(choice())
					runSpawnCommand(t, cmd)
					want := service.AgentSpawnOptions{Start: service.StartTUI, AgentKind: kind, WorkingDir: dir, SessionPolicy: "resume", ResumeSessionID: "old-session", ResumeWorkingDir: "/saved"}
					if agentSvc.lastSpawnOpts == nil || !reflect.DeepEqual(*agentSvc.lastSpawnOpts, want) {
						t.Fatalf("spawn options = %+v, want %+v", agentSvc.lastSpawnOpts, want)
					}
				})
			}
		}
	}
}

func TestAgentSessionNewAndCancel(t *testing.T) {
	for _, key := range []string{"n", "esc"} {
		t.Run(key, func(t *testing.T) {
			svc := &fakeAgentService{resumeSession: &service.TaskResumeSession{AgentKind: "codex", ID: "old-session", CWD: "/saved"}}
			app := newTestApp()
			app.agentSvc = svc
			model, _ := app.Update(overlay.AgentSpawnSubmitMsg{TaskID: "TASK-1", WorkingDir: "/selected"})
			app = model.(App)
			keyMsg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)}
			if key == "esc" {
				keyMsg = tea.KeyMsg{Type: tea.KeyEsc}
			}
			_, choice := app.activeOverlay.Update(keyMsg)
			model, cmd := app.Update(choice())
			if model.(App).overlayType != overlayNone {
				t.Fatal("overlay still open")
			}
			if key == "esc" {
				if cmd != nil || svc.lastSpawnOpts != nil {
					t.Fatal("cancel spawned an agent")
				}
				return
			}
			runSpawnCommand(t, cmd)
			want := service.AgentSpawnOptions{Start: service.StartTUI, WorkingDir: "/selected", SessionPolicy: "new", ResumeSessionID: "old-session"}
			if svc.lastSpawnOpts == nil || !reflect.DeepEqual(*svc.lastSpawnOpts, want) {
				t.Fatalf("new options = %+v", svc.lastSpawnOpts)
			}
		})
	}
}

func TestAgentSpawnWithoutSavedSessionAndEphemeral(t *testing.T) {
	for _, taskID := range []string{"TASK-1", ""} {
		t.Run(taskID, func(t *testing.T) {
			svc := &fakeAgentService{}
			if taskID == "" {
				svc.resumeSession = &service.TaskResumeSession{ID: "ignored"}
			}
			app := newTestApp()
			app.agentSvc = svc
			model, cmd := app.Update(overlay.AgentSpawnSubmitMsg{TaskID: taskID, AgentKind: "codex", WorkingDir: "/selected"})
			if model.(App).overlayType != overlayNone {
				t.Fatal("unexpected session choice")
			}
			runSpawnCommand(t, cmd)
			want := service.AgentSpawnOptions{Start: service.StartTUI, AgentKind: "codex", WorkingDir: "/selected"}
			if svc.lastSpawnOpts == nil || !reflect.DeepEqual(*svc.lastSpawnOpts, want) {
				t.Fatalf("spawn options = %+v", svc.lastSpawnOpts)
			}
			if taskID == "" && svc.lookupCalls != 0 {
				t.Fatal("ephemeral spawn queried task session")
			}
		})
	}
}

func TestAgentSessionLookupErrorIsVisible(t *testing.T) {
	svc := &fakeAgentService{resumeErr: errors.New("storage unavailable")}
	app := newTestApp()
	app.agentSvc = svc
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 40})
	model, cmd := app.Update(overlay.AgentSpawnSubmitMsg{TaskID: "TASK-1", AgentKind: "codex"})
	app = model.(App)
	if cmd == nil {
		t.Fatal("expected lookup error")
	}
	msg, ok := cmd().(statusbar.ErrorMsg)
	if !ok || !strings.Contains(msg.Text, "storage unavailable") {
		t.Fatalf("error = %+v", msg)
	}
	model, _ = app.Update(msg)
	if !strings.Contains(model.(App).View(), "storage unavailable") {
		t.Fatal("lookup error not rendered")
	}
	if svc.lastSpawnOpts != nil || app.overlayType != overlayNone {
		t.Fatal("lookup failure continued launch")
	}
}

func TestDurationDataFlowsToBoard(t *testing.T) {
	agentSvc := &fakeAgentService{
		agents: []service.AgentSession{
			{TaskID: "REX-1", Status: "running", Activity: "working", StartedAt: time.Now()},
		},
		durations: map[string]service.DurationData{
			"REX-1": {Working: 45 * time.Minute, Waiting: 10 * time.Minute},
		},
	}

	app := NewApp(AppOptions{Board: &fakeBoardService{}, Agents: agentSvc, Icons: theme.NewIcons("unicode")})
	cmd := app.Init()
	if cmd != nil {
		msg := cmd()
		app, _ = updateApp(app, msg)
	}
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})

	// After DataLoadedMsg, the board should have duration data on cards
	card := app.board.SelectedCard()
	if card == nil {
		t.Fatal("expected a selected card")
	}
	if card.WorkingDuration != 45*time.Minute {
		t.Errorf("WorkingDuration = %v, want 45m", card.WorkingDuration)
	}
	if card.WaitingDuration != 10*time.Minute {
		t.Errorf("WaitingDuration = %v, want 10m", card.WaitingDuration)
	}
}

func TestBoardSelectionPreservedAfterDetailReturn(t *testing.T) {
	app := initTestApp()
	// Move cursor down
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})

	// Go to detail and back
	app, _ = updateApp(app, board.OpenDetailMsg{CardKey: "REX-1"})
	app, _ = updateApp(app, detail.BackToBoard{})

	if app.active != viewBoard {
		t.Errorf("should be in viewBoard, got %d", app.active)
	}
	// Board model should preserve its state (no re-initialization)
}

func TestShiftTOpensReportView(t *testing.T) {
	app := initTestApp()
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'T'}})
	if app.active != viewReport {
		t.Errorf("expected viewReport, got %d", app.active)
	}
}

func TestReportViewEscReturnsToBoard(t *testing.T) {
	app := initTestApp()
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'T'}})
	if app.active != viewReport {
		t.Fatalf("expected viewReport, got %d", app.active)
	}
	// Report view returns ReturnToBoardMsg on esc
	app, _ = updateApp(app, report.ReturnToBoardMsg{})
	if app.active != viewBoard {
		t.Errorf("expected viewBoard after esc, got %d", app.active)
	}
}

func TestReportViewCopyReportMsg(t *testing.T) {
	app := initTestApp()
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'T'}})
	// CopyReportMsg should not panic even without clipboard
	app, _ = updateApp(app, report.CopyReportMsg{Markdown: "# Test Report"})
	if app.active != viewReport {
		t.Errorf("should still be in report view, got %d", app.active)
	}
}

func TestReportLoadedMsgForwardedRegardlessOfView(t *testing.T) {
	app := initTestApp()
	// Load report while in board view — should not panic
	app, _ = updateApp(app, report.ReportLoadedMsg{
		Report: &service.Report{Period: analytics.Today()},
	})
	// No panic = pass
}

func TestAKeyOpensTaskSpawnOverlay(t *testing.T) {
	// CaptureOutput error means agent is not running; overlay opens instead of spawning
	agentSvc := &fakeAgentService{captureErr: true}
	app := NewApp(AppOptions{Board: &fakeBoardService{}, Agents: agentSvc, Reports: &fakeReportService{}, Icons: theme.NewIcons("unicode"), WorkDir: "/workspace"})
	// Init + load board data
	cmd := app.Init()
	if cmd != nil {
		msg := cmd()
		app, _ = updateApp(app, msg)
	}
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})

	// Press 'a' — should open the spawn overlay for the selected card
	app, cmd = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if app.overlayType != overlayAgentSpawn {
		t.Fatalf("expected overlayAgentSpawn, got overlay %d", app.overlayType)
	}
	if app.activeOverlay == nil {
		t.Fatal("expected activeOverlay to be set")
	}
	// Active view should still be board until spawn is confirmed
	if app.active != viewBoard {
		t.Errorf("expected still in viewBoard, got %d", app.active)
	}
	_ = cmd
}

func TestAKeySwitchesToAgentViewWhenRunning(t *testing.T) {
	// CaptureOutput succeeds means agent is already running; skip overlay
	agentSvc := &fakeAgentService{
		agents: []service.AgentSession{
			{TaskID: "REX-1", Status: "running"},
		},
	}
	app := NewApp(AppOptions{Board: &fakeBoardService{}, Agents: agentSvc, Reports: &fakeReportService{}, Icons: theme.NewIcons("unicode")})
	cmd := app.Init()
	if cmd != nil {
		msg := cmd()
		app, _ = updateApp(app, msg)
	}
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})

	app, cmd = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	// Should switch to agent view without opening overlay
	if app.overlayType != overlayNone {
		t.Errorf("expected no overlay, got %d", app.overlayType)
	}
	if app.active != viewAgents {
		t.Errorf("expected viewAgents, got %d", app.active)
	}
	// cmd should refresh agent list
	if cmd == nil {
		t.Fatal("expected refresh command")
	}
}

func TestTaskAgentSpawnDefaultsToRememberedDirectory(t *testing.T) {
	boardSvc := &fakeBoardService{codeContext: &service.CodeContextView{WorkingDir: "/repos/remembered"}}
	agentSvc := &fakeAgentService{captureErr: true}
	app := NewApp(AppOptions{Board: boardSvc, Agents: agentSvc, Reports: &fakeReportService{}, Icons: theme.NewIcons("unicode"), WorkDir: "/global"})
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})

	model, _ := app.openAgentSpawnOverlay("REX-1", "Test")
	app = model.(App)
	view := app.activeOverlay.View()
	if !strings.Contains(view, "/repos/remembered") {
		t.Fatalf("spawn overlay did not use remembered directory:\n%s", view)
	}
}

func TestTaskAgentSpawnWorktreePrecedesRememberedDirectory(t *testing.T) {
	boardSvc := &fakeBoardService{codeContext: &service.CodeContextView{WorkingDir: "/repos/remembered"}}
	agentSvc := &fakeAgentService{captureErr: true}
	app := NewApp(AppOptions{Board: boardSvc, Agents: agentSvc, Reports: &fakeReportService{}, Icons: theme.NewIcons("unicode"), WorkDir: "/global"})
	app.SetWorktreeService(&fakeWorktreeService{path: "/trees/task-1\n"})
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})

	model, _ := app.openAgentSpawnOverlay("REX-1", "Test")
	app = model.(App)
	view := app.activeOverlay.View()
	if !strings.Contains(view, "/trees/task-1") || strings.Contains(view, "/repos/remembered") {
		t.Fatalf("spawn overlay did not prefer worktree:\n%s", view)
	}
}

func TestTaskAgentSpawnFallsBackToGlobalDirectory(t *testing.T) {
	boardSvc := &fakeBoardService{cardError: errors.New("unavailable")}
	agentSvc := &fakeAgentService{captureErr: true}
	app := NewApp(AppOptions{Board: boardSvc, Agents: agentSvc, Reports: &fakeReportService{}, Icons: theme.NewIcons("unicode"), WorkDir: "/global"})
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})

	model, _ := app.openAgentSpawnOverlay("REX-1", "Test")
	app = model.(App)
	if view := app.activeOverlay.View(); !strings.Contains(view, "/global") {
		t.Fatalf("spawn overlay did not retain global fallback:\n%s", view)
	}
}

func TestAgentSpawnSubmitForTask(t *testing.T) {
	agentSvc := &fakeAgentService{captureErr: true}
	app := NewApp(AppOptions{Board: &fakeBoardService{}, Agents: agentSvc, Reports: &fakeReportService{}, Icons: theme.NewIcons("unicode"), WorkDir: "/workspace"})
	cmd := app.Init()
	if cmd != nil {
		msg := cmd()
		app, _ = updateApp(app, msg)
	}
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})

	// Open overlay
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if app.overlayType != overlayAgentSpawn {
		t.Fatalf("expected overlay open")
	}
	// Simulate submit with specific agent kind and CWD
	submit := overlay.AgentSpawnSubmitMsg{
		TaskID:     "REX-1",
		AgentKind:  "shell",
		WorkingDir: "/custom",
	}
	app, cmd = updateApp(app, submit)
	if app.overlayType != overlayNone {
		t.Error("overlay should be closed after submit")
	}
	if app.active != viewAgents {
		t.Errorf("expected viewAgents after task spawn submit, got %d", app.active)
	}
	if cmd == nil {
		t.Fatal("expected spawn command")
	}
	for _, c := range cmd().(tea.BatchMsg) {
		c()
	}
	if agentSvc.lastSpawnOpts == nil {
		t.Fatal("expected opts to be passed to SpawnAgent")
	}
	if agentSvc.lastSpawnOpts.AgentKind != "shell" {
		t.Errorf("AgentKind = %q, want shell", agentSvc.lastSpawnOpts.AgentKind)
	}
	if agentSvc.lastSpawnOpts.WorkingDir != "/custom" {
		t.Errorf("WorkingDir = %q, want /custom", agentSvc.lastSpawnOpts.WorkingDir)
	}
}

func TestAgentSpawnSubmitEphemeral(t *testing.T) {
	agentSvc := &fakeAgentService{}
	app := NewApp(AppOptions{Board: &fakeBoardService{}, Agents: agentSvc, Reports: &fakeReportService{}, Icons: theme.NewIcons("unicode"), WorkDir: "/workspace"})
	cmd := app.Init()
	if cmd != nil {
		msg := cmd()
		app, _ = updateApp(app, msg)
	}
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})

	// Switch to agent view, then press 's' to open overlay
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'A'}})
	app, keyCmd := updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'s'}})
	// Execute the command to get OpenAgentSpawnMsg
	if keyCmd != nil {
		openMsg := keyCmd()
		app, _ = updateApp(app, openMsg)
	}
	if app.overlayType != overlayAgentSpawn {
		t.Fatalf("expected overlay open, got overlay %d", app.overlayType)
	}
	// Submit ephemeral
	submit := overlay.AgentSpawnSubmitMsg{
		Title:      "Test ephemeral",
		AgentKind:  "shell",
		WorkingDir: "/tmp",
	}
	app, cmd = updateApp(app, submit)
	if app.overlayType != overlayNone {
		t.Error("overlay should be closed after submit")
	}
	// Active view should stay as agents (already was agents before)
	if app.active != viewAgents {
		t.Errorf("expected viewAgents after ephemeral spawn submit, got %d", app.active)
	}
	if cmd == nil {
		t.Fatal("expected spawn command")
	}
	// Execute the batched command to trigger SpawnEphemeralAgent side effects
	for _, c := range cmd().(tea.BatchMsg) {
		c()
	}
	if agentSvc.lastSpawnOpts == nil {
		t.Fatal("expected opts to be passed to SpawnEphemeralAgent")
	}
	if agentSvc.lastSpawnOpts.AgentKind != "shell" {
		t.Errorf("AgentKind = %q, want shell", agentSvc.lastSpawnOpts.AgentKind)
	}
}

func TestTKeyOpensTaskSpawnOverlay(t *testing.T) {
	agentSvc := &fakeAgentService{captureErr: true}
	app := NewApp(AppOptions{Board: &fakeBoardService{}, Agents: agentSvc, Reports: &fakeReportService{}, Icons: theme.NewIcons("unicode"), WorkDir: "/workspace"})
	cmd := app.Init()
	if cmd != nil {
		msg := cmd()
		app, _ = updateApp(app, msg)
	}
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})

	app, cmd = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'t'}})
	if app.overlayType != overlayAgentSpawn {
		t.Fatalf("expected overlayAgentSpawn from 't' key, got overlay %d", app.overlayType)
	}
}

func TestAgentSpawnSubmitSetsSelectTask(t *testing.T) {
	agentSvc := &fakeAgentService{captureErr: true}
	app := NewApp(AppOptions{Board: &fakeBoardService{}, Agents: agentSvc, Reports: &fakeReportService{}, Icons: theme.NewIcons("unicode"), WorkDir: "/workspace"})
	cmd := app.Init()
	if cmd != nil {
		msg := cmd()
		app, _ = updateApp(app, msg)
	}
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})

	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	app, cmd = updateApp(app, overlay.AgentSpawnSubmitMsg{TaskID: "REX-1"})
	if cmd == nil {
		t.Fatal("expected spawn command")
	}
	// Execute the batched command to find AgentsRefreshedMsg
	batch := cmd().(tea.BatchMsg)
	var foundMsg agents.AgentsRefreshedMsg
	for _, c := range batch {
		inner := c()
		if msg, ok := inner.(agents.AgentsRefreshedMsg); ok {
			foundMsg = msg
		}
	}
	if foundMsg.SelectTask != "REX-1" {
		t.Errorf("SelectTask = %q, want REX-1", foundMsg.SelectTask)
	}
}

// --- Agent action overlay integration tests ---

func runAgentActionCmd(app App, cmd tea.Cmd) App {
	if cmd == nil {
		return app
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		for _, c := range batch {
			app = runAgentActionCmd(app, c)
		}
		return app
	}
	if action, ok := msg.(agents.OpenAgentActionMsg); ok {
		app, _ = updateApp(app, action)
	}
	return app
}

func TestOpenAgentActionOverlay(t *testing.T) {
	app := newTestAppWithSwarm()
	cmd := app.Init()
	if cmd != nil {
		msg := cmd()
		app, _ = updateApp(app, msg)
	}
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})
	// Switch to agent view
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'A'}})
	if app.active != viewAgents {
		t.Fatalf("expected viewAgents, got %d", app.active)
	}
	// Feed swarm agent data
	app.agentView.SetAgents([]service.AgentSession{
		{ID: 1, TaskID: "st-abc", TmuxSession: "legato-st-abc", Command: "shell", Status: "running", Role: "backend", ParentTaskID: "swarm-1"},
	})
	// Press Shift+M — the agent view produces OpenAgentActionMsg via a command
	app, cmd = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'M'}})
	app = runAgentActionCmd(app, cmd)
	if app.overlayType != overlayAgentAction {
		t.Fatalf("overlayType = %d, want overlayAgentAction", app.overlayType)
	}
	if app.activeOverlay == nil {
		t.Fatal("expected activeOverlay to be set")
	}
}

func TestOpenAgentActionIsNoOpWithoutSwarmService(t *testing.T) {
	app := initTestApp()
	app.swarmSvc = nil
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'A'}})
	app.agentView.SetAgents([]service.AgentSession{
		{ID: 1, TaskID: "st-abc", TmuxSession: "legato-st-abc", Command: "shell", Status: "running", Role: "backend", ParentTaskID: "swarm-1"},
	})
	app, cmd := updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'M'}})
	// Execute the command so OpenAgentActionMsg reaches the app
	app = runAgentActionCmd(app, cmd)
	if app.overlayType != overlayNone {
		t.Errorf("expected no overlay when swarmSvc is nil, got %d", app.overlayType)
	}
}

func TestAgentActionCancelledDismissesOverlay(t *testing.T) {
	app := newTestAppWithSwarm()
	cmd := app.Init()
	if cmd != nil {
		msg := cmd()
		app, _ = updateApp(app, msg)
	}
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'A'}})
	app.agentView.SetAgents([]service.AgentSession{
		{ID: 1, TaskID: "st-abc", TmuxSession: "legato-st-abc", Command: "shell", Status: "running", Role: "backend", ParentTaskID: "swarm-1"},
	})
	app, cmd = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'M'}})
	app = runAgentActionCmd(app, cmd)
	if app.overlayType != overlayAgentAction {
		t.Fatalf("overlay should be open, got %d", app.overlayType)
	}
	app, _ = updateApp(app, overlay.AgentActionCancelledMsg{})
	if app.overlayType != overlayNone {
		t.Errorf("overlay should be closed after cancel, got %d", app.overlayType)
	}
}

func TestAgentMessageSentRoutesToWorker(t *testing.T) {
	app, svc := newTestAppWithRecordingSwarm()
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})
	app, _ = updateApp(app, overlay.AgentMessageSentMsg{
		TaskID:       "st-abc",
		ParentTaskID: "swarm-1",
		Role:         "backend",
		Text:         "rebase please",
	})
	if app.overlayType != overlayNone {
		t.Errorf("overlay should close after send, got %d", app.overlayType)
	}
	if len(svc.calls) != 1 {
		t.Fatalf("expected 1 swarm call, got %d", len(svc.calls))
	}
	c := svc.calls[0]
	if c.method != "Message" || c.id != "st-abc" || c.text != "rebase please" {
		t.Errorf("unexpected call: %+v", c)
	}
}

func TestAgentMessageSentConductorRoutesToParent(t *testing.T) {
	app, svc := newTestAppWithRecordingSwarm()
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})
	app, _ = updateApp(app, overlay.AgentMessageSentMsg{
		TaskID:       "swarm-1",
		ParentTaskID: "swarm-1",
		Role:         "conductor",
		Text:         "regenerate plan",
	})
	if len(svc.calls) != 1 {
		t.Fatalf("expected 1 swarm call, got %d", len(svc.calls))
	}
	c := svc.calls[0]
	if c.method != "MessageParent" || c.id != "swarm-1" || c.text != "regenerate plan" {
		t.Errorf("unexpected call: %+v", c)
	}
}

func TestAgentCloseConfirmedCallsClose(t *testing.T) {
	app, svc := newTestAppWithRecordingSwarm()
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})
	app, _ = updateApp(app, overlay.AgentCloseConfirmedMsg{TaskID: "st-abc"})
	if app.overlayType != overlayNone {
		t.Errorf("overlay should close, got %d", app.overlayType)
	}
	if len(svc.calls) != 1 || svc.calls[0].method != "Close" || svc.calls[0].id != "st-abc" {
		t.Errorf("expected Close(st-abc), got %+v", svc.calls)
	}
}

func TestSwarmFinishConfirmedCallsFinish(t *testing.T) {
	app, svc := newTestAppWithRecordingSwarm()
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})
	app, _ = updateApp(app, overlay.SwarmFinishConfirmedMsg{
		ParentTaskID: "swarm-1",
		Summary:      "done",
	})
	if app.overlayType != overlayNone {
		t.Errorf("overlay should close, got %d", app.overlayType)
	}
	if len(svc.calls) != 1 {
		t.Fatalf("expected 1 swarm call, got %d", len(svc.calls))
	}
	c := svc.calls[0]
	if c.method != "Finish" || c.id != "swarm-1" || c.text != "done" {
		t.Errorf("unexpected call: %+v", c)
	}
}

func TestOpenMacroPickerOverlay(t *testing.T) {
	app := newTestAppWithSwarm()
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})
	app, _ = updateApp(app, agents.OpenMacroPickerMsg{})
	if app.overlayType != overlayMacroPicker {
		t.Errorf("overlayType = %d, want overlayMacroPicker", app.overlayType)
	}
	if app.activeOverlay == nil {
		t.Fatal("expected activeOverlay to be set")
	}
}

func TestMacroCancelledDismissesOverlay(t *testing.T) {
	app := newTestAppWithSwarm()
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})
	app, _ = updateApp(app, agents.OpenMacroPickerMsg{})
	if app.overlayType != overlayMacroPicker {
		t.Fatalf("overlay should be open, got %d", app.overlayType)
	}
	app, _ = updateApp(app, overlay.MacroCancelledMsg{})
	if app.overlayType != overlayNone {
		t.Errorf("overlay should close after cancel, got %d", app.overlayType)
	}
}

func TestMacroSelectedClosesOverlay(t *testing.T) {
	// We can't easily exercise the tmux send path without a recording tmux
	// (a.tmux == nil short-circuits). Asserting the overlay closes is the
	// part app.go owns.
	app := newTestAppWithSwarm()
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})
	app, _ = updateApp(app, agents.OpenMacroPickerMsg{})
	app, _ = updateApp(app, overlay.MacroSelectedMsg{
		Macro: config.Macro{Name: "tests", Keys: "task test\n"},
	})
	if app.overlayType != overlayNone {
		t.Errorf("overlay should close after select, got %d", app.overlayType)
	}
}

// A macro picked for a running agent goes through the agent's message path
// (its native connection, else its terminal), with or without a final new
// line, never typed into tmux key by key.
func TestAPickedMacroIsSentAsAMessage(t *testing.T) {
	for _, keys := range []string{"task test\n", "task test"} {
		svc := &fakeAgentService{agents: twoAgents()}
		app := NewApp(AppOptions{Board: &fakeBoardService{}, Agents: svc, Reports: &fakeReportService{}, Icons: theme.NewIcons("unicode")})
		app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})
		app, _ = updateApp(app, agents.AgentsRefreshedMsg{Agents: twoAgents()})
		_, cmd := updateApp(app, overlay.MacroSelectedMsg{Macro: config.Macro{Name: "tests", Keys: keys}})
		if cmd == nil {
			t.Fatalf("%q: no command to send the macro", keys)
		}
		msg := cmd()
		if len(svc.sent) != 1 || svc.sent[0] != "task-1:task test" {
			t.Fatalf("%q: sent %v, want [task-1:task test]", keys, svc.sent)
		}
		if info, ok := msg.(statusbar.InfoMsg); !ok || info.Text != "Sent macro: tests" {
			t.Fatalf("%q: status = %#v", keys, msg)
		}
	}
}

func TestSetSparklineWindowOverridesDefaults(t *testing.T) {
	app := newTestApp()
	app.SetSparklineWindow(5*time.Minute, 5)
	if app.sparklineWindow != 5*time.Minute {
		t.Errorf("sparklineWindow = %v, want 5m", app.sparklineWindow)
	}
	if app.sparklineBuckets != 5 {
		t.Errorf("sparklineBuckets = %d, want 5", app.sparklineBuckets)
	}
	// Zero/negative values are ignored — the previous override stays.
	app.SetSparklineWindow(0, -1)
	if app.sparklineWindow != 5*time.Minute || app.sparklineBuckets != 5 {
		t.Errorf("non-positive args should not override; got %v / %d", app.sparklineWindow, app.sparklineBuckets)
	}
}

// --- Swarm cancel overlay tests ---

func TestSwarmCancelOverlayOpensWithShiftC(t *testing.T) {
	app := initTestAppWithSwarm()
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'C'}})
	if app.overlayType != overlaySwarmCancel {
		t.Fatalf("overlayType = %d, want overlaySwarmCancel (%d)", app.overlayType, overlaySwarmCancel)
	}
}

func TestSwarmCancelShiftCNoOpWithoutSwarmService(t *testing.T) {
	app := initTestApp() // no swarmSvc
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'C'}})
	if app.overlayType != overlayNone {
		t.Errorf("overlay should not open without swarmSvc, got %d", app.overlayType)
	}
}

func TestSwarmCancelConfirmedCallsCancelSwarm(t *testing.T) {
	app, svc := newTestAppWithRecordingSwarm()
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})
	app, _ = updateApp(app, overlay.SwarmCancelConfirmedMsg{ParentTaskID: "REX-1"})
	if app.overlayType != overlayNone {
		t.Errorf("overlay should close after confirm, got %d", app.overlayType)
	}
	if len(svc.calls) != 1 || svc.calls[0].method != "CancelSwarm" || svc.calls[0].id != "REX-1" {
		t.Errorf("expected CancelSwarm(REX-1) call, got %+v", svc.calls)
	}
}

func TestSwarmCancelCancelledDismissesOverlay(t *testing.T) {
	app := initTestAppWithSwarm()
	app, _ = updateApp(app, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'C'}})
	if app.overlayType != overlaySwarmCancel {
		t.Fatalf("overlay should be open, got %d", app.overlayType)
	}
	app, _ = updateApp(app, overlay.SwarmCancelCancelledMsg{})
	if app.overlayType != overlayNone {
		t.Errorf("overlay should close after cancel, got %d", app.overlayType)
	}
}

func TestSwarmStartShowsShiftCHintOnExistingSwarmError(t *testing.T) {
	app := newTestAppWithSwarm()
	// Wrap the fake so StartSwarm returns an "existing swarm" error.
	errSvc := &fakeStartSwarmErrorService{existingSwarmErr: true}
	app.swarmSvc = errSvc
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})

	app, cmd := updateApp(app, overlay.SwarmStartMsg{ParentTaskID: "REX-1", WorkingDir: "/tmp"})
	if cmd == nil {
		t.Fatal("expected error command after StartSwarm failure")
	}
	msg := cmd()
	if sb, ok := msg.(statusbar.ErrorMsg); ok {
		if !strings.Contains(sb.Text, "Shift+C") {
			t.Errorf("expected error hint to mention Shift+C, got %q", sb.Text)
		}
	} else {
		t.Fatalf("expected statusbar.ErrorMsg, got %T", msg)
	}
}

func TestSwarmStartNoShiftCHintOnOtherError(t *testing.T) {
	app := newTestAppWithSwarm()
	errSvc := &fakeStartSwarmErrorService{existingSwarmErr: false}
	app.swarmSvc = errSvc
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})

	app, cmd := updateApp(app, overlay.SwarmStartMsg{ParentTaskID: "REX-1", WorkingDir: "/tmp"})
	if cmd == nil {
		t.Fatal("expected error command after StartSwarm failure")
	}
	msg := cmd()
	if sb, ok := msg.(statusbar.ErrorMsg); ok {
		if strings.Contains(sb.Text, "Shift+C") {
			t.Errorf("non-existing-swarm error should not mention Shift+C, got %q", sb.Text)
		}
	} else {
		t.Fatalf("expected statusbar.ErrorMsg, got %T", msg)
	}
}

// fakeStartSwarmErrorService wraps StartSwarm to return a configurable error.
type fakeStartSwarmErrorService struct {
	existingSwarmErr bool
}

func (f *fakeStartSwarmErrorService) ListSubtasks(_ context.Context, _ string) ([]store.Subtask, error) {
	return nil, nil
}
func (f *fakeStartSwarmErrorService) GetSubtask(_ context.Context, _ string) (*store.Subtask, error) {
	return nil, nil
}
func (f *fakeStartSwarmErrorService) ListSubtaskInfos(_ context.Context, _ string) ([]service.SwarmSubtaskInfo, error) {
	return nil, nil
}
func (f *fakeStartSwarmErrorService) Snapshot(_ context.Context, _ string) ([]byte, error) {
	return nil, nil
}
func (f *fakeStartSwarmErrorService) LatestSnapshot(_ string) *service.SwarmSnapshot { return nil }
func (f *fakeStartSwarmErrorService) FetchInbox(_ context.Context, _ string) ([]service.InboxEntry, error) {
	return nil, nil
}
func (f *fakeStartSwarmErrorService) PeekInbox(_ context.Context, _ string) ([]service.InboxEntry, error) {
	return nil, nil
}
func (f *fakeStartSwarmErrorService) LoadPlan(_ string) (*service.SwarmPlan, error) { return nil, nil }
func (f *fakeStartSwarmErrorService) StartSwarm(_ context.Context, _, _ string) error {
	if f.existingSwarmErr {
		return fmt.Errorf("parent task has leftover swarm sub-tasks — cancel the existing swarm first")
	}
	return fmt.Errorf("some other error")
}
func (f *fakeStartSwarmErrorService) CreateAdhocSwarm(_ context.Context, _, _, _ string) error {
	return nil
}
func (f *fakeStartSwarmErrorService) ApplyApprovedPlan(_ context.Context, _ *swarm.Plan) error {
	return nil
}
func (f *fakeStartSwarmErrorService) CancelSwarm(_ context.Context, _ string) error { return nil }
func (f *fakeStartSwarmErrorService) ExtendApprovedPlan(_ context.Context, _ *swarm.Plan) error {
	return nil
}
func (f *fakeStartSwarmErrorService) Dispatch(_ context.Context, _ string) error { return nil }
func (f *fakeStartSwarmErrorService) NextStep(_ context.Context, _ string) error { return nil }
func (f *fakeStartSwarmErrorService) Message(_ context.Context, _, _ string, _ bool) error {
	return nil
}
func (f *fakeStartSwarmErrorService) MessageParent(_ context.Context, _, _ string, _ bool) error {
	return nil
}
func (f *fakeStartSwarmErrorService) Broadcast(_ context.Context, _, _ string, _ bool) (int, error) {
	return 0, nil
}
func (f *fakeStartSwarmErrorService) Close(_ context.Context, _ string) error       { return nil }
func (f *fakeStartSwarmErrorService) Finish(_ context.Context, _, _ string) error   { return nil }
func (f *fakeStartSwarmErrorService) Progress(_ context.Context, _, _ string) error { return nil }
func (f *fakeStartSwarmErrorService) Question(_ context.Context, _, _ string) error { return nil }
func (f *fakeStartSwarmErrorService) Built(_ context.Context, _ string) error       { return nil }
func (f *fakeStartSwarmErrorService) InsertPendingPlan(_ context.Context, _, _, _ string) error {
	return nil
}
func (f *fakeStartSwarmErrorService) GetPendingPlan(_ context.Context, _ string) (*store.PendingPlanEntry, error) {
	return nil, nil
}
func (f *fakeStartSwarmErrorService) ListAllPendingPlans(_ context.Context) ([]store.PendingPlanEntry, error) {
	return nil, nil
}
func (f *fakeStartSwarmErrorService) DeletePendingPlan(_ context.Context, _ string) error { return nil }
func (f *fakeStartSwarmErrorService) HandleAgentDied(_ context.Context, _, _, _ string)   {}
func (f *fakeStartSwarmErrorService) StartEventLoop(_ context.Context) func()             { return func() {} }

func initTestAppWithSwarm() App {
	app := newTestAppWithSwarm()
	cmd := app.Init()
	if cmd != nil {
		msg := cmd()
		app, _ = updateApp(app, msg)
	}
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})
	return app
}

// fakeVoiceService is a test double for the voice service interface.
type fakeVoiceService struct {
	startedRecording bool
	stoppedRecording bool
	transcribed      bool
	delivered        bool
	deliverText      string
	deliverTask      string
	deliverSession   string
	deliverAutoSend  bool
	transcribeText   string
	transcribeErr    error
	levels           []float64
}

func (f *fakeVoiceService) StartRecording(device string) error {
	f.startedRecording = true
	return nil
}
func (f *fakeVoiceService) IsRecording() bool { return f.startedRecording && !f.stoppedRecording }
func (f *fakeVoiceService) Stop() (string, error) {
	f.stoppedRecording = true
	return "", nil
}
func (f *fakeVoiceService) Transcribe(ctx context.Context) (string, error) {
	f.transcribed = true
	return f.transcribeText, f.transcribeErr
}
func (f *fakeVoiceService) Deliver(ctx context.Context, taskID, tmuxSession, agentKind, text string, autoSend bool) error {
	f.delivered = true
	f.deliverText = text
	f.deliverTask = taskID
	f.deliverSession = tmuxSession
	f.deliverAutoSend = autoSend
	return nil
}
func (f *fakeVoiceService) Levels() []float64 { return f.levels }
func (f *fakeVoiceService) Cleanup()          {}
func (f *fakeVoiceService) AutoSend() bool    { return true }
func (f *fakeVoiceService) MicDevice() string { return "default" }

func TestVoiceToggleStartsRecording(t *testing.T) {
	app := initTestApp()
	vs := &fakeVoiceService{}
	app.SetVoiceService(vs, true, "default")
	app.agentView.SetVoiceEnabled(true)
	app.active = viewAgents

	// Set up a selected running agent
	app.agentView.SetAgents([]service.AgentSession{
		{TaskID: "REX-1", TmuxSession: "legato-REX-1", Status: "running", AgentKind: "claude-code"},
	})

	_, cmd := updateApp(app, agents.VoiceToggleMsg{
		TaskID:      "REX-1",
		TmuxSession: "legato-REX-1",
		AgentKind:   "claude-code",
	})
	if cmd == nil {
		t.Fatal("expected command from VoiceToggleMsg")
	}
	msg := cmd()
	if _, ok := msg.(agents.VoiceRecordingMsg); !ok {
		t.Errorf("expected VoiceRecordingMsg, got %T", msg)
	}
	if !vs.startedRecording {
		t.Error("expected StartRecording to be called")
	}
}

func TestVoiceTranscriptionDeliversText(t *testing.T) {
	app := initTestApp()
	vs := &fakeVoiceService{transcribeText: "hello from voice"}
	app.SetVoiceService(vs, true, "default")
	app.agentView.SetVoiceEnabled(true)
	app.active = viewAgents

	app.agentView.SetAgents([]service.AgentSession{
		{TaskID: "REX-1", TmuxSession: "legato-REX-1", Status: "running", AgentKind: "claude-code"},
	})

	// 1. Press v to start recording
	app, cmd := updateApp(app, agents.VoiceToggleMsg{
		TaskID:      "REX-1",
		TmuxSession: "legato-REX-1",
		AgentKind:   "claude-code",
	})
	// Execute the VoiceRecordingMsg{true}
	if cmd != nil {
		app, _ = updateApp(app, cmd())
	}

	// 2. Press v again to stop → transcribe → deliver
	app, cmd = updateApp(app, agents.VoiceToggleMsg{
		TaskID:      "REX-1",
		TmuxSession: "legato-REX-1",
		AgentKind:   "claude-code",
	})
	// The batch should contain the transcription goroutine among others.
	// Execute all commands to let the goroutine run.
	if cmd != nil {
		// tea.Batch returns a command that runs all sub-commands concurrently.
		// In the test harness, executing it runs them synchronously.
		msg := cmd()
		// The transcription goroutine's VoiceTranscriptionMsg should arrive.
		// It may be batched with other messages; execute them all.
		app, _ = updateApp(app, msg)
	}

	if !vs.transcribed {
		t.Error("expected Transcribe to be called")
	}
	if !vs.delivered {
		t.Error("expected Deliver to be called")
	}
	if vs.deliverText != "hello from voice" {
		t.Errorf("deliverText = %q, want %q", vs.deliverText, "hello from voice")
	}
	if vs.deliverTask != "REX-1" {
		t.Errorf("deliverTask = %q, want REX-1: delivery needs the task to reach its native endpoint", vs.deliverTask)
	}
}

// The board strip shows needs you for an idle agent with open operator
// items.
func TestBoardStripShowsNeedsYouForAnAgentWithOpenItems(t *testing.T) {
	app := newTestApp()
	app.agentSvc = &fakeAgentService{agents: []service.AgentSession{{
		TaskID: "REX-1", AttributionTaskID: "REX-1", Status: "running", Activity: "", OpenItems: 1,
	}}}
	model, _ := app.Update(app.board.Init()())
	card := model.(App).board.SelectedCard()
	if card == nil || card.Key != "REX-1" || card.AgentState != "waiting" {
		t.Fatalf("card = %#v, want its agent waiting", card)
	}
}

// Enter on an agent's item in the Attention list shows that agent.
func TestAnAttentionItemOpensItsAgent(t *testing.T) {
	app := newTestApp()
	app.agentSvc = &fakeAgentService{agents: []service.AgentSession{{TaskID: "REX-1", Status: "running"}}}
	model, cmd := app.Update(attention.OpenAgentMsg{TaskID: "REX-1"})
	if model.(App).active != viewAgents || cmd == nil {
		t.Fatalf("view = %v, cmd = %v; want the agents view", model.(App).active, cmd)
	}
}

// fakeWork is a state engine with one item, and counts what is read of it.
type fakeWork struct {
	service.WorkReader
	work  *service.CardWork
	reads *int
}

func (f fakeWork) CardWork(_ context.Context, ids []string) (map[string]*service.CardWork, error) {
	*f.reads++
	return map[string]*service.CardWork{ids[0]: f.work}, nil
}

func (f fakeWork) AgentWork(_ context.Context, ids []string) (map[string]*service.CardWork, error) {
	*f.reads++
	return map[string]*service.CardWork{"ex-1": f.work}, nil
}

// The board reads the work of all its cards at once, and the agents' of all
// of theirs; a change of it is shown without loading the board again, in an
// open detail view too.
func TestTheWorkIsOnTheCardsTheDetailAndTheAgents(t *testing.T) {
	app, reads := newTestApp(), 0
	work := &service.CardWork{State: service.WorkNeedsDecision, Lane: service.WorkLaneNeedsYou, Reason: "Asks you: Which key?", Decision: &service.CardDecision{Verb: "Answer"}}
	app.agentSvc = &fakeAgentService{agents: []service.AgentSession{{TaskID: "REX-1", ExecutionID: "ex-1", Status: "running", Activity: "working"}}}
	app.SetWork(fakeWork{work: work, reads: &reads})
	loaded, _ := app.Update(app.board.Init()())
	app = loaded.(App)
	if card := app.board.SelectedCard(); card == nil || card.Work != work || reads != 2 {
		t.Fatalf("card = %+v after %d reads", card, reads)
	}
	app.width, app.height = 140, 40
	opened, _ := app.Update(board.OpenDetailMsg{CardKey: "REX-1"})
	app = opened.(App)
	for _, want := range []string{"Asks you: Which key?", "Answer"} {
		if view := app.detail.View(); !strings.Contains(view, want) {
			t.Errorf("the detail does not say %q: %q", want, view)
		}
	}
	// What is last known says so, with nothing to act on but to look.
	*work = service.CardWork{State: service.WorkNeedsDecision, Lane: service.WorkLaneNeedsYou, Reason: "#12 is ready", Decision: &service.CardDecision{Verb: "Merge #12", LastKnown: true}}
	known, _ := updateApp(app, workUpdateMsg{})
	known, _ = updateApp(known, board.OpenDetailMsg{CardKey: "REX-1"})
	known.agentView.SetSize(140, 40)
	for name, view := range map[string]string{"detail": known.detail.View(), "agents": known.agentView.View()} {
		if !strings.Contains(view, "Last known · Needs you") || strings.Contains(view, "Merge #12") {
			t.Errorf("the %s say it for sure: %q", name, view)
		}
	}
	*work = service.CardWork{State: service.WorkBuilding, Lane: service.WorkLaneMoving, Reason: "The agent works"}
	changed, _ := updateApp(app, workUpdateMsg{})
	changed.agentView.SetSize(140, 40)
	if view := changed.agentView.View(); !strings.Contains(view, "Building · The agent works") {
		t.Errorf("the agent's row does not say it: %q", view)
	}
}
