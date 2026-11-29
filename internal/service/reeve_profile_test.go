package service

import (
	"context"
	"errors"
	"testing"
)

func profileReeve(t *testing.T, d ReeveDefaults, p NewWorkDefaults, perr error) (*ReeveService, *fakeReeveAgents, *int) {
	t.Helper()
	svc, _, agents, _ := newReeveFixture(t)
	calls := 0
	svc.opts.Defaults = func() ReeveDefaults { return d }
	svc.opts.NewWorkDefaults = func(context.Context) (NewWorkDefaults, error) {
		calls++
		return p, perr
	}
	return svc, agents, &calls
}

var workProfile = NewWorkDefaults{Agent: "claude-code", Account: "work", Tier: "fast"}

func TestFreshReeveFollowsUsageProfile(t *testing.T) {
	svc, agents, _ := profileReeve(t, ReeveDefaults{}, workProfile, nil)
	session, err := svc.Start(context.Background(), ReeveStart{})
	if err != nil {
		t.Fatal(err)
	}
	got := agents.spawned[0]
	if got.AgentKind != "claude-code" || got.Account != "work" || got.Tier != "fast" || got.Model != "" {
		t.Fatalf("spawn = %+v", got)
	}
	if session.AgentKind != "claude-code" || session.Tier != "fast" {
		t.Fatalf("session = %+v", session)
	}
}

func TestExplicitReeveAccountOverridesProfile(t *testing.T) {
	svc, agents, _ := profileReeve(t, ReeveDefaults{Account: "personal"}, NewWorkDefaults{Agent: "codex", Tier: "fast"}, nil)
	if _, err := svc.Start(context.Background(), ReeveStart{}); err != nil {
		t.Fatal(err)
	}
	// An account names a Claude account, so it runs Claude Code, not the
	// profile's codex, and takes none of codex's tier.
	if got := agents.spawned[0]; got.Account != "personal" || got.AgentKind != "claude-code" || got.Tier != "" {
		t.Fatalf("spawn = %+v", got)
	}
}

func TestExplicitReeveModelDropsProfileTier(t *testing.T) {
	svc, agents, _ := profileReeve(t, ReeveDefaults{Model: "opus"}, workProfile, nil)
	if _, err := svc.Start(context.Background(), ReeveStart{}); err != nil {
		t.Fatal(err)
	}
	if got := agents.spawned[0]; got.Model != "opus" || got.Tier != "" || got.Account != "work" {
		t.Fatalf("spawn = %+v", got)
	}
}

func TestReeveStartWithoutProfileWiringIsUnchanged(t *testing.T) {
	svc, _, agents, _ := newReeveFixture(t)
	svc.opts.Defaults = func() ReeveDefaults { return ReeveDefaults{} }
	if _, err := svc.Start(context.Background(), ReeveStart{}); err != nil {
		t.Fatal(err)
	}
	if got := agents.spawned[0]; got.AgentKind != "" || got.Account != "" || got.Tier != "" {
		t.Fatalf("spawn = %+v", got)
	}
}

func TestReeveResumeIgnoresProfileAndKeepsTier(t *testing.T) {
	svc, agents, calls := profileReeve(t, ReeveDefaults{}, workProfile, nil)
	ctx := context.Background()
	session, err := svc.Start(ctx, ReeveStart{})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.End(ctx, session.TaskID); err != nil {
		t.Fatal(err)
	}
	*calls = 0
	svc.opts.NewWorkDefaults = func(context.Context) (NewWorkDefaults, error) {
		*calls++
		return NewWorkDefaults{Agent: "claude-code", Account: "other", Tier: "deep"}, nil
	}
	if _, err := svc.Resume(ctx, session.TaskID, ReeveStart{}); err != nil {
		t.Fatal(err)
	}
	got := agents.spawned[1]
	if got.Account != "" || got.SessionPolicy != "resume" || got.Tier != "fast" || got.AgentKind != "claude-code" {
		t.Fatalf("resume = %+v", got)
	}
	if *calls != 0 {
		t.Fatalf("resume consulted the profile %d times", *calls)
	}
}

func TestReeveResumeWithModelDropsStoredTier(t *testing.T) {
	svc, agents, _ := profileReeve(t, ReeveDefaults{}, workProfile, nil)
	ctx := context.Background()
	session, err := svc.Start(ctx, ReeveStart{})
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.End(ctx, session.TaskID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Resume(ctx, session.TaskID, ReeveStart{Model: "sonnet"}); err != nil {
		t.Fatal(err)
	}
	if got := agents.spawned[1]; got.Tier != "" || got.Model != "sonnet" {
		t.Fatalf("resume = %+v", got)
	}
}

func TestReeveStartsWhenProfileFails(t *testing.T) {
	svc, agents, _ := profileReeve(t, ReeveDefaults{Agent: "chimera"}, NewWorkDefaults{}, errors.New("bad profile"))
	if _, err := svc.Start(context.Background(), ReeveStart{}); err != nil {
		t.Fatalf("the Reeve, the tool to fix a broken profile, refused to start: %v", err)
	}
	if got := agents.spawned[0]; got.AgentKind != "chimera" || got.Account != "" || got.Tier != "" {
		t.Fatalf("spawn = %+v", got)
	}
}

func TestReeveLaunchPrecedence(t *testing.T) {
	codex := NewWorkDefaults{Agent: "codex", Tier: "fast"}
	for _, tc := range []struct {
		name string
		in   ReeveStart
		d    ReeveDefaults
		p    NewWorkDefaults
		want reeveLaunchChoice
	}{
		{"profile", ReeveStart{}, ReeveDefaults{}, workProfile, reeveLaunchChoice{Agent: "claude-code", Tier: "fast", Account: "work"}},
		{"no profile", ReeveStart{}, ReeveDefaults{}, NewWorkDefaults{}, reeveLaunchChoice{}},
		{"reeve.account", ReeveStart{}, ReeveDefaults{Account: "personal"}, workProfile, reeveLaunchChoice{Agent: "claude-code", Account: "personal"}},
		{"reeve.account default", ReeveStart{}, ReeveDefaults{Account: "default"}, workProfile, reeveLaunchChoice{Agent: "claude-code", Account: "default"}},
		{"session account", ReeveStart{Account: "x"}, ReeveDefaults{Account: "personal"}, workProfile, reeveLaunchChoice{Agent: "claude-code", Account: "x"}},
		{"session account alone", ReeveStart{Account: "x"}, ReeveDefaults{}, codex, reeveLaunchChoice{Agent: "claude-code", Account: "x"}},
		// LEG-715: naming the profile's tool keeps its account, but an
		// explicit tool takes no tier.
		{"reeve.agent is the profile's", ReeveStart{}, ReeveDefaults{Agent: "claude-code"}, workProfile, reeveLaunchChoice{Agent: "claude-code", Account: "work"}},
		{"session names the profile's tool", ReeveStart{Agent: "claude-code"}, ReeveDefaults{}, workProfile, reeveLaunchChoice{Agent: "claude-code", Account: "work"}},
		{"session names another tool", ReeveStart{Agent: "codex"}, ReeveDefaults{}, workProfile, reeveLaunchChoice{Agent: "codex"}},
		{"reeve.agent another tool", ReeveStart{}, ReeveDefaults{Agent: "chimera"}, workProfile, reeveLaunchChoice{Agent: "chimera"}},
		{"session tool drops reeve.account", ReeveStart{Agent: "chimera"}, ReeveDefaults{Agent: "claude-code", Account: "work"}, NewWorkDefaults{}, reeveLaunchChoice{Agent: "chimera"}},
		{"session claude keeps reeve.account", ReeveStart{Agent: "claude-code"}, ReeveDefaults{Account: "personal"}, workProfile, reeveLaunchChoice{Agent: "claude-code", Account: "personal"}},
		{"model drops tier", ReeveStart{Model: "sonnet"}, ReeveDefaults{}, workProfile, reeveLaunchChoice{Agent: "claude-code", Model: "sonnet", Account: "work"}},
		{"codex profile", ReeveStart{}, ReeveDefaults{}, codex, reeveLaunchChoice{Agent: "codex", Tier: "fast"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := reeveLaunch(tc.in, tc.d, tc.p); got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}
