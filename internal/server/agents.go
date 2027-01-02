package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

const (
	defaultSparklineWindow  = 10 * time.Minute
	defaultSparklineBuckets = 10
	agentPreviewMaxRunes    = 4000
)

var agentPreviewANSI = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07]*(?:\x07|\x1b\\))`)

// SetNtfyConfigured records whether an ntfy channel is wired so the UI
// can conditionally show notification toggles.
func (s *Server) SetNtfyConfigured(v bool) {
	s.ntfyConfigured = v
}

// SetSparklineWindow configures the window and bucket count used when
// populating AgentResponse.StateTimeline. Zero or negative values fall back to
// the defaults (10 minutes, 10 buckets).
func (s *Server) SetSparklineWindow(window time.Duration, buckets int) {
	if window > 0 {
		s.sparklineWindow = window
	}
	if buckets > 0 {
		s.sparklineBuckets = buckets
	}
}

func (s *Server) sparklineParams() (time.Duration, int) {
	window := s.sparklineWindow
	if window <= 0 {
		window = defaultSparklineWindow
	}
	buckets := s.sparklineBuckets
	if buckets <= 0 {
		buckets = defaultSparklineBuckets
	}
	return window, buckets
}

// AgentResponse is the JSON representation of an agent session.
type AgentResponse struct {
	ID int `json:"id"`
	// TaskID is the agent's address: the task's ID for its main slot,
	// <task>_<slot> for a named slot (a reviewer), which every agent route
	// and WebSocket message takes.
	TaskID string `json:"task_id"`
	// CardTaskID is the task the agent's slot belongs to; Slot its slot.
	CardTaskID        string `json:"card_task_id,omitempty"`
	Slot              string `json:"slot,omitempty"`
	ExecutionID       string `json:"execution_id,omitempty"`
	AttributionTaskID string `json:"attribution_task_id"`
	ExecutionKind     string `json:"execution_kind,omitempty"`
	WorkflowRunID     string `json:"workflow_run_id,omitempty"`
	// RunCard is the card a workflow run is for, on an agent that works on
	// the run's own task (a step's agent, the run's reviewer).
	RunCard      *service.RunCard `json:"run_card,omitempty"`
	Title        string           `json:"task_title"`
	TmuxSession  string           `json:"tmux_session"`
	Command      string           `json:"command"`
	AgentKind    string           `json:"agent_kind"`
	Account      string           `json:"account,omitempty"`
	AccountLabel string           `json:"account_label,omitempty"`
	// Engram is the engram the agent runs as; absent for none.
	Engram string `json:"engram,omitempty"`
	// Group is the group the agent's task is in; absent for none.
	Group    string `json:"group,omitempty"`
	Status   string `json:"status"`
	Activity string `json:"activity"`
	// OpenItems counts the agent's open operator items: with any, a
	// running agent needs the operator whatever its activity.
	OpenItems          int        `json:"open_items"`
	Role               string     `json:"role,omitempty"`
	ParentTaskID       string     `json:"parent_task_id,omitempty"`
	SubtaskID          string     `json:"subtask_id,omitempty"`
	StartedAt          time.Time  `json:"started_at"`
	EndedAt            *time.Time `json:"ended_at,omitempty"`
	WorkingSeconds     float64    `json:"working_seconds"`
	WaitingSeconds     float64    `json:"waiting_seconds"`
	ErrorSeconds       float64    `json:"error_seconds"`
	StateTimeline      []string   `json:"state_timeline,omitempty"`
	NotifyEnabled      bool       `json:"notify_enabled"`
	HasChimeraEndpoint bool       `json:"has_chimera_endpoint"`
	// Sandboxed is true when the agent runs in Legato's sandbox.
	Sandboxed bool `json:"sandboxed"`
	// Unsandboxed is true when the sandbox is on and this agent opted out:
	// it sees the person's whole home folder.
	Unsandboxed bool `json:"unsandboxed,omitempty"`
	// DockerHostNetwork is true when the agent's containers may use the
	// host's network through its filtered Docker socket.
	DockerHostNetwork bool `json:"docker_host_network,omitempty"`
	// ContextUsed and ContextWindow are the last known fill of a native
	// agent's context window; later changes arrive as agent_context.
	ContextUsed   int `json:"context_used,omitempty"`
	ContextWindow int `json:"context_window,omitempty"`
	// Reeve is true for the agent of this Legato itself, which the Agents
	// page pins first.
	Reeve bool `json:"reeve,omitempty"`
	// Eval is true for an eval's agent (a trial's, a judge's), which agent
	// lists tag "Eval" (LEG-923).
	Eval bool `json:"eval,omitempty"`
	// BackgroundJobs is what the agent started that still runs and will
	// wake it: kind (bash, monitor, subagent, cron), id, label, schedule
	// for a cron, started_at.
	BackgroundJobs []store.BackgroundJob `json:"background_jobs,omitempty"`
	// BackgroundShells are the background shells the agent's mod reported,
	// running and ended: id, command, status (running, exited, killed),
	// exit_code, started_at, ended_at. Chimera's; a Claude Code agent's
	// bridge serves its own, with their output, in its snapshot.
	BackgroundShells []store.BackgroundShell `json:"background_shells,omitempty"`
	// HookGate is what a held Stop waits on while its managed stop hooks
	// run ("checking codeeval"); absent when none is held. The agent's
	// activity stays working.
	HookGate string `json:"hook_gate,omitempty"`
	// WorkingDir is the directory the agent was started in (its
	// execution's working directory); absent when none is recorded.
	WorkingDir string `json:"working_dir,omitempty"`
	// Work is the state of the work item the agent is tied to, beside its own
	// (glance); absent for none, and for a parked one.
	Work *service.CardWork `json:"work,omitempty"`
	// Clone is the job clone at WorkingDir, when it is one.
	Clone *AgentClone `json:"clone,omitempty"`
	// StartKind is what started the agent (service.StartKind: board,
	// workflow, review, restart, ...); absent for an agent from before
	// that was recorded.
	StartKind service.StartKind `json:"start_kind,omitempty"`
	AgentStageFields
}

// AgentStageFields are an agent's stage and glance group, in AgentResponse
// and AgentCompact. Stage is absent when none is recorded (the Reeve, or an
// agent from before stages); stage_source is start, operator, agent,
// milestone or evidence. Glance is needs_you, your_turn, working, finished or
// ended. See docs/ai/agent-states.md § Stages.
type AgentStageFields struct {
	Stage       string     `json:"stage,omitempty"`
	StageReason string     `json:"stage_reason,omitempty"`
	StageSource string     `json:"stage_source,omitempty"`
	StageSince  *time.Time `json:"stage_since,omitempty"`
	Glance      string     `json:"glance"`
	// PlanPending says its task has a plan proposed to the operator (a
	// Legato plan, or a swarm plan pending); OpenDoneItems counts its open
	// done notes, which a list marks unread.
	PlanPending   bool `json:"plan_pending,omitempty"`
	OpenDoneItems int  `json:"open_done_items,omitempty"`
	// WaitingOn is "reeve" when the glance is the agent's wait on the
	// Reeve's answer (working; needs_you once it has gone unanswered),
	// with WaitingSince when it asked. See docs/ai/agent-states.md.
	WaitingOn    string     `json:"waiting_on,omitempty"`
	WaitingSince *time.Time `json:"waiting_since,omitempty"`
}

func agentStageFields(agent service.AgentSession) AgentStageFields {
	fields := AgentStageFields{
		Stage: agent.Stage, StageReason: agent.StageReason, StageSource: agent.StageSource,
		StageSince: agent.StageSince, Glance: agent.Glance(),
		PlanPending: agent.PlanPending, OpenDoneItems: agent.OpenDoneItems,
	}
	if agent.WaitingOnReeve() != "" {
		fields.WaitingOn, fields.WaitingSince = "reeve", agent.ReeveWaitSince
	}
	return fields
}

// AgentClone is the job clone an agent works in: its repository (owner/name)
// and the branch it was made on, which the agent may since have changed.
type AgentClone struct {
	// ID is the clone's, for /api/job-clones/{id}.
	ID     int64  `json:"id"`
	Repo   string `json:"repo"`
	Branch string `json:"branch,omitempty"`
}

// agentResponses are agents as the lists give them, each with the work of the
// item it is tied to: one read for all.
func (s *Server) agentResponses(ctx context.Context, agents []service.AgentSession) []AgentResponse {
	work := s.agentWork(ctx, agents)
	out := make([]AgentResponse, len(agents))
	for i, agent := range agents {
		out[i] = agentResponse(agent)
		out[i].Work = work[agent.ExecutionID]
	}
	return out
}

func agentResponse(agent service.AgentSession) AgentResponse {
	return AgentResponse{
		ID: agent.ID, TaskID: agent.TaskID, ExecutionID: agent.ExecutionID,
		AttributionTaskID: agent.AttributionTaskID, ExecutionKind: agent.ExecutionKind,
		WorkflowRunID: agent.WorkflowRunID, RunCard: agent.RunCard, Title: agent.Title, TmuxSession: agent.TmuxSession,
		Command: agent.Command, AgentKind: agent.AgentKind, Engram: agent.Engram, Group: agent.Group, Status: agent.Status,
		Account: agent.Account, AccountLabel: agent.AccountLabel,
		Activity: agent.Activity, OpenItems: agent.OpenItems, Role: agent.Role, ParentTaskID: agent.ParentTaskID,
		SubtaskID: agent.SubtaskID, StartedAt: agent.StartedAt, EndedAt: agent.EndedAt,
		Sandboxed: agent.Sandboxed, DockerHostNetwork: agent.DockerHostNetwork, CardTaskID: agent.CardTaskID, Slot: agent.Slot,
		BackgroundJobs: agent.BackgroundJobs, BackgroundShells: agent.BackgroundShells, HookGate: agent.HookGate,
		WorkingDir: agent.WorkingDir, Clone: agentClone(agent), StartKind: agent.StartKind, AgentStageFields: agentStageFields(agent),
		Eval: agent.Eval,
	}
}

func agentClone(agent service.AgentSession) *AgentClone {
	if agent.CloneRepo == "" {
		return nil
	}
	return &AgentClone{ID: agent.CloneID, Repo: agent.CloneRepo, Branch: agent.CloneBranch}
}

func (s *Server) spawnAgentHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		if s.agents == nil {
			http.Error(w, s.agentsUnavailable(), http.StatusServiceUnavailable)
			return
		}

		var req struct {
			Title     string `json:"title"`
			AgentKind string `json:"agent_kind"`
			Account   string `json:"account"`
			// Model is an optional launch-scoped model override; empty keeps
			// adapter/profile defaults and tier behavior.
			Model string `json:"model"`
			// Tier is one of the agent tool's tiers; "" for none.
			Tier       string   `json:"tier"`
			WorkingDir string   `json:"working_dir"`
			Resources  []string `json:"resources"`
			// Sandbox false starts this agent outside Legato's sandbox.
			Sandbox *bool `json:"sandbox"`
			// DockerHostNetwork lets the agent's containers use the host's
			// network (refused where it cannot apply).
			DockerHostNetwork bool `json:"docker_host_network"`
			// Prompt is the agent's first message.
			Prompt string `json:"prompt"`
			// Repo (owner/name) starts the agent in a fresh clone of the
			// repository at Ref, made for it, instead of a directory.
			Repo string `json:"repo"`
			Ref  string `json:"ref"`
			// Branch is the branch the clone ends on (legato/<task> when
			// empty): GitHub's when it exists, else made from Ref. In a
			// job clone that exists, a new branch at its commit, and its
			// current branch when empty.
			Branch string `json:"branch"`
			// CloneID starts the agent in a job clone that exists: the
			// next branch of a stack in the same folder.
			CloneID int64 `json:"clone_id"`
			// Slot is refused when named: only Legato starts agents in a
			// named slot.
			Slot string `json:"slot"`
			// Engram starts the agent as that engram; empty for none.
			Engram string `json:"engram"`
			// RememberEngram binds Engram to where the agent starts and
			// makes it the default there; with no engram, it clears the
			// default.
			RememberEngram bool `json:"remember_engram"`
			// HooksOff names managed hooks this agent is not given. A name
			// that is no managed hook is ignored, with a note on the task.
			HooksOff []string `json:"hooks_off"`
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&req); err != nil {
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}
		if service.IsNamedSlot(req.Slot) {
			http.Error(w, service.ErrNamedSlotRefused.Error(), http.StatusForbidden)
			return
		}
		if req.Title == "" {
			req.Title = "Ephemeral session"
		}
		req.Repo, req.Ref = strings.TrimSpace(req.Repo), strings.TrimSpace(req.Ref)
		if (req.Repo != "" || req.CloneID != 0) && req.WorkingDir != "" {
			http.Error(w, "give repo or clone_id, or working_dir, not both", http.StatusBadRequest)
			return
		}
		workingDirDefaulted := false
		if req.WorkingDir == "" && req.Repo == "" && req.CloneID == 0 {
			req.WorkingDir, workingDirDefaulted = s.workDir, true
		}
		// The spawn dialog writes paths under the home directory with a tilde.
		if s.directories != nil {
			req.WorkingDir = s.directories.Expand(req.WorkingDir)
		}

		resources, err := s.resolveResources(r.Context(), req.Resources)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		opts := service.AgentSpawnOptions{
			Start:               service.StartEphemeral,
			AgentKind:           req.AgentKind,
			Account:             strings.TrimSpace(req.Account),
			Model:               strings.TrimSpace(req.Model),
			Tier:                strings.TrimSpace(req.Tier),
			WorkingDir:          req.WorkingDir,
			WorkingDirDefaulted: workingDirDefaulted,
			Repo:                req.Repo,
			Ref:                 req.Ref,
			Branch:              strings.TrimSpace(req.Branch),
			Clone:               req.CloneID,
			Resources:           resources,
			Unsandboxed:         req.Sandbox != nil && !*req.Sandbox,
			Prompt:              req.Prompt,
			Engram:              strings.TrimSpace(req.Engram),

			DockerHostNetwork: req.DockerHostNetwork,
			HooksOff:          req.HooksOff,
		}
		if err := s.checkDockerHostNetwork(r.Context(), "", opts); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := s.validateLaunchModel(r.Context(), "", opts); err != nil {
			http.Error(w, err.Error(), taskSpawnStatus(err))
			return
		}
		s.rememberEngram(r.Context(), req.RememberEngram, opts.WorkingDir, opts.Repo, opts.Engram)
		if creator, ok := s.agents.(ephemeralTaskCreator); ok && startsInBackground(opts) {
			// A clone can take minutes: the agent is started in the
			// background and listed as preparing until it runs.
			taskID, err := creator.CreateEphemeralTask(r.Context(), req.Title)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			opts.Ephemeral = true
			s.startInBackground(PreparingAgent{TaskID: taskID, Title: req.Title, AgentKind: req.AgentKind, Repo: opts.Repo, CloneID: opts.Clone},
				func(ctx context.Context) error { return s.agents.SpawnAgent(ctx, taskID, 0, 0, opts) })
			s.writeJSON(w, http.StatusAccepted, map[string]any{"status": "preparing", "task_id": taskID, "preparing": true})
			return
		}
		var report service.SpawnReport
		if err := s.agents.SpawnEphemeralAgent(service.WithSpawnReport(context.Background(), &report), req.Title, 0, 0, opts); err != nil {
			status := http.StatusInternalServerError
			if errors.Is(err, service.ErrDockerHostNetwork) || errors.Is(err, service.ErrInvalidModel) {
				status = http.StatusBadRequest
			} else if errors.Is(err, service.ErrModelConflict) {
				status = http.StatusConflict
			} else if refused := spawnRefusalStatus(err); refused != 0 {
				status = refused
			}
			http.Error(w, err.Error(), status)
			return
		}

		// Notify all clients so they refresh the agent list.
		s.hub.Broadcast(WSMessage{Type: MsgAgentsChanged})

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		json.NewEncoder(w).Encode(spawnResult(map[string]any{"status": "ok"}, report))
	}
}

func (s *Server) killAgentHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		if s.agents == nil {
			http.Error(w, s.agentsUnavailable(), http.StatusServiceUnavailable)
			return
		}

		var req struct {
			TaskID string `json:"task_id"`
			// Slot names the agent slot to stop; empty is the main slot,
			// the task's agent.
			Slot string `json:"slot"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.TaskID == "" {
			http.Error(w, "task_id is required", http.StatusBadRequest)
			return
		}

		ctx := r.Context()
		// The operator's shell is closed, not killed as an agent is.
		if killsShell(req.TaskID, req.Slot) {
			s.closeShell(w, ctx, req.TaskID)
			return
		}
		// Stopping the Reeve's agent ends its session, as End does.
		if s.reeve != nil && !service.IsNamedSlot(req.Slot) {
			handled, err := s.reeve.StopAgent(ctx, req.TaskID)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			if handled {
				s.hub.Broadcast(WSMessage{Type: MsgAgentsChanged})
				w.Header().Set("Content-Type", "application/json")
				json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
				return
			}
		}
		if service.IsNamedSlot(req.Slot) {
			slots, ok := s.agents.(service.SlotAgents)
			if !ok {
				http.Error(w, "this server has no agent slots", http.StatusServiceUnavailable)
				return
			}
			if err := slots.KillAgentInSlot(ctx, req.TaskID, req.Slot); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			s.hub.Broadcast(WSMessage{Type: MsgAgentsChanged})
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
			return
		}
		cancelSwarm, err := s.isSwarmConductor(ctx, req.TaskID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if cancelSwarm {
			if s.swarm == nil {
				http.Error(w, "swarm service not available", http.StatusServiceUnavailable)
				return
			}
			err = s.swarm.CancelSwarm(ctx, req.TaskID)
		} else {
			err = s.agents.KillAgent(ctx, req.TaskID)
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		s.hub.Broadcast(WSMessage{Type: MsgAgentsChanged})

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
	}
}

func (s *Server) isSwarmConductor(ctx context.Context, taskID string) (bool, error) {
	agents, err := s.agents.ListAgents(ctx)
	if err != nil {
		return false, err
	}
	for _, agent := range agents {
		if agent.TaskID == taskID {
			return agent.Role == "conductor", nil
		}
	}
	return false, nil
}

func (s *Server) agentPreviewHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if s.agents == nil {
			http.Error(w, s.agentsUnavailable(), http.StatusServiceUnavailable)
			return
		}

		taskID := r.PathValue("task_id")
		if taskID == "" {
			http.Error(w, "task_id is required", http.StatusBadRequest)
			return
		}
		if s.agents.HasChimeraEndpoint(r.Context(), taskID) {
			http.Error(w, "preview is not available for native agents", http.StatusConflict)
			return
		}

		output, err := s.agents.CaptureOutput(r.Context(), taskID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				http.Error(w, "running agent not found", http.StatusNotFound)
				return
			}
			http.Error(w, "capture agent preview: "+err.Error(), http.StatusBadGateway)
			return
		}

		content := strings.TrimSpace(agentPreviewANSI.ReplaceAllString(output, ""))
		if utf8.RuneCountInString(content) > agentPreviewMaxRunes {
			runes := []rune(content)
			content = string(runes[len(runes)-agentPreviewMaxRunes:])
		}
		s.writeJSON(w, http.StatusOK, map[string]any{
			"task_id":     taskID,
			"content":     content,
			"captured_at": time.Now().UTC(),
		})
	}
}

func (s *Server) agentsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		w.Header().Set("Content-Type", "application/json")

		if s.agents == nil {
			json.NewEncoder(w).Encode([]AgentResponse{})
			return
		}

		agents, err := s.agents.ListAgents(context.Background())
		if err != nil {
			http.Error(w, "failed to list agents", http.StatusInternalServerError)
			return
		}
		agents, err = s.filterAgents(r, agents)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if r.URL.Query().Get("view") == "compact" {
			json.NewEncoder(w).Encode(s.compactAgents(r.Context(), agents))
			return
		}

		// Fetch durations for all agent tasks.
		taskIDs := make([]string, len(agents))
		for i, a := range agents {
			taskIDs[i] = a.TaskID
		}
		durations, _ := s.agents.GetAgentDurations(context.Background(), taskIDs)

		resp := s.agentResponses(r.Context(), agents)
		var native []string
		for i, a := range agents {
			r := resp[i]
			r.Reeve = a.Reeve
			r.Unsandboxed = s.sandboxEnabled && !a.Sandboxed
			if d, ok := durations[a.TaskID]; ok {
				r.WorkingSeconds = d.Working.Seconds()
				r.WaitingSeconds = d.Waiting.Seconds()
				r.ErrorSeconds = d.Error.Seconds()
			}
			window, buckets := s.sparklineParams()
			timeline, tlErr := s.agents.GetStateTimeline(context.Background(), a.TaskID, window, buckets)
			if tlErr == nil {
				r.StateTimeline = timeline
			}
			if s.agents != nil {
				r.NotifyEnabled, _ = s.agents.GetTaskNotifyEnabled(context.Background(), a.TaskID)
				r.HasChimeraEndpoint = s.agents.HasChimeraEndpoint(context.Background(), a.TaskID)
			}
			if reading, ok := s.agentContexts.Context(a.TaskID); ok {
				r.ContextUsed, r.ContextWindow = reading.Used, reading.Window
			}
			if r.HasChimeraEndpoint && a.Status == "running" {
				native = append(native, a.TaskID)
			}
			resp[i] = r
		}
		s.agentContexts.Reconcile(native)
		if listsShells(r) {
			resp = append(resp, s.shellResponses(r.Context())...)
		}

		json.NewEncoder(w).Encode(resp)
	}
}

func (s *Server) agentNotifyHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPatch {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if s.agents == nil {
			http.Error(w, s.agentsUnavailable(), http.StatusServiceUnavailable)
			return
		}

		taskID := r.PathValue("task_id")
		if taskID == "" {
			http.Error(w, "task_id is required", http.StatusBadRequest)
			return
		}

		var req struct {
			Enabled bool `json:"enabled"`
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&req); err != nil {
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}

		if err := s.agents.SetTaskNotifyEnabled(context.Background(), taskID, req.Enabled); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		s.hub.Broadcast(WSMessage{Type: MsgAgentsChanged})

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]bool{"enabled": req.Enabled})
	}
}

func (s *Server) tasksHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			ctx := context.Background()
			columns, err := s.board.ListColumns(ctx)
			if err != nil {
				http.Error(w, "failed to list columns", http.StatusInternalServerError)
				return
			}
			resp := make(TasksResponse)
			for _, col := range columns {
				cards, err := s.board.ListCards(ctx, col.Name)
				if err != nil {
					http.Error(w, "failed to list cards", http.StatusInternalServerError)
					return
				}
				cardResp := make([]CardResponse, len(cards))
				for i, c := range cards {
					cardResp[i] = CardResponse{
						ID:     c.ID,
						Title:  c.Title,
						Status: c.Status,
					}
				}
				resp[col.Name] = cardResp
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(resp)
		case http.MethodPost:
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, "failed to read body", http.StatusBadRequest)
				return
			}
			var req struct {
				Title       string `json:"title"`
				Description string `json:"description"`
				Column      string `json:"column"`
				Priority    string `json:"priority"`
				WorkspaceID *int   `json:"workspace_id,omitempty"`
			}
			if err := json.Unmarshal(body, &req); err != nil {
				http.Error(w, "invalid JSON", http.StatusBadRequest)
				return
			}
			var raw map[string]json.RawMessage
			_ = json.Unmarshal(body, &raw)
			if _, specified := raw["workspace_id"]; !specified {
				req.WorkspaceID = s.defaultWorkspaceID
			}
			if req.Title == "" || req.Column == "" {
				http.Error(w, "title and column are required", http.StatusBadRequest)
				return
			}
			ctx := context.Background()
			card, err := s.board.CreateTask(ctx, req.Title, req.Description, req.Column, req.Priority, req.WorkspaceID)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			s.notifyTaskChanged(card.ID)
			resp := CardResponse{ID: card.ID, Title: card.Title, Priority: card.Priority, Status: card.Status}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			json.NewEncoder(w).Encode(resp)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
	}
}

type taskAgentService interface {
	CaptureOutput(context.Context, string) (string, error)
	DefaultAdapter() string
	GetTaskResumeSession(context.Context, string, string) (*service.TaskResumeSession, error)
	SpawnAgent(context.Context, string, int, int, ...service.AgentSpawnOptions) error
}

// newWorkDefaultsResolver resolves new work's defaults for a task's own
// repository.
type newWorkDefaultsResolver interface {
	NewWorkDefaultsFor(ctx context.Context, taskID string, opt service.AgentSpawnOptions) (service.NewWorkDefaults, error)
}

// messageQueuer sends a message to a running agent.
type messageQueuer interface {
	QueueMessage(ctx context.Context, taskID, message string) error
}

func (s *Server) taskAgentHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		agents, ok := s.agents.(taskAgentService)
		if !ok {
			http.Error(w, s.agentsUnavailable(), http.StatusServiceUnavailable)
			return
		}
		taskID := r.PathValue("id")
		if _, err := s.board.GetCard(r.Context(), taskID); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				http.Error(w, "task not found", http.StatusNotFound)
				return
			}
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		var req struct {
			AgentKind string `json:"agent_kind"`
			Account   string `json:"account"`
			// Model is an optional launch-scoped model override; empty keeps
			// adapter/profile defaults and tier behavior.
			Model string `json:"model"`
			// Tier is one of the agent tool's tiers; "" for none.
			Tier          string   `json:"tier"`
			WorkingDir    string   `json:"working_dir"`
			SessionPolicy string   `json:"session_policy"`
			Resources     []string `json:"resources"`
			Sandbox       *bool    `json:"sandbox"`
			// DockerHostNetwork lets the agent's containers use the host's
			// network (refused where it cannot apply). A running agent is
			// changed by restarting it, not here.
			DockerHostNetwork bool `json:"docker_host_network"`
			// Prompt is the agent's first message, or a message to the
			// agent already running.
			Prompt string `json:"prompt"`
			// Repo (owner/name) starts the agent in a fresh clone of the
			// repository at Ref, made for it, instead of a directory.
			Repo string `json:"repo"`
			Ref  string `json:"ref"`
			// Branch is the branch the clone ends on (legato/<task> when
			// empty): GitHub's when it exists, else made from Ref. In a
			// job clone that exists, a new branch at its commit, and its
			// current branch when empty.
			Branch string `json:"branch"`
			// CloneID starts the agent in a job clone that exists: the
			// next branch of a stack in the same folder.
			CloneID int64 `json:"clone_id"`
			// Slot is refused when named: only Legato starts agents in a
			// named slot.
			Slot string `json:"slot"`
			// Engram starts the agent as that engram; empty for none.
			Engram string `json:"engram"`
			// RememberEngram binds Engram to where the agent starts and
			// makes it the default there; with no engram, it clears the
			// default.
			RememberEngram bool `json:"remember_engram"`
			// HooksOff names managed hooks this agent is not given. A name
			// that is no managed hook is ignored, with a note on the task.
			HooksOff []string `json:"hooks_off"`
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&req); err != nil && err != io.EOF {
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}
		if service.IsNamedSlot(req.Slot) {
			http.Error(w, service.ErrNamedSlotRefused.Error(), http.StatusForbidden)
			return
		}
		if _, err := agents.CaptureOutput(r.Context(), taskID); err == nil {
			if msg := runningRefusal(r.Context(), agents, taskID, runningAsk{DockerHostNetwork: req.DockerHostNetwork, AgentKind: req.AgentKind, SessionPolicy: req.SessionPolicy, Account: req.Account, Model: req.Model}); msg != "" {
				http.Error(w, msg, http.StatusConflict)
				return
			}
			if prompt := strings.TrimSpace(req.Prompt); prompt != "" {
				queuer, ok := s.agents.(messageQueuer)
				if !ok {
					http.Error(w, "this server cannot message a running agent", http.StatusServiceUnavailable)
					return
				}
				if err := queuer.QueueMessage(r.Context(), taskID, prompt); err != nil {
					http.Error(w, err.Error(), http.StatusBadGateway)
					return
				}
			}
			s.writeJSON(w, http.StatusOK, map[string]any{"task_id": taskID, "created": false})
			return
		}
		// The spawn dialog writes paths under the home directory with a tilde.
		if s.directories != nil {
			req.WorkingDir = s.directories.Expand(req.WorkingDir)
		}
		req.Repo, req.Ref = strings.TrimSpace(req.Repo), strings.TrimSpace(req.Ref)
		if (req.Repo != "" || req.CloneID != 0) && req.WorkingDir != "" {
			http.Error(w, "give repo or clone_id, or working_dir, not both", http.StatusBadRequest)
			return
		}
		resources, err := s.resolveResources(r.Context(), req.Resources)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		opts := service.AgentSpawnOptions{Start: service.StartBoard, AgentKind: req.AgentKind, Account: strings.TrimSpace(req.Account), Model: strings.TrimSpace(req.Model), Tier: strings.TrimSpace(req.Tier), WorkingDir: req.WorkingDir, Repo: req.Repo, Ref: req.Ref, Branch: strings.TrimSpace(req.Branch), Clone: req.CloneID, Resources: resources, Unsandboxed: req.Sandbox != nil && !*req.Sandbox, Prompt: req.Prompt, Engram: strings.TrimSpace(req.Engram), DockerHostNetwork: req.DockerHostNetwork, HooksOff: req.HooksOff}
		if opts.Account != "" && opts.AgentKind == "" {
			opts.AgentKind = "claude-code"
			req.AgentKind = "claude-code"
		}
		if err := s.checkDockerHostNetwork(r.Context(), taskID, opts); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if req.SessionPolicy != "" && req.SessionPolicy != "resume" && req.SessionPolicy != "new" {
			http.Error(w, "session_policy must be resume or new", http.StatusBadRequest)
			return
		}
		saved, err := agents.GetTaskResumeSession(r.Context(), taskID, req.AgentKind)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if msg := applyAccountMove(&opts, saved, req.SessionPolicy); msg != "" {
			http.Error(w, msg, http.StatusConflict)
			return
		}
		opts.SessionPolicy = req.SessionPolicy
		if saved != nil && opts.SessionPolicy == "" {
			opts.SessionPolicy = "resume"
		}
		effectiveAdapter := req.AgentKind
		if opts.SessionPolicy == "resume" && saved != nil {
			effectiveAdapter = saved.AgentKind
			opts.AgentKind = saved.AgentKind
		} else if effectiveAdapter == "" {
			// The defaults of the task's own repository, as the spawn will
			// resolve them, not the global ones.
			effectiveAdapter = agents.DefaultAdapter()
			if resolver, ok := agents.(newWorkDefaultsResolver); ok && opts.SessionPolicy != "" {
				if defaults, err := resolver.NewWorkDefaultsFor(r.Context(), taskID, opts); err == nil && defaults.Agent != "" {
					effectiveAdapter = defaults.Agent
				}
			}
		}
		if opts.SessionPolicy != "" && !service.SupportsTaskResume(effectiveAdapter) {
			http.Error(w, "session_policy requires a resumable adapter", http.StatusBadRequest)
			return
		}
		needsSaved := opts.SessionPolicy == "resume" || (opts.SessionPolicy == "new" && effectiveAdapter == "chimera")
		if saved == nil && needsSaved {
			http.Error(w, "the task no longer has a "+effectiveAdapter+" session to "+opts.SessionPolicy, http.StatusConflict)
			return
		}
		if saved != nil {
			// The saved conversation by its storage too: after a move to
			// another account its ID is in both accounts' history.
			opts.ResumeSessionID, opts.ResumeWorkingDir, opts.ResumeStorageDir = saved.ID, saved.CWD, saved.StorageDir
		}
		if opts.WorkingDir == "" && opts.Repo == "" && opts.Clone == 0 {
			opts.WorkingDir, opts.WorkingDirDefaulted = s.workDir, true
			if opts.SessionPolicy == "resume" && opts.ResumeWorkingDir != "" {
				opts.WorkingDir = opts.ResumeWorkingDir
			}
		}
		if err := s.validateLaunchModel(r.Context(), taskID, opts); err != nil {
			http.Error(w, err.Error(), taskSpawnStatus(err))
			return
		}
		if away, ok := s.board.(interface {
			RefuseAway(ctx context.Context, taskID string) error
		}); ok {
			if err := away.RefuseAway(r.Context(), taskID); err != nil {
				http.Error(w, err.Error(), taskErrorStatus(err))
				return
			}
		}
		s.rememberEngram(r.Context(), req.RememberEngram, opts.WorkingDir, opts.Repo, opts.Engram)
		if startsInBackground(opts) {
			// A clone can take minutes: the agent is started in the
			// background and listed as preparing until it runs.
			title := taskID
			if card, err := s.board.GetCard(r.Context(), taskID); err == nil && card.Title != "" {
				title = card.Title
			}
			started := s.startInBackground(PreparingAgent{TaskID: taskID, Title: title, AgentKind: req.AgentKind, Repo: opts.Repo, CloneID: opts.Clone},
				func(ctx context.Context) error { return agents.SpawnAgent(ctx, taskID, 0, 0, opts) })
			if !started {
				http.Error(w, "the task's agent is being prepared already", http.StatusConflict)
				return
			}
			s.writeJSON(w, http.StatusAccepted, map[string]any{"task_id": taskID, "created": true, "preparing": true})
			return
		}
		var report service.SpawnReport
		if err := agents.SpawnAgent(service.WithSpawnReport(r.Context(), &report), taskID, 0, 0, opts); err != nil {
			http.Error(w, err.Error(), taskSpawnStatus(err))
			return
		}
		s.hub.Broadcast(WSMessage{Type: MsgAgentsChanged})
		s.writeJSON(w, http.StatusCreated, spawnResult(map[string]any{"task_id": taskID, "created": true}, report))
	}
}

// movesAccount says whether resuming saved on account would move it to
// another Claude account: a Claude Code conversation, and an account other
// than the one it ran on ("default" naming the implicit one).
func movesAccount(saved *service.TaskResumeSession, account string) bool {
	account = strings.TrimSpace(account)
	if saved == nil || saved.AgentKind != "claude-code" || account == "" {
		return false
	}
	if account == "default" {
		account = ""
	}
	current := ""
	if saved.AccountIdentity != nil {
		current = saved.AccountIdentity.Account
	}
	return account != current
}

// runningAsk is what a task agent request asks of an agent that may be
// running already.
type runningAsk struct {
	DockerHostNetwork bool
	AgentKind         string
	SessionPolicy     string
	Account           string
	Model             string
}

// runningRefusal is why a request cannot be made of the task's running
// agent here, "" when it can: its containers' network, launch model and
// account cannot be silently changed while it runs.
func runningRefusal(ctx context.Context, agents taskAgentService, taskID string, ask runningAsk) string {
	if ask.DockerHostNetwork {
		return "the agent is running: restart it with docker_host_network (POST /api/agents/" + taskID + "/restart) to change its containers' network"
	}
	if model := strings.TrimSpace(ask.Model); model != "" {
		return "the agent is running: switch its model in the panel or stop it to start a new session with model " + model
	}
	if ask.SessionPolicy != "resume" || strings.TrimSpace(ask.Account) == "" {
		return ""
	}
	if saved, _ := agents.GetTaskResumeSession(ctx, taskID, ask.AgentKind); !movesAccount(saved, ask.Account) {
		return ""
	}
	return "the agent is running: restart it with account (POST /api/agents/" + taskID + "/restart) to move its conversation to another Claude account"
}

// validateLaunchModel runs synchronous launch-model validation ahead of
// background clone spawns so invalid/conflicting models fail immediately.
func (s *Server) validateLaunchModel(ctx context.Context, taskID string, opts service.AgentSpawnOptions) error {
	if validator, ok := s.agents.(service.LaunchModelValidator); ok {
		return validator.ValidateLaunchModel(ctx, taskID, opts)
	}
	return nil
}

// taskSpawnStatus is the status of a task agent start that failed.
func taskSpawnStatus(err error) int {
	switch {
	case errors.Is(err, service.ErrTaskResumeConflict), errors.Is(err, service.ErrModelConflict):
		return http.StatusConflict
	case errors.Is(err, service.ErrDockerHostNetwork), errors.Is(err, service.ErrUnknownClaudeAccount), errors.Is(err, service.ErrInvalidModel):
		return http.StatusBadRequest
	}
	return taskErrorStatus(err)
}

// applyAccountMove makes an explicit resume naming another account move
// the saved conversation there, and refuses an implicit one: an account
// picker's value never moves a conversation by itself. It returns why a
// request is refused, "" otherwise.
func applyAccountMove(opts *service.AgentSpawnOptions, saved *service.TaskResumeSession, policy string) string {
	if !movesAccount(saved, opts.Account) {
		return ""
	}
	switch policy {
	case "resume":
		opts.ResumeAccount, opts.Account = opts.Account, ""
	case "":
		return "the task's saved conversation runs on another Claude account; to move it to " + opts.Account + ", send session_policy \"resume\" with account, or session_policy \"new\" to start a new conversation there"
	}
	return ""
}

// spawnResult adds what a spawn reported to its answer: the engram the
// agent started as, or why it started without the one asked for.
func spawnResult(body map[string]any, report service.SpawnReport) map[string]any {
	if report.TaskID != "" {
		body["task_id"] = report.TaskID
	}
	if report.Engram != "" {
		body["engram"] = report.Engram
	}
	if report.EngramWarning != "" {
		body["engram_warning"] = report.EngramWarning
	}
	return body
}

// checkDockerHostNetwork refuses, before anything starts, a spawn that asks
// for the host network where the agent service will not give it: a spawn
// started in the background would otherwise fail out of sight.
func (s *Server) checkDockerHostNetwork(ctx context.Context, taskID string, opts service.AgentSpawnOptions) error {
	if !opts.DockerHostNetwork {
		return nil
	}
	if checker, ok := s.agents.(interface {
		CheckDockerHostNetwork(ctx context.Context, taskID string, opt service.AgentSpawnOptions) error
	}); ok {
		return checker.CheckDockerHostNetwork(ctx, taskID, opts)
	}
	return nil
}
