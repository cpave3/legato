package service

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/storetest"
)

// profileReviewAgents answers a review pass's question for the usage
// profile and resolves an account without touching a real login.
type profileReviewAgents struct {
	ReviewAgents
	defaults NewWorkDefaults
	repos    []string
}

func (a *profileReviewAgents) NewWorkDefaults(_ context.Context, repo string) (NewWorkDefaults, error) {
	a.repos = append(a.repos, repo)
	return a.defaults, nil
}

func (a *profileReviewAgents) resolveClaudeAccount(_ context.Context, opts AgentSpawnOptions, kind string) (*store.AgentAccountIdentity, error) {
	if kind != "claude-code" {
		return nil, nil
	}
	return &store.AgentAccountIdentity{Provider: "claude", Account: opts.Account}, nil
}

// LEG-715: a Claude Code reviewer that names no account keeps the usage
// profile's account; a named account, "default" included, stands.
func TestAClaudeReviewerKeepsTheProfilesAccount(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		defaults ReviewPassSettings
		override *ReviewPassOverride
		profile  NewWorkDefaults
		want     string
	}{
		{"reviewer names no account", ReviewPassSettings{Enabled: true, Agent: "claude-code"}, nil, NewWorkDefaults{Agent: "claude-code", Account: "work"}, "work"},
		{"override back to Claude Code", ReviewPassSettings{Enabled: true, Agent: "codex"}, &ReviewPassOverride{Agent: "claude-code"}, NewWorkDefaults{Agent: "claude-code", Account: "work"}, "work"},
		{"reviewer names default", ReviewPassSettings{Enabled: true, Agent: "claude-code", Account: "default"}, nil, NewWorkDefaults{Agent: "claude-code", Account: "work"}, "default"},
		{"reviewer names an account", ReviewPassSettings{Enabled: true, Agent: "claude-code", Account: "review"}, nil, NewWorkDefaults{Agent: "claude-code", Account: "work"}, "review"},
		{"profile of another tool", ReviewPassSettings{Enabled: true, Agent: "claude-code"}, nil, NewWorkDefaults{Agent: "codex"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := storetest.Open(t, filepath.Join(t.TempDir(), "review.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			agents := &profileReviewAgents{defaults: tc.profile}
			svc := NewReviewPassService(db, ReviewPassOptions{Agents: agents, Config: func() ReviewPassConfig { return ReviewPassConfig{Defaults: tc.defaults} }})
			loop := &store.HandoffReview{TaskID: "T1"}
			if tc.override != nil {
				settings := tc.defaults
				settings.ReviewerOverride = tc.override
				data, _ := encodeJSON(settings)
				loop.Settings = data
			}
			got, err := svc.newPassSettings(context.Background(), loop, 1, "acme/widget")
			if err != nil {
				t.Fatal(err)
			}
			if got.Account != tc.want || got.accountIdentity == nil || got.accountIdentity.Account != tc.want {
				t.Fatalf("settings = %+v identity %+v, want account %q", got, got.accountIdentity, tc.want)
			}
		})
	}
}
