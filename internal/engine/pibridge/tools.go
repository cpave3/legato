package pibridge

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/cpave3/legato/internal/leaf/linediff"
	"github.com/cpave3/legato/internal/leaf/toolsummary"
)

const (
	nativeBash  = "bash"
	nativePatch = "patch"
	nativeRead  = "read"
	nativeSpeak = "speak"

	legatoServer = "legato"
	outputLimit  = 64 * 1024
)

var mcpPattern = regexp.MustCompile(`^mcp__([A-Za-z0-9_-]+?)__([A-Za-z0-9_-]+)$`)

// parseMCPTool splits Pi's mcp__<server>__<tool> naming into server and tool.
func parseMCPTool(name string) (server, tool string, ok bool) {
	m := mcpPattern.FindStringSubmatch(strings.TrimSpace(name))
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

// mapToolCall converts a Pi tool call into the native panel's tool name,
// arguments, and one-line summary.
func mapToolCall(rawName string, args map[string]any) (name string, mapped map[string]any, summary string) {
	if args == nil {
		args = map[string]any{}
	}
	if server, tool, ok := parseMCPTool(rawName); ok {
		sum := toolsummary.FromArgs(args)
		if server == legatoServer && tool == nativeSpeak {
			return nativeSpeak, args, sum
		}
		return server + "." + tool, args, sum
	}
	switch rawName {
	case "bash", "powershell":
		cmd, _ := args["command"].(string)
		return nativeBash, map[string]any{"command": cmd}, toolsummary.FirstLine(cmd)
	case "read":
		path := stringArg(args, "path", "file_path")
		return nativeRead, map[string]any{"path": path}, path
	case "edit":
		path := stringArg(args, "path", "file_path")
		diff := editDiffFromArgs(args)
		change := map[string]any{"path": path, "kind": "update", "diff": toolsummary.Truncate(diff, outputLimit)}
		return nativePatch, map[string]any{"changes": []map[string]any{change}}, filepath.Base(path)
	case "write":
		path := stringArg(args, "path", "file_path")
		content, _ := args["content"].(string)
		change := map[string]any{"path": path, "kind": "add", "diff": toolsummary.Truncate(content, outputLimit)}
		return nativePatch, map[string]any{"changes": []map[string]any{change}}, filepath.Base(path)
	default:
		return rawName, args, toolsummary.FromArgs(args)
	}
}

func stringArg(args map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, _ := args[k].(string); v != "" {
			return v
		}
	}
	return ""
}

// editDiffFromArgs builds an immediate unified diff preview from Pi's edit
// tool arguments ({edits: [{oldText, newText}]} or {oldText, newText}).
func editDiffFromArgs(args map[string]any) string {
	var parts []string
	if edits, ok := args["edits"].([]any); ok {
		for _, item := range edits {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			oldText, _ := m["oldText"].(string)
			newText, _ := m["newText"].(string)
			if d := hunks(oldText, newText); d != "" {
				parts = append(parts, d)
			}
		}
	}
	if len(parts) == 0 {
		oldText, _ := args["oldText"].(string)
		newText, _ := args["newText"].(string)
		if oldText != "" || newText != "" {
			if d := hunks(oldText, newText); d != "" {
				parts = append(parts, d)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func hunks(before, after string) string {
	diff := linediff.Unified("a", "b", before, after, 3)
	return stripDiffHeaders(diff)
}

func stripDiffHeaders(diff string) string {
	if strings.HasPrefix(diff, "--- ") {
		if idx := strings.Index(diff, "\n@@"); idx >= 0 {
			return diff[idx+1:]
		}
	}
	return diff
}

// piToolResult is the shape Pi emits in tool_execution_end.result and
// toolResult messages.
type piToolResult struct {
	Content           []piContentBlock `json:"content"`
	Details           map[string]any   `json:"details"`
	StructuredContent map[string]any   `json:"structuredContent"`
}

type piContentBlock struct {
	Type     string `json:"type"`
	Text     string `json:"text,omitempty"`
	Thinking string `json:"thinking,omitempty"`
	ID       string `json:"id,omitempty"`
	Name     string `json:"name,omitempty"`
	Args     any    `json:"arguments,omitempty"`
}

func (r piToolResult) text() string {
	var parts []string
	for _, b := range r.Content {
		if b.Type == "text" && b.Text != "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// refineToolArgs updates a patch call's diff from Pi's edit result details
// (details.patch holds the authoritative unified diff).
func refineToolArgs(rawName string, mapped map[string]any, result piToolResult) {
	if rawName != "edit" || result.Details == nil {
		return
	}
	patch, _ := result.Details["patch"].(string)
	if patch == "" {
		return
	}
	changes, ok := mapped["changes"].([]map[string]any)
	if !ok || len(changes) == 0 {
		return
	}
	changes[0]["diff"] = toolsummary.Truncate(stripDiffHeaders(patch), outputLimit)
}

// mapToolResult turns Pi's tool execution result into the native panel's
// result record.
func mapToolResult(nativeName string, raw json.RawMessage, isError bool) (map[string]any, piToolResult) {
	var parsed piToolResult
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &parsed)
	}
	output := toolsummary.Truncate(parsed.text(), outputLimit)
	if output == "" && parsed.StructuredContent != nil {
		if text, _ := parsed.StructuredContent["output"].(string); text != "" {
			output = toolsummary.Truncate(text, outputLimit)
		}
	}
	switch nativeName {
	case nativeBash:
		exitCode := 0
		if parsed.StructuredContent != nil {
			if code, ok := parsed.StructuredContent["exit_code"].(float64); ok {
				exitCode = int(code)
			} else if code, ok := parsed.StructuredContent["exitCode"].(float64); ok {
				exitCode = int(code)
			}
		}
		if parsed.Details != nil && exitCode == 0 {
			if code, ok := parsed.Details["exitCode"].(float64); ok {
				exitCode = int(code)
			}
		}
		if isError && exitCode == 0 {
			exitCode = 1
		}
		if exitCode != 0 {
			return map[string]any{"stderr": output, "exit_code": exitCode}, parsed
		}
		return map[string]any{"stdout": output, "exit_code": 0}, parsed
	case nativePatch:
		if isError {
			if output == "" {
				output = "The change failed."
			}
			return map[string]any{"error": output}, parsed
		}
		return map[string]any{"ok": true}, parsed
	default:
		if isError {
			if output == "" {
				output = "The call failed."
			}
			return map[string]any{"error": output}, parsed
		}
		return map[string]any{"output": output}, parsed
	}
}
