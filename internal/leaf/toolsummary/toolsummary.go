// Package toolsummary writes the one-line summary of a tool call that the
// native panel shows beside its name, and bounds the text a bridge keeps of
// a call. The Codex and ACP bridges use it, so a call reads the same
// whichever agent made it. It imports only the standard library (ADR 1).
package toolsummary

import (
	"strconv"
	"strings"
)

// keys are the arguments that best say what a call is about, in the order
// tried.
var keys = []string{"description", "pattern", "query", "url", "file_path", "path", "command", "prompt", "subject", "name", "text"}

// FromArgs is a call's summary from its arguments: the first line of the
// first of them that says what the call is about, cut to 160 bytes.
func FromArgs(args map[string]any) string {
	for _, key := range keys {
		if value, _ := args[key].(string); value != "" {
			return Truncate(FirstLine(value), 160)
		}
	}
	return ""
}

// Names lists file names, the first three and how many more.
func Names(names []string) string {
	const shown = 3
	if len(names) <= shown {
		return strings.Join(names, ", ")
	}
	return strings.Join(names[:shown], ", ") + " +" + strconv.Itoa(len(names)-shown) + " more"
}

// FirstLine is text up to its first newline.
func FirstLine(text string) string {
	if index := strings.IndexByte(text, '\n'); index >= 0 {
		return text[:index]
	}
	return text
}

// Truncate cuts text to limit bytes, saying so.
func Truncate(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return text[:limit] + "\n… (truncated)"
}
