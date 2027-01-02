package server

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"encoding/json"
	"github.com/cpave3/legato/config"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/server/static"
	"github.com/cpave3/legato/internal/service"
)

// Server is the HTTP/WebSocket server for Legato's web UI.
type WorktreeService interface {
	Create(ctx context.Context, taskID, primaryDir, branch, baseBranch string) (*store.TaskWorktree, error)
}

type Server struct {
	doctor DoctorReports
	setup  SetupChecklist
	// agentsOff is why there is no agent service, with the fix.
	agentsOff             string
	board                 service.BoardService
	agents                service.AgentService
	workStages            *service.WorkStageService
	swarm                 SwarmService
	sync                  service.SyncService
	prTracking            service.PRTrackingService
	providerSync          service.ProviderSyncService
	tmux                  service.TmuxManager
	terminal              TerminalAttacher
	bus                   *events.Bus
	updates               UpdateService
	codeeval              CodeEvalService
	restart               func()
	routes                []string // every pattern the mux was given
	settingsRegistry      SettingsRegistry
	settingsExplainer     SettingsExplainer
	reeve                 ReeveSessions
	reeveWatches          ReeveWatches
	sessionHistory        SessionHistory
	reeveRules            ReeveRuleProposer
	reeveChangeSets       ReeveChangeSets
	reeveSecrets          ReeveSecretKeeper
	reeveEngram           ReeveEngramKeeper
	reeveVoice            ReeveVoice
	reevePeers            ReevePeers
	peerApprovals         peerApprovalCache
	mainReeve             MainReeveScope
	settingsMover         SettingsMover
	settingsImporter      SettingsImporter
	moveRestart           func()
	addr                  string
	workDir               string // default CWD for agent spawn
	directories           DirectoryService
	resources             ResourceService
	server                *http.Server
	hub                   *Hub
	streams               *streamManager
	chimeraStreams        *chimeraStreamManager
	agentContexts         *contextWatcher
	tlsCert               string
	tlsKey                string
	caCertPath            string
	authToken             string
	macros                []config.Macro
	macroSvc              MacroSource
	groupDefaults         []string
	sparklineWindow       time.Duration
	sparklineBuckets      int
	ntfyConfigured        bool
	voiceSvc              VoiceService
	localVoice            LocalVoiceService
	localVoiceActive      bool
	voiceAutoSend         bool
	reviews               ReviewService
	briefPoster           ReviewBriefPoster
	handoffs              HandoffService
	plans                 PlanService
	designs               DesignService
	designContentPort     string
	artifacts             ArtifactService
	workflows             WorkflowService
	reviewRuns            ReviewRuns
	workflowTriggers      *service.WorkflowTriggerCoordinator
	evals                 EvalService
	evalJudges            func() []service.JudgeTool
	evalRescorer          EvalRescorer
	evalRunner            EvalRunner
	evalCanceller         EvalCanceller
	evalReleaser          EvalReleaser
	traces                TraceReader
	evalScores            EvalScoreReader
	humanScorer           HumanScorer
	findingMarker         FindingMarker
	evalScorecards        EvalScorecards
	attention             *service.AttentionService
	approvals             *service.ApprovalService
	devices               *service.DeviceService
	credentials           *service.CredentialBroker
	learning              LearningService
	agentUI               AgentUIService
	scope                 ScopeService
	agentStudio           AgentStudioService
	agentStudioNotifier   AgentStudioNotifier
	reviewBriefings       ReviewBriefingService
	agentChanges          AgentChangesService
	reviewBriefingDomains []string
	report                service.ReportService
	reflectionWorkflows   ReflectionWorkflowService
	reviewMaxReentries    func() int
	workflowGlobalDir     string
	workflowProjectDir    string
	workflowRepositories  []workflowengine.RepositoryPreset
	repositoryPresets     RepositoryPresetService
	repositoryGuidance    RepositoryGuidanceService
	skills                SkillService
	managedHooks          ManagedHookService
	reviewPresets         ReviewPresets
	plugins               PluginService
	pluginMedia           *pluginMediaTokens
	jobClones             JobCloneService
	cloneHooks            CloneHookService
	taskStacks            TaskStackService
	relatedAgents         RelatedAgentsService
	reviewLoops           ReviewLoopLookup
	reviewPassReader      ReviewPassReader
	reviewShadowReader    ReviewShadowReader
	reviewScope           ReviewScopePreviewer
	// pages answers the browser extension's sidebar (LEG-795).
	pages         PageService
	shipping      ShippingSource
	reviewAuthors ReviewAuthors
	agentGraph    AgentGraphService
	agentLoad     AgentLoadService
	workItems     WorkItems
	preparing     preparingAgents
	tints         TintService
	knowledge     KnowledgeHealthSource
	rooms         KnowledgeRoomService
	roomPages     KnowledgePageSearch
	roomHub       roomHub
	themes        ThemePreferenceService
	usage         SubscriptionUsageSource
	// tokenUsage makes token usage reports; nil without one.
	tokenUsage               TokenUsageSource
	mcpConnections           MCPConnectionService
	mcpTester                MCPTester
	mcpOAuth                 MCPOAuth
	reeveName                service.ReeveNameSource
	engrams                  EngramService
	builtInWorkflows         []*workflowengine.Definition
	worktrees                WorktreeService
	notifyTaskChanged        func(string)
	hotReloadBuildTrigger    func(<-chan struct{}) (bool, error)
	defaultWorkspaceID       *int
	defaultImportWorkspaceID *int
	pairing                  *service.PairingService
	pairingAddresses         func() []string
	sandboxEnabled           bool
	sandboxDockerEnabled     bool
	sandboxScratchRoot       string
	freshClonesEnabled       bool
	integrationAuth          IntegrationAuthenticator
	owners                   OwnerLookup
	delegations              Delegations
	caseAttention            CaseAttention
	integrationOverview      IntegrationOverview
	burnliteSettings         BurnliteSettings
	chatBots                 ChatBots
	instances                instanceDeps

	// workflowForwarding is set once StartWorkflowEvents sends the bus's
	// workflow changes to the web UI.
	workflowForwarding atomic.Bool

	// reviewEngine says whether some Legato on the data folder runs the
	// review engine (SetReviewEngine).
	reviewEngine func() service.ReviewEngineStatus
}

// New creates a new server. agents and tmux may be nil (agent endpoints will return empty results).
// For swarm support, use NewWithSwarm.
func New(board service.BoardService, agents service.AgentService, tmux service.TmuxManager, addr string) *Server {
	return NewWithSwarm(board, agents, tmux, addr, nil, nil, "")
}

// NewWithSwarm creates a new server with swarm and event bus support.
// agents, tmux, swarm and bus may be nil.
func NewWithSwarm(board service.BoardService, agents service.AgentService, tmux service.TmuxManager, addr string, swarm SwarmService, bus *events.Bus, workDir string) *Server {
	sm := newStreamManager(tmux, agents)
	s := &Server{
		board:          board,
		agents:         agents,
		swarm:          swarm,
		tmux:           tmux,
		bus:            bus,
		addr:           addr,
		workDir:        workDir,
		hub:            newHub(),
		streams:        sm,
		chimeraStreams: newChimeraStreamManager(),
		pluginMedia:    newPluginMediaTokens(),
		notifyTaskChanged: func(taskID string) {
			ipc.Broadcast(ipc.Message{Type: "task_update", TaskID: taskID})
		},
	}
	s.chimeraStreams.agents = agents
	s.agentContexts = newContextWatcher(s.hub.Broadcast)
	if agents != nil {
		s.agentContexts.sessions = agents.GetAgentSession
	}
	// When a pipe-pane stream ends (shell exit), reconcile DB state
	// and notify all web clients so dead agents update in the sidebar.
	sm.onStreamEnd = func(agentID string) {
		if agents != nil {
			_ = agents.ReconcileSessions(context.Background())
		}
		s.NotifyAgentChanged(agentID)
	}
	sm.onAgentActivityChanged = s.NotifyAgentChanged
	mux := newRouteMux()
	mux.HandleFunc("/health", healthHandler())
	mux.HandleFunc("/frontend-meta", frontendMetaHandler())
	mux.HandleFunc("/api/meta", s.mobileMetaHandler())
	mux.HandleFunc("/api/doctor", s.doctorHandler())
	mux.HandleFunc("/api/doctor/check", s.doctorCheckHandler())
	mux.HandleFunc("/api/setup", s.setupHandler())
	mux.HandleFunc("/api/setup/dismissed", s.setupDismissedHandler())
	mux.HandleFunc("/api/pairing", s.pairingHandler())
	mux.HandleFunc("/api/pair/exchange", s.pairExchangeHandler())
	mux.HandleFunc("/api/pair/confirm", s.pairConfirmHandler())
	mux.HandleFunc("/api/agents", s.agentsHandler())
	mux.HandleFunc("/api/agents/spawn", s.spawnAgentHandler())
	mux.HandleFunc("/api/agents/kill", s.killAgentHandler())
	mux.HandleFunc("/api/agents/{task_id}/notify", s.agentNotifyHandler())
	mux.HandleFunc("/api/agents/{task_id}/group", s.agentGroupHandler())
	mux.HandleFunc("/api/agents/{task_id}/stage", s.agentStageHandler())
	mux.HandleFunc("/api/agents/{task_id}/stage-history", s.agentStageHistoryHandler())
	mux.HandleFunc("/api/agent-groups", s.agentGroupsHandler())
	mux.HandleFunc("/api/agent-groups/{name}", s.agentGroupNameHandler())
	mux.HandleFunc("/api/agents/{task_id}/terminal", s.terminalHandler())
	mux.HandleFunc("/api/tasks", s.tasksHandler())
	mux.HandleFunc("/api/tasks/search", s.searchTasksHandler())
	mux.HandleFunc("/api/tasks/{id}/archive", s.archiveTaskHandler())
	mux.HandleFunc("/api/tasks/{id}/restore", s.restoreTaskHandler())
	mux.HandleFunc("/api/tasks/archived", s.archivedTasksHandler())
	mux.HandleFunc("/api/tasks/{id}/activity", s.taskActivityHandler())
	mux.HandleFunc("/api/tasks/{id}/notes", s.taskNotesHandler())
	mux.HandleFunc("/api/tasks/{id}/plans", s.taskPlansHandler())
	mux.HandleFunc("/api/tasks/{id}/stacks", s.taskStacksHandler())
	mux.HandleFunc("/api/tasks/{id}/stacks/{clone}/document", s.taskStackDocumentHandler())
	mux.HandleFunc("/api/tasks/{id}/agent", s.taskAgentHandler())
	mux.HandleFunc("/api/tasks/{id}/macro", s.macroStartHandler())
	mux.HandleFunc("/api/tasks/{id}/worktree", s.taskWorktreeHandler())
	mux.HandleFunc("/api/tasks/{id}/artifacts", s.taskArtifactsHandler())
	mux.HandleFunc("/api/tasks/{id}/link-pr", s.linkPRHandler())
	mux.HandleFunc("/api/tasks/{id}/pr-preview", s.prPreviewHandler())
	mux.HandleFunc("/api/tasks/{id}/unlink-pr", s.unlinkPRHandler())
	mux.HandleFunc("/api/tasks/{id}/code-context", s.codeContextHandler())
	mux.HandleFunc("/api/tasks/{id}/refresh-pr", s.refreshPRHandler())
	mux.HandleFunc("/api/tasks/{id}/rediscover-pr", s.rediscoverPRHandler())
	mux.HandleFunc("/api/tasks/{id}", s.taskHandler())
	mux.HandleFunc("/api/board", s.boardHandler())
	mux.HandleFunc("/api/board/sync", s.boardSyncHandler())
	mux.HandleFunc("/api/board/archive-done", s.archiveDoneHandler())
	mux.HandleFunc("/api/workspaces", s.workspacesHandler())
	mux.HandleFunc("/api/settings", s.settingsHandler())
	mux.HandleFunc("/api/settings/tint", s.tintHandler())
	mux.HandleFunc("GET /api/knowledge/health", s.knowledgeHealthHandler())
	mux.HandleFunc("GET /api/knowledge/pages", s.knowledgePagesHandler())
	mux.HandleFunc("GET /api/knowledge/rooms", s.knowledgeRoomsListHandler())
	mux.HandleFunc("POST /api/knowledge/rooms", s.knowledgeRoomOpenHandler())
	mux.HandleFunc("GET /api/knowledge/rooms/{id}", s.knowledgeRoomHandler())
	mux.HandleFunc("DELETE /api/knowledge/rooms/{id}", s.knowledgeRoomHandler())
	mux.HandleFunc("GET /api/knowledge/rooms/{id}/socket", s.knowledgeRoomSocketHandler())
	mux.HandleFunc("PUT /api/knowledge/rooms/{id}/agent", s.knowledgeRoomAgentHandler())
	mux.HandleFunc("DELETE /api/knowledge/rooms/{id}/agent", s.knowledgeRoomAgentHandler())
	mux.HandleFunc("POST /api/knowledge/sync/retry", s.knowledgeSyncRetryHandler())
	mux.HandleFunc("POST /api/knowledge/ob/install", s.knowledgeObInstallHandler())
	mux.HandleFunc("/api/settings/theme", s.themePreferenceHandler())
	mux.HandleFunc("/api/engrams", s.engramsHandler())
	mux.HandleFunc("/api/engram-bindings", s.engramBindingsHandler())
	mux.HandleFunc("/api/engram-bindings/default", s.engramDefaultHandler())
	mux.HandleFunc("/api/settings/repository-guidance", s.repositoryGuidanceHandler())
	mux.HandleFunc("GET /api/settings/skills", s.skillsHandler())
	mux.HandleFunc("PUT /api/settings/skills/{name}", s.skillHandler())
	s.routePlugins(mux)
	mux.HandleFunc("GET /api/settings/managed-hooks", s.managedHooksHandler())
	mux.HandleFunc("PUT /api/settings/managed-hooks/{name}", s.managedHookHandler())
	mux.HandleFunc("GET /api/settings/review-presets", s.reviewPresetsHandler())
	mux.HandleFunc("/api/settings/review-presets/{name}", s.reviewPresetHandler())
	mux.HandleFunc("/api/settings/updates", s.updateModeHandler())
	mux.HandleFunc("/api/updates", s.updatesHandler())
	mux.HandleFunc("/api/usage", s.usageHandler())
	mux.HandleFunc("/api/usage/pin", s.usagePinHandler())
	mux.HandleFunc("/api/usage/defaults", s.usageDefaultsHandler())
	mux.HandleFunc("/api/usage/refresh", s.usageRefreshHandler())
	mux.HandleFunc("/api/updates/check", s.updateCheckHandler())
	mux.HandleFunc("/api/updates/apply", s.updateApplyHandler())
	mux.HandleFunc("/api/restart", s.restartHandler())
	mux.HandleFunc("/api/config/settings", s.configSettingsHandler())
	mux.HandleFunc("/api/config/settings/{key}", s.configSettingHandler())
	mux.HandleFunc("/api/config/lists", s.configListsHandler())
	mux.HandleFunc("/api/config/search", s.configSearchHandler())
	mux.HandleFunc("/api/config/describe", s.configDescribeHandler())
	mux.HandleFunc("/api/config/check", s.configCheckHandler())
	mux.HandleFunc("/api/config/explain", s.configExplainHandler())
	mux.HandleFunc("/api/config/move", s.configMoveHandler())
	mux.HandleFunc("/api/config/export", s.configExportHandler())
	mux.HandleFunc("/api/config/import", s.configImportHandler())
	mux.HandleFunc("/api/config/lists/{list}/{name}", s.configListEntryHandler())
	mux.HandleFunc("/api/updates/tools/{name}/apply", s.updateToolApplyHandler())
	mux.HandleFunc("/api/updates/tools/{name}/rollback", s.updateToolRollbackHandler())
	mux.HandleFunc("/api/codeeval", s.codeEvalHandler())
	mux.HandleFunc("/api/codeeval/check", s.codeEvalCheckHandler())
	mux.HandleFunc("/api/codeeval/install", s.codeEvalInstallHandler(false))
	mux.HandleFunc("/api/codeeval/manage", s.codeEvalInstallHandler(true))
	mux.HandleFunc("/api/codeeval/rollback", s.codeEvalAction(func(ctx context.Context) error { return s.codeeval.Rollback(ctx) }))
	mux.HandleFunc("/api/codeeval/unpin", s.codeEvalAction(func(ctx context.Context) error { return s.codeeval.Unpin(ctx) }))
	mux.HandleFunc("/api/hot-reload/build", s.hotReloadBuildHandler())
	mux.HandleFunc("/api/navigation-summary", s.navigationSummaryHandler())
	mux.HandleFunc("/api/ca-cert", s.caCertHandler())
	mux.HandleFunc("/api/adapters", s.adaptersHandler())
	mux.HandleFunc("/api/directories", s.directoriesHandler())
	mux.HandleFunc("/api/directories/presets", s.directoryPresetsHandler())
	mux.HandleFunc("/api/repositories", s.repositoriesHandler())
	mux.HandleFunc("/api/repositories/{id}", s.repositoryHandler())
	mux.HandleFunc("/api/preparing-agents", s.preparingAgentsHandler())
	mux.HandleFunc("/api/preparing-agents/{task_id}", s.preparingAgentHandler())
	mux.HandleFunc("/api/job-clones", s.jobClonesHandler())
	mux.HandleFunc("/api/job-clones/{id}", s.jobCloneHandler())
	mux.HandleFunc("/api/job-clones/{id}/hook", s.cloneHookHandler())
	mux.HandleFunc("/api/job-clones/{id}/hook/log", s.cloneHookLogHandler())
	mux.HandleFunc("/api/resources", s.resourcesHandler())
	mux.HandleFunc("/api/resources/{id}", s.resourceHandler())
	mux.HandleFunc("/api/agents/{task_id}/resources", s.agentResourcesHandler())
	mux.HandleFunc("/api/agents/{task_id}/restart", s.agentRestartHandler())
	mux.HandleFunc("/api/agents/{task_id}/compact", s.agentCompactHandler())
	mux.HandleFunc("/api/agents/{task_id}/managed-hooks", s.agentManagedHooksHandler())
	mux.HandleFunc("/api/agents/interrupted", s.interruptedAgentsHandler())
	mux.HandleFunc("/api/agents/interrupted/resume-all", s.interruptedResumeAllHandler())
	mux.HandleFunc("/api/agents/{task_id}/resume", s.interruptedResumeHandler())
	mux.HandleFunc("/api/agents/{task_id}/dismiss", s.interruptedDismissHandler())
	mux.HandleFunc("/api/review-engine", s.reviewEngineHandler())
	mux.HandleFunc("/api/review-loops", s.reviewLoopsHandler())
	mux.HandleFunc("/api/review-loops/{loop}/passes/{n}", s.reviewPassHandler())
	mux.HandleFunc("GET /api/review-loops/{loop}/scope", s.reviewLoopScopeHandler())
	mux.HandleFunc("GET /api/review-loops/{loop}/shadows", s.reviewShadowsHandler())
	mux.HandleFunc("GET /api/review-scope", s.reviewScopeHandler())
	mux.HandleFunc("/api/page", s.pageHandler())
	mux.HandleFunc("/api/page-favorites", s.pageFavoritesHandler())
	mux.HandleFunc("/api/page-favorites/{kind}", s.pageKindFavoritesHandler())
	mux.HandleFunc("/api/shipping", s.shippingHandler())
	mux.HandleFunc("/api/shipping/refresh", s.shippingRefreshHandler())
	mux.HandleFunc("/api/macros", s.macrosHandler())
	mux.HandleFunc("/api/macros/{name}", s.macroEntryHandler())
	mux.HandleFunc("/api/macros/{name}/reset", s.macroActionHandler("reset"))
	mux.HandleFunc("/api/macros/{name}/rename", s.macroActionHandler("rename"))
	mux.HandleFunc("/api/voice/transcribe", s.voiceTranscribeHandler())
	mux.HandleFunc("/api/voice/local", s.localVoiceHandler())
	mux.HandleFunc("POST /api/voice/local/setup", s.localVoiceSetupHandler())
	mux.HandleFunc("/api/remote/search", s.remoteSearchHandler())
	mux.HandleFunc("/api/remote/import", s.remoteImportHandler())
	mux.HandleFunc("/api/repo/detect", s.detectRepoHandler())
	mux.HandleFunc("/api/review/queue", s.reviewQueueHandler())
	mux.HandleFunc("/api/review/tours/bulk-delete", s.reviewBulkDeleteHandler())
	mux.HandleFunc("/api/review/tours/{tour_id}", s.reviewHandler())
	mux.HandleFunc("/api/review/tours/{tour_id}/sync", s.reviewSyncHandler())
	mux.HandleFunc("/api/review/briefs/bulk-remove", s.reviewBriefBulkRemoveHandler())
	mux.HandleFunc("/api/review/briefs/bulk-restore", s.reviewBriefBulkRestoreHandler())
	mux.HandleFunc("/api/review/briefs/{loop_id}", s.reviewBriefEntryHandler())
	mux.HandleFunc("/api/review/briefs/{loop_id}/diff", s.reviewBriefDiffHandler())
	mux.HandleFunc("/api/review/briefs/{loop_id}/complete", s.reviewBriefCompleteHandler())
	mux.HandleFunc("/api/review-briefs/{brief_id}", s.reviewBriefHandler())
	mux.HandleFunc("/api/review-briefs/{brief_id}/items/{item_id}/outcome", s.reviewBriefOutcomeHandler())
	mux.HandleFunc("/api/review-briefs/{brief_id}/post", s.reviewBriefPostHandler())
	mux.HandleFunc("/api/review-briefs/{brief_id}/markdown", s.reviewBriefMarkdownHandler())
	mux.HandleFunc("/api/reports/brief-outcomes", s.reviewBriefOutcomesHandler())
	mux.HandleFunc("/api/review/tours/{tour_id}/handoff", s.handoffHandler())
	mux.HandleFunc("/api/review/tours/{tour_id}/handoff/export", s.handoffExportHandler())
	mux.HandleFunc("/api/review/tours/{tour_id}/handoff/{packet_id}/note", s.handoffNoteHandler())
	mux.HandleFunc("/api/review/tours/{tour_id}/steps/{step_id}/diff", s.reviewStepDiffHandler())
	mux.HandleFunc("/api/review/tours/{tour_id}/steps/{step_id}/reviewed", s.reviewStepReviewedHandler())
	mux.HandleFunc("/api/review/tours/{tour_id}/steps/{step_id}/question", s.reviewQuestionHandler())
	mux.HandleFunc("/api/review/tours/{tour_id}/findings", s.reviewFindingHandler())
	mux.HandleFunc("/api/review/tours/{tour_id}/request-plan", s.reviewRequestPlanHandler())
	mux.HandleFunc("/api/review/tours/{tour_id}/regenerate", s.reviewRegenerateHandler())
	mux.HandleFunc("/api/review/tours/{tour_id}/complete", s.reviewCompleteHandler())
	mux.HandleFunc("/api/plans", s.plansHandler())
	mux.HandleFunc("/api/plans/queue", s.planQueueHandler())
	mux.HandleFunc("/api/plans/{plan_id}", s.planHandler())
	mux.HandleFunc("/api/plans/{plan_id}/revisions", s.planRevisionsHandler())
	mux.HandleFunc("/api/plans/{plan_id}/responses/{question_key}", s.planResponseHandler())
	mux.HandleFunc("/api/plans/{plan_id}/comments", s.planCommentHandler())
	mux.HandleFunc("/api/plans/{plan_id}/comments/{comment_id}", s.planCommentUpdateHandler())
	mux.HandleFunc("/api/plans/{plan_id}/questions", s.planQuestionHandler())
	mux.HandleFunc("/api/plans/{plan_id}/request-changes", s.planRequestChangesHandler())
	mux.HandleFunc("/api/plans/{plan_id}/approve", s.planApproveHandler())
	mux.HandleFunc("/api/plans/{plan_id}/reject", s.planRejectHandler())
	mux.HandleFunc("/api/plans/{plan_id}/reopen", s.planReopenHandler())
	s.registerDesignRoutes(mux)
	mux.HandleFunc("/api/attention", s.attentionHandler())
	mux.HandleFunc("/api/report", s.reportHandler())
	mux.HandleFunc("/api/report/usage", s.tokenUsageHandler())
	mux.HandleFunc("/api/attention/{id}/actions/{action_id}", s.attentionActionHandler())
	mux.HandleFunc("/api/attention/{id}/dismiss", s.attentionDismissHandler())
	mux.HandleFunc("/api/approvals", s.approvalsHandler())
	mux.HandleFunc("/api/approvals/{id}", s.approvalHandler())
	mux.HandleFunc("/api/approvals/{id}/decision", s.approvalDecisionHandler())
	mux.HandleFunc("/api/approvals/{id}/dismiss", s.approvalDismissHandler())
	mux.HandleFunc("/api/approvals/{id}/challenge", s.approvalChallengeHandler())
	mux.HandleFunc("/api/devices", s.devicesHandler())
	mux.HandleFunc("/api/devices/challenge", s.deviceChallengeHandler())
	mux.HandleFunc("/api/devices/passkey/options", s.passkeyOptionsHandler())
	mux.HandleFunc("/api/devices/{id}", s.deviceHandler())
	mux.HandleFunc("/api/credentials", s.credentialsHandler())
	mux.HandleFunc("/api/credentials/grants", s.credentialGrantsHandler())
	mux.HandleFunc("/api/credentials/grants/{id}", s.credentialGrantHandler())
	mux.HandleFunc("/api/credentials/audit", s.credentialAuditHandler())
	mux.HandleFunc("/api/credentials/audit/verify", s.credentialAuditVerifyHandler())
	mux.HandleFunc("/api/learnings", s.learningsHandler())
	mux.HandleFunc("/api/learnings/search", s.learningSearchHandler())
	mux.HandleFunc("/api/learnings/context", s.learningContextHandler())
	mux.HandleFunc("/api/learnings/prompt-preview", s.learningPromptPreviewHandler())
	mux.HandleFunc("/api/learnings/{id}", s.learningShowHandler())
	mux.HandleFunc("/api/learnings/{id}/accept", s.learningDecisionHandler("accept"))
	mux.HandleFunc("/api/learnings/{id}/edit", s.learningDecisionHandler("edit"))
	mux.HandleFunc("/api/learnings/{id}/reject", s.learningDecisionHandler("reject"))
	mux.HandleFunc("/api/learnings/{id}/prompt", s.learningPromptActivationHandler())
	mux.HandleFunc("/api/learnings/{id}/incorporations", s.learningIncorporationProposeHandler())
	mux.HandleFunc("/api/learning-incorporations/{id}/submit", s.learningIncorporationSubmitHandler())
	mux.HandleFunc("/api/learning-incorporations/{id}/verify", s.learningIncorporationVerifyHandler())
	mux.HandleFunc("/api/learning-incorporations/{id}/verify-target", s.learningIncorporationVerifyTargetHandler())
	mux.HandleFunc("/api/learning-incorporations/drift", s.learningIncorporationDriftHandler())
	mux.HandleFunc("/api/learning-reflections/{id}/submit", s.learningReflectionSubmitHandler())
	mux.HandleFunc("/api/learning-prompt-manifests/{id}", s.learningPromptManifestHandler())
	mux.HandleFunc("/api/workflows", s.workflowsHandler())
	mux.HandleFunc("/api/workflows/graph", s.workflowMapHandler())
	mux.HandleFunc("/api/evals", s.evalsHandler())
	mux.HandleFunc("/api/evals/{name}", s.evalHandler())
	mux.HandleFunc("/api/eval-judges", s.evalJudgesHandler())
	mux.HandleFunc("/api/evals/{name}/rescore", s.evalRescoreHandler(false))
	mux.HandleFunc("/api/evals/{name}/run", s.evalRunHandler(false))
	mux.HandleFunc("/api/evals/{name}/run/over-budget", s.evalRunHandler(true))
	mux.HandleFunc("/api/evals/{name}/cancel", s.evalCancelHandler())
	mux.HandleFunc("/api/evals/{name}/release", s.evalReleaseHandler())
	mux.HandleFunc("/api/evals/{name}/rescore/preview", s.evalRescoreHandler(true))
	mux.HandleFunc("/api/evals/{name}/scorecard", s.evalScorecardHandler())
	mux.HandleFunc("/api/evals/{name}/trials", s.evalTrialsHandler())
	mux.HandleFunc("/api/evals/{name}/meets", s.evalMeetsHandler())
	mux.HandleFunc("/api/workflows/{name}/runs", s.workflowStartHandler())
	mux.HandleFunc("/api/workflows/{name}/file", s.workflowFileHandler())
	mux.HandleFunc("/api/workflows/{name}/copy", s.workflowCopyHandler())
	mux.HandleFunc("/api/workflows/{name}/tags", s.workflowTagsHandler())
	mux.HandleFunc("/api/workflow-stats", s.workflowStatsHandler())
	mux.HandleFunc("/api/workflow-files", s.workflowFilesHandler())
	mux.HandleFunc("/api/workflow-files/check", s.workflowFileCheckHandler())
	mux.HandleFunc("/api/workflow-files/upgrade", s.workflowFileUpgradeHandler())
	mux.HandleFunc("/api/workflows/{name}/triggers/{trigger}", s.workflowTriggerSwitchHandler())
	mux.HandleFunc("/api/workflow-triggers/{request_id}", s.workflowTriggerRequestHandler())
	mux.HandleFunc("/api/workflow-schema", s.workflowSchemaHandler())
	mux.HandleFunc("/api/workflow-templates", s.workflowTemplatesHandler())
	mux.HandleFunc("/api/workflow-drafts", s.workflowDraftHandler())
	mux.HandleFunc("/api/workflow-templates/{template}", s.workflowTemplateAddHandler())
	mux.HandleFunc("/api/workflow-runs", s.workflowRunsHandler())
	mux.HandleFunc("/api/workflow-runs/{run_id}", s.workflowRunHandler())
	mux.HandleFunc("/api/workflow-runs/{run_id}/trace", s.workflowRunTraceHandler())
	mux.HandleFunc("/api/workflow-runs/{run_id}/scores", s.workflowRunScoresHandler())
	mux.HandleFunc("PUT /api/workflow-runs/{run_id}/scores/human", s.workflowRunHumanScoreHandler())
	mux.HandleFunc("PUT /api/workflow-runs/{run_id}/scores/findings", s.workflowRunFindingMarkHandler())
	mux.HandleFunc("/api/workflow-runs/{run_id}/cancel", s.workflowCancelHandler())
	mux.HandleFunc("/api/workflow-runs/{run_id}/resume-agent", s.workflowResumeAgentHandler())
	mux.HandleFunc("/api/workflow-runs/{run_id}/steps/{step_id}/retry", s.workflowRetryHandler())
	mux.HandleFunc("/api/workflow-runs/{run_id}/steps/{step_id}/resume", s.workflowStepResumeHandler())
	mux.HandleFunc("/api/workflow-runs/{run_id}/steps/{step_id}/trigger", s.workflowTriggerHandler())
	mux.HandleFunc("/api/workflow-runs/{run_id}/steps/{step_id}/prompt", s.workflowPromptHandler())
	mux.HandleFunc("/api/workflow-runs/{run_id}/steps/{step_id}/another-pass", s.reviewAnotherPassHandler())
	mux.HandleFunc("/api/workflow-runs/{run_id}/steps/{step_id}/action", s.workflowStepActionHandler())
	mux.HandleFunc("/api/workflow-artifacts/{artifact_id}", s.workflowArtifactHandler())
	// Swarm endpoints
	mux.HandleFunc("/api/swarm/start", s.swarmStartHandler())
	mux.HandleFunc("/api/swarm/cancel", s.swarmCancelHandler())
	mux.HandleFunc("/api/swarm/dispatch", s.swarmDispatchHandler())
	mux.HandleFunc("/api/swarm/message", s.swarmMessageHandler())
	mux.HandleFunc("/api/swarm/broadcast", s.swarmBroadcastHandler())
	mux.HandleFunc("/api/swarm/close", s.swarmCloseHandler())
	mux.HandleFunc("/api/swarm/finish", s.swarmFinishHandler())
	mux.HandleFunc("/api/swarm/next-step", s.swarmNextStepHandler())
	mux.HandleFunc("/api/swarm/extend-plan", s.swarmExtendPlanHandler())
	mux.HandleFunc("/api/swarm/status/", s.swarmStatusHandler())
	mux.HandleFunc("/api/swarm/inbox/", s.swarmInboxHandler())
	mux.HandleFunc("/api/swarm/pending-plan/", s.swarmPendingPlanHandler())
	mux.HandleFunc("/api/swarm/pending-plans", s.swarmPendingPlansHandler())
	mux.HandleFunc("/api/agents/{task_id}/preview", s.agentPreviewHandler())
	mux.HandleFunc("/api/agents/{task_id}/conversation", s.agentConversationHandler())
	mux.HandleFunc("/api/agents/{task_id}/related", s.relatedAgentsHandler())
	mux.HandleFunc("/api/agents/graph", s.agentGraphHandler())
	mux.HandleFunc("/api/agents/load", s.agentLoadHandler())
	mux.HandleFunc("/api/work-items", s.workItemsHandler())
	mux.HandleFunc("/api/work-items/disagreements", s.workDisagreementsHandler())
	mux.HandleFunc("/api/work-items/{task_id}", s.workItemHandler())
	mux.HandleFunc("/api/work-items/measures", s.workMeasuresHandler())
	mux.HandleFunc("/api/work-items/{task_id}/nudge", s.workNudgeHandler())
	mux.HandleFunc("/api/work-items/{task_id}/act", s.workActHandler())
	mux.HandleFunc("/api/work-items/{task_id}/act/{id}", s.workUnactHandler())
	mux.HandleFunc("/api/work-items/{task_id}/park", s.workParkHandler())
	mux.HandleFunc("/api/work-items/{task_id}/threads", s.workThreadsHandler())
	mux.HandleFunc("/api/work-items/{task_id}/conditions", s.workConditionsHandler())
	mux.HandleFunc("/api/work-items/{task_id}/conditions/{id}", s.workConditionHandler())
	mux.HandleFunc("/api/agents/{task_id}/image", s.agentImageHandler())
	mux.HandleFunc("/api/agents/{task_id}/ui-items", s.agentUIItemsHandler())
	mux.HandleFunc("/api/ui-items/{id}", s.agentUIItemHandler())
	mux.HandleFunc("/api/scope/batches", s.scopeBatchesHandler())
	mux.HandleFunc("/api/scope/pins", s.scopePinsHandler())
	mux.HandleFunc("/api/scope/pins/{id}/reopen", s.scopeReopenHandler())
	mux.HandleFunc("/api/scope/pins/{id}/withdraw", s.scopeWithdrawHandler())
	mux.HandleFunc("/api/scope/pins/{id}/screenshot", s.scopeScreenshotHandler())
	mux.HandleFunc("/api/ui-items/{id}/studio/{rest...}", s.agentStudioHandler())
	mux.HandleFunc("/api/agents/{task_id}/changes", s.agentChangesHandler())
	mux.HandleFunc("/api/agents/{task_id}/review-briefing", s.reviewBriefingHandler())
	mux.HandleFunc("/api/agents/{task_id}/review-briefing/page", s.reviewBriefingPageHandler())
	// Outside /api/ on purpose: see agentUIImageHandler for why it asks for
	// no token.
	mux.HandleFunc(service.AgentUIImageRoute, s.agentUIImageHandler())
	mux.HandleFunc(service.AgentUIVideoRoute, s.agentUIVideoHandler())
	mux.HandleFunc(service.PlanImageRoute, s.documentImageHandler(service.PlanImageRoute, s.planImages))
	mux.HandleFunc(service.ReviewImageRoute, s.documentImageHandler(service.ReviewImageRoute, s.reviewImages))
	mux.HandleFunc("/api/agents/{task_id}/chimera/discover", s.chimeraDiscoverHandler())
	mux.HandleFunc("/api/agents/{task_id}/chimera/downgrade", s.chimeraDowngradeHandler())
	mux.HandleFunc("/api/agents/{task_id}/chimera/snapshot", s.chimeraSnapshotHandler())
	mux.HandleFunc("/api/agents/{task_id}/chimera/tool-calls/{call_id}", s.chimeraToolCallHandler())
	mux.HandleFunc("/api/agents/{task_id}/chimera/send", s.chimeraSendHandler())
	mux.HandleFunc("/api/agents/{task_id}/message-exact", s.exactMessageHandler)
	mux.HandleFunc("/api/agents/{task_id}/chimera/interrupt", s.chimeraInterruptHandler())
	mux.HandleFunc("/api/agents/{task_id}/chimera/permission", s.chimeraPermissionHandler())
	mux.HandleFunc("/api/agents/{task_id}/chimera/modes", s.chimeraModesHandler())
	mux.HandleFunc("/api/agents/{task_id}/chimera/commands", s.chimeraCommandsHandler())
	mux.HandleFunc("/api/agents/{task_id}/chimera/skills", s.chimeraSkillsHandler())
	mux.HandleFunc("/api/agents/{task_id}/chimera/bang", s.chimeraBangHandler())
	mux.HandleFunc("/api/agents/{task_id}/chimera/model", s.chimeraModelHandler())
	mux.HandleFunc("/api/agents/{task_id}/chimera/models", s.chimeraModelsHandler())
	mux.HandleFunc("/ws", s.wsHandler())
	s.registerIntegrationRoutes(mux)
	s.registerMCPConnectionRoutes(mux)
	s.registerMCPOAuthRoutes(mux)
	s.registerInstanceRoutes(mux)
	s.registerBurnliteRoutes(mux)
	s.registerChatBotRoutes(mux)
	s.registerReeveRoutes(mux)
	s.registerReeveWatchRoutes(mux)
	s.registerSessionHistoryRoutes(mux)
	s.registerReevePeerRoutes(mux)

	// A route under /api/ that nothing above serves answers 404 in JSON,
	// never the web UI's page.
	mux.HandleFunc(notServedPattern, s.notServedHandler())

	// SPA fallback — serve embedded frontend for all non-API paths.
	if fsys := static.DistFS(); fsys != nil {
		mux.HandleFunc("/", spaHandler(fsys))
	}

	s.routes = mux.patterns
	s.server = &http.Server{
		Addr: addr,
		// CORS outside the token check: a refusal reaches another origin's
		// web UI as a 401, which asks for a token, not as a network error.
		Handler: corsMiddleware(s.authMiddleware(mux)),
		// Disable HTTP/2 — WebSocket upgrades require the HTTP/1.1
		// Connection: Upgrade mechanism which doesn't exist in HTTP/2.
		TLSNextProto: make(map[string]func(*http.Server, *tls.Conn, http.Handler)),
	}
	return s
}

// SetTLS configures TLS certificate paths. Call before Start/Serve.
// SetAgentsOff says why this server has no agent service, with the fix
// (tmux missing): what agent routes answer instead of a bare refusal.
func (s *Server) SetAgentsOff(reason string) {
	s.agentsOff = reason
}

// agentsUnavailable is what an agent route answers without an agent service.
func (s *Server) agentsUnavailable() string {
	if s.agentsOff != "" {
		return s.agentsOff
	}
	return "agent service not available"
}

func (s *Server) SetTLS(certFile, keyFile string) {
	s.tlsCert = certFile
	s.tlsKey = keyFile
}

// SetCACertPath sets the path to the CA certificate for download.
func (s *Server) SetCACertPath(path string) {
	s.caCertPath = path
}

// AuthToken is the token the server checks, empty when it checks none.
func (s *Server) AuthToken() string { return s.authToken }

// SetAuthToken sets the bearer token required for all API/WebSocket requests.
// Call before Start/Serve. If empty, auth is disabled (open access).
func (s *Server) SetAuthToken(token string) {
	s.authToken = token
}

// SetWorkflowService sets the workflow lifecycle and definition locations.
func (s *Server) SetWorkflowService(svc WorkflowService, globalDir, projectDir string, repositories ...workflowengine.RepositoryPreset) {
	s.workflows = svc
	if completion, ok := svc.(ReflectionWorkflowService); ok {
		s.reflectionWorkflows = completion
	}
	s.workflowGlobalDir = globalDir
	s.workflowProjectDir = projectDir
	s.workflowRepositories = append([]workflowengine.RepositoryPreset(nil), repositories...)
}

// SetReviewMaxReentries gives the editor this Legato's
// review_passes.max_reentries, which a workflow's review loop may lower but
// never raise (workflowengine.ReviewLoopDiagnostics).
func (s *Server) SetReviewMaxReentries(max func() int) {
	s.reviewMaxReentries = max
}

func (s *Server) SetWorkflowTriggerCoordinator(coordinator *service.WorkflowTriggerCoordinator) {
	s.workflowTriggers = coordinator
}

// SetLearningService enables the authenticated learning API.
func (s *Server) SetLearningService(learning LearningService) {
	s.learning = learning
}

// SetReportService enables the authenticated reporting API.
func (s *Server) SetReportService(report service.ReportService) {
	s.report = report
}

// SetReflectionWorkflowService enables reflection callbacks to complete their
// persisted workflow attempt. SetWorkflowService configures this automatically
// when the service supports completion.
func (s *Server) SetReflectionWorkflowService(workflows ReflectionWorkflowService) {
	s.reflectionWorkflows = workflows
}

// SetSandboxEnabled says that agents run in Legato's sandbox unless their
// spawn opts out, for the spawn dialog and the agent list.
func (s *Server) SetSandboxEnabled(enabled bool) { s.sandboxEnabled = enabled }

// SetSandboxScratchRoot says where sandboxes keep each execution's
// private /tmp (`<root>/<execution>/tmp`): the image preview reads a
// sandboxed agent's /tmp from there, not from the host's.
func (s *Server) SetSandboxScratchRoot(root string) { s.sandboxScratchRoot = root }

// SetSandboxDockerEnabled says that sandboxed agents get a filtered Docker
// socket, so a spawn may ask for the host network for its containers.
func (s *Server) SetSandboxDockerEnabled(enabled bool) { s.sandboxDockerEnabled = enabled }

// SetFreshClonesEnabled says that the spawn dialog offers a fresh clone of
// a repository (repository_cache.enabled).
func (s *Server) SetFreshClonesEnabled(enabled bool) { s.freshClonesEnabled = enabled }

func (s *Server) SetWorktreeService(worktrees WorktreeService) {
	s.worktrees = worktrees
}

// SetWorkspaceDefaults configures omission defaults for local task creation and provider imports.
func (s *Server) SetWorkspaceDefaults(defaultWorkspaceID, defaultImportWorkspaceID *int) {
	s.defaultWorkspaceID = defaultWorkspaceID
	s.defaultImportWorkspaceID = defaultImportWorkspaceID
}

// SetSyncService sets the optional sync service for remote search/import endpoints.
func (s *Server) SetSyncService(svc service.SyncService) {
	s.sync = svc
}

func (s *Server) SetProviderSyncService(svc service.ProviderSyncService) {
	s.providerSync = svc
}

// SetVoiceService wires the voice dictation service into the server. When svc
// is non-nil, the /api/voice/transcribe endpoint is active and voice_enabled
// is reported as true in /api/settings.
func (s *Server) SetVoiceService(svc VoiceService, autoSend bool) {
	s.voiceSvc = svc
	s.voiceAutoSend = autoSend
}

// SetPRTrackingService sets the optional PR tracking service for link-pr endpoints.
func (s *Server) SetPRTrackingService(svc service.PRTrackingService) {
	s.prTracking = svc
}

// SetHotReloadBuildTrigger exposes the development rebuild capability.
func (s *Server) SetHotReloadBuildTrigger(trigger func(<-chan struct{}) (bool, error)) {
	s.hotReloadBuildTrigger = trigger
}

// corsMiddleware adds CORS headers to all responses so the PWA served from
// one legato instance can talk to another. Wildcard origin is acceptable
// because the server runs on a local network with self-signed TLS — the CA
// trust requirement is the real access control.
func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// authMiddleware checks for a valid bearer token on all requests except
// GET /health (monitoring) and OPTIONS (CORS preflight). WebSocket upgrades
// use ?token= query param since browsers can't set headers on WS connections.
func (s *Server) authMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// No token configured — auth disabled.
		if s.authToken == "" {
			next.ServeHTTP(w, r)
			return
		}

		// Exempt endpoints.
		if r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}
		// The CA certificate is public, and a device fetches it before it
		// has a token, through a plain link that sends none.
		if (r.URL.Path == "/health" || r.URL.Path == "/frontend-meta" || r.URL.Path == "/api/meta" || r.URL.Path == "/api/ca-cert") && r.Method == http.MethodGet {
			next.ServeHTTP(w, r)
			return
		}
		// A phone pairing by phrase has no token yet; the phrase is its check.
		if isPairingStep(r) {
			next.ServeHTTP(w, r)
			return
		}

		// Static assets (SPA shell) are public — auth is enforced on API/WS only.
		if !strings.HasPrefix(r.URL.Path, "/api/") && r.URL.Path != "/ws" {
			next.ServeHTTP(w, r)
			return
		}

		// WebSocket: token in query param.
		if r.URL.Path == "/ws" || isTerminalPath(r.URL.Path) || r.URL.Path == voiceSessionPath || isRoomSocketPath(r.URL.Path) {
			token := r.URL.Query().Get("token")
			if subtle.ConstantTimeCompare([]byte(token), []byte(s.authToken)) == 1 {
				next.ServeHTTP(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized"})
			return
		}

		// REST: Authorization: Bearer <token>
		auth := r.Header.Get("Authorization")
		if strings.HasPrefix(auth, "Bearer ") {
			token := strings.TrimPrefix(auth, "Bearer ")
			if subtle.ConstantTimeCompare([]byte(token), []byte(s.authToken)) == 1 {
				next.ServeHTTP(w, r)
				return
			}
			if strings.HasPrefix(token, service.ReeveTokenPrefix) {
				s.serveReeveToken(w, r, next, token)
				return
			}
			if s.integrationAuth != nil && strings.HasPrefix(token, service.IntegrationTokenPrefix) {
				s.serveScopedToken(w, r, next, token)
				return
			}
		}
		if isIntegrationPath(r.URL.Path) {
			writeIntegrationError(w, http.StatusUnauthorized, "unauthorized", "send a bearer token")
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]string{"error": "unauthorized"})
	})
}

func (s *Server) settingsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		hasCACert := s.caCertPath != ""
		resp := struct {
			CaCertAvailable  bool   `json:"ca_cert_available"`
			WorkingDir       string `json:"working_dir"`
			NtfyConfigured   bool   `json:"ntfy_configured"`
			VoiceEnabled     bool   `json:"voice_enabled"`
			WorktreesEnabled bool   `json:"worktrees_enabled"`
			SandboxEnabled   bool   `json:"sandbox_enabled"`
			// SandboxDockerEnabled: sandboxed agents have Docker, and a
			// spawn may ask for the host network for its containers.
			SandboxDockerEnabled bool `json:"sandbox_docker_enabled"`
			FreshClonesEnabled   bool `json:"fresh_clones_enabled"`
			HotReloadEnabled     bool `json:"hot_reload_enabled"`
			// SwarmEnabled: the server has a swarm service (swarm.enabled).
			SwarmEnabled             bool                              `json:"swarm_enabled"`
			DefaultWorkspaceID       *int                              `json:"default_workspace_id"`
			DefaultImportWorkspaceID *int                              `json:"default_import_workspace_id"`
			Repositories             []workflowengine.RepositoryPreset `json:"repositories"`
			// Tint is this Legato's colour, "" for none (service.Tints).
			Tint string `json:"tint"`
			// ReeveName is reeve.name, "" when the Reeve has none.
			ReeveName string `json:"reeve_name"`
			// Updates is where this Legato's updates stand; absent when it
			// has no updater. Here so the web UI's update bar costs no
			// request of its own.
			Updates *service.UpdateStatus `json:"updates,omitempty"`
			// SetupIncomplete: a required check of the doctor failed, so
			// the web UI reads /api/doctor for its banner, and only then.
			SetupIncomplete bool `json:"setup_incomplete"`
			// Setup is the setup checklist's chip: whether it shows, and
			// how many of its items are done. Absent without a checklist.
			Setup *setupSummary `json:"setup,omitempty"`
		}{
			CaCertAvailable:          hasCACert,
			WorkingDir:               s.workDir,
			NtfyConfigured:           s.ntfyConfigured,
			VoiceEnabled:             s.voiceSvc != nil,
			WorktreesEnabled:         s.worktrees != nil,
			SandboxEnabled:           s.sandboxEnabled,
			SandboxDockerEnabled:     s.sandboxEnabled && s.sandboxDockerEnabled,
			FreshClonesEnabled:       s.freshClonesEnabled,
			HotReloadEnabled:         s.hotReloadBuildTrigger != nil,
			SwarmEnabled:             s.swarm != nil,
			DefaultWorkspaceID:       s.defaultWorkspaceID,
			DefaultImportWorkspaceID: s.defaultImportWorkspaceID,
			Repositories:             s.repositories(r.Context()),
			Tint:                     s.tint(r.Context()),
			ReeveName:                string(s.reeveName.Of(r.Context())),
			SetupIncomplete:          s.setupIncomplete(),
			Setup:                    s.setupSummary(r.Context()),
		}
		if s.updates != nil {
			status := s.updates.Status(r.Context())
			resp.Updates = &status
		}
		_ = json.NewEncoder(w).Encode(resp)
	}
}

func (s *Server) hotReloadBuildHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if s.hotReloadBuildTrigger == nil {
			http.NotFound(w, r)
			return
		}
		start := make(chan struct{})
		started, err := s.hotReloadBuildTrigger(start)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if !started {
			http.Error(w, "a hot reload build is already running", http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		close(start)
	}
}

func (s *Server) adaptersHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		defaultAdapter := ""
		adapters := []string{}
		if s.agents != nil {
			defaultAdapter = s.agents.DefaultAdapter()
			adapters = s.agents.RegisteredAdapters()
		}
		resp := struct {
			Adapters []string                                    `json:"adapters"`
			Default  string                                      `json:"default"`
			Accounts []service.ClaudeAccountChoice               `json:"accounts"`
			Models   map[string]service.AdapterModelCapabilities `json:"models,omitempty"`
		}{
			Adapters: adapters,
			Default:  defaultAdapter,
		}
		if accounts, ok := s.agents.(interface {
			ClaudeAccountChoices() []service.ClaudeAccountChoice
		}); ok {
			resp.Accounts = accounts.ClaudeAccountChoices()
		}
		if modelsReader, ok := s.agents.(service.AdapterModelCapabilitiesReader); ok {
			workDir := strings.TrimSpace(r.URL.Query().Get("working_dir"))
			if workDir != "" && s.directories != nil {
				workDir = s.directories.Expand(workDir)
			}
			if workDir == "" {
				workDir = s.workDir
			}
			refresh := r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("refresh") == "true"
			if refresher, ok := s.agents.(service.AdapterModelCapabilitiesRefresher); refresh && ok {
				resp.Models = refresher.RefreshAdapterModelCapabilities(r.Context(), workDir)
			} else {
				resp.Models = modelsReader.AdapterModelCapabilities(r.Context(), workDir)
			}
		}
		_ = json.NewEncoder(w).Encode(resp)
	}
}

func (s *Server) caCertHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if s.caCertPath == "" {
			http.Error(w, "no CA certificate configured", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/x-pem-file")
		w.Header().Set("Content-Disposition", `attachment; filename="legato-ca.pem"`)
		http.ServeFile(w, r, s.caCertPath)
	}
}

// Handler returns the HTTP handler (useful for testing).
func (s *Server) Handler() http.Handler {
	return s.server.Handler
}

// Start begins listening. Blocks until the server is stopped or encounters an error.
func (s *Server) Start() error {
	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		return err
	}
	return s.Serve(ln)
}

// Serve accepts connections on an existing listener. Use this when the
// caller has already bound the port (e.g. to probe availability).
func (s *Server) Serve(ln net.Listener) error {
	s.addr = ln.Addr().String()
	if s.tlsCert != "" && s.tlsKey != "" {
		return s.server.ServeTLS(ln, s.tlsCert, s.tlsKey)
	}
	return s.server.Serve(ln)
}

// Addr returns the server's listen address (useful after :0 binding).
func (s *Server) Addr() string {
	return s.addr
}

type workflowAgentAttemptLookup interface {
	ActiveAgentAttemptsByTask(context.Context, string) ([]store.WorkflowStepAttempt, error)
}

// NotifyAgentChanged broadcasts generic agent/card refreshes and a targeted workflow
// refresh when the changed task backs an active agent workflow attempt.
func (s *Server) NotifyAgentChanged(taskID string) {
	s.NotifyAgentsChanged()
	if taskID == "" {
		return
	}
	lookup, ok := s.workflows.(workflowAgentAttemptLookup)
	if !ok {
		return
	}
	attempts, err := lookup.ActiveAgentAttemptsByTask(context.Background(), taskID)
	if err != nil {
		return
	}
	for _, attempt := range attempts {
		s.NotifyWorkflowChanged(attempt.RunID, attempt.Path)
	}
}

// NotifyAgentsChanged broadcasts global agent and card refresh messages.
func (s *Server) NotifyAgentsChanged() {
	s.chimeraStreams.refreshBindings()
	s.hub.Broadcast(WSMessage{Type: MsgAgentsChanged})
	s.hub.Broadcast(WSMessage{Type: MsgCardsChanged})
}

// StartSwarmEvents subscribes to swarm events from the event bus and broadcasts
// them to all connected WebSocket clients. Call once after server creation.
func (s *Server) StartSwarmEvents() {
	if s.bus == nil {
		return
	}

	go func() {
		ch := s.bus.Subscribe(events.EventPlanProposed)
		for ev := range ch {
			if p, ok := ev.Payload.(events.PlanProposedPayload); ok {
				// Persist so web clients can discover the plan after a cold load.
				if s.swarm != nil {
					_ = s.swarm.InsertPendingPlan(context.Background(), p.ParentTaskID, p.PlanPath, p.ReplySocket)
				}

				s.hub.Broadcast(WSMessage{
					Type:         MsgPlanProposed,
					ParentTaskID: p.ParentTaskID,
					PlanPath:     p.PlanPath,
					ReplySocket:  p.ReplySocket,
					Mode:         p.Mode,
				})
			}
		}
	}()

	go func() {
		ch := s.bus.Subscribe(events.EventSwarmChanged)
		for ev := range ch {
			if p, ok := ev.Payload.(events.SwarmChangedPayload); ok {
				// clear pending plan on terminal status transitions
				if p.NewStatus == "plan_applied" || p.NewStatus == "rejected" {
					if s.swarm != nil {
						_ = s.swarm.DeletePendingPlan(context.Background(), p.ParentTaskID)
					}
				}

				s.hub.Broadcast(WSMessage{
					Type:         MsgSwarmChanged,
					ParentTaskID: p.ParentTaskID,
					SubtaskID:    p.SubtaskID,
					Status:       p.NewStatus,
				})
			}
		}
	}()
}

// StartAgentLifecycleEvents broadcasts agent list invalidations for lifecycle
// changes from any caller, including workflows and the TUI.
func (s *Server) StartAgentLifecycleEvents() {
	if s.bus == nil {
		return
	}
	for _, eventType := range []events.EventType{events.EventAgentStarted, events.EventAgentDied} {
		ch := s.bus.Subscribe(eventType)
		go func() {
			for range ch {
				s.chimeraStreams.refreshBindings()
				s.hub.Broadcast(WSMessage{Type: MsgAgentsChanged})
			}
		}()
	}
}

// StartChimeraDiscoveryEvents subscribes to Chimera lockfile discovery events
// and broadcasts agents_changed so connected web clients re-fetch the agent
// list and switch to the NativeAgentPanel when an endpoint is discovered.
func (s *Server) StartChimeraDiscoveryEvents() {
	if s.bus == nil {
		return
	}
	ch := s.bus.Subscribe(events.EventAgentChimeraDiscovered)
	go func() {
		for range ch {
			s.chimeraStreams.refreshBindings()
			s.hub.Broadcast(WSMessage{Type: MsgAgentsChanged})
		}
	}()
}

// StartReviewEvents subscribes to review mutations and broadcasts them to web clients.
func (s *Server) StartReviewEvents() {
	if s.bus == nil {
		return
	}
	ch := s.bus.Subscribe(events.EventReviewChanged)
	go func() {
		for ev := range ch {
			if p, ok := ev.Payload.(events.ReviewChangedPayload); ok {
				s.hub.Broadcast(WSMessage{
					Type: MsgReviewChanged, TaskID: p.TaskID, TourID: p.TourID, StepID: p.StepID, Kind: p.Kind,
				})
			}
		}
	}()
}

// StartPlanEvents subscribes to plan mutations and broadcasts them to web clients.
func (s *Server) StartPlanEvents() {
	if s.bus == nil {
		return
	}
	ch := s.bus.Subscribe(events.EventPlanChanged)
	go func() {
		for ev := range ch {
			if p, ok := ev.Payload.(events.PlanChangedPayload); ok {
				s.hub.Broadcast(WSMessage{Type: MsgPlanChanged, PlanID: p.PlanID, TaskID: p.TaskID, RevisionID: p.RevisionID, Kind: p.Kind})
			}
		}
	}()
}

// StartBoardEvents subscribes to card-related events and broadcasts
// cards_changed to all connected WebSocket clients.
func (s *Server) StartAttentionEvents() {
	if s.bus == nil {
		return
	}
	ch := s.bus.Subscribe(events.EventAttentionChanged)
	go func() {
		for ev := range ch {
			if p, ok := ev.Payload.(events.AttentionChangedPayload); ok {
				s.hub.Broadcast(WSMessage{Type: MsgAttentionChanged, ItemID: p.ItemID, Producer: p.Producer, SourceKey: p.SourceKey, Kind: p.Kind})
			}
		}
	}()
}

func (s *Server) StartLearningEvents() {
	if s.bus == nil {
		return
	}
	ch := s.bus.Subscribe(events.EventLearningChanged)
	go func() {
		for ev := range ch {
			if p, ok := ev.Payload.(events.LearningChangedPayload); ok {
				s.hub.Broadcast(WSMessage{Type: MsgLearningChanged, LearningID: p.LearningID, Kind: p.Kind})
			}
		}
	}()
}

func (s *Server) StartBoardEvents() {
	if s.bus == nil {
		return
	}
	go func() {
		ch := s.bus.Subscribe(events.EventCardsRefreshed)
		for range ch {
			s.hub.Broadcast(WSMessage{Type: MsgCardsChanged})
		}
	}()
	go func() {
		ch := s.bus.Subscribe(events.EventCardMoved)
		for range ch {
			s.hub.Broadcast(WSMessage{Type: MsgCardsChanged})
		}
	}()
	go func() {
		ch := s.bus.Subscribe(events.EventCardUpdated)
		for range ch {
			s.hub.Broadcast(WSMessage{Type: MsgCardsChanged})
		}
	}()
	go func() {
		ch := s.bus.Subscribe(events.EventPRStatusUpdated)
		for range ch {
			s.hub.Broadcast(WSMessage{Type: MsgCardsChanged})
			s.hub.Broadcast(WSMessage{Type: MsgPRStatusChanged})
		}
	}()
}

// Stop gracefully shuts down the server.
func (s *Server) Stop(ctx context.Context) error {
	s.agentContexts.Stop()
	return s.server.Shutdown(ctx)
}

// isTerminalPath reports whether path is an agent's terminal WebSocket,
// which carries its token in the query like /ws.
func isTerminalPath(path string) bool {
	return strings.HasPrefix(path, "/api/agents/") && strings.HasSuffix(path, "/terminal")
}
