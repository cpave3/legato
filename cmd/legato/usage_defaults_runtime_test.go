package main

import (
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/service"
)

// LEG-715 review: a profile's Claude Code reviewer left on Default account
// keeps the default login; the pass must not take the author's account.
func TestAProfileReviewerOnTheDefaultLoginStaysThere(t *testing.T) {
	t.Parallel()
	base := service.ReviewPassSettings{Enabled: true, Agent: "codex", Model: "gpt"}
	for _, tc := range []struct {
		reviewer config.UsageProfileReviewer
		want     string
	}{
		{config.UsageProfileReviewer{Agent: "claude-code"}, "default"},
		{config.UsageProfileReviewer{Agent: "claude-code", Account: "review"}, "review"},
		{config.UsageProfileReviewer{Agent: "codex"}, ""},
	} {
		got := applyProfileReviewer(base, tc.reviewer)
		if got.Agent != tc.reviewer.Agent || got.Account != tc.want || got.Model != "" || !got.Enabled {
			t.Fatalf("%+v: %+v, want account %q", tc.reviewer, got, tc.want)
		}
	}
}
