package service

import "regexp"

var sensitiveText = regexp.MustCompile(`(?i)(?:bearer\s+|(?:[\w.-]*(?:token|secret|password|api[_-]?key|authorization))["']?\s*[:=]\s*["']?)[^\s"',}]+|(?:gh[pousr]_|github_pat_|sk-|lgr_)[\w.-]+`)

func RedactReeveText(s string) string { return sensitiveText.ReplaceAllString(s, "[redacted]") }
