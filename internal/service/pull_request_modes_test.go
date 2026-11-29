package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

func pullRequestRules(rules ...config.PullRequestRule) PullRequestModes {
	return func(context.Context) (config.PullRequestsConfig, error) {
		return config.PullRequestsConfig{Rules: rules}, nil
	}
}

// The launch prompt says how the repository opens pull requests: drafts,
// or ready for review. agent, and no rule, say nothing: the agent chooses.
func TestSpawnAgent_TheLaunchPromptSaysTheRepositorysPullRequestMode(t *testing.T) {
	modes := pullRequestRules(
		config.PullRequestRule{Match: "acme/*", Mode: config.PullRequestsDraft},
		config.PullRequestRule{Match: "acme/web-app", Mode: config.PullRequestsReady},
		config.PullRequestRule{Match: "acme/tools", Mode: config.PullRequestsAgent},
	)
	for repo, want := range map[string]string{
		"git@github.com:Acme/Web-App.git": "Open pull requests in acme/web-app ready for review, not as drafts. While a Legato review loop holds one, Legato keeps it a draft until it approves the head: do not mark it ready yourself.",
		"git@github.com:acme/api.git":     "Open pull requests in acme/api as drafts (`gh pr create --draft`): Legato refuses any other there.",
		"git@github.com:acme/tools.git":   "",
		"git@github.com:other/thing.git":  "",
	} {
		t.Run(repo, func(t *testing.T) {
			db := newServiceTestStore(t)
			ctx := context.Background()
			createTask(t, db, "task-1")
			if err := db.SetCodeContext(ctx, "task-1", &store.CodeContext{Repo: repo}); err != nil {
				t.Fatal(err)
			}
			mt := newMockTmux()
			svc := NewAgentService(db, mt, t.TempDir(), AgentServiceOptions{
				Adapter:            &fakeAdapter{name: "claude-code"},
				RepositoryGuidance: NewRepositoryGuidanceService(nil, nil),
				PullRequestModes:   modes,
			})
			if err := svc.SpawnAgent(ctx, "task-1", 0, 0); err != nil {
				t.Fatal(err)
			}
			prompt := spawnedLaunchPrompt(t, mt, "task-1")
			if want == "" {
				if strings.Contains(prompt, "## Pull requests") {
					t.Fatalf("launch prompt names a pull request mode: %q", prompt)
				}
				return
			}
			if !strings.Contains(prompt, "## Pull requests\n\n"+want) {
				t.Fatalf("launch prompt does not say %q: %q", want, prompt)
			}
		})
	}
}

func TestThePullRequestModeReadsTheRulesEachTime(t *testing.T) {
	t.Parallel()
	rules := []config.PullRequestRule{}
	modes := PullRequestModes(func(context.Context) (config.PullRequestsConfig, error) {
		return config.PullRequestsConfig{Rules: rules}, nil
	})
	if got := modes.PullRequestMode(context.Background(), "cpave3/legato"); got != "" {
		t.Fatalf("mode = %q", got)
	}
	rules = append(rules, config.PullRequestRule{Match: "CPAVE3/*", Mode: config.PullRequestsReady})
	if got := modes.PullRequestMode(context.Background(), "github.com/cpave3/legato"); got != config.PullRequestsReady {
		t.Fatalf("mode = %q", got)
	}
	var none PullRequestModes
	if got := none.PullRequestMode(context.Background(), "cpave3/legato"); got != "" {
		t.Fatalf("mode = %q", got)
	}
}

func TestReadyAfterReviewReadsTheRulesEachTime(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	rules := []config.PullRequestRule{{Match: "acme/*", Mode: config.PullRequestsDraft}}
	modes := PullRequestModes(func(context.Context) (config.PullRequestsConfig, error) {
		return config.PullRequestsConfig{Rules: rules}, nil
	})
	if modes.ReadyAfterReview(ctx, "acme/widget") {
		t.Fatal("a draft rule without ready_after_review marks stacks ready")
	}
	rules[0].ReadyAfterReview = true
	if !modes.ReadyAfterReview(ctx, "acme/widget") {
		t.Fatal("the saved ready_after_review is not read")
	}
	failing := PullRequestModes(func(context.Context) (config.PullRequestsConfig, error) {
		return config.PullRequestsConfig{}, errors.New("unreadable")
	})
	var none PullRequestModes
	if failing.ReadyAfterReview(ctx, "acme/widget") || none.ReadyAfterReview(ctx, "acme/widget") {
		t.Fatal("rules that cannot be read mark stacks ready")
	}
}

// Both questions read the rules each time; no rules, or rules that cannot
// be read, give the answer that changes nothing ("" and false).
func TestPullRequestModesAnswerFromTheRulesOrNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var none PullRequestModes
	if got := none.PullRequestMode(ctx, "acme/api"); got != "" {
		t.Fatalf("nil PullRequestMode = %q", got)
	}
	if none.ReadyAfterReview(ctx, "acme/api") {
		t.Fatal("nil ReadyAfterReview = true")
	}
	broken := PullRequestModes(func(context.Context) (config.PullRequestsConfig, error) {
		return config.PullRequestsConfig{}, errors.New("unreadable")
	})
	if got := broken.PullRequestMode(ctx, "acme/api"); got != "" {
		t.Fatalf("unreadable PullRequestMode = %q", got)
	}
	if broken.ReadyAfterReview(ctx, "acme/api") {
		t.Fatal("unreadable ReadyAfterReview = true")
	}
	reads := 0
	rules := PullRequestModes(func(context.Context) (config.PullRequestsConfig, error) {
		reads++
		return config.PullRequestsConfig{Rules: []config.PullRequestRule{
			{Match: "acme/*", Mode: config.PullRequestsDraft, ReadyAfterReview: true},
			{Match: "acme/web", Mode: config.PullRequestsReady},
		}}, nil
	})
	if got := rules.PullRequestMode(ctx, "acme/api"); got != config.PullRequestsDraft {
		t.Fatalf("PullRequestMode = %q", got)
	}
	if !rules.ReadyAfterReview(ctx, "acme/api") || rules.ReadyAfterReview(ctx, "acme/web") || rules.ReadyAfterReview(ctx, "other/x") {
		t.Fatal("ReadyAfterReview answered from the wrong rule")
	}
	if reads != 4 {
		t.Fatalf("rules read %d times, want once per question", reads)
	}
}
