package pibridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
)

const permissionTarget = "host"

var errInvalidAnswer = errors.New("invalid answer")

// extensionUIRequest is a blocking or fire-and-forget UI request emitted by a
// Pi extension in RPC mode.
type extensionUIRequest struct {
	ID          string   `json:"id"`
	Method      string   `json:"method"`
	Title       string   `json:"title"`
	Message     string   `json:"message"`
	Options     []string `json:"options"`
	Placeholder string   `json:"placeholder"`
	Prefill     string   `json:"prefill"`
	NotifyType  string   `json:"notifyType"`
}

type question struct {
	ID          string           `json:"id"`
	Header      string           `json:"header,omitempty"`
	Question    string           `json:"question"`
	Options     []questionOption `json:"options"`
	MultiSelect bool             `json:"multiSelect"`
	AllowOther  bool             `json:"allowOther"`
}

type questionOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type snapshotPermission struct {
	RequestID string `json:"requestId"`
	Tool      string `json:"tool"`
	Target    string `json:"target"`
	Command   string `json:"command"`
	Reason    string `json:"reason,omitempty"`
	CWD       string `json:"cwd"`
}

type snapshotQuestion struct {
	RequestID string     `json:"requestId"`
	Questions []question `json:"questions"`
}

// uiRequest is a held extension_ui_request awaiting the operator's answer in
// Legato: confirm maps to a native permission card; select, input and editor
// map to a native question card.
type uiRequest struct {
	requestID string
	method    string
	tool      string
	command   string
	reason    string
	questions []question
}

func newUIRequest(req extensionUIRequest) (uiRequest, bool) {
	if req.ID == "" {
		return uiRequest{}, false
	}
	switch req.Method {
	case "confirm":
		cmd := strings.TrimSpace(req.Title)
		if cmd == "" {
			cmd = "Confirm action"
		}
		return uiRequest{
			requestID: req.ID,
			method:    req.Method,
			tool:      "pi",
			command:   cmd,
			reason:    strings.TrimSpace(req.Message),
		}, true
	case "select":
		opts := make([]questionOption, 0, len(req.Options))
		for _, opt := range req.Options {
			opts = append(opts, questionOption{Label: opt})
		}
		prompt := strings.TrimSpace(req.Title)
		if prompt == "" {
			prompt = "Choose an option"
		}
		return uiRequest{
			requestID: req.ID,
			method:    req.Method,
			questions: []question{{
				ID:         "answer",
				Question:   prompt,
				Options:    opts,
				AllowOther: len(opts) == 0,
			}},
		}, true
	case "input", "editor":
		prompt := strings.TrimSpace(req.Title)
		if prompt == "" {
			prompt = "Enter a response"
		}
		if req.Placeholder != "" {
			prompt += "\n" + req.Placeholder
		}
		return uiRequest{
			requestID: req.ID,
			method:    req.Method,
			questions: []question{{
				ID:         "answer",
				Question:   prompt,
				Options:    []questionOption{},
				AllowOther: true,
			}},
		}, true
	default:
		return uiRequest{}, false
	}
}

func (r uiRequest) raisedEvent() nativeEvent {
	if r.questions != nil {
		return nativeEvent{"type": "question_request", "requestId": r.requestID, "questions": r.questions}
	}
	return nativeEvent{
		"type":      "permission_request",
		"requestId": r.requestID,
		"tool":      r.tool,
		"target":    permissionTarget,
		"command":   r.command,
		"reason":    r.reason,
	}
}

func (r uiRequest) timeoutEvent() nativeEvent {
	kind := "permission_timeout"
	if r.questions != nil {
		kind = "question_timeout"
	}
	return nativeEvent{"type": kind, "requestId": r.requestID}
}

func (r uiRequest) cancelPayload() map[string]any {
	return map[string]any{"type": "extension_ui_response", "id": r.requestID, "cancelled": true}
}

func (s *session) pendingIndex(requestID string) int {
	for i, p := range s.pending {
		if p.requestID == requestID {
			return i
		}
	}
	return -1
}

func (s *session) takePending(index int) uiRequest {
	taken := s.pending[index]
	s.pending = append(s.pending[:index], s.pending[index+1:]...)
	return taken
}

func (s *session) pendingSnapshot() ([]snapshotPermission, []snapshotQuestion) {
	perms, qs := []snapshotPermission{}, []snapshotQuestion{}
	for _, p := range s.pending {
		if p.questions != nil {
			qs = append(qs, snapshotQuestion{RequestID: p.requestID, Questions: p.questions})
			continue
		}
		perms = append(perms, snapshotPermission{
			RequestID: p.requestID, Tool: p.tool, Target: permissionTarget,
			Command: p.command, Reason: p.reason, CWD: s.cwd,
		})
	}
	return perms, qs
}

func (s *session) expirePending() ([]nativeEvent, []uiRequest) {
	if len(s.pending) == 0 {
		return nil, nil
	}
	events := make([]nativeEvent, 0, len(s.pending))
	expired := make([]uiRequest, len(s.pending))
	copy(expired, s.pending)
	for _, p := range s.pending {
		events = append(events, p.timeoutEvent())
	}
	s.pending = nil
	return events, expired
}

func (b *Bridge) handlePermission(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Decision string `json:"decision"`
		Feedback string `json:"feedback"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	if body.Decision != "allow" && body.Decision != "deny" {
		http.Error(w, "decision must be allow or deny", http.StatusBadRequest)
		return
	}
	requestID := r.PathValue("requestId")

	b.mu.Lock()
	idx := b.session.pendingIndex(requestID)
	if idx < 0 || b.session.pending[idx].questions != nil {
		b.mu.Unlock()
		http.Error(w, "no pending permission request "+requestID, http.StatusNotFound)
		return
	}
	pending := b.session.takePending(idx)
	b.publish([]nativeEvent{{"type": "permission_resolved", "requestId": requestID, "decision": body.Decision}})
	b.reportActivity()
	b.mu.Unlock()

	payload := map[string]any{
		"type":      "extension_ui_response",
		"id":        pending.requestID,
		"confirmed": body.Decision == "allow",
	}
	if err := b.conn.writeJSON(payload); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	if feedback := strings.TrimSpace(body.Feedback); body.Decision == "deny" && feedback != "" {
		go b.deliver(feedback, false)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (b *Bridge) handleQuestion(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Answers   map[string][]string `json:"answers"`
		Dismissed bool                `json:"dismissed"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	requestID := r.PathValue("requestId")

	b.mu.Lock()
	idx := b.session.pendingIndex(requestID)
	if idx < 0 || b.session.pending[idx].questions == nil {
		b.mu.Unlock()
		http.Error(w, "no pending question "+requestID, http.StatusNotFound)
		return
	}
	pending := b.session.pending[idx]

	var payload map[string]any
	var event nativeEvent
	if body.Dismissed {
		payload = pending.cancelPayload()
		event = nativeEvent{"type": "question_resolved", "requestId": requestID, "dismissed": true}
	} else {
		val, err := extractQuestionAnswer(pending, body.Answers)
		if err != nil {
			b.mu.Unlock()
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		payload = map[string]any{"type": "extension_ui_response", "id": pending.requestID, "value": val}
		event = nativeEvent{"type": "question_resolved", "requestId": requestID, "answers": map[string][]string{"answer": {val}}}
	}
	b.session.takePending(idx)
	b.publish([]nativeEvent{event})
	b.reportActivity()
	b.mu.Unlock()

	if err := b.conn.writeJSON(payload); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func extractQuestionAnswer(req uiRequest, answers map[string][]string) (string, error) {
	var chosen string
	if vals := answers["answer"]; len(vals) > 0 {
		chosen = strings.TrimSpace(vals[0])
	} else {
		for _, vals := range answers {
			if len(vals) > 0 && strings.TrimSpace(vals[0]) != "" {
				chosen = strings.TrimSpace(vals[0])
				break
			}
		}
	}
	if chosen == "" {
		return "", fmt.Errorf("%w: answer is required", errInvalidAnswer)
	}
	if req.method == "select" && len(req.questions) > 0 && len(req.questions[0].Options) > 0 {
		matched := false
		for _, opt := range req.questions[0].Options {
			if opt.Label == chosen {
				matched = true
				break
			}
		}
		if !matched {
			return "", fmt.Errorf("%w: %q is not one of the options", errInvalidAnswer, chosen)
		}
	}
	return chosen, nil
}
