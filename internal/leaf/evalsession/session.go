// Package evalsession defines the contract between pure trials and adapters
// that control a conversation at settled turn boundaries.
package evalsession

import (
	"fmt"
	"io/fs"
	"strings"
)

type Plan struct {
	ContextWindow *int              `yaml:"context_window,omitempty" json:"context_window,omitempty"`
	Checkpoints   []Checkpoint      `yaml:"checkpoints,omitempty" json:"checkpoints,omitempty"`
	Verify        map[string]string `yaml:"verify,omitempty" json:"verify,omitempty"`
}

type Checkpoint struct {
	Compact bool   `yaml:"compact,omitempty" json:"compact,omitempty"`
	Reopen  bool   `yaml:"reopen,omitempty" json:"reopen,omitempty"`
	Prompt  string `yaml:"prompt" json:"prompt"`
}

func (p Plan) Validate() error {
	if p.ContextWindow != nil && *p.ContextWindow <= 0 {
		return fmt.Errorf("context_window must be positive")
	}
	for i, c := range p.Checkpoints {
		if strings.TrimSpace(c.Prompt) == "" || strings.HasPrefix(strings.TrimSpace(c.Prompt), "/") {
			return fmt.Errorf("checkpoints[%d] requires a plain follow-up prompt", i)
		}
	}
	if len(p.Checkpoints) > 64 || len(p.Verify) > 32 {
		return fmt.Errorf("at most 64 checkpoints and 32 files")
	}
	size := 0
	for path, value := range p.Verify {
		if !fs.ValidPath(path) || path == "." || strings.ContainsAny(path, "\\:\x00") || strings.Contains("/"+path+"/", "/.git/") {
			return fmt.Errorf("verify requires a fixture file path, got %q", path)
		}
		size += len(value)
	}
	if size > 1<<20 {
		return fmt.Errorf("verified content exceeds 1 MiB")
	}
	return nil
}

// Report contains no model text. Nil means unavailable, zero is measured.
type Report struct {
	Requested       *int         `json:"requested_window"`
	Capacity        int          `json:"capacity"`
	Observed        int          `json:"observed_window"`
	Reserve         int          `json:"reserve"`
	Compactions     []Compaction `json:"compactions"`
	Reopens         int          `json:"reopens"`
	Turns           int          `json:"turns"`
	Verified        *bool        `json:"verified"`
	FirstVerifiedMS *int64       `json:"first_verified_ms"`
}
type Compaction struct {
	NextInput  *Size `json:"next_input"`
	DurationMS int64 `json:"duration_ms"`
	Before     *Size `json:"before"`
	After      *Size `json:"after"`
}
type Size struct {
	Tokens int    `json:"tokens"`
	Source string `json:"source"`
}
