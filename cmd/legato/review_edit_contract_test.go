package main

import (
	"encoding/json"
	"testing"
)

// Chapter and annotation edits read --risk and --order the same way, and
// refuse what neither can take before any store is opened.
func TestReviewEditsRefuseBadRiskAndOrderAlike(t *testing.T) {
	cases := []struct {
		name string
		args []string
		code string
	}{
		{"an unknown risk", []string{"--risk", "huge"}, "invalid_risk"},
		{"a risk with --clear-risk", []string{"--risk", "high", "--clear-risk"}, "invalid_risk"},
		{"an order that is not a number", []string{"--order", "x"}, "invalid_order"},
		{"an order with --clear-order", []string{"--order", "1", "--clear-order"}, "conflicting_input"},
		{"no change", nil, "no_changes"},
	}
	edits := []struct {
		command string
		run     func([]string) int
	}{
		{"review.chapter.edit", runReviewChapterEditContract},
		{"review.annotation.edit", runReviewAnnotationEditContract},
	}
	for _, edit := range edits {
		for _, tc := range cases {
			args := append([]string{"id-1", "--json"}, tc.args...)
			out, exit := captureStderrWithCode(t, func() int { return edit.run(args) })
			var envelope struct {
				OK      bool   `json:"ok"`
				Command string `json:"command"`
				Error   struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			if err := json.Unmarshal([]byte(out), &envelope); err != nil {
				t.Fatalf("%s, %s: %q: %v", edit.command, tc.name, out, err)
			}
			if exit != exitUsage || envelope.OK || envelope.Command != edit.command || envelope.Error.Code != tc.code {
				t.Errorf("%s, %s: exit %d, %s; want %s", edit.command, tc.name, exit, out, tc.code)
			}
		}
	}
}
