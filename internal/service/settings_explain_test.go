package service

import (
	"context"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
)

func TestExplainTheReviewerForARepository(t *testing.T) {
	t.Parallel()
	cfg, err := config.LoadBytes([]byte(lookupConfig))
	if err != nil {
		t.Fatal(err)
	}
	var asked string
	e := NewSettingsExplainer(SettingsExplainerOptions{
		Started: func() *config.Config { return cfg },
		Selection: func(_ context.Context, repo string) (UsageSelection, error) {
			asked = repo
			return UsageSelection{Repository: repo, Source: "pin", Profile: config.UsageProfile{Name: "Economy", Agent: "codex", Reviewer: &config.UsageProfileReviewer{Agent: "codex"}}}, nil
		},
	})
	got, err := e.Explain(context.Background(), "review_passes.reviewer.agent", "cpave3/legato", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Key != "review_passes.reviewer" || asked != got.Repo || !strings.HasSuffix(got.Repo, "cpave3/legato") || got.Effective.Agent != "codex" {
		t.Fatalf("explanation %+v (asked %q)", got, asked)
	}
	for _, c := range got.Candidates {
		if c.Layer == ReviewerLayerConfig && (c.Won || !strings.Contains(c.Value, "chimera")) {
			t.Fatalf("config candidate %+v", c)
		}
		if c.Layer == ReviewerLayerProfile && !c.Won {
			t.Fatalf("the profile should win: %+v", c)
		}
	}
	if _, err := e.Explain(context.Background(), "icons", "", ""); err == nil {
		t.Fatal("explained a setting that combines with nothing")
	}
}

func TestExplainNamesAMissingLoop(t *testing.T) {
	t.Parallel()
	s := newLookupFixture(t, "")
	e := NewSettingsExplainer(SettingsExplainerOptions{Store: s.db, Settings: s})
	if _, err := e.Explain(context.Background(), "review_passes.reviewer", "", "no-such-loop"); err == nil || !strings.Contains(err.Error(), "no review loop") {
		t.Fatalf("err %v", err)
	}
}
