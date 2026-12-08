package service

import (
	"context"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

// A trial's agent (a shadow's, a pure trial's) uses a credential only for a
// read whose rule is auto: a read whose rule would ask, and anything that is
// not a read whatever its rule, is refused at once without asking anyone.
// Each refusal is audited, which is where the trace counts it, and none
// raises an approval.
func TestATrialAgentUsesACredentialOnlyForAReadAnAutoRuleAllows(t *testing.T) {
	for _, mark := range []string{store.ExecutionEvalShadow, store.ExecutionEvalTrial} {
		t.Run(mark, func(t *testing.T) {
			// As the Jira profile's policy reads, with a read that asks too.
			f := newBrokerFixture(t, eleven(
				rule("auto", "search", "read"),
				rule("session", "http.read"),
				rule("request", "comment", "create"),
				rule("auto", "write"),
			))
			ctx := context.Background()
			if err := f.store.SetExecutionEvalMark(ctx, "ex-1", mark); err != nil {
				t.Fatal(err)
			}
			for _, op := range []string{"search", "read"} {
				for _, decider := range useDeciders {
					if d, err := decider.decide(f.broker, ctx, use(op, "issue/OPS-1")); err != nil || !d.Allowed {
						t.Errorf("%s %s = %+v, %v; an auto read goes through", decider.name, op, d, err)
					}
				}
			}
			refused := map[string]string{
				"http.read": "would ask the operator",
				"comment":   "only to read",
				"create":    "only to read",
				"write":     "only to read",
			}
			for op, reason := range refused {
				for _, decider := range useDeciders {
					d, err := decider.decide(f.broker, ctx, use(op, "issue/OPS-1"))
					if err != nil || d.Allowed || d.ApprovalID != "" || !strings.Contains(d.Reason, reason) {
						t.Errorf("%s %s = %+v, %v; want refused: %s", decider.name, op, d, err, reason)
					}
				}
			}
			if result, err := f.broker.Request(ctx, request([]string{"read"})); err != nil || result.Status != AccessGranted {
				t.Errorf("request read = %+v, %v", result, err)
			}
			for _, op := range []string{"http.read", "comment"} {
				result, err := f.broker.Request(ctx, request([]string{op}))
				if err != nil || result.Status != AccessDenied || result.ApprovalID != "" {
					t.Errorf("request %s = %+v, %v; want refused without asking", op, result, err)
				}
			}
			approvals, err := f.approvals.List(ctx, store.ApprovalFilter{})
			if err != nil || len(approvals) != 0 {
				t.Fatalf("a trial agent raised approvals: %+v, %v", approvals, err)
			}
			refusals := 0
			for _, event := range auditEvents(t, f.store) {
				if event == "refuse" {
					refusals++
				}
			}
			// Four refused ops by two deciders, and two requests.
			if refusals != 10 {
				t.Fatalf("refusals audited = %d, want 10: %v", refusals, auditEvents(t, f.store))
			}
		})
	}
}

// A trial's agent, a shadow's or a pure trial's (LEG-928), is refused an
// SSH login, which could carry a push past Legato's proxy, and every push,
// whatever the rules say; each refusal is audited, where the trace reads it.
func TestATrialAgentIsRefusedPushesAndSSHLogins(t *testing.T) {
	for _, mark := range []string{store.ExecutionEvalShadow, store.ExecutionEvalTrial} {
		f := newBrokerFixture(t, eleven(rule("auto", "git.read", "git.push", "ssh.login", "pr.create")))
		ctx := context.Background()
		if err := f.store.SetExecutionEvalMark(ctx, "ex-1", mark); err != nil {
			t.Fatal(err)
		}
		if d, err := f.broker.Authorize(ctx, use("git.read", "github:acme/app")); err != nil || !d.Allowed {
			t.Fatalf("%s: fetch = %+v, %v", mark, d, err)
		}
		for _, op := range []string{"git.push", "ssh.login", "pr.create"} {
			if d, err := f.broker.Authorize(ctx, use(op, "github:acme/app")); err != nil || d.Allowed || d.ApprovalID != "" {
				t.Errorf("%s: %s = %+v, %v", mark, op, d, err)
			}
		}
		refusals, err := f.store.ListCredentialAudit(ctx, store.CredentialAuditFilter{Event: "refuse", ExecutionID: "ex-1"})
		if err != nil || len(refusals) != 3 {
			t.Errorf("%s: audited refusals %d (%v), want 3", mark, len(refusals), err)
		}
	}
}

// An execution with no eval mark is decided by the rules as ever: a read
// whose rule asks raises an approval.
func TestAnExecutionThatIsNoTrialsStillAsks(t *testing.T) {
	f := newBrokerFixtureWith(t, CredentialBrokerOptions{}, config.CredentialConfig{Name: "eleven", Secret: "env://BROKER_TEST_KEY", Profile: "secret",
		Policy: []config.CredentialRule{rule("session", "http.read")}})
	d, err := f.broker.CheckUse(context.Background(), use("http.read", ""))
	if err != nil || d.Allowed || d.ApprovalID == "" {
		t.Fatalf("check = %+v, %v; want a pending approval", d, err)
	}
}
