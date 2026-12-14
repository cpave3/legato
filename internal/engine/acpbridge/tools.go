package acpbridge

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/leaf/linediff"
	"github.com/cpave3/legato/internal/leaf/toolsummary"
)

// The native panel has dedicated cards for a handful of tool names. ACP's
// tool kinds are mapped onto them, so a command or a file change renders as
// richly as its Codex or Claude Code counterpart, and Legato's stage evidence
// (bash, patch) works without knowing the agent.
const (
	nativeBash  = "bash"
	nativePatch = "patch"
	nativeRead  = "read"
	nativeSpeak = "speak"
)

// LegatoServer is the name Legato's MCP server has among a session's
// mcpServers.
const LegatoServer = "legato"

// outputLimit bounds the tool output kept and streamed per call. The model
// read the whole result; the panel only needs enough to inspect.
const outputLimit = 64 * 1024

// acpTool is a tool call as the agent has described it: a tool_call and the
// tool_call_updates that followed, merged.
type acpTool struct {
	ID        string
	Name      string
	Title     string
	Kind      string
	Status    string
	Content   []toolContent
	Locations []toolLocation
	RawInput  json.RawMessage
	RawOutput json.RawMessage
}

type toolContent struct {
	Type string `json:"type"`
	// content
	Content *contentBlock `json:"content,omitempty"`
	// diff
	Path    string  `json:"path,omitempty"`
	OldText *string `json:"oldText,omitempty"`
	NewText string  `json:"newText,omitempty"`
}

type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type toolLocation struct {
	Path string `json:"path"`
	Line *int   `json:"line,omitempty"`
}

// toolFields is a tool_call or tool_call_update: an update sends only what
// changed, and its content and locations replace the earlier ones.
type toolFields struct {
	ToolCallID string          `json:"toolCallId"`
	Name       *string         `json:"name"`
	Title      *string         `json:"title"`
	Kind       *string         `json:"kind"`
	Status     *string         `json:"status"`
	Content    *[]toolContent  `json:"content"`
	Locations  *[]toolLocation `json:"locations"`
	RawInput   json.RawMessage `json:"rawInput"`
	RawOutput  json.RawMessage `json:"rawOutput"`
}

func (t *acpTool) merge(fields toolFields) {
	if fields.ToolCallID != "" {
		t.ID = fields.ToolCallID
	}
	if fields.Name != nil {
		t.Name = *fields.Name
	}
	if fields.Title != nil {
		t.Title = *fields.Title
	}
	if fields.Kind != nil {
		t.Kind = *fields.Kind
	}
	if fields.Status != nil {
		t.Status = *fields.Status
	}
	if fields.Content != nil {
		t.Content = *fields.Content
	}
	if fields.Locations != nil {
		t.Locations = *fields.Locations
	}
	if len(fields.RawInput) > 0 && string(fields.RawInput) != "null" {
		t.RawInput = fields.RawInput
	}
	if len(fields.RawOutput) > 0 && string(fields.RawOutput) != "null" {
		t.RawOutput = fields.RawOutput
	}
}

func (t acpTool) settled() bool { return t.Status == "completed" || t.Status == "failed" }

func (t acpTool) input() map[string]any {
	args := map[string]any{}
	if json.Unmarshal(t.RawInput, &args) != nil || args == nil {
		return map[string]any{}
	}
	return args
}

func (t acpTool) diffs() []toolContent {
	var out []toolContent
	for _, entry := range t.Content {
		if entry.Type == "diff" {
			out = append(out, entry)
		}
	}
	return out
}

// text is what the call's content says in words.
func (t acpTool) text() string {
	var parts []string
	for _, entry := range t.Content {
		if entry.Type == "content" && entry.Content != nil && entry.Content.Type == "text" && entry.Content.Text != "" {
			parts = append(parts, entry.Content.Text)
		}
	}
	return strings.Join(parts, "\n")
}

var mcpTitle = regexp.MustCompile(`^(?:mcp__)?([A-Za-z0-9_-]+?)(?:__|\.)([A-Za-z0-9_-]+)$`)

// mcpName reads an MCP call from the call's tool name or title:
// legato.show_card, mcp__legato__show_card, or single-underscore
// mcp_legato_show_card (as Antigravity names MCP tools while putting the
// human summary in title).
func (t acpTool) mcpName(servers []string) (server, tool string, ok bool) {
	if t.Kind != "" && t.Kind != "other" {
		return "", "", false
	}
	for _, candidate := range []string{t.Name, t.Title} {
		if server, tool, ok := parseMCPName(strings.TrimSpace(candidate), servers); ok {
			return server, tool, true
		}
	}
	return "", "", false
}

func parseMCPName(raw string, servers []string) (server, tool string, ok bool) {
	if raw == "" {
		return "", "", false
	}
	if strings.HasPrefix(raw, "mcp_") && !strings.HasPrefix(raw, "mcp__") {
		rest := raw[len("mcp_"):]
		// Check known MCP server names first (longest first) so server names
		// containing underscores (such as my_server) split cleanly.
		known := append([]string{LegatoServer}, servers...)
		slices.SortFunc(known, func(a, b string) int { return len(b) - len(a) })
		for _, srv := range known {
			if srv == "" {
				continue
			}
			if tool, matched := strings.CutPrefix(rest, srv+"_"); matched && tool != "" {
				return srv, tool, true
			}
		}
		if srv, tool, found := strings.Cut(rest, "_"); found && srv != "" && tool != "" {
			return srv, tool, true
		}
		return "", "", false
	}
	match := mcpTitle.FindStringSubmatch(raw)
	if match == nil {
		return "", "", false
	}
	return match[1], match[2], true
}

// named converts a call the agent's tool name decides: an MCP tool's, or
// the one that starts a subagent.
func (t acpTool) named(servers []string) (name string, args map[string]any, summary string, ok bool) {
	if t.Name == subagentTool {
		args, role := subagentArgs(t.input())
		return nativeSpawnAgent, args, role, true
	}
	server, tool, ok := t.mcpName(servers)
	if !ok {
		return "", nil, "", false
	}
	args = t.input()
	summary = toolsummary.FromArgs(args)
	if summary == "" && t.Title != "" && t.Title != t.Name {
		summary = toolsummary.Truncate(toolsummary.FirstLine(t.Title), 160)
	}
	if server == LegatoServer && tool == nativeSpeak {
		return nativeSpeak, args, summary, true
	}
	return server + "." + tool, args, summary, true
}

// native converts the call into the name, arguments and summary the native
// panel renders.
func (t acpTool) native(servers ...string) (name string, args map[string]any, summary string) {
	if name, args, summary, ok := t.named(servers); ok {
		return name, args, summary
	}
	switch t.Kind {
	case "execute":
		command := t.command()
		return nativeBash, map[string]any{"command": command}, toolsummary.FirstLine(command)
	case "edit", "delete", "move":
		changes := t.changes()
		names := make([]string, 0, len(changes))
		for _, change := range changes {
			path, _ := change["path"].(string)
			names = append(names, filepath.Base(path))
		}
		summary := toolsummary.Names(names)
		if summary == "" {
			summary = t.Title
		}
		return nativePatch, map[string]any{"changes": changes}, summary
	case "read":
		path := t.path()
		return nativeRead, map[string]any{"path": path}, firstNonEmpty(path, t.Title)
	}
	kind := t.Kind
	if kind == "" {
		kind = "other"
	}
	return kind, t.input(), toolsummary.Truncate(toolsummary.FirstLine(t.Title), 160)
}

// command is the command an execute call runs, from its raw input when the
// agent gave it, its title otherwise.
func (t acpTool) command() string {
	args := t.input()
	switch command := args["command"].(type) {
	case string:
		if command != "" {
			return command
		}
	case []any:
		parts := make([]string, 0, len(command))
		for _, part := range command {
			if text, ok := part.(string); ok {
				parts = append(parts, text)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, " ")
		}
	}
	for _, key := range []string{"cmd", "CommandLine", "commandLine"} {
		if command, _ := args[key].(string); command != "" {
			return command
		}
	}
	return strings.TrimSpace(strings.Trim(strings.TrimSpace(t.Title), "`"))
}

func (t acpTool) isBackground() bool {
	args := t.input()
	for _, key := range []string{"IsDaemon", "isDaemon", "run_in_background", "runInBackground"} {
		if flag, ok := args[key].(bool); ok && flag {
			return true
		}
	}
	return false
}

func (t acpTool) shellDescription() string {
	args := t.input()
	cmd := t.command()
	for _, key := range []string{"toolSummary", "description"} {
		if text, _ := args[key].(string); text != "" && text != cmd {
			return toolsummary.Truncate(toolsummary.FirstLine(text), 160)
		}
	}
	return ""
}

func (t acpTool) path() string {
	if len(t.Locations) > 0 && t.Locations[0].Path != "" {
		return t.Locations[0].Path
	}
	args := t.input()
	for _, key := range []string{"path", "file_path", "filePath", "AbsolutePath", "absolutePath"} {
		if path, _ := args[key].(string); path != "" {
			return path
		}
	}
	return ""
}

// changes are a file change's files as the panel's patch card reads them: a
// unified diff for an update, the whole text for a file made or removed.
func (t acpTool) changes() []map[string]any {
	diffs := t.diffs()
	changes := make([]map[string]any, 0, len(diffs))
	for _, diff := range diffs {
		old := ""
		if diff.OldText != nil {
			old = *diff.OldText
		}
		var change map[string]any
		switch {
		case t.Kind == "delete" || (diff.NewText == "" && old != ""):
			change = map[string]any{"path": diff.Path, "kind": "delete", "diff": toolsummary.Truncate(old, outputLimit)}
		case diff.OldText == nil || old == "":
			change = map[string]any{"path": diff.Path, "kind": "add", "diff": toolsummary.Truncate(diff.NewText, outputLimit)}
		default:
			change = map[string]any{"path": diff.Path, "kind": "update", "diff": toolsummary.Truncate(hunks(old, diff.NewText), outputLimit)}
		}
		changes = append(changes, change)
	}
	if len(changes) == 0 {
		for _, location := range t.Locations {
			kind := "update"
			if t.Kind == "delete" {
				kind = "delete"
			}
			changes = append(changes, map[string]any{"path": location.Path, "kind": kind, "diff": ""})
		}
	}
	if t.Kind == "move" && len(changes) == 1 && len(t.Locations) > 1 {
		changes[0]["movePath"] = t.Locations[1].Path
	}
	return changes
}

// hunks is the unified diff of a file's text, without the file headers the
// panel's card names itself.
func hunks(before, after string) string {
	diff := linediff.Unified("a", "b", before, after, 3)
	if strings.HasPrefix(diff, "--- ") {
		if index := strings.Index(diff, "\n@@"); index >= 0 {
			return diff[index+1:]
		}
	}
	return diff
}

// bashOutcome extracts an execute call's output text and exit code.
func (t acpTool) bashOutcome() (output string, code int) {
	failed := t.Status == "failed"
	output = t.text()
	if output == "" {
		output = rawText(t.RawOutput)
	}
	output = toolsummary.Truncate(output, outputLimit)
	var raw map[string]any
	if json.Unmarshal(t.RawOutput, &raw) == nil {
		for _, key := range []string{"exit_code", "exitCode"} {
			if value, ok := raw[key].(float64); ok {
				code = int(value)
			}
		}
		if stdout, _ := raw["stdout"].(string); stdout != "" && t.text() == "" {
			output = toolsummary.Truncate(stdout, outputLimit)
		}
	}
	if failed && code == 0 {
		code = 1
	}
	return output, code
}

// result is the record the panel renders for a call that is over.
func (t acpTool) result() map[string]any {
	failed := t.Status == "failed"
	output := t.text()
	if output == "" {
		output = rawText(t.RawOutput)
	}
	output = toolsummary.Truncate(output, outputLimit)
	name, _, _ := t.native()
	switch name {
	case nativeBash:
		bashOut, code := t.bashOutcome()
		if code != 0 {
			return map[string]any{"stderr": bashOut, "exit_code": code}
		}
		return map[string]any{"stdout": bashOut, "exit_code": 0}
	case nativePatch:
		if failed {
			return map[string]any{"error": firstNonEmpty(output, "The change failed.")}
		}
		return map[string]any{"ok": true}
	}
	if failed {
		return map[string]any{"error": firstNonEmpty(output, "The call failed.")}
	}
	return map[string]any{"output": output}
}

// rawText reads a raw output as text: a string, MCP's content list, or JSON.
func rawText(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var result struct {
		Content []contentBlock `json:"content"`
		Output  string         `json:"output"`
	}
	if json.Unmarshal(raw, &result) == nil {
		var out strings.Builder
		for _, part := range result.Content {
			if part.Type == "text" {
				out.WriteString(part.Text)
			}
		}
		if out.Len() > 0 {
			return out.String()
		}
		if result.Output != "" {
			return result.Output
		}
	}
	return string(raw)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
