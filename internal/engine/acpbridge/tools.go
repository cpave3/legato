package acpbridge

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/cpave3/legato/internal/leaf/linediff"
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

// mcpName reads an MCP call from a title such as legato.show_card or
// mcp__legato__show_card, which is how agents name calls to MCP servers.
func (t acpTool) mcpName() (server, tool string, ok bool) {
	if t.Kind != "" && t.Kind != "other" {
		return "", "", false
	}
	match := mcpTitle.FindStringSubmatch(strings.TrimSpace(t.Title))
	if match == nil {
		return "", "", false
	}
	return match[1], match[2], true
}

// native converts the call into the name, arguments and summary the native
// panel renders.
func (t acpTool) native() (name string, args map[string]any, summary string) {
	if server, tool, ok := t.mcpName(); ok {
		args := t.input()
		if server == LegatoServer && tool == nativeSpeak {
			return nativeSpeak, args, toolSummary(args)
		}
		return server + "." + tool, args, toolSummary(args)
	}
	switch t.Kind {
	case "execute":
		command := t.command()
		return nativeBash, map[string]any{"command": command}, firstLine(command)
	case "edit", "delete", "move":
		changes := t.changes()
		names := make([]string, 0, len(changes))
		for _, change := range changes {
			path, _ := change["path"].(string)
			names = append(names, filepath.Base(path))
		}
		summary := summarizeNames(names)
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
	return kind, t.input(), truncate(firstLine(t.Title), 160)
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
			change = map[string]any{"path": diff.Path, "kind": "delete", "diff": truncate(old, outputLimit)}
		case diff.OldText == nil || old == "":
			change = map[string]any{"path": diff.Path, "kind": "add", "diff": truncate(diff.NewText, outputLimit)}
		default:
			change = map[string]any{"path": diff.Path, "kind": "update", "diff": truncate(hunks(old, diff.NewText), outputLimit)}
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

// result is the record the panel renders for a call that is over.
func (t acpTool) result() map[string]any {
	failed := t.Status == "failed"
	output := t.text()
	if output == "" {
		output = rawText(t.RawOutput)
	}
	output = truncate(output, outputLimit)
	name, _, _ := t.native()
	switch name {
	case nativeBash:
		code := 0
		var raw map[string]any
		if json.Unmarshal(t.RawOutput, &raw) == nil {
			for _, key := range []string{"exit_code", "exitCode"} {
				if value, ok := raw[key].(float64); ok {
					code = int(value)
				}
			}
			if stdout, _ := raw["stdout"].(string); stdout != "" && t.text() == "" {
				output = truncate(stdout, outputLimit)
			}
		}
		if failed && code == 0 {
			code = 1
		}
		if code != 0 {
			return map[string]any{"stderr": output, "exit_code": code}
		}
		return map[string]any{"stdout": output, "exit_code": 0}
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

// summaryKeys are the arguments that best say what a call is about, in the
// order tried.
var summaryKeys = []string{"description", "pattern", "query", "url", "file_path", "path", "command", "prompt", "subject", "name", "text"}

func toolSummary(args map[string]any) string {
	for _, key := range summaryKeys {
		if value, _ := args[key].(string); value != "" {
			return truncate(firstLine(value), 160)
		}
	}
	return ""
}

func summarizeNames(names []string) string {
	const shown = 3
	if len(names) <= shown {
		return strings.Join(names, ", ")
	}
	return strings.Join(names[:shown], ", ") + " +" + strconv.Itoa(len(names)-shown) + " more"
}

func firstLine(text string) string {
	if index := strings.IndexByte(text, '\n'); index >= 0 {
		return text[:index]
	}
	return text
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func truncate(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return text[:limit] + "\n… (truncated)"
}
