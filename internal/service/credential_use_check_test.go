package service

import (
	"context"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

// useDecider is Authorize or CheckUse: both refuse the same uses for the
// same reasons.
type useDecider struct {
	name   string
	decide func(*CredentialBroker, context.Context, CredentialUse) (UseDecision, error)
}

var useDeciders = []useDecider{
	{"authorize", (*CredentialBroker).Authorize},
	{"check", (*CredentialBroker).CheckUse},
}

// Every refusal of a use, by Authorize and by CheckUse alike: the agent is
// told the bare reason, the audit log records it once with the call that
// made the use, and nothing is metered.
func TestEveryRefusalOfAUseIsTheSameForAuthorizeAndCheck(t *testing.T) {
	const call = "curl -X POST https://api.example.com/thing"
	cases := []struct {
		name        string
		credentials []config.CredentialConfig
		setup       func(t *testing.T, f brokerFixture)
		use         CredentialUse
		reason      string
	}{
		{
			name:        "the agent is not running",
			credentials: []config.CredentialConfig{eleven(rule("auto", "read"))},
			setup: func(t *testing.T, f brokerFixture) {
				if err := f.store.TerminalizeExecution(context.Background(), "ex-1", store.ExecutionCancelled); err != nil {
					t.Fatal(err)
				}
			},
			use:    use("read", ""),
			reason: "the agent is not running",
		},
		{
			name:        "a host-only credential",
			credentials: []config.CredentialConfig{{Name: "eleven", Secret: "env://BROKER_TEST_KEY", Profile: "mqtt", Policy: []config.CredentialRule{rule("auto", "read")}}},
			use:         use("read", ""),
			reason:      hostOnlyReason("eleven"),
		},
		{
			name:        "a read-only execution",
			credentials: []config.CredentialConfig{eleven(rule("auto", "git.push"))},
			setup: func(t *testing.T, f brokerFixture) {
				if err := f.store.SetExecutionReadOnly(context.Background(), "ex-1"); err != nil {
					t.Fatal(err)
				}
			},
			use:    use("git.push", ""),
			reason: "this agent may only look: it was started to find something out, so git.push is refused",
		},
		{
			name:        "a pull request that is not a draft in a draft repository",
			credentials: []config.CredentialConfig{eleven(rule("auto", "pr.create"))},
			setup: func(t *testing.T, f brokerFixture) {
				f.broker.SetPullRequestModes(pullRequestRules(config.PullRequestRule{Match: "acme/app", Mode: config.PullRequestsDraft}))
			},
			use:    use("pr.create", "github:acme/app"),
			reason: pullRequestDraftRefusal("acme/app"),
		},
		{
			name:        "no rule",
			credentials: []config.CredentialConfig{eleven(rule("auto", "read"))},
			use:         use("admin", ""),
			reason:      "no rule of eleven allows admin on all of it",
		},
		{
			name: "a repository the credential does not list",
			credentials: []config.CredentialConfig{{Name: "eleven", Secret: "env://BROKER_TEST_KEY", Profile: "secret",
				Settings: config.CredentialSettings{Repositories: []string{"acme/app"}}, Policy: []config.CredentialRule{rule("auto", "write")}}},
			use:    use("admin", "github:other/thing"),
			reason: "other/thing is not one of the repositories of eleven (settings.repositories in config.yaml)",
		},
		{
			name:        "a deny rule",
			credentials: []config.CredentialConfig{eleven(rule("deny", "admin"))},
			use:         use("admin", ""),
			reason:      "eleven does not allow admin on all of it",
		},
	}
	for _, tc := range cases {
		for _, d := range useDeciders {
			t.Run(tc.name+"/"+d.name, func(t *testing.T) {
				f := newBrokerFixture(t, tc.credentials...)
				if tc.setup != nil {
					tc.setup(t, f)
				}
				ctx := context.Background()
				u := tc.use
				u.Call = call
				decision, err := d.decide(f.broker, ctx, u)
				if err != nil {
					t.Fatal(err)
				}
				if decision.Allowed || decision.ApprovalID != "" || decision.Reason != tc.reason {
					t.Fatalf("decision = %+v; want refused with %q", decision, tc.reason)
				}
				entries, err := f.store.ListCredentialAudit(ctx, store.CredentialAuditFilter{})
				if err != nil {
					t.Fatal(err)
				}
				if len(entries) != 1 {
					t.Fatalf("audit = %+v; want one refusal", entries)
				}
				e := entries[0]
				if e.Event != "refuse" || e.Detail != tc.reason+" · "+call || e.Credential != u.Credential ||
					e.Operation != u.Operation || e.Resource != u.Resource || e.TaskID != "task-1" || e.ExecutionID != "ex-1" {
					t.Fatalf("audit entry = %+v", e)
				}
				if total, _ := f.store.CredentialMeterTotal(ctx, u.Credential, "requests", time.Time{}); total != 0 {
					t.Fatalf("a refusal was metered: %d", total)
				}
			})
		}
	}
}

// A use no credential of that name covers is an error, not a refusal.
func TestAUseOfAnUnknownCredentialIsAnError(t *testing.T) {
	for _, d := range useDeciders {
		f := newBrokerFixture(t, eleven(rule("auto", "read")))
		u := use("read", "")
		u.Credential = "nope"
		if decision, err := d.decide(f.broker, context.Background(), u); err == nil || decision.Allowed {
			t.Errorf("%s = %+v, %v; want an error", d.name, decision, err)
		}
		if events := auditEvents(t, f.store); len(events) != 0 {
			t.Errorf("%s audited %v", d.name, events)
		}
	}
}

// An auto rule allows the use either way; only Authorize records and
// meters it, since CheckUse decides without using.
func TestAnAutoUseIsRecordedByAuthorizeAndNotByCheck(t *testing.T) {
	ctx := context.Background()
	f := newBrokerFixture(t, eleven(rule("auto", "read")))
	u := use("read", "")
	u.Call = "curl"
	if d, err := f.broker.CheckUse(ctx, u); err != nil || !d.Allowed {
		t.Fatalf("check = %+v, %v", d, err)
	}
	if events := auditEvents(t, f.store); len(events) != 0 {
		t.Fatalf("check audited %v", events)
	}
	if total, _ := f.store.CredentialMeterTotal(ctx, "eleven", "requests", time.Time{}); total != 0 {
		t.Fatalf("check metered %d", total)
	}
	if d, err := f.broker.Authorize(ctx, u); err != nil || !d.Allowed {
		t.Fatalf("authorize = %+v, %v", d, err)
	}
	entries, _ := f.store.ListCredentialAudit(ctx, store.CredentialAuditFilter{})
	if len(entries) != 1 || entries[0].Event != "use" || entries[0].Detail != "auto · curl" {
		t.Fatalf("audit = %+v", entries)
	}
	if total, _ := f.store.CredentialMeterTotal(ctx, "eleven", "requests", time.Time{}); total != 1 {
		t.Fatalf("requests metered = %d; want 1", total)
	}
}

// A grant for one use is allowed by CheckUse as often as it is asked, and
// spent by the first Authorize.
func TestCheckDoesNotSpendAGrantAndAuthorizeDoes(t *testing.T) {
	ctx := context.Background()
	f := newBrokerFixture(t, eleven(rule("request", "read")))
	d, err := f.broker.CheckUse(ctx, use("read", ""))
	if err != nil || d.Allowed || d.ApprovalID == "" {
		t.Fatalf("first check = %+v, %v; want it to ask", d, err)
	}
	if _, err := f.approvals.Decide(ctx, d.ApprovalID, ApprovalDecision{Decision: ApprovalAllow, Option: grantOnce}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if d, err := f.broker.CheckUse(ctx, use("read", "")); err != nil || !d.Allowed {
			t.Fatalf("check %d = %+v, %v", i, d, err)
		}
	}
	if d, err := f.broker.Authorize(ctx, use("read", "")); err != nil || !d.Allowed {
		t.Fatalf("authorize = %+v, %v", d, err)
	}
	if d, err := f.broker.CheckUse(ctx, use("read", "")); err != nil || d.Allowed {
		t.Fatalf("check after the grant was spent = %+v, %v", d, err)
	}
	uses := 0
	for _, event := range auditEvents(t, f.store) {
		if event == "use" {
			uses++
		}
	}
	if uses != 1 {
		t.Fatalf("uses audited = %d; want 1", uses)
	}
}
