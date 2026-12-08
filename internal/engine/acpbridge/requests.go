package acpbridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/cpave3/legato/internal/leaf/toolsummary"
)

// request is something the agent asked the person: leave to run a tool
// (session/request_permission), or answers to a form (elicitation/create).
type request struct {
	requestID string
	// rpcID is the id the agent gave the request.
	rpcID json.RawMessage
	// toolCallID is the tool call the request is about, when it says.
	toolCallID string

	tool    string
	command string
	reason  string
	// allow lists the ways the request can be allowed, the first being what
	// a plain allow takes; deny is the option a denial takes, "" to cancel.
	allow []permissionOption
	deny  string

	// questions are set for a form: it is answered, not allowed or denied.
	questions []question
	fields    map[string]formField
}

// permissionOption is one way a request can be allowed.
type permissionOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// question is one thing the agent asks the person, in the native protocol's
// own shape: the panel draws it without knowing which agent asked.
type question struct {
	ID          string           `json:"id"`
	Header      string           `json:"header,omitempty"`
	Question    string           `json:"question"`
	Options     []questionOption `json:"options"`
	MultiSelect bool             `json:"multiSelect"`
	// AllowOther lets the person type an answer of their own.
	AllowOther bool `json:"allowOther"`
}

type questionOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// formField is how one answer goes back into the form: the JSON type the
// schema wants, and the value each option label stands for.
type formField struct {
	kind     string
	values   map[string]any
	required bool
}

type snapshotPermission struct {
	RequestID string             `json:"requestId"`
	Tool      string             `json:"tool"`
	Target    string             `json:"target"`
	Command   string             `json:"command"`
	Reason    string             `json:"reason,omitempty"`
	CWD       string             `json:"cwd"`
	Options   []permissionOption `json:"options,omitempty"`
}

type snapshotQuestion struct {
	RequestID string     `json:"requestId"`
	Questions []question `json:"questions"`
}

// permissionTarget is the only target the native panel models: the machine
// the agent runs on.
const permissionTarget = "host"

var errInvalidAnswer = errors.New("invalid answer")

func (r request) options() []permissionOption {
	if len(r.allow) < 2 {
		return nil
	}
	return r.allow
}

func (r request) timeoutEvent() nativeEvent {
	kind := "permission_timeout"
	if r.questions != nil {
		kind = "question_timeout"
	}
	return nativeEvent{"type": kind, "requestId": r.requestID}
}

func (r request) raisedEvent() nativeEvent {
	if r.questions != nil {
		return nativeEvent{"type": "question_request", "requestId": r.requestID, "questions": r.questions}
	}
	event := nativeEvent{
		"type": "permission_request", "requestId": r.requestID, "tool": r.tool,
		"target": permissionTarget, "command": r.command, "reason": r.reason,
	}
	if options := r.options(); options != nil {
		event["options"] = options
	}
	return event
}

// cancelAnswer is what the agent is told when the request goes unanswered:
// the turn was interrupted or is over.
func (r request) cancelAnswer() any {
	if r.questions != nil {
		return map[string]any{"action": "cancel"}
	}
	return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}
}

type permissionParams struct {
	SessionID string     `json:"sessionId"`
	ToolCall  toolFields `json:"toolCall"`
	Options   []struct {
		OptionID string `json:"optionId"`
		Name     string `json:"name"`
		Kind     string `json:"kind"`
	} `json:"options"`
}

// permissionRequest reads session/request_permission. The caller holds b.mu.
func (s *session) permissionRequest(id json.RawMessage, params permissionParams) (request, bool) {
	raised := request{requestID: "request-" + strings.Trim(string(id), `"`), rpcID: id, toolCallID: params.ToolCall.ToolCallID}
	call := acpTool{}
	if index, known := s.byID[params.ToolCall.ToolCallID]; known && s.items[index].tool != nil {
		call = s.items[index].tool.acp
	}
	call.merge(params.ToolCall)
	name, args, summary := call.native(s.mcpServers...)
	raised.tool = name
	switch name {
	case nativeBash:
		raised.command, _ = args["command"].(string)
	case nativePatch:
		raised.command = describeChanges(args)
	}
	if strings.TrimSpace(raised.command) == "" {
		raised.command = firstNonEmpty(call.Title, summary, "A tool call")
	}
	for _, option := range params.Options {
		switch option.Kind {
		case "allow_once":
			raised.allow = append(raised.allow, permissionOption{ID: option.OptionID, Label: firstNonEmpty(option.Name, "Allow once")})
		case "allow_always":
			raised.allow = append(raised.allow, permissionOption{ID: option.OptionID, Label: firstNonEmpty(option.Name, "Always allow")})
		case "reject_once":
			raised.deny = option.OptionID
		case "reject_always":
			if raised.deny == "" {
				raised.deny = option.OptionID
			}
		}
	}
	// A plain allow takes the narrowest grant: once before always.
	sort.SliceStable(raised.allow, func(i, j int) bool {
		return rankOf(params.Options, raised.allow[i].ID) < rankOf(params.Options, raised.allow[j].ID)
	})
	if len(raised.allow) == 0 {
		return raised, false
	}
	return raised, true
}

func rankOf(options []struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}, id string) int {
	for _, option := range options {
		if option.OptionID == id {
			if option.Kind == "allow_once" {
				return 0
			}
			return 1
		}
	}
	return 2
}

// describeChanges renders a file change as the text a person approves.
func describeChanges(args map[string]any) string {
	changes, _ := args["changes"].([]map[string]any)
	var out strings.Builder
	for index, change := range changes {
		if index > 0 {
			out.WriteString("\n")
		}
		path, _ := change["path"].(string)
		diff, _ := change["diff"].(string)
		switch change["kind"] {
		case "add":
			out.WriteString("Add " + path + "\n" + prefixLines("+", diff))
		case "delete":
			out.WriteString("Delete " + path)
		default:
			out.WriteString("Update " + path + "\n" + strings.TrimRight(toolsummary.Truncate(diff, 4000), "\n"))
		}
	}
	return strings.TrimRight(out.String(), "\n")
}

func prefixLines(prefix, text string) string {
	if text == "" {
		return ""
	}
	lines := strings.Split(strings.TrimRight(toolsummary.Truncate(text, 4000), "\n"), "\n")
	for index, line := range lines {
		lines[index] = prefix + line
	}
	return strings.Join(lines, "\n")
}

type elicitationParams struct {
	SessionID       string `json:"sessionId"`
	Mode            string `json:"mode"`
	Message         string `json:"message"`
	ToolCallID      string `json:"toolCallId"`
	RequestedSchema struct {
		Properties map[string]schemaProperty `json:"properties"`
		Required   []string                  `json:"required"`
	} `json:"requestedSchema"`
}

type schemaProperty struct {
	Type        string        `json:"type"`
	Title       string        `json:"title"`
	Description string        `json:"description"`
	Enum        []any         `json:"enum"`
	EnumNames   []string      `json:"enumNames"`
	OneOf       []schemaConst `json:"oneOf"`
	AnyOf       []schemaConst `json:"anyOf"`
	Items       *struct {
		Type  string        `json:"type"`
		Enum  []any         `json:"enum"`
		AnyOf []schemaConst `json:"anyOf"`
		OneOf []schemaConst `json:"oneOf"`
	} `json:"items"`
	Default json.RawMessage `json:"default"`
}

type schemaConst struct {
	Const any    `json:"const"`
	Title string `json:"title"`
}

// choices are a property's options, each with the value it stands for.
func choices(enum []any, names []string, consts []schemaConst) ([]questionOption, map[string]any) {
	var options []questionOption
	values := map[string]any{}
	add := func(label string, value any) {
		if label == "" {
			label = fmt.Sprint(value)
		}
		if _, seen := values[label]; seen {
			return
		}
		values[label] = value
		options = append(options, questionOption{Label: label})
	}
	for index, value := range enum {
		label := ""
		if index < len(names) {
			label = names[index]
		}
		add(label, value)
	}
	for _, entry := range consts {
		add(entry.Title, entry.Const)
	}
	return options, values
}

// formRequest reads elicitation/create in form mode as one native question
// per property of the form, in the order of the schema's required list and
// then by name. The caller holds b.mu.
func formRequest(id json.RawMessage, params elicitationParams) (request, bool) {
	raised := request{requestID: "question-" + strings.Trim(string(id), `"`), rpcID: id, toolCallID: params.ToolCallID, fields: map[string]formField{}}
	properties := params.RequestedSchema.Properties
	if len(properties) == 0 {
		return raised, false
	}
	required := map[string]bool{}
	var names []string
	for _, name := range params.RequestedSchema.Required {
		if _, ok := properties[name]; ok && !required[name] {
			required[name] = true
			names = append(names, name)
		}
	}
	var rest []string
	for name := range properties {
		if !required[name] {
			rest = append(rest, name)
		}
	}
	sort.Strings(rest)
	names = append(names, rest...)
	for _, name := range names {
		property := properties[name]
		asked := question{ID: name, Header: property.Title, Options: []questionOption{}}
		asked.Question = firstNonEmpty(property.Description, property.Title, name)
		if len(properties) == 1 && params.Message != "" {
			asked.Question = params.Message
			if property.Description != "" && property.Description != params.Message {
				asked.Question += "\n\n" + property.Description
			}
		}
		field := formField{kind: property.Type, required: required[name]}
		switch property.Type {
		case "boolean":
			asked.Options = []questionOption{{Label: "Yes"}, {Label: "No"}}
			field.values = map[string]any{"Yes": true, "No": false}
		case "array":
			asked.MultiSelect = true
			if property.Items != nil {
				consts := append(property.Items.AnyOf, property.Items.OneOf...)
				asked.Options, field.values = choices(property.Items.Enum, nil, consts)
			}
		default:
			asked.Options, field.values = choices(property.Enum, property.EnumNames, append(property.OneOf, property.AnyOf...))
		}
		if asked.Options == nil {
			asked.Options = []questionOption{}
		}
		// With nothing to pick from, the answer is the person's own words.
		asked.AllowOther = len(asked.Options) == 0
		raised.questions = append(raised.questions, asked)
		raised.fields[name] = field
	}
	return raised, true
}

// formContent turns the answers given in Legato into the form's content,
// each value of the type its schema asks for.
func formContent(r request, given map[string][]string) (map[string]any, map[string][]string, error) {
	content := map[string]any{}
	shown := map[string][]string{}
	known := map[string]bool{}
	for _, asked := range r.questions {
		known[asked.ID] = true
		field := r.fields[asked.ID]
		var chosen []string
		for _, answer := range given[asked.ID] {
			if answer = strings.TrimSpace(answer); answer != "" {
				chosen = append(chosen, answer)
			}
		}
		if len(chosen) == 0 {
			if field.required {
				return nil, nil, fmt.Errorf("%w: question %s has no answer", errInvalidAnswer, asked.ID)
			}
			continue
		}
		if len(chosen) > 1 && !asked.MultiSelect {
			return nil, nil, fmt.Errorf("%w: question %s takes one answer", errInvalidAnswer, asked.ID)
		}
		shown[asked.ID] = chosen
		if asked.MultiSelect {
			values := make([]any, 0, len(chosen))
			for _, answer := range chosen {
				value, ok := field.values[answer]
				if !ok {
					value = answer
				}
				values = append(values, value)
			}
			content[asked.ID] = values
			continue
		}
		value, err := typed(field, chosen[0])
		if err != nil {
			return nil, nil, fmt.Errorf("%w: question %s: %v", errInvalidAnswer, asked.ID, err)
		}
		content[asked.ID] = value
	}
	for id := range given {
		if !known[id] {
			return nil, nil, fmt.Errorf("%w: %s is not one of the questions asked", errInvalidAnswer, id)
		}
	}
	return content, shown, nil
}

func typed(field formField, answer string) (any, error) {
	if value, ok := field.values[answer]; ok {
		return value, nil
	}
	switch field.kind {
	case "boolean":
		switch strings.ToLower(answer) {
		case "yes", "true":
			return true, nil
		case "no", "false":
			return false, nil
		}
		return nil, fmt.Errorf("%q is not yes or no", answer)
	case "integer":
		value, err := strconv.ParseInt(answer, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%q is not a whole number", answer)
		}
		return value, nil
	case "number":
		value, err := strconv.ParseFloat(answer, 64)
		if err != nil {
			return nil, fmt.Errorf("%q is not a number", answer)
		}
		return value, nil
	}
	if len(field.values) > 0 {
		return nil, fmt.Errorf("%q is not one of the options", answer)
	}
	return answer, nil
}

func (s *session) pendingIndex(requestID string) int {
	for index, pending := range s.pending {
		if pending.requestID == requestID {
			return index
		}
	}
	return -1
}

func (s *session) take(index int) request {
	taken := s.pending[index]
	s.pending = append(s.pending[:index], s.pending[index+1:]...)
	return taken
}

func (s *session) pendingSnapshot() ([]snapshotPermission, []snapshotQuestion) {
	permissions, questions := []snapshotPermission{}, []snapshotQuestion{}
	for _, pending := range s.pending {
		if pending.questions != nil {
			questions = append(questions, snapshotQuestion{RequestID: pending.requestID, Questions: pending.questions})
			continue
		}
		permissions = append(permissions, snapshotPermission{
			RequestID: pending.requestID, Tool: pending.tool, Target: permissionTarget,
			Command: pending.command, Reason: pending.reason, CWD: s.cwd, Options: pending.options(),
		})
	}
	return permissions, questions
}

// expireRequests closes every request nobody answered in Legato, and returns
// them, so the agent can be told.
func (s *session) expireRequests() []nativeEvent {
	var out []nativeEvent
	for _, pending := range s.pending {
		out = append(out, pending.timeoutEvent())
	}
	s.expired = append(s.expired, s.pending...)
	s.pending = nil
	return out
}

// handlePermission applies Legato's decision on a permission request.
func (b *Bridge) handlePermission(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Decision string `json:"decision"`
		Feedback string `json:"feedback"`
		Option   string `json:"option"`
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
	index := b.session.pendingIndex(requestID)
	if index < 0 || b.session.pending[index].questions != nil {
		b.mu.Unlock()
		http.Error(w, "no pending permission request "+requestID, http.StatusNotFound)
		return
	}
	pending := b.session.pending[index]
	optionID, err := pending.decide(body.Decision, body.Option)
	if err != nil {
		b.mu.Unlock()
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	b.session.take(index)
	event := nativeEvent{"type": "permission_resolved", "requestId": requestID, "decision": body.Decision}
	if body.Option != "" {
		event["option"] = body.Option
	}
	b.publish([]nativeEvent{event})
	b.reportActivity()
	b.mu.Unlock()

	answer := map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}
	if optionID != "" {
		answer = map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": optionID}}
	}
	if err := b.conn.respond(pending.rpcID, answer); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	// ACP's decisions carry no message: feedback is the person's next words,
	// which an agent that steers reads in the same turn.
	if feedback := strings.TrimSpace(body.Feedback); body.Decision == "deny" && feedback != "" {
		go b.deliver(feedback, false)
	}
	w.WriteHeader(http.StatusNoContent)
}

// decide names the option the agent is told of: an allow's chosen or first
// option, a denial's reject option, "" to cancel.
func (r request) decide(decision, optionID string) (string, error) {
	if decision == "deny" {
		if optionID != "" {
			return "", fmt.Errorf("%w: an option is a way to allow, not to deny", errInvalidAnswer)
		}
		return r.deny, nil
	}
	if optionID == "" {
		return r.allow[0].ID, nil
	}
	for _, option := range r.allow {
		if option.ID == optionID {
			return option.ID, nil
		}
	}
	return "", fmt.Errorf("%w: %s is not one of this request's options", errInvalidAnswer, optionID)
}

// handleQuestion applies the answers given in Legato, or the person's choice
// not to answer.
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
	index := b.session.pendingIndex(requestID)
	if index < 0 || b.session.pending[index].questions == nil {
		b.mu.Unlock()
		http.Error(w, "no pending question "+requestID, http.StatusNotFound)
		return
	}
	pending := b.session.pending[index]
	answer := map[string]any{"action": "decline"}
	event := nativeEvent{"type": "question_resolved", "requestId": requestID, "dismissed": true}
	if !body.Dismissed {
		content, shown, err := formContent(pending, body.Answers)
		if err != nil {
			b.mu.Unlock()
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		answer = map[string]any{"action": "accept", "content": content}
		event = nativeEvent{"type": "question_resolved", "requestId": requestID, "answers": shown}
	}
	b.session.take(index)
	b.publish([]nativeEvent{event})
	b.reportActivity()
	b.mu.Unlock()

	if err := b.conn.respond(pending.rpcID, answer); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
