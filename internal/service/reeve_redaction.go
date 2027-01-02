package service

import "regexp"

// Match the complete value before clipping or paging. Keep boundaries on
// standalone keys so, for example, "task-123" remains an address.
var sensitiveText = regexp.MustCompile(`(?i)(?:\bbearer\s+|(?:[\w.-]*(?:token|secret|password|passphrase|api[_-]?key|authorization))["']?[ \t]*[:=][ \t]*(?:(?:bearer|basic)\s+)?|--[\w-]*(?:token|secret|password|passphrase|api[_-]?key)\s+)(?:"(?:\\.|[^"\\])*"?|'[^']*'?|[^\s"',}]+)|\b(?:gh[pousr]_|github_pat_|sk-|lg[bri]_)[\w.-]+`)

func RedactReeveText(s string) string { return sensitiveText.ReplaceAllString(s, "[redacted]") }
