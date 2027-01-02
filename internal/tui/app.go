package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/cpave3/legato/config"
	"os"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
	"github.com/cpave3/legato/internal/tui/agents"
	"github.com/cpave3/legato/internal/tui/attention"
	"github.com/cpave3/legato/internal/tui/board"
	"github.com/cpave3/legato/internal/tui/clipboard"
	"github.com/cpave3/legato/internal/tui/detail"
	"github.com/cpave3/legato/internal/tui/hotkey"
	"github.com/cpave3/legato/internal/tui/overlay"
	"github.com/cpave3/legato/internal/tui/plan"
	"github.com/cpave3/legato/internal/tui/report"
	"github.com/cpave3/legato/internal/tui/review"
	"github.com/cpave3/legato/internal/tui/statusbar"
	"github.com/cpave3/legato/internal/tui/theme"
)

type viewType int

const (
	viewBoard viewType = iota
	viewDetail
	viewAgents
	viewReport
	viewReview
	viewPlans
	viewAttention
)

// WorktreeService is the task worktree lifecycle used by the TUI.
type WorktreeService interface {
	Create(ctx context.Context, taskID, primaryDir, branch, baseBranch string) (*store.TaskWorktree, error)
	Path(ctx context.Context, taskID string) (string, error)
}

// TaskWorkflowLauncher discovers and starts workflows that consume a selected card.
type TaskWorkflowLauncher interface {
	List(ctx context.Context, taskID string) ([]service.TaskWorkflowOption, error)
	Start(ctx context.Context, name string, inputs map[string]string) (*service.TaskWorkflowRun, error)
	// ReviewUnavailable says why the card offers no review passes when no
	// Legato on the data folder runs the review engine ("" otherwise).
	ReviewUnavailable(ctx context.Context, taskID string) string
}

// VoiceService is the interface the TUI uses for voice dictation. The
// concrete implementation is service.VoiceService.
type VoiceService interface {
	StartRecording(device string) error
	IsRecording() bool
	Stop() (string, error)
	Transcribe(ctx context.Context) (string, error)
	Deliver(ctx context.Context, taskID, tmuxSession, agentKind, text string, autoSend bool) error
	Levels() []float64
	Cleanup()
	AutoSend() bool
	MicDevice() string
}

type overlayKind int

const (
	overlayNone overlayKind = iota
	overlayMove
	overlaySearch
	overlayHelp
	overlayCreate
	overlayDelete
	overlayImport
	overlayTitleEdit
	overlayWorkspace
	overlayMoveWorkspace
	overlayArchive
	overlayArchived
	overlayLinkPR
	overlayOpenURL
	overlayAgentSpawn
	overlayAgentSession
	overlaySwarmInit
	overlayPlanApproval
	overlayAgentAction
	overlayMacroPicker
	overlaySwarmCancel
	overlayWorktree
	overlayGroup
	overlayWorkflowTrigger
	overlayCardContext
	overlayApproval
	overlaySessionHistory
)

// EventBusMsg wraps an event bus event as a Bubbletea message.
type EventBusMsg struct {
	Event events.Event
	ch    <-chan events.Event // source channel, for re-subscribing
}

// ClipboardWarningMsg signals that clipboard is unavailable.
type ClipboardWarningMsg struct{}

// SearchResultsMsg carries search results back to the app.
type SearchResultsMsg struct {
	Results []service.Card
}

// ImportRemoteResultsMsg carries remote search results back to the app.
type ImportRemoteResultsMsg struct {
	Results []service.RemoteSearchResult
	Err     string
}

// boardRefreshMsg triggers a board data reload.
type boardRefreshMsg struct{}

type targetedPRDoneMsg struct {
	TaskID     string
	Rediscover bool
	Meta       *store.PRMeta
	Err        string
}

// importRemoteDoneMsg carries the result of an asynchronous remote ticket import.
type importRemoteDoneMsg struct {
	TicketID string
	Err      string
}

// worktreeCreateDoneMsg carries the result of asynchronous worktree creation.
type worktreeCreateDoneMsg struct {
	TaskID string
	Err    string
}

// manualRefreshDoneMsg triggers a board reload and reports provider outcomes.
type manualRefreshDoneMsg struct {
	Result service.ProviderSyncResult
	Err    error
}

type taskWorkflowsLoadedMsg struct {
	Workflows []service.TaskWorkflowOption
	Err       error
	// ReviewNotice is why the card offers no review passes, or "".
	ReviewNotice string
}

type taskWorkflowStartedMsg struct {
	Run *service.TaskWorkflowRun
	Err error
}

// App is the root Bubbletea model.
type App struct {
	// shells opens the operator's own shell beside an agent; nil for none.
	shells OperatorShells
	// agentsOff is why agents cannot run here, with the fix (SetAgentsOff).
	agentsOff string
	// starterTask is the task setup made, which the board selects once it
	// has loaded, with a hint to start an agent on it (SetStarterTask).
	starterTask   string
	svc           service.BoardService
	syncSvc       service.SyncService
	providerSync  service.ProviderSyncService
	agentSvc      service.AgentService
	board         board.Model
	detail        detail.Model
	agentView     agents.Model
	reportView    report.Model
	reviewView    review.Model
	reviewSvc     review.Service
	planView      plan.Model
	planSvc       plan.Service
	designSvc     DesignLister
	attentionView attention.Model
	attentionSvc  attention.Service
	attentionSub  <-chan events.Event
	// work reads the state of the work (service.WorkReader), nil for none;
	// workSub hears that it changed.
	work       service.WorkReader
	workSub    <-chan events.Event
	agentUISvc AgentUIService
	// sessionHistory is the session history (H in the agents view), and
	// sessionHistoryQuery the search its overlay shows.
	sessionHistory      SessionHistory
	sessionHistoryQuery string
	usageSvc            service.UsageService
	subscriptionUsage   SubscriptionUsageSource
	dirSvc              DirectoryService
	engramSvc           EngramPickerService
	// sandbox: agents run in Legato's sandbox unless their spawn opts out.
	sandbox bool
	// sandboxDocker: sandboxed agents have Docker, so a spawn may give
	// their containers the host network.
	sandboxDocker bool
	resourceSvc   ResourceService
	// spinFrame is the frame of the mark of a running agent, and
	// spinnerRunning whether a tick that will advance it is on its way.
	spinFrame      int
	spinnerRunning bool
	agentUIWebURL  string
	agentUISub     <-chan events.Event
	approvalSub    <-chan events.Event
	approvalSvc    ApprovalService
	// reeve opens the Reeve (R) and asks it about an agent (a); nil
	// without one.
	reeve     ReeveOpener
	approvals []service.Approval
	openURL   func(string) error
	// webURL is where this Legato's web UI is served, for links to it:
	// "" when it is off.
	webURL             string
	statusBar          statusbar.Model
	clip               *clipboard.Clipboard
	editor             string
	activeOverlay      tea.Model
	overlayType        overlayKind
	active             viewType
	width              int
	height             int
	pendingNav         string // card ID to navigate to after next board data load
	pendingImport      string // remote ticket ID waiting to appear on the board
	prSvc              service.PRTrackingService
	eventBus           service.EventStream
	eventSubs          []<-chan events.Event // sync lifecycle events (started/completed/failed/errors)
	cardUpdateSub      <-chan events.Event
	cardMoveSub        <-chan events.Event
	prSub              <-chan events.Event
	swarmSub           <-chan events.Event
	planSub            <-chan events.Event
	durablePlanSub     <-chan events.Event
	reviewSub          <-chan events.Event
	tmux               service.TmuxManager
	swarmSvc           service.SwarmService
	workDir            string
	claudeAccounts     []overlay.SpawnAccount
	macros             []config.Macro
	macroSource        func(context.Context) ([]config.Macro, error)
	macroStarter       TaskMacroStarter
	lastSparklineFetch time.Time
	sparklineWindow    time.Duration
	sparklineBuckets   int
	voiceSvc           VoiceService
	voiceEnabled       bool
	voiceAutoSend      bool
	voiceMicDevice     string
	voiceRecording     bool
	voiceTargetTask    string
	voiceTargetSession string
	voiceTargetKind    string
	worktreeSvc        WorktreeService
	worktreesEnabled   bool
	groupDefaults      []string
	// notifyTaskChanged tells the other Legato processes (a web server)
	// that a task changed here.
	notifyTaskChanged        func(taskID string)
	workflowTriggers         *service.WorkflowTriggerCoordinator
	workflowRepositories     []workflowengine.RepositoryPreset
	taskWorkflows            TaskWorkflowLauncher
	hotkeys                  *hotkey.Registry
	ntfyConfigured           bool
	defaultWorkspaceID       *int
	defaultImportWorkspaceID *int
}

// SetWorktreeService enables task worktree actions.
func (a *App) SetWorktreeService(svc WorktreeService) {
	a.worktreeSvc = svc
	a.worktreesEnabled = svc != nil
}

// SetGroupDefaults configures the group choices always shown in the group modal.
func (a *App) SetGroupDefaults(defaults []string) {
	a.groupDefaults = append([]string(nil), defaults...)
}

// SetTaskChangedNotifier sets how the other Legato processes are told that
// the TUI changed a task, such as its group.
func (a *App) SetTaskChangedNotifier(notify func(taskID string)) {
	a.notifyTaskChanged = notify
}

// SetReviewService enables the review queue and tour view.
func (a *App) SetReviewService(svc review.Service) {
	a.reviewSvc = svc
	a.reviewView = review.New(svc)
}

// DesignLister lists a task's designs, which the detail view shows.
type DesignLister interface {
	TaskDesigns(ctx context.Context, taskID string) ([]service.DesignListItem, error)
}

// SetDesignService lets the detail view list a task's designs.
func (a *App) SetDesignService(svc DesignLister) { a.designSvc = svc }

// SetPlanService enables the durable plan queue and reader.
func (a *App) SetPlanService(svc plan.Service) {
	a.planSvc = svc
	a.planView = plan.New(svc)
}

func (a *App) SetWorkflowTriggerCoordinator(coordinator *service.WorkflowTriggerCoordinator, repositories []workflowengine.RepositoryPreset) {
	a.workflowTriggers = coordinator
	a.workflowRepositories = append([]workflowengine.RepositoryPreset(nil), repositories...)
}

// SetWebURL is where the web UI is served ("http://localhost:3080"), for
// the links the TUI opens there, such as a card's running review loop.
func (a *App) SetWebURL(url string) {
	a.webURL = strings.TrimRight(url, "/")
	a.attentionView.SetWebURL(a.webURL)
}

func (a *App) SetTaskWorkflowLauncher(launcher TaskWorkflowLauncher) {
	a.taskWorkflows = launcher
}

// SetWork gives the app the state engine to read the work from.
func (a *App) SetWork(work service.WorkReader) { a.work = work }

func (a *App) SetAttentionService(svc attention.Service) {
	a.attentionSvc = svc
	a.attentionView = attention.New(svc)
	a.attentionView.SetWebURL(a.webURL)
}

// SetWebServerRunning tells the TUI that the web server web.enabled started
// is running, so the status bar shows it. The TUI does not manage the server.
// SetAgentsOff says agents cannot run here and why, with the fix, such as
// tmux missing. The TUI warns at start and every spawn shows it instead of
// doing nothing.
func (a *App) SetAgentsOff(reason string) {
	a.agentsOff = reason
}

// SetStarterTask makes the board open on the task setup made, with the hint
// to start an agent on it.
func (a *App) SetStarterTask(id string) {
	a.starterTask = id
}

// agentsOffCmd is the refusal of a spawn while agents are off.
func (a App) agentsOffCmd() tea.Cmd {
	reason := a.agentsOff
	if reason == "" {
		reason = "Agents are off in this Legato."
	}
	return func() tea.Msg { return statusbar.ErrorMsg{Text: reason} }
}

func (a *App) SetWebServerRunning(port string) {
	a.statusBar = a.statusBar.SetWebServer(port)
}

// SetNtfyConfigured tells the agent view and status bar whether a
// notification channel is available, so the 'n' keybinding shows conditionally.
func (a *App) SetNtfyConfigured(v bool) {
	a.ntfyConfigured = v
	a.agentView.SetNtfyConfigured(v)
	a.statusBar, _ = a.statusBar.Update(statusbar.NtfyMsg{Configured: v})
}

// SetVoiceService wires the voice dictation service into the TUI. When svc
// is non-nil, the 'v' keybinding is enabled in the agents view and status bar.
// autoSend and micDevice are forwarded from config.
func (a *App) SetVoiceService(svc VoiceService, autoSend bool, micDevice string) {
	a.voiceSvc = svc
	a.voiceEnabled = svc != nil
	a.voiceAutoSend = autoSend
	a.voiceMicDevice = micDevice
	a.agentView.SetVoiceEnabled(a.voiceEnabled)
	a.statusBar, _ = a.statusBar.Update(statusbar.VoiceMsg{Enabled: a.voiceEnabled})
}

// SetWorkspaceDefaults configures task and provider-import workspace prefills.
func (a *App) SetWorkspaceDefaults(defaultWorkspaceID, defaultImportWorkspaceID *int) {
	a.defaultWorkspaceID = defaultWorkspaceID
	a.defaultImportWorkspaceID = defaultImportWorkspaceID
}

func (a *App) SetProviderSyncService(sync service.ProviderSyncService) {
	a.providerSync = sync
}

// SetSparklineWindow configures the window and bucket count used when
// fetching state timelines for the agent sidebar. Zero or negative values are
// ignored (the handler's fallback applies).
func (a *App) SetSparklineWindow(window time.Duration, buckets int) {
	if window > 0 {
		a.sparklineWindow = window
	}
	if buckets > 0 {
		a.sparklineBuckets = buckets
	}
}

// AppOptions are what the root application model is made from. A service
// left nil turns its part of the UI off.
type AppOptions struct {
	Board   service.BoardService
	Sync    service.SyncService // nil: no sync, import or remote search
	Agents  service.AgentService
	PRs     service.PRTrackingService
	Reports service.ReportService
	Icons   theme.Icons
	// Events is the event bus the app listens to. nil (the interface
	// itself, not a nil *events.Bus inside it) subscribes to nothing.
	Events     service.EventStream
	Editor     string // resolved with config.ResolveEditor
	Workspaces []service.Workspace
	Tmux       service.TmuxManager
	WorkDir    string
	// Swarm nil disables the swarm UI (the S binding does nothing, swarm
	// panels are hidden).
	Swarm  service.SwarmService
	Macros []config.Macro
	Review review.Service
	// Shells opens the operator's own shell beside an agent ($); nil
	// without tmux.
	Shells OperatorShells
}

// OperatorShells opens the operator's own shell in the folder an agent
// works in (service.OperatorShells, LEG-1112).
type OperatorShells interface {
	Open(ctx context.Context, agentID string, cols, rows int) (service.OperatorShell, bool, error)
}

// NewApp creates a new root application model.
func NewApp(opts AppOptions) App {
	clip := clipboard.New()
	b := board.New(opts.Board, opts.Icons)
	b.SetWorkspaces(opts.Workspaces)
	app := App{
		svc:          opts.Board,
		syncSvc:      opts.Sync,
		providerSync: service.NewProviderSyncService(opts.Sync, opts.PRs),
		agentSvc:     opts.Agents,
		prSvc:        opts.PRs,
		board:        b,
		agentView:    agents.New(opts.Icons),
		reportView:   report.New(opts.Reports),
		statusBar:    statusbar.New(),
		clip:         clip,
		openURL:      clipboard.OpenURL,
		editor:       opts.Editor,
		active:       viewBoard,
		eventBus:     opts.Events,
		tmux:         opts.Tmux,
		workDir:      opts.WorkDir,
		swarmSvc:     opts.Swarm,
		macros:       opts.Macros,
		hotkeys:      hotkey.DefaultRegistry(),
		shells:       opts.Shells,
	}
	if opts.Review != nil {
		app.SetReviewService(opts.Review)
	}
	if bus := opts.Events; bus != nil {
		app.eventSubs = []<-chan events.Event{
			bus.Subscribe(events.EventSyncStarted),
			bus.Subscribe(events.EventSyncCompleted),
			bus.Subscribe(events.EventSyncFailed),
			bus.Subscribe(events.EventSyncError),
			bus.Subscribe(events.EventAuthFailed),
			bus.Subscribe(events.EventRateLimited),
			bus.Subscribe(events.EventTransitionFailed),
			bus.Subscribe(events.EventAgentStarted),
			bus.Subscribe(events.EventAgentDied),
		}
		app.cardUpdateSub = bus.Subscribe(events.EventCardUpdated)
		app.cardMoveSub = bus.Subscribe(events.EventCardMoved)
		app.prSub = bus.Subscribe(events.EventPRStatusUpdated)
		app.swarmSub = bus.Subscribe(events.EventSwarmChanged)
		app.planSub = bus.Subscribe(events.EventPlanProposed)
		app.durablePlanSub = bus.Subscribe(events.EventPlanChanged)
		app.reviewSub = bus.Subscribe(events.EventReviewChanged)
		app.attentionSub = bus.Subscribe(events.EventAttentionChanged)
		app.workSub = bus.Subscribe(events.EventWorkItemsChanged)
		app.agentUISub = bus.Subscribe(events.EventAgentUIChanged)
		app.approvalSub = bus.Subscribe(events.EventApprovalChanged)
	}
	return app
}

// Init returns initial commands.
func (a App) Init() tea.Cmd {
	cmds := []tea.Cmd{a.board.Init()}
	if a.agentsOff != "" {
		warning, _, _ := strings.Cut(a.agentsOff, ". ")
		cmds = append(cmds, func() tea.Msg { return statusbar.WarningMsg{Text: warning} })
	}
	for _, sub := range a.eventSubs {
		cmds = append(cmds, a.listenEventBusCh(sub))
	}
	if a.cardUpdateSub != nil {
		cmds = append(cmds, a.listenCardUpdates())
	}
	if a.cardMoveSub != nil {
		cmds = append(cmds, a.listenCardMoves())
	}
	if a.prSub != nil {
		cmds = append(cmds, a.listenPRUpdates())
	}
	if a.swarmSub != nil {
		cmds = append(cmds, a.listenSwarmUpdates())
	}
	if a.planSub != nil {
		cmds = append(cmds, a.listenPlanProposals())
	}
	if a.reviewSub != nil {
		cmds = append(cmds, a.listenReviewUpdates())
	}
	if a.durablePlanSub != nil {
		cmds = append(cmds, a.listenDurablePlanUpdates())
	}
	if a.workSub != nil {
		cmds = append(cmds, a.listenWorkUpdates())
	}
	if a.attentionSub != nil {
		cmds = append(cmds, a.listenAttentionUpdates())
	}
	if a.agentUISub != nil {
		cmds = append(cmds, a.listenAgentUIUpdates())
	}
	if a.approvalSvc != nil {
		cmds = append(cmds, a.loadApprovals())
		if a.approvalSub != nil {
			cmds = append(cmds, a.listenApprovalUpdates())
		}
	}
	if a.reviewSvc != nil {
		cmds = append(cmds, a.loadReviewBadges())
	}
	if cmd := a.loadUsage(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	if cmd := a.loadSubscriptionUsage(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	// Clipboard availability check
	if a.clip == nil || !a.clip.Available() {
		a.statusBar, _ = a.statusBar.Update(statusbar.WarningMsg{
			Text: "clipboard unavailable -- install xclip or wl-copy",
		})
	}
	return tea.Batch(cmds...)
}

// listenEventBusCh returns a command that bridges a single EventBus channel into Bubbletea messages.
func (a App) listenEventBusCh(ch <-chan events.Event) tea.Cmd {
	return func() tea.Msg {
		event, ok := <-ch
		if !ok {
			return nil
		}
		return EventBusMsg{Event: event, ch: ch}
	}
}

// cardUpdateMsg triggers a board data reload when agent state or card data changes via IPC.
type cardUpdateMsg struct{}

// listenCardUpdates returns a command that listens for EventCardUpdated and triggers a refresh.
func (a App) listenCardUpdates() tea.Cmd {
	return listenCardChanges(a.cardUpdateSub)
}

func (a App) listenCardMoves() tea.Cmd {
	return listenCardChanges(a.cardMoveSub)
}

func listenCardChanges(ch <-chan events.Event) tea.Cmd {
	return func() tea.Msg {
		_, ok := <-ch
		if !ok {
			return nil
		}
		return cardUpdateMsg{}
	}
}

// prUpdateMsg triggers a board data reload when PR status changes.
type prUpdateMsg struct{}

// swarmUpdateMsg triggers a board data reload when swarm state changes.
type swarmUpdateMsg struct {
	Payload events.SwarmChangedPayload
}

type reviewUpdateMsg struct {
	Payload events.ReviewChangedPayload
}

type durablePlanUpdateMsg struct {
	Payload events.PlanChangedPayload
}

type attentionUpdateMsg struct {
	Payload events.AttentionChangedPayload
}

type reviewBadgesMsg struct {
	States map[string]service.ReviewBadgeState
}

func (a App) listenDurablePlanUpdates() tea.Cmd {
	return func() tea.Msg {
		ev, ok := <-a.durablePlanSub
		if !ok {
			return nil
		}
		payload, _ := ev.Payload.(events.PlanChangedPayload)
		return durablePlanUpdateMsg{Payload: payload}
	}
}

// workUpdateMsg says the state engine wrote work items, or swept them.
type workUpdateMsg struct{}

func (a App) listenWorkUpdates() tea.Cmd {
	ch := a.workSub
	return func() tea.Msg {
		if _, ok := <-ch; !ok {
			return nil
		}
		return workUpdateMsg{}
	}
}

func (a App) listenAttentionUpdates() tea.Cmd {
	ch := a.attentionSub
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return nil
		}
		payload, _ := ev.Payload.(events.AttentionChangedPayload)
		return attentionUpdateMsg{Payload: payload}
	}
}

func (a App) listenReviewUpdates() tea.Cmd {
	ch := a.reviewSub
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return nil
		}
		payload, _ := ev.Payload.(events.ReviewChangedPayload)
		return reviewUpdateMsg{Payload: payload}
	}
}

func (a App) loadReviewBadges() tea.Cmd {
	svc, ok := a.reviewSvc.(interface {
		ReviewBadgeStates(context.Context) (map[string]service.ReviewBadgeState, error)
	})
	if !ok {
		return nil
	}
	return func() tea.Msg {
		states, _ := svc.ReviewBadgeStates(context.Background())
		return reviewBadgesMsg{States: states}
	}
}

// listenPRUpdates returns a command that listens for EventPRStatusUpdated.
func (a App) listenPRUpdates() tea.Cmd {
	ch := a.prSub
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		_, ok := <-ch
		if !ok {
			return nil
		}
		return prUpdateMsg{}
	}
}

// listenSwarmUpdates returns a command that listens for EventSwarmChanged.
func (a App) listenSwarmUpdates() tea.Cmd {
	ch := a.swarmSub
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return nil
		}
		var payload events.SwarmChangedPayload
		if p, ok2 := ev.Payload.(events.SwarmChangedPayload); ok2 {
			payload = p
		}
		return swarmUpdateMsg{Payload: payload}
	}
}

// planProposalMsg carries a plan-proposed payload from the IPC server through
// to the bubbletea Update loop, which opens the approval overlay.
type planProposalMsg struct {
	ParentTaskID string
	PlanPath     string
	ReplySocket  string
	Mode         string
}

// listenPlanProposals returns a command that listens for EventPlanProposed.
func (a App) listenPlanProposals() tea.Cmd {
	ch := a.planSub
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		ev, ok := <-ch
		if !ok {
			return nil
		}
		p, ok := ev.Payload.(events.PlanProposedPayload)
		if !ok {
			return nil
		}
		return planProposalMsg{
			ParentTaskID: p.ParentTaskID,
			PlanPath:     p.PlanPath,
			ReplySocket:  p.ReplySocket,
			Mode:         p.Mode,
		}
	}
}

// setMode switches the active view and notifies the status bar so its key
// hints match the current context.
func (a App) setMode(v viewType) App {
	a.active = v
	a.statusBar, _ = a.statusBar.Update(statusbar.HotkeyContextMsg{Registry: a.hotkeys, Context: a.hotkeyContext()})
	return a
}

func (a App) boardHasTask(taskID string) bool {
	for _, visibleID := range a.board.TaskIDs() {
		if visibleID == taskID {
			return true
		}
	}
	return false
}

func (a App) openMoveOverlay(taskID string) (tea.Model, tea.Cmd) {
	if a, cmd, away := a.refuseAway(taskID); away {
		return a, cmd
	}
	// Get columns from the board
	columns, err := a.svc.ListColumns(context.Background())
	if err != nil {
		return a, nil
	}
	colNames := make([]string, len(columns))
	for i, c := range columns {
		colNames[i] = c.Name
	}
	// Get current column for the ticket
	card, _ := a.svc.GetCard(context.Background(), taskID)
	currentCol := ""
	if card != nil {
		currentCol = card.Status
	}

	moveModel := overlay.NewMove(taskID, colNames, currentCol)
	// Send size
	sized, _ := moveModel.Update(tea.WindowSizeMsg{Width: a.width, Height: a.height})
	a.activeOverlay = sized
	a.overlayType = overlayMove
	return a, nil
}

func (a App) handleMoveSelected(msg overlay.MoveSelectedMsg) (tea.Model, tea.Cmd) {
	a.overlayType = overlayNone
	a.activeOverlay = nil
	var err error
	if mover, ok := a.syncSvc.(service.CardMoveSync); ok {
		err = mover.PushMove(context.Background(), msg.TaskID, msg.TargetColumn)
	} else {
		err = a.svc.MoveCard(context.Background(), msg.TaskID, msg.TargetColumn)
	}
	if err != nil {
		a, cmd, _ := a.showAwayError(err)
		return a, cmd
	}
	if a.workflowTriggers != nil {
		_ = a.workflowTriggers.CaptureLatestForTask(context.Background(), msg.TaskID)
		requests, _ := a.workflowTriggers.RequestsForTask(context.Background(), msg.TaskID)
		for i := len(requests) - 1; i >= 0; i-- {
			if requests[i].Status == "waiting_input" || requests[i].Status == "waiting_confirmation" {
				model := overlay.NewWorkflowTrigger(requests[i].ID, a.workflowRepositories)
				if requests[i].Status == "waiting_confirmation" {
					title := requests[i].WorkflowName
					var definition struct {
						Title string `json:"title"`
					}
					if json.Unmarshal([]byte(requests[i].DefinitionJSON), &definition) == nil && definition.Title != "" {
						title = definition.Title
					}
					model = overlay.NewWorkflowConfirmation(requests[i].ID, title)
				}
				sized, _ := model.Update(tea.WindowSizeMsg{Width: a.width, Height: a.height})
				a.activeOverlay, a.overlayType = sized, overlayWorkflowTrigger
				break
			}
		}
	}
	// Refresh board data
	cmd := a.board.Init()
	// If in detail view, refresh the card
	if a.active == viewDetail {
		card, err := a.svc.GetCard(context.Background(), msg.TaskID)
		if err == nil {
			a.detail.SetCard(card)
		}
	}
	return a, cmd
}

func (a App) openHelpOverlay() (tea.Model, tea.Cmd) {
	a.activeOverlay = overlay.NewHelpWithContext(a.width, a.height, a.hotkeys, a.hotkeyContext())
	a.overlayType = overlayHelp
	return a, nil
}

func (a App) openSearchOverlay() (tea.Model, tea.Cmd) {
	a.activeOverlay = overlay.NewSearch(a.width, a.height)
	a.overlayType = overlaySearch
	return a, nil
}

func (a App) handleSearchQuery(msg overlay.SearchQueryChangedMsg) (tea.Model, tea.Cmd) {
	svc := a.svc
	query := msg.Query
	cmd := func() tea.Msg {
		results, err := svc.SearchCards(context.Background(), query)
		if err != nil {
			return SearchResultsMsg{}
		}
		return SearchResultsMsg{Results: results}
	}
	return a, cmd
}

func (a App) handleSearchSelected(msg overlay.SearchSelectedMsg) (tea.Model, tea.Cmd) {
	a.overlayType = overlayNone
	a.activeOverlay = nil
	// Keep the board cursor in sync when the result is active; archived cards
	// are absent from the board but can still be opened directly.
	a.board.NavigateTo(msg.CardID)
	return a, func() tea.Msg { return board.OpenDetailMsg{CardKey: msg.CardID} }
}

func (a App) openCreateOverlay() (tea.Model, tea.Cmd) {
	cols, err := a.svc.ListColumns(context.Background())
	if err != nil || len(cols) == 0 {
		return a, nil
	}
	colNames := make([]string, len(cols))
	for i, c := range cols {
		colNames[i] = c.Name
	}
	// Default to the column the cursor is in
	currentCol := colNames[0]
	if selected := a.board.SelectedCard(); selected != nil {
		for _, col := range colNames {
			cards, _ := a.svc.ListCards(context.Background(), col)
			for _, c := range cards {
				if c.ID == selected.Key {
					currentCol = col
				}
			}
		}
	}
	// A configured default takes precedence; otherwise preserve active-view inheritance.
	workspaceID := a.defaultWorkspaceID
	if workspaceID == nil {
		wsView := a.board.WorkspaceView()
		if wsView.Kind == store.ViewWorkspace {
			workspaceID = &wsView.WorkspaceID
		}
	}
	createModel := overlay.NewCreateWithWorkspaces(colNames, currentCol, a.board.Workspaces(), workspaceID)
	sized, _ := createModel.Update(tea.WindowSizeMsg{Width: a.width, Height: a.height})
	a.activeOverlay = sized
	a.overlayType = overlayCreate
	return a, nil
}

func (a App) openDeleteOverlay(taskID string) (tea.Model, tea.Cmd) {
	if a, cmd, away := a.refuseAway(taskID); away {
		return a, cmd
	}
	card, err := a.svc.GetCard(context.Background(), taskID)
	if err != nil {
		return a, nil
	}
	isRemote := card.Provider != ""
	deleteModel := overlay.NewDelete(taskID, card.Title, isRemote)
	sized, _ := deleteModel.Update(tea.WindowSizeMsg{Width: a.width, Height: a.height})
	a.activeOverlay = sized
	a.overlayType = overlayDelete
	return a, nil
}

func (a App) handleDeleteConfirmed(msg overlay.DeleteConfirmedMsg) (tea.Model, tea.Cmd) {
	a.overlayType = overlayNone
	a.activeOverlay = nil
	err := a.svc.DeleteTask(context.Background(), msg.TaskID)
	// If we were in detail view, return to board
	if a.active == viewDetail {
		a = a.setMode(viewBoard)
	}
	if refused, cmd, away := a.showAwayError(err); away {
		return refused, tea.Batch(cmd, refused.board.Init())
	}
	// Refresh board
	cmd := a.board.Init()
	return a, cmd
}

func (a App) openArchiveOverlay() (tea.Model, tea.Cmd) {
	count, err := a.svc.CountDoneCards(context.Background())
	if err != nil || count == 0 {
		return a, nil
	}
	archiveModel := overlay.NewArchive(count)
	sized, _ := archiveModel.Update(tea.WindowSizeMsg{Width: a.width, Height: a.height})
	a.activeOverlay = sized
	a.overlayType = overlayArchive
	return a, nil
}

func (a App) openArchivedOverlay() (tea.Model, tea.Cmd) {
	cards, err := a.svc.ListArchivedTasks(context.Background())
	if err != nil {
		return a, func() tea.Msg { return statusbar.ErrorMsg{Text: err.Error()} }
	}
	a.activeOverlay = overlay.NewArchived(cards)
	a.overlayType = overlayArchived
	return a, nil
}

func (a App) handleArchiveConfirmed() (tea.Model, tea.Cmd) {
	a.overlayType = overlayNone
	a.activeOverlay = nil
	before, _ := a.svc.CountDoneCards(context.Background())
	archived, err := a.svc.ArchiveDoneCards(context.Background())
	cmd := a.board.Init()
	if err != nil {
		var bar tea.Cmd
		a.statusBar, bar = a.statusBar.Update(statusbar.ErrorMsg{Text: "archive: " + err.Error()})
		return a, tea.Batch(cmd, bar)
	}
	if kept := before - archived; kept > 0 {
		var bar tea.Cmd
		a.statusBar, bar = a.statusBar.Update(statusbar.WarningMsg{Text: keptDoneText(kept)})
		return a, tea.Batch(cmd, bar)
	}
	return a, cmd
}

func (a App) openMoveWorkspaceOverlay(taskID string) (tea.Model, tea.Cmd) {
	if a, cmd, away := a.refuseAway(taskID); away {
		return a, cmd
	}
	workspaces := a.board.Workspaces()
	card, err := a.svc.GetCard(context.Background(), taskID)
	if err != nil {
		return a, nil
	}

	mwModel := overlay.NewMoveWorkspace(taskID, workspaces, card.WorkspaceID)
	sized, _ := mwModel.Update(tea.WindowSizeMsg{Width: a.width, Height: a.height})
	a.activeOverlay = sized
	a.overlayType = overlayMoveWorkspace
	return a, nil
}

func (a App) handleWorkspaceAssigned(msg overlay.WorkspaceAssignedMsg) (tea.Model, tea.Cmd) {
	a.overlayType = overlayNone
	a.activeOverlay = nil
	err := a.svc.UpdateTaskWorkspace(context.Background(), msg.TaskID, msg.WorkspaceID)
	if refused, cmd, away := a.showAwayError(err); away {
		return refused, cmd
	}
	if err != nil {
		return a, func() tea.Msg {
			return statusbar.ErrorMsg{Text: "workspace: " + err.Error()}
		}
	}
	cmd := a.board.Init()
	return a, cmd
}

func (a App) openWorkspaceOverlay() (tea.Model, tea.Cmd) {
	workspaces := a.board.Workspaces()
	current := a.board.WorkspaceView()
	wsModel := overlay.NewWorkspace(workspaces, current)
	sized, _ := wsModel.Update(tea.WindowSizeMsg{Width: a.width, Height: a.height})
	a.activeOverlay = sized
	a.overlayType = overlayWorkspace
	return a, nil
}

func (a App) handleWorkspaceSelected(msg overlay.WorkspaceSelectedMsg) (tea.Model, tea.Cmd) {
	a.overlayType = overlayNone
	a.activeOverlay = nil
	a.board.SetWorkspaceView(msg.View)
	// Update status bar with workspace indicator
	wsName := "All"
	wsColor := ""
	if msg.View.Kind == store.ViewUnassigned {
		wsName = "Unassigned"
	} else if msg.View.Kind == store.ViewWorkspace {
		for _, ws := range a.board.Workspaces() {
			if ws.ID == msg.View.WorkspaceID {
				wsName = ws.Name
				wsColor = ws.Color
				break
			}
		}
	}
	a.statusBar, _ = a.statusBar.Update(statusbar.WorkspaceMsg{Name: wsName, Color: wsColor})
	// Refresh board data with new filter
	cmd := a.board.Init()
	return a, cmd
}

func (a App) openImportOverlay() (tea.Model, tea.Cmd) {
	if a.syncSvc == nil {
		return a, nil
	}
	importModel := overlay.NewImportWithWorkspaces(a.width, a.height, a.board.Workspaces(), a.defaultImportWorkspaceID)
	a.activeOverlay = importModel
	a.overlayType = overlayImport
	return a, nil
}

func (a App) handleImportQuery(msg overlay.ImportQueryChangedMsg) (tea.Model, tea.Cmd) {
	if a.syncSvc == nil {
		return a, nil
	}
	svc := a.syncSvc
	query := msg.Query
	cmd := func() tea.Msg {
		results, err := svc.SearchRemote(context.Background(), query)
		if err != nil {
			return ImportRemoteResultsMsg{Err: err.Error()}
		}
		return ImportRemoteResultsMsg{Results: results}
	}
	return a, cmd
}

func (a App) handleImportSelected(msg overlay.ImportSelectedMsg) (tea.Model, tea.Cmd) {
	a.overlayType = overlayNone
	a.activeOverlay = nil
	if a.syncSvc == nil {
		return a, nil
	}
	svc := a.syncSvc
	ticketID, provider := msg.TicketID, msg.Provider
	workspaceID := msg.WorkspaceID
	a.pendingImport = ticketID
	a.statusBar, _ = a.statusBar.Update(statusbar.ProgressMsg{Text: "importing " + ticketID + "..."})
	return a, func() tea.Msg {
		_, err := svc.ImportRemoteTask(context.Background(), provider, ticketID, service.ImportRemoteTaskOptions{WorkspaceID: workspaceID})
		if err != nil {
			return importRemoteDoneMsg{TicketID: ticketID, Err: err.Error()}
		}
		return importRemoteDoneMsg{TicketID: ticketID}
	}
}

func (a App) manualRefresh() (tea.Model, tea.Cmd) {
	providerSync := a.providerSync
	if providerSync == nil {
		return a, a.board.Init()
	}
	a.statusBar, _ = a.statusBar.Update(statusbar.SyncStartedMsg{})
	return a, func() tea.Msg {
		result, err := providerSync.Sync(context.Background())
		return manualRefreshDoneMsg{Result: result, Err: err}
	}
}

// providerLabels are the providers' names for people, in the order the
// summary gives them; another provider follows by its own name.
var providerLabels = []struct{ name, label string }{{"jira", "Jira"}, {"burnlite", "Burnlite"}, {"github", "GitHub"}, {"workers", "Workers"}}

type providerSyncSource struct {
	name   string
	result service.ProviderSyncSourceResult
}

func providerSyncSources(result service.ProviderSyncResult) []providerSyncSource {
	var out []providerSyncSource
	known := map[string]bool{}
	for _, p := range providerLabels {
		known[p.name] = true
		if r, ok := result[p.name]; ok {
			out = append(out, providerSyncSource{p.label, r})
		}
	}
	var others []string
	for name := range result {
		if !known[name] {
			others = append(others, name)
		}
	}
	sort.Strings(others)
	for _, name := range others {
		out = append(out, providerSyncSource{name, result[name]})
	}
	return out
}

func providerSyncSummary(result service.ProviderSyncResult) (string, bool) {
	failed := make([]string, 0, 2)
	completed := make([]string, 0, 2)
	for _, source := range providerSyncSources(result) {
		switch source.result.Status {
		case service.ProviderSyncFailed:
			failed = append(failed, source.name+": "+source.result.Error)
		case service.ProviderSyncCompleted:
			completed = append(completed, source.name)
		}
	}
	if len(failed) > 0 {
		prefix := "provider sync failed; "
		if len(completed) > 0 {
			prefix = "provider sync partially completed; "
		}
		return prefix + strings.Join(failed, "; "), true
	}
	if len(completed) == 0 {
		return "no providers configured", false
	}
	return strings.Join(completed, " + ") + " sync completed", false
}

// pullRequestStates are the PRs of the given tasks, in stack order: from
// the board service, which reads them without GitHub, else the single PR
// the PR service has for each.
func (a App) pullRequestStates(taskIDs []string) map[string][]board.PRStateData {
	states := make(map[string][]board.PRStateData)
	if lister, ok := a.svc.(service.PullRequestLister); ok {
		prs, err := lister.ListPullRequests(context.Background(), taskIDs)
		if err != nil {
			return states
		}
		for id, list := range prs {
			for _, pr := range list {
				states[id] = append(states[id], board.PRStateData{
					Label: pr.Status.Label, Tone: pr.Status.Tone, ReadAt: pr.Status.ReadAt,
					CommentCount: pr.CommentCount, PRNumber: pr.PRNumber,
				})
			}
		}
		return states
	}
	if a.prSvc == nil {
		return states
	}
	for _, id := range taskIDs {
		meta, err := a.prSvc.GetPRStatus(context.Background(), id)
		if err == nil && meta != nil && meta.PRNumber > 0 {
			// The single field does not say where it stands.
			states[id] = []board.PRStateData{{Label: "Not read yet", Tone: "muted", CommentCount: meta.CommentCount, PRNumber: meta.PRNumber}}
		}
	}
	return states
}

func targetedPROutcome(meta *store.PRMeta, rediscover bool) string {
	if meta == nil {
		return "PR sync completed"
	}
	if meta.PRNumber > 0 {
		if rediscover {
			return fmt.Sprintf("PR #%d linked", meta.PRNumber)
		}
		return fmt.Sprintf("PR #%d refreshed", meta.PRNumber)
	}
	switch meta.SyncOutcome {
	case "no_match":
		return "no matching PR found"
	case "ambiguous":
		return "multiple matching PRs found; edit context or link manually"
	case "error":
		if meta.SyncError != "" {
			return "PR sync failed: " + meta.SyncError
		}
	}
	return "PR sync completed"
}

func (a App) runTargetedPRAction(taskID string, rediscover bool) (tea.Model, tea.Cmd) {
	actions, ok := a.prSvc.(service.PRTaskActions)
	if !ok {
		return a, func() tea.Msg { return statusbar.ErrorMsg{Text: "targeted PR actions unavailable"} }
	}
	verb := "refreshing"
	if rediscover {
		verb = "rediscovering"
	}
	progress := verb + " PR for " + taskID + "..."
	if rediscover {
		progress += " (one repository lookup, up to 30s)"
	}
	a.statusBar, _ = a.statusBar.Update(statusbar.ProgressMsg{Text: progress})
	prSvc := a.prSvc
	return a, func() tea.Msg {
		var err error
		if rediscover {
			err = actions.RediscoverPR(context.Background(), taskID)
		} else {
			err = actions.RefreshPR(context.Background(), taskID)
		}
		if err != nil {
			return targetedPRDoneMsg{TaskID: taskID, Rediscover: rediscover, Err: err.Error()}
		}
		meta, statusErr := prSvc.GetPRStatus(context.Background(), taskID)
		if statusErr != nil {
			return targetedPRDoneMsg{TaskID: taskID, Rediscover: rediscover, Err: statusErr.Error()}
		}
		return targetedPRDoneMsg{TaskID: taskID, Rediscover: rediscover, Meta: meta}
	}
}

func (a App) openLinkPROverlay(taskID string) (tea.Model, tea.Cmd) {
	if a.prSvc == nil {
		return a, nil
	}
	if a, cmd, away := a.refuseAway(taskID); away {
		return a, cmd
	}
	// Try to detect repo for pre-fill
	defaultRepo := ""
	if owner, repo, err := a.prSvc.DetectRepo(); err == nil {
		defaultRepo = owner + "/" + repo
	}
	linkModel := overlay.NewLinkPR(taskID, defaultRepo, a.width, a.height)
	a.activeOverlay = linkModel
	a.overlayType = overlayLinkPR
	return a, nil
}

func (a App) handleLinkPRFetch(msg overlay.LinkPRFetchMsg) (tea.Model, tea.Cmd) {
	if a.prSvc == nil {
		return a, nil
	}
	prSvc := a.prSvc
	return a, func() tea.Msg {
		status, err := prSvc.FetchPRByNumber(msg.Owner, msg.Repo, msg.PRNumber)
		if err != nil {
			return overlay.LinkPRResultMsg{Err: err.Error()}
		}
		return overlay.LinkPRResultMsg{Status: status}
	}
}

func (a App) handleLinkPRConfirmed(msg overlay.LinkPRConfirmedMsg) (tea.Model, tea.Cmd) {
	a.overlayType = overlayNone
	a.activeOverlay = nil
	if a.prSvc == nil {
		return a, nil
	}
	prSvc := a.prSvc
	return a, func() tea.Msg {
		if err := prSvc.LinkPR(context.Background(), msg.TaskID, msg.Owner, msg.Repo, msg.PRNumber); err != nil {
			return statusbar.ErrorMsg{Text: "link PR failed: " + err.Error()}
		}
		return boardRefreshMsg{}
	}
}

func (a App) openTitleEditOverlay(taskID, currentTitle string) (tea.Model, tea.Cmd) {
	if a, cmd, away := a.refuseAway(taskID); away {
		return a, cmd
	}
	editModel := overlay.NewTitleEdit(taskID, currentTitle)
	sized, _ := editModel.Update(tea.WindowSizeMsg{Width: a.width, Height: a.height})
	a.activeOverlay = sized
	a.overlayType = overlayTitleEdit
	return a, nil
}

func (a App) openSwarmInitOverlay() (tea.Model, tea.Cmd) {
	selected := a.board.SelectedCard()
	if selected == nil {
		return a, nil
	}
	if a, cmd, away := a.refuseAway(selected.Key); away {
		return a, cmd
	}
	suggested, _ := os.Getwd()
	swModel := overlay.NewSwarmInit(selected.Key, selected.Title, suggested)
	sized, _ := swModel.Update(tea.WindowSizeMsg{Width: a.width, Height: a.height})
	a.activeOverlay = sized
	a.overlayType = overlaySwarmInit
	return a, nil
}

func (a App) openSwarmCancelOverlay() (tea.Model, tea.Cmd) {
	selected := a.board.SelectedCard()
	if selected == nil {
		return a, nil
	}
	cancelModel := overlay.NewSwarmCancel(selected.Key, selected.Title)
	sized, _ := cancelModel.Update(tea.WindowSizeMsg{Width: a.width, Height: a.height})
	a.activeOverlay = sized
	a.overlayType = overlaySwarmCancel
	return a, nil
}

func (a App) handleSwarmCancelConfirmed(msg overlay.SwarmCancelConfirmedMsg) (tea.Model, tea.Cmd) {
	a.overlayType = overlayNone
	a.activeOverlay = nil
	if a.swarmSvc == nil {
		return a, nil
	}
	if err := a.swarmSvc.CancelSwarm(context.Background(), msg.ParentTaskID); err != nil {
		return a, func() tea.Msg {
			return statusbar.ErrorMsg{Text: fmt.Sprintf("Cancel swarm failed: %v", err)}
		}
	}
	return a, a.board.Init()
}

func (a App) openPlanApprovalOverlay(parentTaskID, planPath, replySocket string) (tea.Model, tea.Cmd) {
	return a.openPlanApprovalOverlayWithMode(parentTaskID, planPath, replySocket, "")
}

func (a App) openPlanApprovalOverlayWithMode(parentTaskID, planPath, replySocket, mode string) (tea.Model, tea.Cmd) {
	var (
		plan    *service.SwarmPlan
		loadErr error
	)
	if a.swarmSvc != nil {
		plan, loadErr = a.swarmSvc.LoadPlan(planPath)
	} else {
		loadErr = fmt.Errorf("swarm service unavailable")
	}
	isExtension := mode == "extension"
	po := overlay.NewPlanApproval(parentTaskID, planPath, replySocket, a.editor, plan, loadErr, overlay.WithExtension(isExtension))
	sized, _ := po.Update(tea.WindowSizeMsg{Width: a.width, Height: a.height})
	a.activeOverlay = sized
	a.overlayType = overlayPlanApproval
	return a, nil
}

func (a App) handleSwarmStart(msg overlay.SwarmStartMsg) (tea.Model, tea.Cmd) {
	a.overlayType = overlayNone
	a.activeOverlay = nil
	if a.swarmSvc == nil {
		return a, nil
	}
	if err := a.swarmSvc.StartSwarm(context.Background(), msg.ParentTaskID, msg.WorkingDir); err != nil {
		errText := fmt.Sprintf("Start swarm failed: %v", err)
		if strings.Contains(err.Error(), "cancel the existing swarm first") {
			errText = errText + " (press Shift+C to cancel the existing swarm)"
		}
		return a, func() tea.Msg {
			return statusbar.ErrorMsg{Text: errText}
		}
	}
	return a, a.board.Init()
}

func (a App) handlePlanApprove(msg overlay.PlanApproveMsg) (tea.Model, tea.Cmd) {
	a.overlayType = overlayNone
	a.activeOverlay = nil
	if msg.ReplySocket != "" {
		_ = service.SendPlanVerdict(msg.ReplySocket, service.PlanVerdict{
			ParentTaskID: msg.ParentTaskID,
			Status:       "approved",
			PlanPath:     msg.PlanPath,
		})
	}
	// Notify the rest of the system (web clients, other TUIs) so the modal
	// disappears everywhere.
	if a.eventBus != nil && a.swarmSvc != nil {
		_ = a.swarmSvc.DeletePendingPlan(context.Background(), msg.ParentTaskID)
		a.eventBus.Publish(events.Event{
			Type: events.EventSwarmChanged,
			Payload: events.SwarmChangedPayload{
				ParentTaskID: msg.ParentTaskID,
				NewStatus:    "plan_applied",
			},
			At: time.Now(),
		})
	}
	return a, a.board.Init()
}

func (a App) handlePlanReject(msg overlay.PlanRejectMsg) (tea.Model, tea.Cmd) {
	a.overlayType = overlayNone
	a.activeOverlay = nil
	if msg.ReplySocket != "" {
		_ = service.SendPlanVerdict(msg.ReplySocket, service.PlanVerdict{
			ParentTaskID: msg.ParentTaskID,
			Status:       "rejected",
			Notes:        msg.Notes,
		})
	}
	// Notify the rest of the system (web clients, other TUIs) so the modal
	// disappears everywhere.
	if a.eventBus != nil && a.swarmSvc != nil {
		_ = a.swarmSvc.DeletePendingPlan(context.Background(), msg.ParentTaskID)
		a.eventBus.Publish(events.Event{
			Type: events.EventSwarmChanged,
			Payload: events.SwarmChangedPayload{
				ParentTaskID: msg.ParentTaskID,
				NewStatus:    "rejected",
			},
			At: time.Now(),
		})
	}
	return a, nil
}

func (a App) handlePlanCancel(msg overlay.PlanCancelMsg) (tea.Model, tea.Cmd) {
	// User dismissed without verdict — leave the conductor blocked. They can
	// restart the propose-plan call or the conductor's CLI will time out.
	a.overlayType = overlayNone
	a.activeOverlay = nil
	return a, func() tea.Msg {
		return statusbar.InfoMsg{Text: "Plan dismissed; the conductor is still waiting on a verdict."}
	}
}

func (a App) handleTitleEditSubmit(msg overlay.TitleEditSubmitMsg) (tea.Model, tea.Cmd) {
	a.overlayType = overlayNone
	a.activeOverlay = nil

	err := a.svc.UpdateTaskTitle(context.Background(), msg.TaskID, msg.Title)
	if err != nil {
		a, cmd, _ := a.showAwayError(err)
		return a, cmd
	}

	var cmds []tea.Cmd
	// Refresh board
	cmds = append(cmds, a.board.Init())

	// If in detail view, update the card title
	if a.active == viewDetail {
		card, err := a.svc.GetCard(context.Background(), msg.TaskID)
		if err == nil {
			a.detail.SetCard(card)
		}
		detailModel, cmd := a.detail.Update(detail.TitleUpdatedMsg{Title: msg.Title})
		a.detail = detailModel.(detail.Model)
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
	}

	return a, tea.Batch(cmds...)
}

func (a App) openAgentActionOverlay(taskID, parentTaskID, role string) (tea.Model, tea.Cmd) {
	if a.swarmSvc == nil {
		return a, nil
	}
	model := overlay.NewAgentAction(taskID, parentTaskID, role)
	sized, _ := model.Update(tea.WindowSizeMsg{Width: a.width, Height: a.height})
	a.activeOverlay = sized
	a.overlayType = overlayAgentAction
	return a, nil
}

func (a App) handleAgentMessageSent(msg overlay.AgentMessageSentMsg) (tea.Model, tea.Cmd) {
	a.overlayType = overlayNone
	a.activeOverlay = nil
	if a.swarmSvc == nil {
		return a, nil
	}
	// If role is conductor, message the parent; otherwise message the worker subtask.
	var err error
	if msg.Role == "conductor" {
		err = a.swarmSvc.MessageParent(context.Background(), msg.ParentTaskID, msg.Text, false)
	} else {
		err = a.swarmSvc.Message(context.Background(), msg.TaskID, msg.Text, false)
	}
	if err != nil {
		return a, func() tea.Msg {
			return statusbar.ErrorMsg{Text: "message failed: " + err.Error()}
		}
	}
	return a, func() tea.Msg {
		return statusbar.InfoMsg{Text: "Message sent"}
	}
}

func (a App) handleAgentCloseConfirmed(msg overlay.AgentCloseConfirmedMsg) (tea.Model, tea.Cmd) {
	a.overlayType = overlayNone
	a.activeOverlay = nil
	if a.swarmSvc == nil {
		return a, nil
	}
	err := a.swarmSvc.Close(context.Background(), msg.TaskID)
	if err != nil {
		return a, func() tea.Msg {
			return statusbar.ErrorMsg{Text: "close failed: " + err.Error()}
		}
	}
	return a, tea.Batch(
		func() tea.Msg {
			return statusbar.InfoMsg{Text: "Worker closed"}
		},
		a.board.Init(),
	)
}

func (a App) handleSwarmFinishConfirmed(msg overlay.SwarmFinishConfirmedMsg) (tea.Model, tea.Cmd) {
	a.overlayType = overlayNone
	a.activeOverlay = nil
	if a.swarmSvc == nil {
		return a, nil
	}
	err := a.swarmSvc.Finish(context.Background(), msg.ParentTaskID, msg.Summary)
	if err != nil {
		return a, func() tea.Msg {
			return statusbar.ErrorMsg{Text: "finish failed: " + err.Error()}
		}
	}
	return a, tea.Batch(
		func() tea.Msg {
			return statusbar.InfoMsg{Text: "Swarm finished"}
		},
		a.board.Init(),
	)
}

func (a App) openGroupOverlay(taskID, current string) (tea.Model, tea.Cmd) {
	seen := make(map[string]bool)
	options := make([]string, 0, len(a.groupDefaults))
	add := func(group string) {
		group = strings.TrimSpace(group)
		if group != "" && !seen[group] {
			seen[group] = true
			options = append(options, group)
		}
	}
	for _, group := range a.groupDefaults {
		add(group)
	}
	for _, agent := range a.agentView.Agents() {
		add(agent.Group)
	}
	add(current)
	model := overlay.NewGroup(taskID, current, options)
	sized, _ := model.Update(tea.WindowSizeMsg{Width: a.width, Height: a.height})
	a.activeOverlay, a.overlayType = sized, overlayGroup
	return a, nil
}

func (a App) openAgentSpawnOverlay(taskID, title string) (tea.Model, tea.Cmd) {
	if a.agentSvc == nil {
		return a, a.agentsOffCmd()
	}
	defaultAdapter := ""
	var adapters []string
	if a.agentSvc != nil {
		defaultAdapter = a.agentSvc.DefaultAdapter()
		adapters = a.agentSvc.RegisteredAdapters()
	}
	defaultDir := a.workDir
	if taskID != "" && a.svc != nil {
		if card, err := a.svc.GetCard(context.Background(), taskID); err == nil && card.CodeContext != nil && card.CodeContext.WorkingDir != "" {
			defaultDir = card.CodeContext.WorkingDir
		}
	}
	if taskID != "" && a.worktreeSvc != nil {
		if path, err := a.worktreeSvc.Path(context.Background(), taskID); err == nil && path != "" {
			defaultDir = path
			if idx := strings.IndexAny(defaultDir, "\n\r"); idx >= 0 {
				defaultDir = strings.TrimSpace(defaultDir[:idx])
			}
		}
	}
	spawnModel := a.withSpawnResources(a.withSpawnLocations(overlay.NewAgentSpawn(adapters, defaultAdapter, defaultDir, taskID, title), defaultDir))
	spawnModel = spawnModel.WithClaudeAccounts(a.claudeAccounts)
	if a.sandbox {
		spawnModel = spawnModel.WithSandbox()
		if a.sandboxDocker {
			spawnModel = spawnModel.WithDockerHostNetwork()
		}
	}
	sized, _ := spawnModel.Update(tea.WindowSizeMsg{Width: a.width, Height: a.height})
	a.activeOverlay = sized
	a.overlayType = overlayAgentSpawn
	// The engram and model rows populate once their readers answer for where it starts.
	return a, tea.Batch(a.spawnEngrams(defaultDir, taskID), a.spawnModels(defaultDir))
}

func (a App) handleAgentSpawnSubmit(msg overlay.AgentSpawnSubmitMsg) (tea.Model, tea.Cmd) {
	a.overlayType = overlayNone
	a.activeOverlay = nil

	if a.agentSvc == nil {
		return a, a.agentsOffCmd()
	}

	svc := a.agentSvc
	termW := a.width - agents.SidebarWidthFor(a.width)
	if termW < 1 {
		termW = 1
	}
	termH := a.height - 1

	// A path that was typed may start with a tilde.
	if a.dirSvc != nil {
		msg.WorkingDir = a.dirSvc.Expand(msg.WorkingDir)
	}
	resources, err := a.spawnResources(msg.Resources)
	if err != nil {
		return a, func() tea.Msg { return statusbar.ErrorMsg{Text: "spawn failed: " + err.Error()} }
	}
	opts := service.AgentSpawnOptions{
		Start:       service.StartTUI,
		AgentKind:   msg.AgentKind,
		Model:       msg.Model,
		Account:     msg.Account,
		WorkingDir:  msg.WorkingDir,
		Resources:   resources,
		Unsandboxed: msg.Unsandboxed,
		Engram:      msg.Engram,

		DockerHostNetwork: msg.DockerHostNetwork,
	}

	if msg.TaskID == "" {
		// Ephemeral agent: no task backing
		title := msg.Title
		a.rememberSpawnEngram(msg)
		return a, tea.Batch(
			func() tea.Msg {
				var report service.SpawnReport
				if err := svc.SpawnEphemeralAgent(service.WithSpawnReport(context.Background(), &report), title, termW, termH, opts); err != nil {
					return statusbar.ErrorMsg{Text: "spawn failed: " + err.Error()}
				}
				agentList, _ := svc.ListAgents(context.Background())
				return spawnDone(agents.AgentsRefreshedMsg{Agents: agentList}, report)
			},
			agentTickCmd(),
		)
	}

	agentKind := msg.AgentKind
	session, err := svc.GetTaskResumeSession(context.Background(), msg.TaskID, agentKind)
	if err != nil {
		return a, func() tea.Msg {
			return statusbar.ErrorMsg{Text: "session lookup failed: " + err.Error()}
		}
	}
	if session != nil {
		model := overlay.NewAgentSession(msg, session.ID, session.AgentKind)
		model.ResumeWorkingDir = session.CWD
		sized, _ := model.Update(tea.WindowSizeMsg{Width: a.width, Height: a.height})
		a.activeOverlay = sized
		a.overlayType = overlayAgentSession
		return a, nil
	}
	return a.spawnTaskAgent(msg, "", "", "")
}

func (a App) spawnTaskAgent(msg overlay.AgentSpawnSubmitMsg, sessionPolicy, resumeSessionID, resumeWorkingDir string) (tea.Model, tea.Cmd) {
	svc := a.agentSvc
	termW := a.width - agents.SidebarWidthFor(a.width)
	if termW < 1 {
		termW = 1
	}
	termH := a.height - 1
	resources, err := a.spawnResources(msg.Resources)
	if err != nil {
		return a, func() tea.Msg { return statusbar.ErrorMsg{Text: "spawn failed: " + err.Error()} }
	}
	opts := service.AgentSpawnOptions{Start: service.StartTUI, AgentKind: msg.AgentKind, Model: msg.Model, Account: msg.Account, WorkingDir: msg.WorkingDir, SessionPolicy: sessionPolicy, ResumeSessionID: resumeSessionID, ResumeWorkingDir: resumeWorkingDir, Resources: resources, Unsandboxed: msg.Unsandboxed, Engram: msg.Engram, DockerHostNetwork: msg.DockerHostNetwork}
	a.rememberSpawnEngram(msg)

	// Task-bound agent: switch to agent view and spawn with options
	a = a.setMode(viewAgents)
	a.agentView.StartPolling()
	return a, tea.Batch(
		func() tea.Msg {
			var report service.SpawnReport
			if err := svc.SpawnAgent(service.WithSpawnReport(context.Background(), &report), msg.TaskID, termW, termH, opts); err != nil {
				if text, away := awayErrorText(err); away {
					return statusbar.ErrorMsg{Text: text}
				}
				return statusbar.ErrorMsg{Text: "spawn failed: " + err.Error()}
			}
			agentList, _ := svc.ListAgents(context.Background())
			return spawnDone(agents.AgentsRefreshedMsg{Agents: agentList, SelectTask: msg.TaskID}, report)
		},
		agentTickCmd(),
	)
}

// TaskMacroStarter lists the macros and starts one on a task: the macro
// service.
type TaskMacroStarter interface {
	List(ctx context.Context) ([]service.MacroEntry, error)
	Start(ctx context.Context, req service.MacroStart) (service.MacroStartResult, error)
}

// SetMacroStarter offers Macros in the card menu.
func (a *App) SetMacroStarter(starter TaskMacroStarter) {
	a.macroStarter = starter
}

type cardMacrosLoadedMsg struct {
	Items []overlay.CardContextMacro
	Err   error
}

type cardMacroStartedMsg struct {
	Name   string
	Result service.MacroStartResult
	Err    error
}

// cardMacroItems lists the card menu's macros: the task's, the suggested
// first, then each open pull request's, the suggested first.
func cardMacroItems(list []service.MacroEntry, prs []service.PRMetaView) []overlay.CardContextMacro {
	ordered := func(target service.MacroTarget) []service.MacroEntry {
		want := config.MacroAppliesToTask
		if target.PR {
			want = config.MacroAppliesToPR
		}
		suggested := service.SuggestedMacro(target)
		var first, rest []service.MacroEntry
		for _, m := range list {
			if m.AppliesTo != "" && m.AppliesTo != want {
				continue
			}
			if strings.EqualFold(m.Name, suggested) {
				first = append(first, m)
			} else {
				rest = append(rest, m)
			}
		}
		return append(first, rest...)
	}
	all := make([]config.Macro, len(list))
	for i, m := range list {
		all[i] = m.Macro
	}
	starred := config.AnyFavoriteMacro(all)
	favorite := func(m service.MacroEntry) bool { return !starred || m.Favorite }
	var items []overlay.CardContextMacro
	for _, m := range ordered(service.MacroTarget{}) {
		items = append(items, overlay.CardContextMacro{Label: m.Name, Name: m.Name, Favorite: favorite(m)})
	}
	for _, pr := range prs {
		if pr.Repo == "" || pr.PRNumber == 0 || strings.EqualFold(pr.State, "MERGED") || strings.EqualFold(pr.State, "CLOSED") {
			continue
		}
		target := &service.MacroPR{Repo: pr.Repo, Number: pr.PRNumber, URL: pr.PRURL}
		for _, m := range ordered(service.MacroTarget{PR: true, Mine: !pr.Pinned}) {
			items = append(items, overlay.CardContextMacro{Label: fmt.Sprintf("%s · #%d", m.Name, pr.PRNumber), Name: m.Name, PR: target, Favorite: favorite(m)})
		}
	}
	return items
}

// SetMacroSource reads the macros at each use, so an edit needs no
// restart; without it the picker offers the list NewApp was given.
func (a *App) SetMacroSource(source func(context.Context) ([]config.Macro, error)) {
	a.macroSource = source
}

func (a App) openMacroPickerOverlay() (tea.Model, tea.Cmd) {
	list := a.macros
	if a.macroSource != nil {
		if live, err := a.macroSource(context.Background()); err == nil {
			list = live
		}
	}
	model := overlay.NewMacroPicker(list)
	sized, _ := model.Update(tea.WindowSizeMsg{Width: a.width, Height: a.height})
	a.activeOverlay = sized
	a.overlayType = overlayMacroPicker
	return a, nil
}

func (a App) handleMacroSelected(msg overlay.MacroSelectedMsg) (tea.Model, tea.Cmd) {
	a.overlayType = overlayNone
	a.activeOverlay = nil

	if a.agentSvc == nil {
		return a, nil
	}
	sel := a.agentView.SelectedAgent()
	if sel == nil {
		return a, nil
	}

	// A macro is a message: it goes the way any message to the agent goes
	// (its native connection, else its terminal), so a final new line is
	// not needed to submit it.
	taskID, name := sel.TaskID, msg.Macro.Name
	text := strings.TrimRight(msg.Macro.Keys, "\n")
	agentSvc := a.agentSvc
	return a, func() tea.Msg {
		if err := agentSvc.SendMessage(context.Background(), taskID, text); err != nil {
			return statusbar.ErrorMsg{Text: "macro send failed: " + err.Error()}
		}
		// A macro is the operator's own words: it closes what the agent
		// posted for them.
		service.NoteOperatorMessage(context.Background(), agentSvc, taskID, text)
		return statusbar.InfoMsg{Text: "Sent macro: " + name}
	}
}
func (a App) handleCreateTask(msg overlay.CreateTaskMsg) (tea.Model, tea.Cmd) {
	a.overlayType = overlayNone
	a.activeOverlay = nil
	card, err := a.svc.CreateTask(context.Background(), msg.Title, msg.Description, msg.Column, msg.Priority, msg.WorkspaceID)
	if err != nil {
		return a, nil
	}
	// Refresh board — navigation happens when DataLoadedMsg arrives
	cmd := a.board.Init()
	if card != nil {
		a.pendingNav = card.ID
	}
	return a, cmd
}

func (a App) switchToReportView() (tea.Model, tea.Cmd) {
	a = a.setMode(viewReport)
	cmd := a.reportView.Init()
	return a, cmd
}

// webServerStartedMsg signals that the web server started.
type webServerStartedMsg struct{ port string }

// agentTickMsg is an internal tick for agent capture polling.
type agentTickMsg struct{}

func agentTickCmd() tea.Cmd {
	return tea.Tick(200*time.Millisecond, func(t time.Time) tea.Msg {
		return agentTickMsg{}
	})
}

func (a App) switchToAgentView() (tea.Model, tea.Cmd) {
	a = a.setMode(viewAgents)
	a.agentView.StartPolling()

	var cmds []tea.Cmd
	if a.agentSvc != nil {
		svc := a.agentSvc
		cmds = append(cmds, func() tea.Msg {
			_ = svc.ReconcileSessions(context.Background())
			agentList, _ := svc.ListAgents(context.Background())
			return agents.AgentsRefreshedMsg{Agents: agentList}
		})
	}
	cmds = append(cmds, agentTickCmd(), sparklineTickCmd())
	return a, tea.Batch(cmds...)
}

// sparklineTickMsg is the 5-second tick for fetching sparkline data.
type sparklineTickMsg struct{}

func sparklineTickCmd() tea.Cmd {
	return tea.Tick(5*time.Second, func(t time.Time) tea.Msg {
		return sparklineTickMsg{}
	})
}

func (a App) handleAgentTick() (tea.Model, tea.Cmd) {
	if a.agentSvc == nil {
		return a, nil
	}
	svc := a.agentSvc
	if a.agentView.Layout() == agents.LayoutGrid {
		// The ensemble shows what every agent is at, read less often than
		// the one terminal of the list.
		cmds := []tea.Cmd{agentTickCmd()}
		if now := time.Now(); a.agentView.PreviewsDue(now) {
			a.agentView.PreviewsRequested(now)
			for _, agent := range a.agentView.Agents() {
				if agent.Status == "running" {
					cmds = append(cmds, loadAgentPreview(svc, agent.TaskID))
				}
			}
		}
		return a, tea.Batch(cmds...)
	}

	selected := a.agentView.SelectedAgent()
	if selected == nil || selected.Status != "running" {
		return a, agentTickCmd()
	}

	taskID := selected.TaskID
	return a, tea.Batch(
		func() tea.Msg {
			output, _ := svc.CaptureOutput(context.Background(), taskID)
			return agents.CaptureOutputMsg{Output: output}
		},
		agentTickCmd(),
	)
}

// previewTimeout bounds one read of what an agent is at, so an endpoint that
// has stopped answering does not hold a read open for every tick.
const previewTimeout = 3 * time.Second

// loadAgentPreview reads what one agent is at for its tile in the ensemble:
// the end of its conversation when it has a native endpoint that answers,
// and of its terminal otherwise.
func loadAgentPreview(svc service.AgentService, taskID string) tea.Cmd {
	reader, _ := svc.(service.AgentConversationReader)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), previewTimeout)
		defer cancel()
		if reader != nil {
			if tail, err := reader.ConversationTail(ctx, taskID, agents.ConversationEntries); err == nil {
				return agents.ConversationMsg{TaskID: taskID, Tail: *tail}
			}
		}
		output, _ := svc.CaptureOutput(ctx, taskID)
		return agents.PreviewMsg{TaskID: taskID, Output: output}
	}
}

func (a App) handleSparklineTick() (tea.Model, tea.Cmd) {
	if a.agentSvc == nil || a.active != viewAgents {
		return a, sparklineTickCmd()
	}
	agentList := a.agentView.Agents()
	if len(agentList) == 0 {
		return a, sparklineTickCmd()
	}
	window := a.sparklineWindow
	if window <= 0 {
		window = 10 * time.Minute
	}
	buckets := a.sparklineBuckets
	if buckets <= 0 {
		buckets = 10
	}
	svc := a.agentSvc
	cmds := make([]tea.Cmd, 0, len(agentList))
	for _, ag := range agentList {
		tid := ag.TaskID
		cmds = append(cmds, func() tea.Msg {
			tl, _ := svc.GetStateTimeline(context.Background(), tid, window, buckets)
			return agents.StateTimelinesRefreshedMsg{Timelines: map[string][]string{tid: tl}}
		})
	}
	cmds = append(cmds, sparklineTickCmd())
	return a, tea.Batch(cmds...)
}

func (a App) handleKillAgent(msg agents.KillAgentMsg) (tea.Model, tea.Cmd) {
	if a.agentSvc == nil {
		return a, nil
	}
	svc := a.agentSvc
	reeve := a.reeve
	reeveName := a.agentView.ReeveName()
	taskID := msg.TaskID
	return a, func() tea.Msg {
		// Killing the Reeve's agent ends its session, as End does.
		handled := false
		if reeve != nil {
			var err error
			if handled, err = reeve.StopAgent(context.Background(), taskID); err != nil {
				return statusbar.ErrorMsg{Text: "Ending " + reeveName.Mid() + "'s session: " + err.Error()}
			}
		}
		if !handled {
			_ = svc.KillAgent(context.Background(), taskID)
		}
		agentList, _ := svc.ListAgents(context.Background())
		return agents.AgentsRefreshedMsg{Agents: agentList}
	}
}

// handleReloadAgent stops the selected agent and starts it again with its
// tool, directory and resources, resuming its conversation, as Reload agent
// does in the web UI. Switching the sandbox starts it on the other side of
// the sandbox.
func (a App) handleReloadAgent(msg agents.ReloadAgentMsg) (tea.Model, tea.Cmd) {
	restarter, ok := a.agentSvc.(service.AgentRestarter)
	if !ok {
		return a, func() tea.Msg { return statusbar.ErrorMsg{Text: "This Legato cannot reload agents"} }
	}
	// restart says how the agent came back.
	restart := func(taskID string) (string, error) {
		return ", resuming its conversation", restarter.RestartAgent(context.Background(), taskID, nil)
	}
	if msg.SwitchSandbox {
		switcher, ok := a.agentSvc.(service.SandboxSwitcher)
		if !ok {
			return a, func() tea.Msg {
				return statusbar.ErrorMsg{Text: "This Legato cannot move agents in or out of the sandbox"}
			}
		}
		restart = func(taskID string) (string, error) {
			sandboxed, err := switcher.RestartAgentSwitchingSandbox(context.Background(), taskID, nil)
			if sandboxed {
				return " in the sandbox, resuming its conversation", err
			}
			return " without the sandbox, resuming its conversation", err
		}
	}
	svc := a.agentSvc
	taskID := msg.TaskID
	return a, tea.Batch(
		func() tea.Msg { return statusbar.ProgressMsg{Text: "Reloading " + taskID + "…"} },
		func() tea.Msg {
			// The list is read after the restart, so it shows the new agent.
			var outcome tea.Msg
			if how, err := restart(taskID); err != nil {
				outcome = statusbar.ErrorMsg{Text: "Could not reload " + taskID + ": " + err.Error()}
			} else {
				outcome = statusbar.InfoMsg{Text: "Reloaded " + taskID + how}
			}
			agentList, _ := svc.ListAgents(context.Background())
			return tea.BatchMsg{
				func() tea.Msg { return outcome },
				func() tea.Msg { return agents.AgentsRefreshedMsg{Agents: agentList} },
			}
		},
	)
}

func (a App) handleAttachSession(msg agents.AttachSessionMsg) (tea.Model, tea.Cmd) {
	if a.agentSvc == nil {
		return a, nil
	}
	// Find the ticket ID for the session
	selected := a.agentView.SelectedAgent()
	if selected == nil {
		return a, nil
	}
	svc := a.agentSvc
	taskID := selected.TaskID
	cmd, err := svc.AttachCmd(context.Background(), taskID)
	if err != nil {
		return a, nil
	}
	// Revert to tmux auto-sizing so the terminal gets its natural
	// dimensions when attached. The web server's resize heartbeat
	// will re-apply manual sizing if web clients are still connected.
	sessionName := "legato-" + taskID
	if a.tmux != nil {
		a.tmux.SetOption(sessionName, "window-size", "latest")
	}
	return a, tea.ExecProcess(cmd, func(err error) tea.Msg {
		// After detach, refresh agent list
		agentList, _ := svc.ListAgents(context.Background())
		return agents.AgentsRefreshedMsg{Agents: agentList}
	})
}

// handleVoiceToggle starts or stops recording. When starting, it records the
// target session/kind for later delivery. When stopping, it kicks off
// transcription and then delivery in a goroutine.
func (a App) handleVoiceToggle(msg agents.VoiceToggleMsg) (tea.Model, tea.Cmd) {
	if a.voiceSvc == nil {
		return a, nil
	}

	if !a.voiceRecording {
		// Start recording
		if err := a.voiceSvc.StartRecording(a.voiceMicDevice); err != nil {
			return a, func() tea.Msg {
				return statusbar.ErrorMsg{Text: "voice: " + err.Error()}
			}
		}
		a.voiceRecording = true
		a.voiceTargetTask = msg.TaskID
		a.voiceTargetSession = msg.TmuxSession
		a.voiceTargetKind = msg.AgentKind
		if a.voiceTargetSession == "" {
			a.voiceTargetSession = "legato-" + msg.TaskID
		}
		return a, func() tea.Msg {
			return agents.VoiceRecordingMsg{Recording: true}
		}
	}

	// Stop recording → transcribe → deliver.
	// Update model state directly so the UI transitions immediately.
	a.voiceRecording = false
	a.agentView, _ = a.agentView.Update(agents.VoiceRecordingMsg{Recording: false})
	a.agentView, _ = a.agentView.Update(agents.VoiceTranscribingMsg{})

	svc := a.voiceSvc
	taskID := a.voiceTargetTask
	session := a.voiceTargetSession
	agentKind := a.voiceTargetKind
	autoSend := a.voiceAutoSend

	return a, func() tea.Msg {
		text, err := svc.Transcribe(context.Background())
		if err != nil {
			return agents.VoiceTranscriptionMsg{Err: err.Error()}
		}
		if err := svc.Deliver(context.Background(), taskID, session, agentKind, text, autoSend); err != nil {
			return agents.VoiceTranscriptionMsg{Err: err.Error()}
		}
		return agents.VoiceTranscriptionMsg{Text: text}
	}
}

// handleVoiceTranscription delivers the transcribed text and shows a
// status bar message.
func (a App) handleVoiceTranscription(msg agents.VoiceTranscriptionMsg) (tea.Model, tea.Cmd) {
	a.agentView, _ = a.agentView.Update(msg)
	if msg.Err != "" {
		return a, func() tea.Msg {
			return statusbar.ErrorMsg{Text: "voice: " + msg.Err}
		}
	}
	return a, func() tea.Msg {
		return statusbar.InfoMsg{Text: "Sent voice: " + msg.Text}
	}
}

// voiceLevelTickMsg is the fast tick for polling audio levels during recording.
type voiceLevelTickMsg struct{}

func voiceLevelTickCmd() tea.Cmd {
	return tea.Tick(50*time.Millisecond, func(t time.Time) tea.Msg {
		return voiceLevelTickMsg{}
	})
}

func (a App) handleBoardSpawnAgent() (tea.Model, tea.Cmd) {
	card := a.board.SelectedCard()
	if card == nil {
		return a, nil
	}
	if a, cmd, away := a.refuseAway(card.Key); away {
		return a, cmd
	}
	if a.agentSvc == nil {
		return a, a.agentsOffCmd()
	}

	taskID := card.Key
	svc := a.agentSvc

	// Check if agent already exists for this card
	_, err := svc.CaptureOutput(context.Background(), taskID)
	if err == nil {
		// Agent already running — switch to agent view with it selected
		a = a.setMode(viewAgents)
		a.agentView.StartPolling()
		a.agentView.SelectByTaskID(taskID)
		return a, tea.Batch(
			func() tea.Msg {
				_ = svc.ReconcileSessions(context.Background())
				agentList, _ := svc.ListAgents(context.Background())
				return agents.AgentsRefreshedMsg{Agents: agentList, SelectTask: taskID}
			},
			agentTickCmd(),
		)
	}

	// Open spawn overlay so user can pick agent + CWD
	return a.openAgentSpawnOverlay(taskID, card.Title)
}

// openAgentView shows the agents view with taskID's agent selected.
func (a App) openAgentView(taskID string) (tea.Model, tea.Cmd) {
	if a.agentSvc == nil {
		return a, a.agentsOffCmd()
	}
	svc := a.agentSvc
	a = a.setMode(viewAgents)
	a.agentView.StartPolling()
	a.agentView.SelectByTaskID(taskID)
	return a, tea.Batch(
		func() tea.Msg {
			agentList, _ := svc.ListAgents(context.Background())
			return agents.AgentsRefreshedMsg{Agents: agentList, SelectTask: taskID}
		},
		agentTickCmd(),
	)
}

func (a App) hotkeyContext() hotkey.Context {
	ctx := hotkey.Context{Page: viewToHotkeyPage(a.active), Capabilities: hotkey.NewCapabilities()}
	if a.syncSvc != nil {
		ctx.Capabilities[hotkey.CapabilitySync] = true
	}
	if a.prSvc != nil {
		ctx.Capabilities[hotkey.CapabilityPR] = true
	}
	if a.swarmSvc != nil {
		ctx.Capabilities[hotkey.CapabilitySwarm] = true
	}
	if a.worktreesEnabled {
		ctx.Capabilities[hotkey.CapabilityWorktrees] = true
	}
	if a.reviewSvc != nil {
		ctx.Capabilities[hotkey.CapabilityReview] = true
	}
	if a.planSvc != nil {
		ctx.Capabilities[hotkey.CapabilityPlans] = true
	}
	if a.attentionSvc != nil {
		ctx.Capabilities[hotkey.CapabilityAttention] = true
	}
	if a.approvalSvc != nil {
		ctx.Capabilities[hotkey.CapabilityApprovals] = true
	}
	if a.agentUISvc != nil {
		ctx.Capabilities[hotkey.CapabilityAgentUI] = true
	}
	if a.reeve != nil {
		ctx.Capabilities[hotkey.CapabilityReeve] = true
	}
	if a.sessionHistory != nil {
		ctx.Capabilities[hotkey.CapabilityHistory] = true
	}
	if a.voiceEnabled {
		ctx.Capabilities[hotkey.CapabilityVoice] = true
	}
	if a.ntfyConfigured {
		ctx.Capabilities[hotkey.CapabilityNotifications] = true
	}
	if a.active == viewDetail {
		ctx.Predicates = a.detail.HotkeyPredicates()
	}
	if a.active == viewAgents {
		ctx.Mode = a.agentView.HotkeyMode()
	}
	if a.active == viewReview {
		ctx.InputFocused = a.reviewView.InputFocused()
		ctx.Mode = a.reviewView.HotkeyMode()
	}
	if a.active == viewPlans {
		ctx.InputFocused = a.planView.InputFocused()
		ctx.Mode = a.planView.HotkeyMode()
	}
	return ctx
}

func viewToHotkeyPage(v viewType) hotkey.Page {
	switch v {
	case viewDetail:
		return hotkey.PageDetail
	case viewAgents:
		return hotkey.PageAgents
	case viewReport:
		return hotkey.PageReport
	case viewReview:
		return hotkey.PageReview
	case viewPlans:
		return hotkey.PagePlans
	case viewAttention:
		return hotkey.PageAttention
	default:
		return hotkey.PageBoard
	}
}

func (a App) nestedPageMode() bool {
	return (a.active == viewReview && a.reviewView.HotkeyMode() == hotkey.ModeTour) ||
		(a.active == viewPlans && a.planView.HotkeyMode() == hotkey.ModeReader)
}

func (a App) dispatchHotkey(binding hotkey.Binding, msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if binding.ID == hotkey.ActionBack && msg.String() == "q" && !a.nestedPageMode() {
		if a.active == viewAgents {
			a.agentView.StopPolling()
		}
		a = a.setMode(viewBoard)
		return a, nil
	}
	if binding.Target == hotkey.TargetPage {
		var cmd tea.Cmd
		switch a.active {
		case viewBoard:
			a.board, cmd = a.board.HandleAction(binding.ID)
		case viewDetail:
			var model tea.Model
			model, cmd = a.detail.HandleAction(binding.ID)
			a.detail = model.(detail.Model)
		case viewAgents:
			a.agentView, cmd = a.agentView.HandleAction(binding.ID)
		case viewReport:
			a.reportView, cmd = a.reportView.HandleAction(binding.ID)
		case viewReview:
			a.reviewView, cmd = a.reviewView.HandleAction(binding.ID)
		case viewPlans:
			a.planView, cmd = a.planView.HandleAction(binding.ID)
		case viewAttention:
			a.attentionView, cmd = a.attentionView.HandleAction(binding.ID)
		}
		return a, cmd
	}
	switch binding.ID {
	case hotkey.ActionHelp:
		return a.openHelpOverlay()
	case hotkey.ActionQuit:
		return a, tea.Quit
	case hotkey.ActionBoardSearch:
		return a.openSearchOverlay()
	case hotkey.ActionBoardRefresh:
		return a.manualRefresh()
	case hotkey.ActionBoardCreate:
		return a.openCreateOverlay()
	case hotkey.ActionBoardStartSwarm:
		return a.openSwarmInitOverlay()
	case hotkey.ActionBoardCancelSwarm:
		return a.openSwarmCancelOverlay()
	case hotkey.ActionViewReport:
		return a.switchToReportView()
	case hotkey.ActionOpenReeve:
		return a, a.openReeve()
	case hotkey.ActionViewReview:
		a = a.setMode(viewReview)
		return a, a.reviewView.Init()
	case hotkey.ActionViewPlans:
		a = a.setMode(viewPlans)
		return a, a.planView.Init()
	case hotkey.ActionViewAttention:
		a = a.setMode(viewAttention)
		return a, a.attentionView.Init()
	case hotkey.ActionApprovals:
		return a.openApprovalOverlay()
	case hotkey.ActionViewAgents:
		return a.switchToAgentView()
	case hotkey.ActionBoardArchive:
		return a.openArchiveOverlay()
	case hotkey.ActionBoardArchived:
		return a.openArchivedOverlay()
	case hotkey.ActionBoardWorktree:
		card := a.board.SelectedCard()
		if card == nil {
			return a, nil
		}
		if a, cmd, away := a.refuseAway(card.Key); away {
			return a, cmd
		}
		branch := strings.ToLower(strings.ReplaceAll(card.Key, "_", "-"))
		model := overlay.NewWorktree(card.Key, a.workDir, branch)
		sized, _ := model.Update(tea.WindowSizeMsg{Width: a.width, Height: a.height})
		a.activeOverlay, a.overlayType = sized, overlayWorktree
		return a, nil
	case hotkey.ActionBoardSpawnAgent, hotkey.ActionBoardTerminal:
		return a.handleBoardSpawnAgent()
	}
	return a.delegateKey(msg)
}

func (a App) delegateKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	switch a.active {
	case viewBoard:
		var cmd tea.Cmd
		a.board, cmd = a.board.Update(msg)
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
	case viewDetail:
		var detailModel tea.Model
		var cmd tea.Cmd
		detailModel, cmd = a.detail.Update(msg)
		a.detail = detailModel.(detail.Model)
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
	case viewAgents:
		var cmd tea.Cmd
		a.agentView, cmd = a.agentView.Update(msg)
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
	case viewReport:
		var cmd tea.Cmd
		a.reportView, cmd = a.reportView.Update(msg)
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
	case viewReview:
		var cmd tea.Cmd
		a.reviewView, cmd = a.reviewView.Update(msg)
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
	case viewPlans:
		var cmd tea.Cmd
		a.planView, cmd = a.planView.Update(msg)
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
	case viewAttention:
		var cmd tea.Cmd
		a.attentionView, cmd = a.attentionView.Update(msg)
		if cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	return a, tea.Batch(cmds...)
}

// View renders the application on the theme's background, at exactly the
// size of the terminal.
func (a App) View() string {
	return theme.Canvas(a.render(), a.width, a.height, theme.Background)
}

func (a App) render() string {
	if a.overlayType != overlayNone && a.activeOverlay != nil {
		return a.activeOverlay.View()
	}
	if a.active == viewDetail {
		return a.detail.View()
	}

	// The board and the agents view show the sync state themselves; in the
	// other views the bar along the bottom does.
	ownStatus := a.active == viewBoard || a.active == viewAgents
	a.statusBar, _ = a.statusBar.Update(statusbar.StatusShownElsewhereMsg{Elsewhere: ownStatus})
	a.statusBar, _ = a.statusBar.Update(statusbar.HotkeyContextMsg{Registry: a.hotkeys, Context: a.hotkeyContext()})
	statusBar := a.statusBar.View()
	contentHeight := a.height - lipgloss.Height(statusBar)

	var content string
	switch a.active {
	case viewAgents:
		a.agentView.SetSize(a.width, contentHeight)
		a.agentView.SetStatus(a.statusBar.SyncLabel(), a.statusBar.WebLabel())
		content = a.agentView.View()
	case viewReport:
		a.reportView.SetSize(a.width, contentHeight)
		content = a.reportView.View()
	case viewReview:
		a.reviewView.SetSize(a.width, contentHeight)
		content = a.reviewView.View()
	case viewPlans:
		a.planView.SetSize(a.width, contentHeight)
		content = a.planView.View()
	case viewAttention:
		a.attentionView.SetSize(a.width, contentHeight)
		content = a.attentionView.View()
	default:
		a.board.SetStatus(a.statusBar.SyncLabel(), a.statusBar.WebLabel())
		content = a.board.View()
	}
	if contentHeight < 1 {
		return statusBar
	}
	return theme.Canvas(content, a.width, contentHeight, theme.Background) + "\n" + statusBar
}
