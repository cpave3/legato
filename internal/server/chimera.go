package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/cpave3/legato/internal/engine/chimera"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// nativeAgentKinds are the adapters whose sessions can be driven through the
// native protocol, by the name shown in messages about them.
var nativeAgentKinds = map[string]string{
	"chimera":     "Chimera",
	"claude-code": "Claude Code",
	"codex":       "Codex",
	"antigravity": "Antigravity",
	"pi":          "Pi",
	"quaver":      "Quaver",
}

func (s *Server) chimeraDiscoverHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if s.agents == nil {
			http.Error(w, "agent service not available", http.StatusServiceUnavailable)
			return
		}
		taskID := r.PathValue("task_id")
		session, err := s.agents.GetAgentSession(r.Context(), taskID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				http.Error(w, "active agent not found", http.StatusNotFound)
				return
			}
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		// Chimera sessions serve the native protocol themselves; a Claude Code
		// session serves it through the bridge its Legato mod starts, and a
		// Codex session through the bridge `legato agent codex` starts, and an
		// Antigravity session through `legato agent acp`, its pane's process.
		native := nativeAgentKinds[session.AgentKind]
		if native == "" || session.Status != "running" {
			http.Error(w, "native upgrade requires an active Chimera, Claude Code, Codex, Antigravity, Pi or Quaver agent", http.StatusConflict)
			return
		}
		if session.ChimeraEndpoint != nil || session.ChimeraSessionID != nil {
			http.Error(w, native+" agent is already native", http.StatusConflict)
			return
		}
		if err := s.agents.DiscoverChimera(service.WithOperatorUpgrade(r.Context()), taskID); err != nil {
			switch {
			case errors.Is(err, service.ErrChimeraDiscoveryNotFound) && session.AgentKind == "claude-code":
				http.Error(w, "no live Claude Code bridge for this task was found; the session may not have loaded the Legato mod", http.StatusNotFound)
			case errors.Is(err, service.ErrChimeraDiscoveryNotFound) && session.AgentKind == "antigravity":
				http.Error(w, "no live Antigravity bridge for this task was found; its terminal says why", http.StatusNotFound)
			case errors.Is(err, service.ErrChimeraDiscoveryNotFound) && (session.AgentKind == "pi" || session.AgentKind == "quaver"):
				http.Error(w, "no live "+native+" bridge for this task was found; its terminal says why", http.StatusNotFound)
			case errors.Is(err, service.ErrChimeraDiscoveryNotFound) && session.AgentKind == "codex":
				http.Error(w, "no live Codex bridge for this task was found; the session may have started plain codex (its terminal says why)", http.StatusNotFound)
			case errors.Is(err, service.ErrChimeraDiscoveryNotFound):
				http.Error(w, "no live Chimera instance for this task was found", http.StatusNotFound)
			case errors.Is(err, service.ErrChimeraDiscoveryAmbiguous):
				http.Error(w, "multiple live Chimera instances match this task", http.StatusConflict)
			default:
				http.Error(w, err.Error(), http.StatusInternalServerError)
			}
			return
		}
		s.writeJSON(w, http.StatusOK, map[string]any{"task_id": taskID, "upgraded": true})
	}
}

func (s *Server) chimeraDowngradeHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if s.agents == nil {
			http.Error(w, "agent service not available", http.StatusServiceUnavailable)
			return
		}
		taskID := r.PathValue("task_id")
		agentSession, err := s.agents.GetAgentSession(r.Context(), taskID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				http.Error(w, "active agent not found", http.StatusNotFound)
				return
			}
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if agentSession.ChimeraEndpoint == nil || agentSession.ChimeraSessionID == nil {
			http.Error(w, "agent is already using tmux", http.StatusConflict)
			return
		}
		downgrader, ok := s.agents.(service.NativeDowngrader)
		if !ok {
			http.Error(w, "agent service does not support Chimera downgrade", http.StatusNotImplemented)
			return
		}
		cleared, err := downgrader.DowngradeToTmux(r.Context(), agentSession.ID, *agentSession.ChimeraSessionID, *agentSession.ChimeraEndpoint)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if !cleared {
			http.Error(w, "Chimera binding changed before downgrade", http.StatusConflict)
			return
		}
		s.NotifyAgentsChanged()
		s.writeJSON(w, http.StatusOK, map[string]any{"task_id": taskID, "downgraded": true})
	}
}

// chimeraSnapshotHandler proxies GET /v1/sessions/:id from the Chimera
// server to the browser. The endpoint and session ID are resolved from
// the agent session row (populated by lockfile discovery), not exposed
// directly to the client.
//
// The answer holds a window of the conversation (chimera.WindowRequest): the
// newest entries, those before the cursor in ?before=, or those from the one
// in ?after=. ?limit= sizes it and each ?call= names an earlier tool call to
// report too. 409 says the conversation before ?before= has changed.
func (s *Server) chimeraSnapshotHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		taskID := r.PathValue("task_id")
		if taskID == "" {
			// Fall back to path split for older Go versions.
			taskID = strings.TrimPrefix(r.URL.Path, "/api/agents/")
			taskID = strings.TrimSuffix(taskID, "/chimera/snapshot")
		}
		if taskID == "" {
			http.Error(w, "task_id required", http.StatusBadRequest)
			return
		}

		if s.agents == nil {
			http.Error(w, "agent service not available", http.StatusServiceUnavailable)
			return
		}
		agentSession, err := s.agents.GetAgentSession(r.Context(), taskID)
		if err != nil || agentSession.ChimeraEndpoint == nil || agentSession.ChimeraSessionID == nil {
			if err == nil {
				err = errors.New("no chimera endpoint discovered for " + taskID)
			}
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		endpoint := *agentSession.ChimeraEndpoint
		sessionID := *agentSession.ChimeraSessionID

		window, err := snapshotWindowRequest(r.URL.Query())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		client := chimera.NewClient(endpoint)
		snap, err := client.GetSession(r.Context(), sessionID)
		if err != nil {
			s.nativeSnapshotFailed(w, r, agentSession, err)
			return
		}
		if err := addSessionContext(r.Context(), client, sessionID, snap); err != nil {
			http.Error(w, "chimera context: "+err.Error(), http.StatusBadGateway)
			return
		}
		if len(snap.SubagentStates) == 0 || string(snap.SubagentStates) == "null" {
			addRecordedSubagents(snap, agentSession)
		}
		if err := snap.Window(window); err != nil {
			status := http.StatusBadGateway
			if errors.Is(err, chimera.ErrWindowMoved) {
				status = http.StatusConflict
			}
			http.Error(w, err.Error(), status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(snap)
	}
}

// nativeSnapshotFailed answers for a snapshot the endpoint did not give. When
// the panel opens on a session that is gone, the binding to it is cleared.
func (s *Server) nativeSnapshotFailed(w http.ResponseWriter, r *http.Request, session *store.AgentSession, err error) {
	class := chimera.FailureClass(err)
	initial := r.URL.Query().Get("initial") == "true"
	if !chimera.IsSessionGone(err) {
		// The endpoint may be alive and failing for the moment (busy,
		// slow, a broken body, a refused credential): keep its binding.
		// Only the class is logged; the error may carry what it sent.
		if initial {
			log.Printf("native binding for %s kept: snapshot failed (%s)", session.TaskID, class)
		}
		http.Error(w, "chimera: unavailable ("+class+"): "+err.Error(), http.StatusBadGateway)
		return
	}
	if initial {
		if clearErr := s.clearGoneBinding(r.Context(), session, class); clearErr != nil {
			http.Error(w, "chimera: "+err.Error()+"; invalidating binding: "+clearErr.Error(), http.StatusBadGateway)
			return
		}
	}
	http.Error(w, "chimera: "+err.Error(), http.StatusBadGateway)
}

func (s *Server) clearGoneBinding(ctx context.Context, session *store.AgentSession, class string) error {
	invalidator, ok := s.agents.(service.ChimeraBindingInvalidator)
	if !ok {
		return errors.New("unsupported agent service")
	}
	cleared, err := invalidator.InvalidateChimeraBinding(ctx, session.ID, *session.ChimeraSessionID, *session.ChimeraEndpoint)
	if err != nil {
		return err
	}
	if cleared {
		log.Printf("native binding for %s cleared: snapshot_%s", session.TaskID, class)
		s.NotifyAgentsChanged()
	}
	return nil
}

// addSessionContext puts how full the session's context is into its snapshot.
func addSessionContext(ctx context.Context, client *chimera.Client, sessionID string, snap *chimera.SessionSnapshot) error {
	sessionContext, err := client.GetSessionContext(ctx, sessionID)
	if err != nil {
		return err
	}
	snap.ContextWindow = sessionContext.ContextWindow
	if sessionContext.LastPromptTokens != nil {
		snap.UsedContextTokens = *sessionContext.LastPromptTokens
	}
	return nil
}

// addRecordedSubagents gives a snapshot that lists no subagents those Legato
// recorded of the same session.
func addRecordedSubagents(snap *chimera.SessionSnapshot, session *store.AgentSession) {
	recorded := session.ChimeraSubagents
	if recorded != "" && recorded != "[]" && *session.ChimeraSessionID == snap.ID {
		snap.SubagentStates = json.RawMessage(recorded)
	}
}

func snapshotWindowRequest(query url.Values) (chimera.WindowRequest, error) {
	request := chimera.WindowRequest{Before: query.Get("before"), After: query.Get("after"), Calls: query["call"]}
	if raw := query.Get("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit < 1 {
			return request, errors.New("limit must be a positive number")
		}
		request.Limit = limit
	}
	return request, nil
}

// chimeraToolCallHandler returns one tool call of the session in full: a
// window of the conversation carries only the beginning of a long one.
func (s *Server) chimeraToolCallHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		endpoint, sessionID, err := s.getChimeraEndpoint(r, r.PathValue("task_id"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		snap, err := chimera.NewClient(endpoint).GetSession(r.Context(), sessionID)
		if err != nil {
			http.Error(w, "chimera: "+err.Error(), http.StatusBadGateway)
			return
		}
		call, ok := snap.ToolCall(r.PathValue("call_id"))
		if !ok {
			http.Error(w, "the session no longer has this tool call", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(call)
	}
}

// chimeraSendHandler sends a message to the Chimera session via the HTTP API.
func (s *Server) chimeraSendHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		taskID := r.PathValue("task_id")
		if taskID == "" {
			taskID = strings.TrimPrefix(r.URL.Path, "/api/agents/")
			taskID = strings.TrimSuffix(taskID, "/chimera/send")
		}
		if taskID == "" {
			http.Error(w, "task_id required", http.StatusBadRequest)
			return
		}

		var req struct {
			Content string `json:"content"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}
		if req.Content == "" {
			http.Error(w, "content required", http.StatusBadRequest)
			return
		}

		endpoint, sessionID, err := s.getChimeraEndpoint(r, taskID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}

		client := chimera.NewClient(endpoint)
		if err := client.PostMessage(r.Context(), sessionID, req.Content); err != nil {
			if err == chimera.ErrBusy {
				http.Error(w, `{"error":"busy"}`, http.StatusConflict)
				return
			}
			http.Error(w, "chimera: "+err.Error(), http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	}
}

// chimeraInterruptHandler sends an interrupt to the Chimera session.
func (s *Server) chimeraInterruptHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		taskID := r.PathValue("task_id")
		if taskID == "" {
			taskID = strings.TrimPrefix(r.URL.Path, "/api/agents/")
			taskID = strings.TrimSuffix(taskID, "/chimera/interrupt")
		}
		if taskID == "" {
			http.Error(w, "task_id required", http.StatusBadRequest)
			return
		}

		endpoint, sessionID, err := s.getChimeraEndpoint(r, taskID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}

		client := chimera.NewClient(endpoint)
		if err := client.Interrupt(r.Context(), sessionID); err != nil {
			http.Error(w, "chimera: "+err.Error(), http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// chimeraPermissionHandler resolves a pending permission request.
func (s *Server) chimeraPermissionHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		taskID := r.PathValue("task_id")
		if taskID == "" {
			taskID = strings.TrimPrefix(r.URL.Path, "/api/agents/")
			taskID = strings.TrimSuffix(taskID, "/chimera/permission")
		}
		if taskID == "" {
			http.Error(w, "task_id required", http.StatusBadRequest)
			return
		}

		var req struct {
			RequestID string  `json:"request_id"`
			Decision  string  `json:"decision"`
			Feedback  *string `json:"feedback,omitempty"`
			Option    string  `json:"option,omitempty"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid JSON", http.StatusBadRequest)
			return
		}
		if req.RequestID == "" || (req.Decision != "allow" && req.Decision != "deny") {
			http.Error(w, "request_id and a valid decision required", http.StatusBadRequest)
			return
		}
		feedback := ""
		if req.Feedback != nil {
			feedback = strings.TrimSpace(*req.Feedback)
			if feedback == "" || req.Decision != "deny" {
				http.Error(w, "non-empty feedback is only valid for deny", http.StatusBadRequest)
				return
			}
		}

		endpoint, sessionID, err := s.getChimeraEndpoint(r, taskID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}

		client := chimera.NewClient(endpoint)
		if req.Option != "" && req.Decision != "allow" {
			http.Error(w, "an option is only valid for allow", http.StatusBadRequest)
			return
		}
		action := chimera.PermissionAction{Decision: req.Decision, Feedback: feedback, Option: req.Option}
		if err := client.ResolvePermission(r.Context(), sessionID, req.RequestID, action); err != nil {
			http.Error(w, "chimera: "+err.Error(), http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// chimeraModesHandler returns the available modes for the session.
func (s *Server) chimeraModesHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		taskID := r.PathValue("task_id")
		if taskID == "" {
			taskID = strings.TrimPrefix(r.URL.Path, "/api/agents/")
			taskID = strings.TrimSuffix(taskID, "/chimera/modes")
		}
		endpoint, sessionID, err := s.getChimeraEndpoint(r, taskID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		client := chimera.NewClient(endpoint)
		if r.Method == http.MethodGet {
			modes, err := client.ListModes(r.Context(), sessionID)
			if err != nil {
				http.Error(w, "chimera: "+err.Error(), http.StatusBadGateway)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(modes)
		} else if r.Method == http.MethodPost {
			var req struct {
				Mode string `json:"mode"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, "invalid JSON", http.StatusBadRequest)
				return
			}
			if err := client.SetMode(r.Context(), sessionID, req.Mode); err != nil {
				http.Error(w, "chimera: "+err.Error(), http.StatusBadGateway)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		}
	}
}

// chimeraModelHandler sets the model for the session.
func (s *Server) chimeraModelHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost && r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		taskID := r.PathValue("task_id")
		endpoint, sessionID, err := s.getChimeraEndpoint(r, taskID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		var body json.RawMessage
		if r.Method == http.MethodPost {
			var req map[string]json.RawMessage
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil || req == nil {
				http.Error(w, "invalid model settings JSON", http.StatusBadRequest)
				return
			}
			if raw, ok := req["model"]; ok {
				var ref string
				if string(raw) != "null" {
					if err := json.Unmarshal(raw, &ref); err != nil {
						http.Error(w, "model must be a string or null", http.StatusBadRequest)
						return
					}
					if ref == "" || ref == "default" || ref == "reset" {
						req["model"] = json.RawMessage(`null`)
					}
				}
			}
			body, _ = json.Marshal(req)
		}
		client := chimera.NewClient(endpoint)
		payload, status, err := client.ModelSettings(r.Context(), sessionID, r.Method, body)
		if err != nil {
			http.Error(w, "chimera: "+err.Error(), http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write(payload)
	}
}

// chimeraCommandsHandler returns the slash commands available for the session.
func (s *Server) chimeraCommandsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		taskID := r.PathValue("task_id")
		endpoint, sessionID, err := s.getChimeraEndpoint(r, taskID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		client := chimera.NewClient(endpoint)
		commands, err := client.ListCommands(r.Context(), sessionID)
		if err != nil {
			http.Error(w, "chimera: "+err.Error(), http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(commands)
	}
}

// chimeraSkillsHandler returns the skills available for the session.
func (s *Server) chimeraSkillsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		taskID := r.PathValue("task_id")
		endpoint, sessionID, err := s.getChimeraEndpoint(r, taskID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		client := chimera.NewClient(endpoint)
		skills, err := client.ListSkills(r.Context(), sessionID)
		if err != nil {
			http.Error(w, "chimera: "+err.Error(), http.StatusBadGateway)
			return
		}
		// Codex and Chimera list no compact of their own: Legato offers its
		// compact operation for every agent it can compact.
		if session, err := s.agents.GetAgentSession(r.Context(), taskID); err == nil && session != nil && service.CanCompact(session.AgentKind) && !slices.ContainsFunc(skills, func(skill chimera.SkillInfo) bool { return skill.Name == "compact" }) {
			skills = append(skills, chimera.SkillInfo{Name: "compact", Description: "Compact the conversation with the agent's own compaction, between turns", Source: "legato"})
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(skills)
	}
}

// chimeraModelsHandler returns the models available for the session.
func (s *Server) chimeraModelsHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		taskID := r.PathValue("task_id")
		endpoint, sessionID, err := s.getChimeraEndpoint(r, taskID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		client := chimera.NewClient(endpoint)
		models, err := client.ListModels(r.Context(), sessionID)
		if err != nil {
			http.Error(w, "chimera: "+err.Error(), http.StatusBadGateway)
			return
		}
		if recorder, ok := s.agents.(service.ObservedModelRecorder); ok && len(models) > 0 {
			if session, err := s.agents.GetAgentSession(r.Context(), taskID); err == nil && session != nil && session.AgentKind != "" {
				refs := make([]service.ObservedModelRef, 0, len(models))
				for _, m := range models {
					refs = append(refs, service.ObservedModelRef{Ref: m.Ref, IsDefault: m.IsDefault})
				}
				recorder.RecordObservedAdapterModels(r.Context(), session.AgentKind, refs)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(models)
	}
}

// getChimeraEndpoint resolves the private Chimera endpoint URL and session ID
// for the given task from the agent service. Returns an error if the agent
// doesn't have a discovered Chimera endpoint.
func (s *Server) getChimeraEndpoint(r *http.Request, taskID string) (endpoint, sessionID string, err error) {
	if s.agents == nil {
		return "", "", &chimeraError{msg: "agent service not available", code: http.StatusServiceUnavailable}
	}
	if !s.agents.HasChimeraEndpoint(r.Context(), taskID) {
		return "", "", &chimeraError{msg: "no chimera endpoint discovered for " + taskID, code: http.StatusNotFound}
	}
	// We need the raw session row. Use the store directly via the service
	// interface — but since AgentService doesn't expose the store, we
	// route through the agent service's internal access. For now, use the
	// interaction methods which already resolve the endpoint internally.
	// The snapshot/send/interrupt/permission handlers all use this path.
	//
	// We need to get the endpoint from somewhere. The AgentService.SendMessage
	// already resolves it internally via the ChimeraInteractionAdapter, but
	// for the snapshot proxy we need the raw endpoint URL. Let's add a method.
	session, err := s.agents.GetAgentSession(r.Context(), taskID)
	if err != nil {
		return "", "", err
	}
	if session.ChimeraEndpoint == nil || session.ChimeraSessionID == nil {
		return "", "", &chimeraError{msg: "no chimera endpoint", code: http.StatusNotFound}
	}
	return *session.ChimeraEndpoint, *session.ChimeraSessionID, nil
}

type chimeraError struct {
	msg  string
	code int
}

func (e *chimeraError) Error() string { return e.msg }
func (e *chimeraError) HTTPCode() int { return e.code }

func (s *Server) exactMessageHandler(w http.ResponseWriter, r *http.Request) {
	sender, ok := s.agents.(interface {
		DispatchExact(context.Context, service.ExactMessage) error
	})
	if !ok {
		http.Error(w, "native delivery unavailable", 503)
		return
	}
	var msg service.ExactMessage
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if r.Method != "POST" || dec.Decode(&msg) != nil || msg.TaskID != r.PathValue("task_id") {
		http.Error(w, "invalid target", 400)
		return
	}
	if err := sender.DispatchExact(r.Context(), msg); err != nil {
		code := http.StatusConflict
		if !strings.HasPrefix(err.Error(), "refused") {
			code = http.StatusBadGateway
		}
		http.Error(w, err.Error(), code)
		return
	}
	s.writeJSON(w, http.StatusAccepted, map[string]string{"delivery": "accepted", "execution_id": msg.ExecutionID})
}
