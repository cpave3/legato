package tui

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/tui/agents"
	"github.com/cpave3/legato/internal/tui/attention"
	"github.com/cpave3/legato/internal/tui/board"
	"github.com/cpave3/legato/internal/tui/detail"
	"github.com/cpave3/legato/internal/tui/overlay"
	"github.com/cpave3/legato/internal/tui/plan"
	"github.com/cpave3/legato/internal/tui/report"
	"github.com/cpave3/legato/internal/tui/review"
	"github.com/cpave3/legato/internal/tui/statusbar"
	"github.com/cpave3/legato/internal/tui/theme"
)

// These tests hold what each message does to the app, through Update, so
// that its dispatch can be reorganised without changing it.

// awaitMsg runs everything a command batches and returns the first message
// of type T it produces. Commands that wait (listeners, ticks) are left to
// wait.
func awaitMsg[T any](t *testing.T, cmd tea.Cmd) T {
	t.Helper()
	got := make(chan tea.Msg, 64)
	var run func(tea.Cmd)
	run = func(c tea.Cmd) {
		if c == nil {
			return
		}
		go func() {
			msg := c()
			if batch, ok := msg.(tea.BatchMsg); ok {
				for _, next := range batch {
					run(next)
				}
				return
			}
			got <- msg
		}()
	}
	run(cmd)
	deadline := time.After(5 * time.Second)
	for {
		select {
		case msg := <-got:
			if want, ok := msg.(T); ok {
				return want
			}
		case <-deadline:
			var zero T
			t.Fatalf("the command gave no %T", zero)
			return zero
		}
	}
}

func wantStatus(t *testing.T, a App, want string) {
	t.Helper()
	if got := statusText(a); !strings.Contains(got, want) {
		t.Fatalf("status bar = %q, want %q in it", got, want)
	}
}

// loadedApp is an app whose board has loaded, in a window.
func loadedApp(t *testing.T, app App) App {
	t.Helper()
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 160, Height: 40})
	app, _ = updateApp(app, app.board.Init()())
	return app
}

// subscribed is a channel with one event waiting on it.
func subscribed(payload any) <-chan events.Event {
	ch := make(chan events.Event, 1)
	ch <- events.Event{Payload: payload}
	return ch
}

func TestEveryCancelClosesTheOverlay(t *testing.T) {
	for _, msg := range []tea.Msg{
		overlay.MoveCancelledMsg{}, overlay.WorkflowTriggerCancelledMsg{}, overlay.CardContextCancelledMsg{},
		overlay.WorkspaceAssignCancelledMsg{}, overlay.SearchCancelledMsg{}, overlay.HelpClosedMsg{},
		overlay.CreateCancelledMsg{}, overlay.DeleteCancelledMsg{}, overlay.ArchiveCancelledMsg{},
		overlay.ArchivedCancelledMsg{}, overlay.WorkspaceCancelledMsg{}, overlay.ImportCancelledMsg{},
		overlay.LinkPRCancelledMsg{}, overlay.OpenURLCancelledMsg{}, overlay.TitleEditCancelledMsg{},
		overlay.SwarmInitCancelledMsg{}, overlay.MacroCancelledMsg{}, overlay.SwarmCancelCancelledMsg{},
		overlay.AgentActionCancelledMsg{}, overlay.GroupCancelledMsg{}, overlay.AgentSessionCancelledMsg{},
		overlay.AgentSpawnCancelledMsg{}, overlay.WorktreeCancelledMsg{},
		// Without a coordinator, what a workflow trigger overlay sends only
		// closes it.
		overlay.WorkflowTriggerSubmitMsg{RequestID: "r-1"}, overlay.WorkflowTriggerConfirmMsg{RequestID: "r-1"},
		overlay.WorkflowTriggerSkipMsg{RequestID: "r-1"},
	} {
		app := newTestApp()
		app.activeOverlay, app.overlayType = overlay.NewCardContext("REX-1"), overlayCardContext
		app, cmd := updateApp(app, msg)
		if app.overlayType != overlayNone || app.activeOverlay != nil {
			t.Errorf("%T left the overlay open", msg)
		}
		if cmd != nil {
			t.Errorf("%T returned a command", msg)
		}
	}
}

func TestReturnMessagesShowTheBoard(t *testing.T) {
	for _, tc := range []struct {
		from viewType
		msg  tea.Msg
	}{
		{viewDetail, detail.BackToBoard{}},
		{viewAgents, agents.ReturnToBoardMsg{}},
		{viewReport, report.ReturnToBoardMsg{}},
		{viewReview, review.ReturnToBoardMsg{}},
		{viewPlans, plan.ReturnToBoardMsg{}},
		{viewAttention, attention.ReturnToBoardMsg{}},
	} {
		app := newTestApp()
		app.active = tc.from
		if app, _ = updateApp(app, tc.msg); app.active != viewBoard {
			t.Errorf("%T: active = %v, want the board", tc.msg, app.active)
		}
	}
}

func TestEscapeWhileRecordingCancelsWithoutTranscribing(t *testing.T) {
	voice := &fakeVoiceService{}
	app := newTestApp()
	app.SetVoiceService(voice, true, "")
	app, _ = updateApp(app, agents.VoiceToggleMsg{TaskID: "REX-1"})
	if !app.voiceRecording {
		t.Fatal("not recording")
	}
	app, cmd := updateApp(app, tea.KeyMsg{Type: tea.KeyEsc})
	if app.voiceRecording || !voice.stoppedRecording || voice.transcribed {
		t.Fatalf("recording %v, stopped %v, transcribed %v", app.voiceRecording, voice.stoppedRecording, voice.transcribed)
	}
	if info := awaitMsg[statusbar.InfoMsg](t, cmd); info.Text != "voice: cancelled" {
		t.Fatalf("info = %q", info.Text)
	}
}

func TestVoiceLevelsKeepTickingOnlyWhileRecording(t *testing.T) {
	app := newTestApp()
	app.SetVoiceService(&fakeVoiceService{levels: []float64{0.5}}, true, "")

	app, cmd := updateApp(app, agents.VoiceRecordingMsg{Recording: true})
	if !app.voiceRecording {
		t.Fatal("not recording")
	}
	awaitMsg[voiceLevelTickMsg](t, cmd)
	for _, msg := range []tea.Msg{voiceLevelTickMsg{}, agents.VoiceLevelMsg{Levels: []float64{0.5}}} {
		_, cmd = updateApp(app, msg)
		awaitMsg[voiceLevelTickMsg](t, cmd)
	}

	app, cmd = updateApp(app, agents.VoiceRecordingMsg{Recording: false})
	if app.voiceRecording || cmd != nil {
		t.Fatalf("recording %v, command %v", app.voiceRecording, cmd != nil)
	}
	for _, msg := range []tea.Msg{voiceLevelTickMsg{}, agents.VoiceLevelMsg{}, agents.VoiceTranscribingMsg{}} {
		if _, cmd = updateApp(app, msg); cmd != nil {
			t.Fatalf("%T ticked on when not recording", msg)
		}
	}
}

func TestOpeningATaskThatCannotBeReadShowsItLoading(t *testing.T) {
	app := newTestAppWithBoardService(&fakeBoardService{cardError: errors.New("locked")})
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 100, Height: 30})
	app, _ = updateApp(app, board.OpenDetailMsg{CardKey: "REX-1"})
	if app.active != viewDetail || app.detail.TaskID() != "REX-1" || app.detail.Card() != nil {
		t.Fatalf("active %v, task %q, card %v", app.active, app.detail.TaskID(), app.detail.Card())
	}

	// The task, once read, is shown in the open view only.
	app, _ = updateApp(app, detail.CardLoadedMsg{Card: &service.CardDetail{ID: "REX-1", Title: "Read at last"}})
	if card := app.detail.Card(); card == nil || card.Title != "Read at last" {
		t.Fatalf("card = %v", card)
	}
	app, _ = updateApp(app, detail.BackToBoard{})
	app, _ = updateApp(app, detail.CardLoadedMsg{Card: &service.CardDetail{ID: "REX-1", Title: "Too late"}})
	if card := app.detail.Card(); card.Title != "Read at last" {
		t.Fatalf("a card loaded behind the board replaced it: %q", card.Title)
	}
}

func TestResizingReachesTheOpenDetailView(t *testing.T) {
	app := newTestApp()
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 200, Height: 50})
	app, _ = updateApp(app, board.OpenDetailMsg{CardKey: "REX-1"})
	before := strings.Count(app.detail.View(), "\n")
	app, _ = updateApp(app, tea.WindowSizeMsg{Width: 90, Height: 20})
	if after := strings.Count(app.detail.View(), "\n"); after >= before {
		t.Fatalf("the detail view is %d lines, was %d before the window shrank", after, before)
	}
}

// subtaskSwarmService answers with sub-tasks, and records what is asked.
type subtaskSwarmService struct {
	fakeSwarmService
	subs    map[string][]service.SwarmSubtaskInfo
	loaded  []string
	stepErr error
	stepped []string
}

func (f *subtaskSwarmService) ListSubtaskInfos(_ context.Context, id string) ([]service.SwarmSubtaskInfo, error) {
	return f.subs[id], nil
}
func (f *subtaskSwarmService) LoadPlan(path string) (*service.SwarmPlan, error) {
	f.loaded = append(f.loaded, path)
	return nil, nil
}
func (f *subtaskSwarmService) NextStep(_ context.Context, id string) error {
	f.stepped = append(f.stepped, id)
	return f.stepErr
}

func TestASwarmsSubtasksReachTheBoardAndTheDetailView(t *testing.T) {
	app := newTestApp()
	app.swarmSvc = &subtaskSwarmService{subs: map[string][]service.SwarmSubtaskInfo{"REX-1": {
		{ID: "st-1", Title: "Write the parser", Status: "done"}, {Status: "reporting"}, {Status: "in_progress"}, {Status: "queued"},
		{Status: "cancelled"}, {Status: "cancelled"}, {Status: "dispatched"},
	}}}
	app = loadedApp(t, app)
	want := board.SwarmStats{Total: 7, Done: 1, InReview: 1, Building: 1, Queued: 1, Rejected: 2}
	if got := app.board.SelectedCard().SwarmStats; got != want {
		t.Fatalf("swarm stats = %+v, want %+v", got, want)
	}
	app, _ = updateApp(app, board.OpenDetailMsg{CardKey: "REX-1"})
	if !strings.Contains(app.detail.View(), "Write the parser") {
		t.Fatal("the detail view has no sub-tasks")
	}
}

func TestTheNextSwarmStepReportsHowItWent(t *testing.T) {
	svc := &subtaskSwarmService{}
	app := newTestApp()
	if _, cmd := updateApp(app, detail.SwarmNextStepMsg{TaskID: "REX-1"}); cmd != nil {
		t.Fatal("a step without a swarm service")
	}
	app.swarmSvc = svc
	_, cmd := updateApp(app, detail.SwarmNextStepMsg{TaskID: "REX-1"})
	if info := awaitMsg[statusbar.InfoMsg](t, cmd); info.Text != "Advanced swarm for REX-1" {
		t.Fatalf("info = %q", info.Text)
	}
	svc.stepErr = errors.New("step 2 is still running")
	_, cmd = updateApp(app, detail.SwarmNextStepMsg{TaskID: "REX-1"})
	if failed := awaitMsg[statusbar.ErrorMsg](t, cmd); failed.Text != "step 2 is still running" {
		t.Fatalf("error = %q", failed.Text)
	}
	if !reflect.DeepEqual(svc.stepped, []string{"REX-1", "REX-1"}) {
		t.Fatalf("stepped = %v", svc.stepped)
	}
}

// notifyAgentService keeps whether a task notifies.
type notifyAgentService struct {
	fakeAgentService
	enabled bool
	setErr  error
}

func (f *notifyAgentService) GetTaskNotifyEnabled(context.Context, string) (bool, error) {
	return f.enabled, nil
}
func (f *notifyAgentService) SetTaskNotifyEnabled(_ context.Context, _ string, on bool) error {
	if f.setErr == nil {
		f.enabled = on
	}
	return f.setErr
}

func TestTogglingNotificationsSavesAndSaysSo(t *testing.T) {
	app := newTestApp()
	if _, cmd := updateApp(app, agents.ToggleNotifyMsg{TaskID: "REX-1"}); cmd != nil {
		t.Fatal("toggled without an agent service")
	}
	svc := &notifyAgentService{}
	app.agentSvc = svc
	for _, want := range []struct {
		on   bool
		text string
	}{{true, "notify on for REX-1"}, {false, "notify off for REX-1"}} {
		_, cmd := updateApp(app, agents.ToggleNotifyMsg{TaskID: "REX-1"})
		toggled := awaitMsg[agents.NotifyToggledMsg](t, cmd)
		if toggled.Enabled != want.on || svc.enabled != want.on {
			t.Fatalf("toggled %+v, saved %v, want %v", toggled, svc.enabled, want.on)
		}
		app, _ = updateApp(app, toggled)
		wantStatus(t, app, want.text)
	}

	svc.setErr = errors.New("read-only")
	_, cmd := updateApp(app, agents.ToggleNotifyMsg{TaskID: "REX-1"})
	toggled := awaitMsg[agents.NotifyToggledMsg](t, cmd)
	if toggled.Enabled {
		t.Fatalf("a failed toggle claims it is on: %+v", toggled)
	}
	app, _ = updateApp(app, toggled)
	wantStatus(t, app, "notify error: read-only")
}

func TestAgentTicksStopOutsideTheAgentsView(t *testing.T) {
	app := newTestApp()
	app.agentSvc = &fakeAgentService{}
	for _, msg := range []tea.Msg{agentTickMsg{}, sparklineTickMsg{}} {
		if _, cmd := updateApp(app, msg); cmd != nil {
			t.Errorf("%T ticked on behind the board", msg)
		}
	}
	app.active = viewAgents
	for _, msg := range []tea.Msg{agentTickMsg{}, sparklineTickMsg{}} {
		if _, cmd := updateApp(app, msg); cmd == nil {
			t.Errorf("%T stopped in the agents view", msg)
		}
	}
}

func TestTheCardMenuOpensMovesAndDeletes(t *testing.T) {
	for _, tc := range []struct {
		action      overlay.CardContextAction
		wantOverlay overlayKind
		wantView    viewType
	}{
		{overlay.CardContextOpen, overlayNone, viewDetail},
		{overlay.CardContextMove, overlayMove, viewBoard},
		{overlay.CardContextDelete, overlayDelete, viewBoard},
	} {
		app := newTestApp()
		app.activeOverlay, app.overlayType = overlay.NewCardContext("REX-1"), overlayCardContext
		app, _ = updateApp(app, overlay.CardContextActionMsg{Action: tc.action, TaskID: "REX-1"})
		if app.overlayType != tc.wantOverlay || app.active != tc.wantView {
			t.Errorf("%v: overlay %v, view %v", tc.action, app.overlayType, app.active)
		}
	}
}

// What the card menu asks for and cannot have is said in the menu, which
// stays open.
func TestTheCardMenuSaysWhatIsUnavailable(t *testing.T) {
	menu := overlay.NewCardContext("REX-1")
	workflows := menu.SetWorkflows([]service.TaskWorkflowOption{{Name: "triage", Title: "Triage"}}, nil)
	macros := menu.SetMacros([]overlay.CardContextMacro{{Name: "Plan"}}, nil)
	for _, tc := range []struct {
		menu overlay.CardContextOverlay
		msg  tea.Msg
		want string
	}{
		{menu, overlay.CardContextLoadWorkflowsMsg{TaskID: "REX-1"}, "workflow launcher is unavailable"},
		{workflows, overlay.CardContextStartWorkflowMsg{Name: "triage"}, "workflow launcher is unavailable"},
		{menu, overlay.CardContextLoadMacrosMsg{TaskID: "REX-1"}, "macros cannot start agents here"},
		{macros, overlay.CardContextStartMacroMsg{TaskID: "REX-1", Name: "Plan"}, "macros cannot start agents here"},
	} {
		app := newTestApp()
		app.activeOverlay, app.overlayType = tc.menu, overlayCardContext
		app, _ = updateApp(app, tc.msg)
		if app.overlayType != overlayCardContext || !strings.Contains(app.activeOverlay.View(), tc.want) {
			t.Errorf("%T: overlay %v says %q", tc.msg, app.overlayType, app.activeOverlay.View())
		}
	}
}

func TestTheCardMenuRefusesAnAwayCard(t *testing.T) {
	for _, msg := range []tea.Msg{
		overlay.CardContextLoadWorkflowsMsg{TaskID: "AWAY-1"},
		overlay.CardContextLoadMacrosMsg{TaskID: "AWAY-1"},
	} {
		app, _ := newAwayApp(t)
		app.activeOverlay, app.overlayType = overlay.NewCardContext("AWAY-1"), overlayCardContext
		app, _ = updateApp(app, msg)
		if app.overlayType != overlayNone || app.activeOverlay != nil {
			t.Errorf("%T left the menu open", msg)
		}
		wantStatus(t, app, awayRefusal)
	}
}

func TestAMacroStartedOnABusyAgentIsQueued(t *testing.T) {
	app := newTestApp()
	app.SetMacroStarter(&fakeMacroStarter{result: service.MacroStartResult{Queued: true}})
	app.activeOverlay, app.overlayType = overlay.NewCardContext("REX-1"), overlayCardContext
	app, cmd := updateApp(app, overlay.CardContextStartMacroMsg{TaskID: "REX-1", Name: "Plan"})
	app, _ = updateApp(app, awaitMsg[cardMacroStartedMsg](t, cmd))
	if app.overlayType != overlayNone {
		t.Fatal("the menu stayed open")
	}
	wantStatus(t, app, "Plan will be the agent's next message")
}

// restoringBoard restores archived tasks, or fails to.
type restoringBoard struct {
	fakeBoardService
	restored string
	err      error
}

func (f *restoringBoard) RestoreTask(_ context.Context, id string) error {
	f.restored = id
	return f.err
}

func TestRestoringAnArchivedTask(t *testing.T) {
	svc := &restoringBoard{}
	app := NewApp(svc, nil, nil, nil, &fakeReportService{}, theme.NewIcons("unicode"), nil, "", nil, nil, "", nil, nil)
	app.activeOverlay, app.overlayType = overlay.NewArchived([]service.Card{{ID: "OLD-1"}}), overlayArchived

	svc.err = errors.New("no such task")
	failed, cmd := updateApp(app, overlay.ArchivedRestoreMsg{CardID: "OLD-1"})
	if failed.overlayType != overlayArchived {
		t.Fatal("a failed restore closed the list")
	}
	if msg := awaitMsg[statusbar.ErrorMsg](t, cmd); msg.Text != "no such task" {
		t.Fatalf("error = %q", msg.Text)
	}

	svc.err = nil
	app, cmd = updateApp(app, overlay.ArchivedRestoreMsg{CardID: "OLD-1"})
	if app.overlayType != overlayNone || svc.restored != "OLD-1" || cmd == nil {
		t.Fatalf("overlay %v, restored %q, refresh %v", app.overlayType, svc.restored, cmd != nil)
	}
}

// Results reach the overlay that asked for them, and nothing else.
func TestResultsReachOnlyTheirOwnOverlay(t *testing.T) {
	for _, tc := range []struct {
		name string
		open func(App) (tea.Model, tea.Cmd)
		msg  tea.Msg
		want string
	}{
		{"linked PR error", func(a App) (tea.Model, tea.Cmd) { return a.openLinkPROverlay("REX-1") }, overlay.LinkPRResultMsg{Err: "no such PR"}, "no such PR"},
		{"import error", App.openImportOverlay, ImportRemoteResultsMsg{Err: "jira is down"}, "jira is down"},
		{"import results", App.openImportOverlay, ImportRemoteResultsMsg{Results: []service.RemoteSearchResult{{ID: "JIRA-7", Summary: "Found it"}}}, "Found it"},
		{"search results", App.openSearchOverlay, SearchResultsMsg{Results: []service.Card{{ID: "REX-9", Title: "Found card"}}}, "Found card"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := NewApp(&fakeBoardService{}, &fakeSyncService{}, nil, &fakeTargetedPRService{}, &fakeReportService{}, theme.NewIcons("unicode"), nil, "", nil, nil, "", nil, nil)
			app, _ = updateApp(app, tea.WindowSizeMsg{Width: 120, Height: 40})
			model, _ := tc.open(app)
			app = model.(App)
			if app.activeOverlay == nil {
				t.Fatal("the overlay did not open")
			}
			app, _ = updateApp(app, tc.msg)
			if view := app.activeOverlay.View(); !strings.Contains(view, tc.want) {
				t.Fatalf("overlay = %q, want %q in it", view, tc.want)
			}

			app.activeOverlay, app.overlayType = overlay.NewCardContext("REX-1"), overlayCardContext
			app, cmd := updateApp(app, tc.msg)
			if _, ok := app.activeOverlay.(overlay.CardContextOverlay); !ok || cmd != nil {
				t.Fatalf("a late result changed %T", app.activeOverlay)
			}
		})
	}
}

func TestChoosingBetweenATasksURLsOpensThePicker(t *testing.T) {
	app, _ := updateApp(newTestApp(), detail.OpenURLPickerMsg{Provider: "jira", ProviderURL: "https://jira.example/REX-1", PRURL: "https://github.example/pull/1"})
	if app.overlayType != overlayOpenURL || app.activeOverlay == nil {
		t.Fatalf("overlay = %v", app.overlayType)
	}
}

func TestAnEditedPlanIsReadAgain(t *testing.T) {
	svc := &subtaskSwarmService{}
	app := newTestApp()
	app.swarmSvc = svc
	edited := overlay.PlanEditedMsg{ParentTaskID: "REX-1", PlanPath: "/plans/p.md"}

	// With no plan in front, an editor that closes late changes nothing.
	if next, _ := updateApp(app, edited); next.activeOverlay != nil || len(svc.loaded) != 0 {
		t.Fatalf("a closed plan was read: %v", svc.loaded)
	}

	app, _ = updateApp(app, planProposalMsg{ParentTaskID: "REX-1", PlanPath: "/plans/p.md"})
	svc.loaded = nil
	app, _ = updateApp(app, edited)
	if !reflect.DeepEqual(svc.loaded, []string{"/plans/p.md"}) {
		t.Fatalf("loaded = %v", svc.loaded)
	}

	// An editor that failed is said in the overlay, and the plan not read.
	svc.loaded = nil
	edited.Err = errors.New("editor crashed")
	app, _ = updateApp(app, edited)
	if len(svc.loaded) != 0 || !strings.Contains(app.activeOverlay.View(), "editor crashed") {
		t.Fatalf("loaded %v, overlay %q", svc.loaded, app.activeOverlay.View())
	}
}

func TestAProposedPlanOpensForApprovalAndKeepsListening(t *testing.T) {
	app := newTestApp()
	app.planSub = subscribed(events.PlanProposedPayload{ParentTaskID: "REX-2"})
	app, cmd := updateApp(app, planProposalMsg{ParentTaskID: "REX-1", PlanPath: "/plans/p.md"})
	if app.overlayType != overlayPlanApproval {
		t.Fatalf("overlay = %v", app.overlayType)
	}
	if next := awaitMsg[planProposalMsg](t, cmd); next.ParentTaskID != "REX-2" {
		t.Fatalf("next = %+v", next)
	}
}

func TestAPlanSettledElsewhereClosesItsApproval(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change events.SwarmChangedPayload
		closes bool
	}{
		{"applied", events.SwarmChangedPayload{ParentTaskID: "REX-1", NewStatus: "plan_applied"}, true},
		{"rejected", events.SwarmChangedPayload{ParentTaskID: "REX-1", NewStatus: "rejected"}, true},
		{"another status", events.SwarmChangedPayload{ParentTaskID: "REX-1", NewStatus: "in_progress"}, false},
		{"another swarm", events.SwarmChangedPayload{ParentTaskID: "REX-2", NewStatus: "plan_applied"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := newTestApp()
			app, _ = updateApp(app, planProposalMsg{ParentTaskID: "REX-1", PlanPath: "/plans/p.md"})
			app, cmd := updateApp(app, swarmUpdateMsg{Payload: tc.change})
			if closed := app.overlayType == overlayNone; closed != tc.closes {
				t.Fatalf("closed = %v, want %v", closed, tc.closes)
			}
			if tc.closes {
				if info := awaitMsg[statusbar.InfoMsg](t, cmd); info.Text != "Plan resolved on another surface" {
					t.Fatalf("info = %q", info.Text)
				}
			}
		})
	}
}

// Each change event reloads what shows it and listens for the next one.
func TestChangeEventsReloadAndKeepListening(t *testing.T) {
	base := newTestApp()
	base.agentSvc = &fakeAgentService{agents: []service.AgentSession{{TaskID: "REX-1"}}}

	t.Run("swarm", func(t *testing.T) {
		app := base
		_, cmd := updateApp(app, swarmUpdateMsg{})
		awaitMsg[board.DataLoadedMsg](t, cmd)
		// A worker just dispatched shows without asking again.
		if list := awaitMsg[agents.AgentsRefreshedMsg](t, cmd); len(list.Agents) != 1 {
			t.Fatalf("agents = %v", list.Agents)
		}
		app.swarmSub = subscribed(events.SwarmChangedPayload{ParentTaskID: "REX-9"})
		_, cmd = updateApp(app, swarmUpdateMsg{})
		if next := awaitMsg[swarmUpdateMsg](t, cmd); next.Payload.ParentTaskID != "REX-9" {
			t.Fatalf("next = %+v", next)
		}
	})
	t.Run("pull requests", func(t *testing.T) {
		app := base
		_, cmd := updateApp(app, prUpdateMsg{})
		awaitMsg[board.DataLoadedMsg](t, cmd)
		app.prSub = subscribed(nil)
		_, cmd = updateApp(app, prUpdateMsg{})
		awaitMsg[prUpdateMsg](t, cmd)
	})
	t.Run("cards", func(t *testing.T) {
		for _, listen := range []func(*App){
			func(a *App) { a.cardUpdateSub = subscribed(nil) },
			func(a *App) { a.cardMoveSub = subscribed(nil) },
		} {
			app := base
			listen(&app)
			_, cmd := updateApp(app, cardUpdateMsg{})
			awaitMsg[cardUpdateMsg](t, cmd)
		}
		app := base
		app.active = viewAgents
		_, cmd := updateApp(app, cardUpdateMsg{})
		awaitMsg[agents.AgentsRefreshedMsg](t, cmd)
	})
	t.Run("reviews", func(t *testing.T) {
		app := base
		app.SetReviewService(&fakeReviewService{})
		app.active = viewReview
		_, cmd := updateApp(app, reviewUpdateMsg{})
		awaitMsg[review.QueueLoadedMsg](t, cmd)
		awaitMsg[reviewBadgesMsg](t, cmd)
		app.reviewSub = subscribed(events.ReviewChangedPayload{TourID: "rt-2"})
		_, cmd = updateApp(app, reviewUpdateMsg{})
		if next := awaitMsg[reviewUpdateMsg](t, cmd); next.Payload.TourID != "rt-2" {
			t.Fatalf("next = %+v", next)
		}
	})
	t.Run("attention", func(t *testing.T) {
		app := base
		app.attentionSub = subscribed(events.AttentionChangedPayload{})
		_, cmd := updateApp(app, attentionUpdateMsg{})
		awaitMsg[attentionUpdateMsg](t, cmd)
	})
	t.Run("work", func(t *testing.T) {
		app := base
		if _, cmd := updateApp(app, workUpdateMsg{}); cmd != nil {
			t.Fatal("it listens to nothing")
		}
		app.workSub = subscribed(events.WorkItemsChangedPayload{})
		_, cmd := updateApp(app, workUpdateMsg{})
		awaitMsg[workUpdateMsg](t, cmd)
	})
	t.Run("durable plans", func(t *testing.T) {
		app := base
		app.durablePlanSub = subscribed(events.PlanChangedPayload{PlanID: "p-2"})
		_, cmd := updateApp(app, durablePlanUpdateMsg{})
		if next := awaitMsg[durablePlanUpdateMsg](t, cmd); next.Payload.PlanID != "p-2" {
			t.Fatalf("next = %+v", next)
		}
	})
}

// countingPlans and countingAttention count the reads of their queue.
type countingPlans struct {
	plan.Service
	reads *int
}

func (f countingPlans) Queue(context.Context) ([]service.PlanQueueItem, error) {
	*f.reads++
	return nil, nil
}

type countingAttention struct {
	attention.Service
	reads *int
}

func (f countingAttention) List(context.Context, service.AttentionFilter) ([]service.AttentionItem, error) {
	*f.reads++
	return nil, nil
}

// A change to plans or Attention reads the queue of the view in front only.
func TestQueuesAreReadOnlyWhileInFront(t *testing.T) {
	for _, tc := range []struct {
		name string
		view viewType
		msg  tea.Msg
		set  func(*App, *int)
	}{
		{"plans", viewPlans, durablePlanUpdateMsg{}, func(a *App, reads *int) { a.SetPlanService(countingPlans{reads: reads}) }},
		{"attention", viewAttention, attentionUpdateMsg{}, func(a *App, reads *int) { a.SetAttentionService(countingAttention{reads: reads}) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, reads := newTestApp(), 0
			tc.set(&app, &reads)
			app.active = viewReport
			if _, cmd := updateApp(app, tc.msg); cmd != nil {
				t.Fatal("read behind another view")
			}
			app.active = tc.view
			_, cmd := updateApp(app, tc.msg)
			if cmd == nil {
				t.Fatal("not read in front")
			}
			cmd()
			if reads != 1 {
				t.Fatalf("reads = %d", reads)
			}
		})
	}
}

func TestSyncEventsReachTheStatusBar(t *testing.T) {
	app := newTestApp()
	for _, tc := range []struct {
		event events.Event
		want  string
	}{
		{events.Event{Type: events.EventSyncStarted}, "syncing..."},
		{events.Event{Type: events.EventSyncFailed}, "sync error"},
		{events.Event{Type: events.EventSyncCompleted}, "synced"},
	} {
		app, _ = updateApp(app, EventBusMsg{Event: tc.event})
		if got := app.statusBar.SyncLabel(); !strings.Contains(got, tc.want) {
			t.Fatalf("%v: sync label = %q", tc.event.Type, got)
		}
	}
	for _, kind := range []events.EventType{events.EventSyncError, events.EventAuthFailed, events.EventRateLimited, events.EventTransitionFailed} {
		next, _ := updateApp(app, EventBusMsg{Event: events.Event{Type: kind, Payload: events.ErrorPayload{Message: "it broke"}}})
		wantStatus(t, next, "it broke")
	}
}

func TestBusEventsKeepTheirOwnChannel(t *testing.T) {
	ch := make(chan events.Event, 1)
	ch <- events.Event{Type: events.EventSyncStarted}
	_, cmd := updateApp(newTestApp(), EventBusMsg{Event: events.Event{Type: events.EventSyncCompleted}, ch: ch})
	if next := awaitMsg[EventBusMsg](t, cmd); next.Event.Type != events.EventSyncStarted || next.ch != (<-chan events.Event)(ch) {
		t.Fatalf("next = %+v", next)
	}
}

func TestAnAgentStartingOrDyingRefreshesTheAgentsView(t *testing.T) {
	app := newTestApp()
	app.agentSvc = &fakeAgentService{agents: []service.AgentSession{{TaskID: "REX-1"}}}
	for _, kind := range []events.EventType{events.EventAgentStarted, events.EventAgentDied} {
		msg := EventBusMsg{Event: events.Event{Type: kind}}
		app.active = viewBoard
		if _, cmd := updateApp(app, msg); cmd != nil {
			t.Fatal("refreshed behind the board")
		}
		app.active = viewAgents
		_, cmd := updateApp(app, msg)
		if list := awaitMsg[agents.AgentsRefreshedMsg](t, cmd); len(list.Agents) != 1 {
			t.Fatalf("agents = %v", list.Agents)
		}
	}
}

func TestAManualRefreshSaysHowItWent(t *testing.T) {
	failed := service.ProviderSyncResult{"github": {Status: service.ProviderSyncFailed, Error: "unreachable"}}
	for _, tc := range []struct {
		msg  manualRefreshDoneMsg
		want string
	}{
		{manualRefreshDoneMsg{Err: errors.New("sync already running")}, "sync already running"},
		{manualRefreshDoneMsg{Result: failed}, "provider sync failed; GitHub: unreachable"},
		{manualRefreshDoneMsg{}, "no providers configured"},
	} {
		app := newTestApp()
		app.statusBar, _ = app.statusBar.Update(statusbar.ProgressMsg{Text: "syncing providers"})
		app, cmd := updateApp(app, tc.msg)
		if strings.Contains(statusText(app), "syncing providers") {
			t.Fatal("progress left behind")
		}
		wantStatus(t, app, tc.want)
		awaitMsg[board.DataLoadedMsg](t, cmd)
	}
}

// groupErrAgentService fails to save a group, or to list agents after.
type groupErrAgentService struct {
	fakeAgentService
	setErr, listErr error
}

func (f *groupErrAgentService) SetTaskGroup(context.Context, string, *string) error { return f.setErr }
func (f *groupErrAgentService) ListAgents(context.Context) ([]service.AgentSession, error) {
	return nil, f.listErr
}

func TestChoosingAGroupThatFails(t *testing.T) {
	app := newTestApp()
	app, cmd := updateApp(app, overlay.GroupSelectedMsg{TaskID: "REX-1"})
	if cmd != nil {
		t.Fatal("a group without an agent service")
	}
	for _, tc := range []struct {
		svc  *groupErrAgentService
		want string
		told bool
	}{
		{&groupErrAgentService{setErr: errors.New("locked")}, "group failed: locked", false},
		{&groupErrAgentService{listErr: errors.New("tmux is gone")}, "refresh agents: tmux is gone", true},
	} {
		told := false
		app.agentSvc = tc.svc
		app.SetTaskChangedNotifier(func(string) { told = true })
		_, cmd := updateApp(app, overlay.GroupSelectedMsg{TaskID: "REX-1"})
		if failed := awaitMsg[statusbar.ErrorMsg](t, cmd); failed.Text != tc.want || told != tc.told {
			t.Fatalf("error %q, told %v; want %q, %v", failed.Text, told, tc.want, tc.told)
		}
	}
}

func TestSpawnSuggestionsNeedTheSpawnOverlay(t *testing.T) {
	app, cmd := updateApp(newTestApp(), overlay.AgentSpawnSuggestionsMsg{Query: "~/pro"})
	if app.activeOverlay != nil || cmd != nil {
		t.Fatal("suggestions opened something")
	}
}

func TestAnAttentionItemsAgentOpensInTheAgentsView(t *testing.T) {
	app := newTestApp()
	app.agentSvc = &fakeAgentService{agents: []service.AgentSession{{TaskID: "REX-1"}, {TaskID: "REX-2"}}}
	app.active = viewAttention
	app, cmd := updateApp(app, attention.OpenAgentMsg{TaskID: "REX-2"})
	if app.active != viewAgents {
		t.Fatalf("active = %v", app.active)
	}
	if list := awaitMsg[agents.AgentsRefreshedMsg](t, cmd); list.SelectTask != "REX-2" {
		t.Fatalf("selects %q", list.SelectTask)
	}
}

func TestTheBoardLoadingFollowsPendingNavigation(t *testing.T) {
	t.Run("a created task", func(t *testing.T) {
		app := newTestAppWithBoardService(&fakeBoardService{imported: []service.Card{{ID: "REX-2", Status: "Backlog"}}})
		app.pendingNav = "REX-2"
		app = loadedApp(t, app)
		if app.pendingNav != "" || app.board.SelectedCard().Key != "REX-2" {
			t.Fatalf("pending %q, selected %q", app.pendingNav, app.board.SelectedCard().Key)
		}
	})
	t.Run("an import not on the board yet", func(t *testing.T) {
		app := newTestApp()
		app.pendingNav, app.pendingImport = "JIRA-1", "JIRA-1"
		app.statusBar, _ = app.statusBar.Update(statusbar.ProgressMsg{Text: "importing JIRA-1"})
		app = loadedApp(t, app)
		if app.pendingNav != "JIRA-1" {
			t.Fatal("gave up on the import")
		}
		wantStatus(t, app, "importing JIRA-1")
	})
}

// interruptedAgentService also lists agents a crash interrupted.
type interruptedAgentService struct {
	fakeAgentService
	service.InterruptedAgents
	interrupted []service.InterruptedAgent
}

func (f *interruptedAgentService) ListInterruptedAgents(context.Context) ([]service.InterruptedAgent, error) {
	return f.interrupted, nil
}

func TestTheBoardLoadingKeepsTheAgentsViewCurrent(t *testing.T) {
	app := newTestApp()
	app.agentSvc = &interruptedAgentService{
		fakeAgentService: fakeAgentService{
			agents:    []service.AgentSession{{TaskID: "REX-1", Status: "running", Activity: "working"}},
			durations: map[string]service.DurationData{"REX-1": {Working: 3 * time.Hour, Waiting: time.Minute}},
		},
		interrupted: []service.InterruptedAgent{{TaskID: "REX-7", Title: "Cut short"}},
	}
	app = loadedApp(t, app)

	shown := map[string]bool{}
	for _, agent := range app.agentView.Agents() {
		shown[agent.TaskID] = true
	}
	if !shown["REX-1"] || !shown["REX-7"] {
		t.Fatalf("agents = %v, want the running and the interrupted one", shown)
	}
	card := app.board.SelectedCard()
	if card.WorkingDuration != 3*time.Hour || card.WaitingDuration != time.Minute {
		t.Fatalf("card durations = %v, %v", card.WorkingDuration, card.WaitingDuration)
	}
	app.agentView.SetSize(160, 40)
	if !strings.Contains(app.agentView.View(), "3h") {
		t.Fatalf("the agents view does not show the working time:\n%s", app.agentView.View())
	}
}

func TestReviewBadgesReachTheBoard(t *testing.T) {
	app := loadedApp(t, newTestApp())
	app, _ = updateApp(app, reviewBadgesMsg{States: map[string]service.ReviewBadgeState{"REX-1": {Unreviewed: 4, Ready: true}}})
	if card := app.board.SelectedCard(); card.ReviewUnreviewed != 4 || !card.ReviewReady {
		t.Fatalf("card = %+v", card)
	}
}

// A message the app does not know goes to the view in front.
func TestUnknownMessagesGoToTheDetailViewInFront(t *testing.T) {
	app := loadedApp(t, newTestApp())
	app, _ = updateApp(app, board.OpenDetailMsg{CardKey: "REX-1"})
	app, _ = updateApp(app, detail.FeedbackMsg{Text: "copied REX-1"})
	if !strings.Contains(app.detail.View(), "copied REX-1") {
		t.Fatalf("the detail view did not get it:\n%s", app.detail.View())
	}
}

func TestATransientNoticeIsCleared(t *testing.T) {
	app := newTestApp()
	app, cmd := updateApp(app, statusbar.InfoMsg{Text: "just so you know"})
	wantStatus(t, app, "just so you know")
	if cmd == nil {
		t.Fatal("nothing clears the notice")
	}
	app, _ = updateApp(app, statusbar.ClearTransientMsg{Kind: "info", Seq: 1})
	if strings.Contains(statusText(app), "just so you know") {
		t.Fatal("the notice stayed")
	}
}
