package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// ---------- GET /api/board ----------

func (s *Server) boardHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}

		ctx := context.Background()
		view := parseWorkspaceView(r.URL.Query().Get("workspace"))

		columns, err := s.board.ListColumns(ctx)
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, "failed to list columns")
			return
		}

		resp := BoardResponse{
			Columns: make([]ColumnResponse, len(columns)),
			Workers: s.boardWorkers(ctx),
		}

		allTaskIDs := make([]string, 0, 64)
		type ref struct{ col, card int }
		cardRefs := make(map[string]ref)

		for i, col := range columns {
			cards, err := s.board.ListCardsByWorkspace(ctx, col.Name, view)
			if err != nil {
				s.writeError(w, http.StatusInternalServerError, "failed to list cards")
				return
			}
			cardResp := make([]CardResponse, len(cards))
			for j, c := range cards {
				cardResp[j] = CardResponse{
					ID:             c.ID,
					Title:          c.Title,
					Priority:       c.Priority,
					IssueType:      c.IssueType,
					Status:         c.Status,
					Provider:       c.Provider,
					RemoteID:       c.RemoteID,
					SourceURL:      c.URL,
					BlockedBy:      c.BlockedBy,
					Milestone:      c.Milestone,
					Labels:         c.Labels,
					HasWarning:     c.HasWarning,
					HasWorktree:    c.HasWorktree,
					WorkspaceID:    c.WorkspaceID,
					WorkspaceName:  c.WorkspaceName,
					WorkspaceColor: c.WorkspaceColor,
				}
				if c.HandedOffFrom != nil {
					cardResp[j].HandoffFrom = &HandoffFromResponse{Main: c.HandedOffFrom.MainName, MainTaskID: c.HandedOffFrom.MainTaskID}
				}
				cardResp[j].Away = awayResponse(c.Away)
				allTaskIDs = append(allTaskIDs, c.ID)
				cardRefs[c.ID] = ref{col: i, card: j}
			}
			resp.Columns[i] = ColumnResponse{Name: col.Name, Cards: cardResp}
		}

		// durations
		if s.agents != nil && len(allTaskIDs) > 0 {
			durations, _ := s.agents.GetTaskDurations(ctx, allTaskIDs)
			for id, d := range durations {
				if r, ok := cardRefs[id]; ok {
					resp.Columns[r.col].Cards[r.card].WorkingSeconds = d.Working.Seconds()
					resp.Columns[r.col].Cards[r.card].WaitingSeconds = d.Waiting.Seconds()
					resp.Columns[r.col].Cards[r.card].ErrorSeconds = d.Error.Seconds()
				}
			}
		}

		// agent states
		var agents []service.AgentSession
		if s.agents != nil && len(allTaskIDs) > 0 {
			agents, _ = s.agents.ListAgents(ctx)
			for id, summary := range service.SummarizeRelatedAgents(agents) {
				if r, ok := cardRefs[id]; ok {
					// The main agent's own state: a named slot that waits
					// says so in needs_you.
					state := summary.State
					if summary.Count > 0 {
						state = summary.MainState
					}
					resp.Columns[r.col].Cards[r.card].AgentActive = summary.Active
					resp.Columns[r.col].Cards[r.card].AgentState = state
					resp.Columns[r.col].Cards[r.card].AgentHookGate = summary.HookGate
					resp.Columns[r.col].Cards[r.card].AgentKind = summary.Kind
					resp.Columns[r.col].Cards[r.card].AgentEngram = summary.Engram
					resp.Columns[r.col].Cards[r.card].SlotAgents = summary.Slots
					resp.Columns[r.col].Cards[r.card].Stage = summary.Stage
					resp.Columns[r.col].Cards[r.card].StageReason = summary.StageReason
					resp.Columns[r.col].Cards[r.card].Glance = summary.Glance
					resp.Columns[r.col].Cards[r.card].WaitingOn = summary.WaitingOn
					resp.Columns[r.col].Cards[r.card].WaitingSince = summary.WaitingSince
				}
			}
		}

		work := s.showCardWork(ctx, resp.Columns, allTaskIDs)

		// What waits on the operator, by task.
		if len(allTaskIDs) > 0 {
			for id, needs := range s.needsYouByTask(ctx, agents, work) {
				if r, ok := cardRefs[id]; ok {
					resp.Columns[r.col].Cards[r.card].NeedsYou = needs
				}
			}
		}

		// Review tour badges.
		if reviews, ok := s.reviews.(interface {
			ReviewBadgeStates(context.Context) (map[string]service.ReviewBadgeState, error)
		}); ok {
			if states, stateErr := reviews.ReviewBadgeStates(ctx); stateErr == nil {
				for id, state := range states {
					if ref, exists := cardRefs[id]; exists {
						resp.Columns[ref.col].Cards[ref.card].ReviewTourID = state.TourID
						resp.Columns[ref.col].Cards[ref.card].ReviewName = state.Name
						resp.Columns[ref.col].Cards[ref.card].ReviewReady = state.Ready
						resp.Columns[ref.col].Cards[ref.card].ReviewUnreviewed = state.Unreviewed
					}
				}
			}
		}

		// PR metadata
		for _, id := range allTaskIDs {
			if r, ok := cardRefs[id]; ok {
				s.enrichPRMeta(ctx, id, &resp.Columns[r.col].Cards[r.card])
			}
		}

		// swarm stats
		if s.swarm != nil {
			for _, id := range allTaskIDs {
				if r, ok := cardRefs[id]; ok {
					if stats := computeSwarmStats(ctx, s.swarm, id); stats != nil {
						resp.Columns[r.col].Cards[r.card].SwarmStats = stats
					}
				}
			}
		}

		// workspaces
		workspaces, err := s.board.ListWorkspaces(ctx)
		if err == nil {
			resp.Workspaces = make([]WorkspaceResponse, len(workspaces))
			for i, w := range workspaces {
				resp.Workspaces[i] = WorkspaceResponse{ID: w.ID, Name: w.Name, Color: w.Color}
			}
		}

		s.writeJSON(w, http.StatusOK, resp)
	}
}

func parseWorkspaceView(raw string) store.WorkspaceView {
	switch raw {
	case "", "all":
		return store.WorkspaceView{Kind: store.ViewAll}
	case "unassigned":
		return store.WorkspaceView{Kind: store.ViewUnassigned}
	default:
		if id, err := strconv.Atoi(raw); err == nil {
			return store.WorkspaceView{Kind: store.ViewWorkspace, WorkspaceID: id}
		}
		return store.WorkspaceView{Kind: store.ViewAll}
	}
}

func (s *Server) enrichPRMeta(ctx context.Context, taskID string, card *CardResponse) {
	detail, err := s.board.GetCard(ctx, taskID)
	if err != nil || detail == nil {
		return
	}
	stewards, _ := s.reviewLoops.(ReviewStewardStates)
	for _, pr := range detail.PullRequests {
		row := prMetaResponse(pr)
		if stewards != nil && pr.Repo != "" && pr.PRNumber > 0 {
			row.Steward = stewards.StewardState(ctx, pr.Repo, pr.PRNumber)
		}
		card.PullRequests = append(card.PullRequests, row)
	}
}

func prMetaResponse(pr service.PRMetaView) PRMetaResponse {
	return PRMetaResponse{
		Repo: pr.Repo, Branch: pr.Branch, PRNumber: pr.PRNumber, PRURL: pr.PRURL, State: pr.State,
		IsDraft: pr.IsDraft, ReviewDecision: pr.ReviewDecision, CheckStatus: pr.CheckStatus,
		Status: statusOf(pr), CommentCount: pr.CommentCount, Base: pr.Base, Pinned: pr.Pinned, MatchMethod: pr.MatchMethod,
		SyncOutcome: pr.SyncOutcome, SyncError: pr.SyncError,
	}
}

// statusOf is where a task's pull request stands; nil for a PR field that
// names none.
func statusOf(pr service.PRMetaView) *service.PRStatusView {
	if pr.PRNumber == 0 || pr.Status.State == "" {
		return nil
	}
	status := pr.Status
	return &status
}

func computeSwarmStats(ctx context.Context, swarm SwarmService, parentID string) *SwarmStatsResponse {
	subs, err := swarm.ListSubtaskInfos(ctx, parentID)
	if err != nil || len(subs) == 0 {
		return nil
	}
	stats := &SwarmStatsResponse{Total: len(subs)}
	for _, sub := range subs {
		switch sub.Status {
		case "done":
			stats.Done++
		case "reporting":
			stats.InReview++
		case "in_progress":
			stats.Building++
		case "queued":
			stats.Queued++
		case "cancelled":
			stats.Rejected++
		}
	}
	return stats
}

// ---------- GET /api/workspaces and POST /api/workspaces ----------

func (s *Server) workspacesHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			ctx := context.Background()
			workspaces, err := s.board.ListWorkspaces(ctx)
			if err != nil {
				s.writeError(w, http.StatusInternalServerError, "failed to list workspaces")
				return
			}
			resp := make([]WorkspaceResponse, len(workspaces))
			for i, w := range workspaces {
				resp[i] = WorkspaceResponse{ID: w.ID, Name: w.Name, Color: w.Color}
			}
			s.writeJSON(w, http.StatusOK, resp)
		case http.MethodPost:
			var req struct {
				Name  string `json:"name"`
				Color string `json:"color,omitempty"`
			}
			// Read the whole body and Unmarshal it: Decode alone
			// would accept a second JSON value (or garbage) after
			// the first and create a row from a malformed request.
			body, err := io.ReadAll(r.Body)
			if err != nil {
				s.writeError(w, http.StatusBadRequest, "failed to read body")
				return
			}
			if err := json.Unmarshal(body, &req); err != nil {
				s.writeError(w, http.StatusBadRequest, "invalid JSON")
				return
			}
			created, alreadyExists, err := s.board.CreateWorkspace(r.Context(), service.CreateWorkspaceInput{Name: req.Name, Color: req.Color})
			if err != nil {
				if errors.Is(err, service.ErrInvalidWorkspace) {
					s.writeError(w, http.StatusBadRequest, err.Error())
					return
				}
				s.writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			resp := WorkspaceResponse{ID: created.ID, Name: created.Name, Color: created.Color}
			if alreadyExists {
				// The name is taken: say which workspace holds it, so
				// the caller can select it instead of creating one.
				s.writeJSON(w, http.StatusConflict, map[string]any{
					"error":    "a workspace named " + strconv.Quote(created.Name) + " already exists",
					"existing": resp,
				})
				return
			}
			s.writeJSON(w, http.StatusCreated, resp)
		default:
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	}
}

// ---------- GET /api/tasks/{id} ----------

func (s *Server) taskHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if id == "" {
			s.writeError(w, http.StatusBadRequest, "task id is required")
			return
		}
		ctx := context.Background()

		switch r.Method {
		case http.MethodGet:
			if r.URL.Query().Get("format") == "full" {
				text, err := s.board.ExportCardContext(ctx, id, service.ExportFormatFull)
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						s.writeError(w, http.StatusNotFound, "task not found")
						return
					}
					s.writeError(w, http.StatusInternalServerError, err.Error())
					return
				}
				w.Header().Set("Content-Type", "text/plain")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(text))
				return
			}

			detail, err := s.board.GetCard(ctx, id)
			if err != nil {
				if errors.Is(err, store.ErrNotFound) {
					s.writeError(w, http.StatusNotFound, "task not found")
					return
				}
				s.writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			if detail == nil {
				s.writeError(w, http.StatusNotFound, "task not found")
				return
			}
			if r.URL.Query().Get("view") == "summary" {
				s.writeJSON(w, http.StatusOK, taskSummary(detail, s.cardWork(r.Context(), detail.ID)[detail.ID]))
				return
			}
			resp := cardDetailToResponse(detail)
			resp.Work = s.cardWork(r.Context(), detail.ID)[detail.ID]
			s.writeJSON(w, http.StatusOK, resp)

		case http.MethodPatch:
			body, err := io.ReadAll(r.Body)
			if err != nil {
				s.writeError(w, http.StatusBadRequest, "failed to read body")
				return
			}
			var req struct {
				Title       *string `json:"title,omitempty"`
				Description *string `json:"description,omitempty"`
				WorkspaceID *int    `json:"workspace_id,omitempty"`
				Column      *string `json:"column,omitempty"`
				// Before places the card, in its column (after any move),
				// just before that card; null or "" places it last.
				Before   *string        `json:"before,omitempty"`
				Metadata map[string]any `json:"metadata,omitempty"`
			}
			if err := json.Unmarshal(body, &req); err != nil {
				s.writeError(w, http.StatusBadRequest, "invalid JSON")
				return
			}
			var raw map[string]json.RawMessage
			_ = json.Unmarshal(body, &raw)
			mutated := false
			defer func() {
				if mutated {
					s.notifyTaskChanged(id)
				}
			}()

			if req.Title != nil {
				if err := s.board.UpdateTaskTitle(ctx, id, *req.Title); err != nil {
					if errors.Is(err, store.ErrNotFound) {
						s.writeError(w, http.StatusNotFound, "task not found")
						return
					}
					s.writeError(w, taskErrorStatus(err), err.Error())
					return
				}
				mutated = true
			}
			if req.Description != nil {
				if err := s.board.UpdateTaskDescription(ctx, id, *req.Description); err != nil {
					if errors.Is(err, store.ErrNotFound) {
						s.writeError(w, http.StatusNotFound, "task not found")
						return
					}
					s.writeError(w, taskErrorStatus(err), err.Error())
					return
				}
				mutated = true
			}
			if _, ok := raw["workspace_id"]; ok {
				if err := s.board.UpdateTaskWorkspace(ctx, id, req.WorkspaceID); err != nil {
					if errors.Is(err, store.ErrNotFound) {
						s.writeError(w, http.StatusNotFound, "task not found")
						return
					}
					s.writeError(w, taskErrorStatus(err), err.Error())
					return
				}
				mutated = true
			}
			if req.Metadata != nil {
				metadata, ok := s.board.(service.TaskMetadataService)
				if !ok {
					s.writeError(w, http.StatusNotImplemented, "task metadata is not supported")
					return
				}
				for path, value := range req.Metadata {
					if err := metadata.SetTaskMetadata(ctx, id, path, value); err != nil {
						s.writeError(w, http.StatusBadRequest, err.Error())
						return
					}
					mutated = true
				}
			}
			if req.Column != nil {
				var err error
				if mover, ok := s.sync.(service.CardMoveSync); ok {
					err = mover.PushMove(ctx, id, *req.Column)
				} else {
					err = s.board.MoveCard(ctx, id, *req.Column)
				}
				if err != nil {
					if errors.Is(err, store.ErrNotFound) {
						s.writeError(w, http.StatusNotFound, "task not found")
						return
					}
					s.writeError(w, taskErrorStatus(err), err.Error())
					return
				}
				mutated = true
			}
			if _, ok := raw["before"]; ok {
				before := ""
				if req.Before != nil {
					before = *req.Before
				}
				err := s.board.PlaceCard(ctx, id, before)
				switch {
				case err == nil:
					mutated = true
				case errors.Is(err, store.ErrConflict) && req.Column != nil:
					// The move is made; a neighbour that left the column
					// since the board was drawn only costs the card its
					// place, and it stays last, where the move put it.
					log.Printf("task %s: moved to %s, left last: %v", id, *req.Column, err)
				case errors.Is(err, store.ErrNotFound):
					s.writeError(w, http.StatusNotFound, "task not found")
					return
				case errors.Is(err, store.ErrConflict):
					s.writeError(w, http.StatusConflict, err.Error())
					return
				default:
					s.writeError(w, taskErrorStatus(err), err.Error())
					return
				}
			}
			response := struct {
				Status   string                         `json:"status"`
				Triggers []store.WorkflowTriggerRequest `json:"triggers,omitempty"`
			}{Status: "ok"}
			if req.Column != nil && s.workflowTriggers != nil {
				transition, err := s.workflowTriggers.LatestTransitionForTask(ctx, id)
				if err != nil {
					s.writeError(w, http.StatusInternalServerError, "workflow trigger capture failed: "+err.Error())
					return
				}
				if err := s.workflowTriggers.CaptureTransition(ctx, transition.ID); err != nil {
					s.writeError(w, http.StatusInternalServerError, "workflow trigger capture failed: "+err.Error())
					return
				}
				requests, err := s.workflowTriggers.RequestsForTransition(ctx, transition.ID)
				if err != nil {
					s.writeError(w, http.StatusInternalServerError, err.Error())
					return
				}
				response.Triggers = requests
			}
			s.writeJSON(w, http.StatusOK, response)

		case http.MethodDelete:
			if err := s.board.DeleteTask(ctx, id); err != nil {
				if errors.Is(err, store.ErrNotFound) {
					s.writeError(w, http.StatusNotFound, "task not found")
					return
				}
				s.writeError(w, taskErrorStatus(err), err.Error())
				return
			}
			s.notifyTaskChanged(id)
			s.writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})

		default:
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		}
	}
}

// taskErrorStatus is the status of a failed change to a task: 409 for a
// task away on a worker, which changes only there, and for a handed-off
// card a worker will not archive or delete, else 500.
func taskErrorStatus(err error) int {
	if errors.Is(err, service.ErrTaskAway) || errors.Is(err, service.ErrTaskHandedOff) {
		return http.StatusConflict
	}
	if status := spawnRefusalStatus(err); status != 0 {
		return status
	}
	return http.StatusInternalServerError
}

// spawnRefusalStatus is the status of a spawn refused because its agent
// tool cannot start (the doctor's check, with its fix in the message), or 0.
func spawnRefusalStatus(err error) int {
	var unavailable *service.AgentToolUnavailableError
	if errors.As(err, &unavailable) {
		return http.StatusFailedDependency
	}
	return 0
}

func cardDetailToResponse(d *service.CardDetail) CardDetailResponse {
	resp := CardDetailResponse{
		ID:                  d.ID,
		Title:               d.Title,
		DescriptionMD:       d.DescriptionMD,
		LocalDescriptionMD:  d.LocalDescriptionMD,
		RemoteDescriptionMD: d.RemoteDescriptionMD,
		Status:              d.Status,
		Priority:            d.Priority,
		Provider:            d.Provider,
		RemoteID:            d.RemoteID,
		RemoteMeta:          d.RemoteMeta,
		Metadata:            d.Metadata,
		WorkspaceID:         d.WorkspaceID,
		HasChimeraSession:   d.HasChimeraSession,
		ResumableAgentKinds: append([]string{}, d.ResumableAgentKinds...),
		SwarmActiveStep:     d.SwarmActiveStep,
		SwarmStepNames:      d.SwarmStepNames,
		CreatedAt:           d.CreatedAt.Format(time.RFC3339),
		UpdatedAt:           d.UpdatedAt.Format(time.RFC3339),
		Notes:               d.Notes,
	}
	if d.Worktree != nil {
		resp.Worktree = &TaskWorktreeResponse{
			PrimaryDir: d.Worktree.PrimaryDir,
			Path:       d.Worktree.Path,
			Branch:     d.Worktree.Branch,
			BaseBranch: d.Worktree.BaseBranch,
		}
	}
	if d.CodeContext != nil {
		resp.CodeContext = &CodeContextResponse{
			Repo: d.CodeContext.Repo, Branch: d.CodeContext.Branch, HeadSHA: d.CodeContext.HeadSHA,
			WorkingDir: d.CodeContext.WorkingDir, BaseBranch: d.CodeContext.BaseBranch,
			RepoSource: d.CodeContext.RepoSource, BranchSource: d.CodeContext.BranchSource,
		}
	}
	if d.PRMeta != nil {
		meta := prMetaResponse(*d.PRMeta)
		resp.PRMeta = &meta
	}
	resp.PullRequests = make([]PRMetaResponse, 0, len(d.PullRequests))
	for _, pr := range d.PullRequests {
		resp.PullRequests = append(resp.PullRequests, prMetaResponse(pr))
	}
	resp.TrackedBranches = make([]TrackedBranchResponse, 0, len(d.Branches))
	for _, b := range d.Branches {
		branch := TrackedBranchResponse{Repo: b.Repo, Branch: b.Branch, Source: b.Source}
		if b.PR != nil {
			pr := prMetaResponse(*b.PR)
			branch.PR = &pr
		}
		resp.TrackedBranches = append(resp.TrackedBranches, branch)
	}
	return resp
}

// ---------- POST /api/tasks/{id}/archive ----------

func (s *Server) archiveTaskHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		id := r.PathValue("id")
		ctx := context.Background()
		if err := s.board.ArchiveTask(ctx, id); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				s.writeError(w, http.StatusNotFound, "task not found")
				return
			}
			s.writeError(w, taskErrorStatus(err), err.Error())
			return
		}
		s.notifyTaskChanged(id)
		s.writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

func (s *Server) archivedTasksHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		cards, err := s.board.ListArchivedTasks(r.Context())
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		response := make([]CardResponse, len(cards))
		for i, card := range cards {
			response[i] = CardResponse{ID: card.ID, Title: card.Title, Priority: card.Priority, IssueType: card.IssueType, Status: card.Status, Provider: card.Provider, HasWarning: card.HasWarning, WorkspaceName: card.WorkspaceName, WorkspaceColor: card.WorkspaceColor}
		}
		s.writeJSON(w, http.StatusOK, response)
	}
}

func (s *Server) restoreTaskHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		id := r.PathValue("id")
		if err := s.board.RestoreTask(r.Context(), id); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				s.writeError(w, http.StatusNotFound, "archived task not found")
				return
			}
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.notifyTaskChanged(id)
		s.writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

// ---------- POST /api/board/archive-done ----------

func (s *Server) archiveDoneHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		ctx := context.Background()
		count, err := s.board.ArchiveDoneCards(ctx)
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		if count > 0 {
			s.notifyTaskChanged("")
		}
		s.writeJSON(w, http.StatusOK, ArchiveDoneResponse{Archived: count})
	}
}

// ---------- GET /api/tasks/search ----------

func (s *Server) searchTasksHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if len(q) < 2 {
			s.writeJSON(w, http.StatusOK, []CardResponse{})
			return
		}
		ctx := context.Background()
		cards, err := s.board.SearchCards(ctx, q)
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		resp := make([]CardResponse, len(cards))
		for i, c := range cards {
			resp[i] = CardResponse{
				ID:        c.ID,
				Title:     c.Title,
				Priority:  c.Priority,
				IssueType: c.IssueType,
				Status:    c.Status,
			}
		}
		s.writeJSON(w, http.StatusOK, resp)
	}
}

// ---------- POST /api/tasks/{id}/link-pr ----------

func (s *Server) linkPRHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.prTracking == nil {
			s.writeError(w, http.StatusServiceUnavailable, "pr tracking service not available")
			return
		}
		id := r.PathValue("id")
		var req struct {
			Owner    string `json:"owner"`
			Repo     string `json:"repo"`
			PRNumber int    `json:"pr_number"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			s.writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		if req.Owner == "" || req.Repo == "" || req.PRNumber <= 0 {
			s.writeError(w, http.StatusBadRequest, "owner, repo and pr_number are required")
			return
		}
		ctx := context.Background()
		if err := s.prTracking.LinkPR(ctx, id, req.Owner, req.Repo, req.PRNumber); err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

func (s *Server) prTaskActions(w http.ResponseWriter) (service.PRTaskActions, bool) {
	if s.prTracking == nil {
		s.writeError(w, http.StatusServiceUnavailable, "PR tracking service not available")
		return nil, false
	}
	actions, ok := s.prTracking.(service.PRTaskActions)
	if !ok {
		s.writeError(w, http.StatusServiceUnavailable, "targeted PR actions not available")
		return nil, false
	}
	return actions, true
}

func (s *Server) codeContextHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		actions, ok := s.prTaskActions(w)
		if !ok {
			return
		}
		var context store.CodeContext
		if err := json.NewDecoder(r.Body).Decode(&context); err != nil {
			s.writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		parts := strings.Split(context.Repo, "/")
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			s.writeError(w, http.StatusBadRequest, "repo must be owner/name")
			return
		}
		context.RepoSource, context.BranchSource = "manual", "manual"
		if err := actions.SetCodeContext(r.Context(), r.PathValue("id"), &context); err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

func (s *Server) refreshPRHandler() http.HandlerFunc {
	return s.targetedPRHandler(func(ctx context.Context, actions service.PRTaskActions, taskID string) error {
		return actions.RefreshPR(ctx, taskID)
	})
}

func (s *Server) rediscoverPRHandler() http.HandlerFunc {
	return s.targetedPRHandler(func(ctx context.Context, actions service.PRTaskActions, taskID string) error {
		return actions.RediscoverPR(ctx, taskID)
	})
}

func (s *Server) targetedPRHandler(action func(context.Context, service.PRTaskActions, string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		actions, ok := s.prTaskActions(w)
		if !ok {
			return
		}
		if err := action(r.Context(), actions, r.PathValue("id")); err != nil {
			s.writeError(w, http.StatusBadGateway, err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

// ---------- GET /api/tasks/{id}/pr-preview ----------

func (s *Server) prPreviewHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.prTracking == nil {
			s.writeError(w, http.StatusServiceUnavailable, "pr tracking service not available")
			return
		}
		owner := r.URL.Query().Get("owner")
		repo := r.URL.Query().Get("repo")
		numberStr := r.URL.Query().Get("number")
		if owner == "" || repo == "" || numberStr == "" {
			s.writeError(w, http.StatusBadRequest, "owner, repo and number are required")
			return
		}
		number, err := strconv.Atoi(numberStr)
		if err != nil || number <= 0 {
			s.writeError(w, http.StatusBadRequest, "invalid pr number")
			return
		}
		status, err := s.prTracking.FetchPRByNumber(owner, repo, number)
		if err != nil {
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		preview := PRPreviewResponse{
			Number:       status.Number,
			URL:          status.URL,
			State:        status.State,
			IsDraft:      status.IsDraft,
			CommentCount: status.CommentCount,
			HeadBranch:   status.HeadBranch,
			Title:        status.Title,
		}
		if reader, ok := s.prTracking.(service.PRStatusReader); ok {
			if view, err := reader.ReadPRStatus(r.Context(), owner+"/"+repo, number); err == nil {
				preview.Status, preview.CheckStatus, preview.ReviewDecision = &view, view.CheckWord(), view.ReviewDecision
			}
		}
		s.writeJSON(w, http.StatusOK, preview)
	}
}

// ---------- POST /api/tasks/{id}/unlink-pr ----------

func (s *Server) unlinkPRHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.prTracking == nil {
			s.writeError(w, http.StatusServiceUnavailable, "pr tracking service not available")
			return
		}
		id := r.PathValue("id")
		ctx := context.Background()
		if err := s.prTracking.UnlinkBranch(ctx, id); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				s.writeError(w, http.StatusNotFound, "task not found")
				return
			}
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}

// ---------- GET /api/remote/search ----------

func (s *Server) remoteSearchHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.sync == nil {
			s.writeError(w, http.StatusServiceUnavailable, "sync service not available")
			return
		}
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if len(q) < 2 {
			s.writeJSON(w, http.StatusOK, []RemoteSearchResultResponse{})
			return
		}
		ctx := context.Background()
		results, err := s.sync.SearchRemote(ctx, q)
		if err != nil {
			s.writeError(w, remoteErrorStatus(err), err.Error())
			return
		}
		resp := make([]RemoteSearchResultResponse, len(results))
		for i, r := range results {
			resp[i] = RemoteSearchResultResponse{
				ID:        r.ID,
				Summary:   r.Summary,
				Status:    r.Status,
				Priority:  r.Priority,
				IssueType: r.IssueType,
				Provider:  r.Provider,
			}
		}
		s.writeJSON(w, http.StatusOK, resp)
	}
}

// remoteErrorStatus is the status of a search or import that failed: 503
// when no provider (or not the one named) is connected, 409 for a key
// another provider owns.
func remoteErrorStatus(err error) int {
	switch {
	case errors.Is(err, service.ErrNoTicketProvider):
		return http.StatusServiceUnavailable
	case errors.Is(err, service.ErrTicketKeyTaken):
		return http.StatusConflict
	case errors.Is(err, service.ErrUnknownColumn):
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

// ---------- POST /api/remote/import ----------

func (s *Server) remoteImportHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.sync == nil {
			s.writeError(w, http.StatusServiceUnavailable, "sync service not available")
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			s.writeError(w, http.StatusBadRequest, "failed to read body")
			return
		}
		var req struct {
			TicketID string `json:"ticket_id"`
			// Provider is the ticket's source; "" is the only one connected.
			Provider    string `json:"provider,omitempty"`
			WorkspaceID *int   `json:"workspace_id,omitempty"`
			// Column is where the task starts; "" is the provider's mapping.
			Column string `json:"column,omitempty"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			s.writeError(w, http.StatusBadRequest, "invalid JSON")
			return
		}
		var raw map[string]json.RawMessage
		_ = json.Unmarshal(body, &raw)
		if _, specified := raw["workspace_id"]; !specified {
			req.WorkspaceID = s.defaultImportWorkspaceID
		}
		if req.TicketID == "" {
			s.writeError(w, http.StatusBadRequest, "ticket_id is required")
			return
		}
		ctx := context.Background()
		card, err := s.sync.ImportRemoteTask(ctx, req.Provider, req.TicketID, service.ImportRemoteTaskOptions{WorkspaceID: req.WorkspaceID, Column: req.Column})
		if err != nil {
			s.writeError(w, remoteErrorStatus(err), err.Error())
			return
		}
		resp := CardResponse{
			ID:             card.ID,
			Title:          card.Title,
			Priority:       card.Priority,
			Status:         card.Status,
			Provider:       card.Provider,
			WorkspaceID:    card.WorkspaceID,
			WorkspaceName:  card.WorkspaceName,
			WorkspaceColor: card.WorkspaceColor,
		}
		s.writeJSON(w, http.StatusCreated, resp)
	}
}

// ---------- GET /api/repo/detect ----------

func (s *Server) detectRepoHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		if s.prTracking == nil {
			s.writeError(w, http.StatusServiceUnavailable, "pr tracking service not available")
			return
		}
		owner, repo, err := s.prTracking.DetectRepo()
		if err != nil || owner == "" || repo == "" {
			s.writeError(w, http.StatusNotFound, "repo not detectable")
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]string{"owner": owner, "repo": repo})
	}
}

func (s *Server) taskActivityHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			s.writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		activityService, ok := s.board.(service.TaskActivityService)
		if !ok {
			s.writeError(w, http.StatusServiceUnavailable, "task activity unavailable")
			return
		}
		activity, err := activityService.TaskActivity(r.Context(), r.PathValue("id"))
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				s.writeError(w, http.StatusNotFound, "task not found")
				return
			}
			s.writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		// Its runs say they need the operator as every list of runs does.
		runs := make([]*store.WorkflowRun, len(activity.WorkflowRuns))
		for i := range activity.WorkflowRuns {
			runs[i] = &activity.WorkflowRuns[i].Run
		}
		s.showRuns(r.Context(), runs...)
		s.writeJSON(w, http.StatusOK, activity)
	}
}

// needsYouByTask is what waits on the operator for each task, from
// Attention's open items, the cards' work, the pending approvals, the agents and
// the interrupted agents; each source left out when its service is missing.
func (s *Server) needsYouByTask(ctx context.Context, agents []service.AgentSession, work map[string]*service.CardWork) map[string]*service.CardNeedsYou {
	readers := service.NeedsYouReaders{Attention: s.attention, Approvals: s.approvals}
	readers.Interrupted, _ = s.agents.(service.InterruptedAgents)
	src, _ := readers.Read(ctx, agents)
	src.Work = work
	return service.NeedsYouByTask(src)
}
