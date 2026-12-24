package service

import (
	"context"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
)

func resourceRule(approve, resource string, ops ...string) config.CredentialRule {
	return config.CredentialRule{Operation: ops, Resource: resource, Approve: approve}
}

// grantByAsking asks for ops on resources, allows the approval with option,
// and returns the approval's ID.
func grantByAsking(t *testing.T, f brokerFixture, option string, ops []string, resources ...string) string {
	t.Helper()
	ctx := context.Background()
	result, err := f.broker.Request(ctx, request(ops, resources...))
	if err != nil || result.Status != AccessPending {
		t.Fatalf("the request = %+v, %v; want it pending", result, err)
	}
	if _, err := f.approvals.Decide(ctx, result.ApprovalID, ApprovalDecision{Decision: ApprovalAllow, Option: option, By: "web"}); err != nil {
		t.Fatal(err)
	}
	return result.ApprovalID
}

// A grant on a pattern allows a use only where the rule that decides that
// use is no stricter than the grant: a resource a more specific rule asks
// for each time still asks.
func TestAPatternGrantDoesNotCoverAResourceAStricterRuleGuards(t *testing.T) {
	for _, decider := range useDeciders {
		t.Run(decider.name, func(t *testing.T) {
			f := newBrokerFixture(t, eleven(
				resourceRule("session", "host/**", "write"),
				resourceRule("request", "host/issue/SEC-*", "write"),
			))
			ctx := context.Background()
			grantByAsking(t, f, "session", []string{"write"}, "host/**")

			if d, err := decider.decide(f.broker, ctx, use("write", "host/issue/AG-1")); err != nil || !d.Allowed {
				t.Fatalf("a resource of the grant's own rule: %+v, %v", d, err)
			}
			d, err := decider.decide(f.broker, ctx, use("write", "host/issue/SEC-1"))
			if err != nil || d.Allowed || d.ApprovalID == "" {
				t.Fatalf("a resource a request rule guards: %+v, %v; want it asked", d, err)
			}
			approval, _ := f.approvals.Get(ctx, d.ApprovalID)
			if approval.Options[0].ID != "once" {
				t.Fatalf("options = %+v; want the request rule's", approval.Options)
			}
		})
	}
}

// A use that falls to a stricter rule because the first rule's limit is
// spent asks, whatever grant the first rule's approval left.
func TestASessionGrantDoesNotCoverAUseThatFellToAStricterRule(t *testing.T) {
	limited := rule("session", "speak")
	limited.Limits = []config.RuleLimit{{Meter: "requests", Count: 1, Period: 24 * time.Hour}}
	f := newBrokerFixture(t, eleven(limited, rule("request", "speak")))
	ctx := context.Background()
	grantByAsking(t, f, "session", []string{"speak"})

	if d, _ := f.broker.Authorize(ctx, use("speak", "")); !d.Allowed {
		t.Fatalf("the use within the limit: %+v", d)
	}
	d, _ := f.broker.Authorize(ctx, use("speak", ""))
	if d.Allowed || d.ApprovalID == "" {
		t.Fatalf("a use past the limit: %+v; want it asked", d)
	}
}

// A grant from a decision no device signed does not cover a resource whose
// rule needs a signed one.
func TestAPatternGrantDoesNotCoverAResourceThatNeedsASignature(t *testing.T) {
	signed := resourceRule("session", "host/issue/SEC-*", "write")
	yes := true
	signed.Signed = &yes
	f := newBrokerFixture(t, eleven(resourceRule("session", "host/**", "write"), signed))
	ctx := context.Background()
	grantByAsking(t, f, "session", []string{"write"}, "host/**")

	d, err := f.broker.Authorize(ctx, use("write", "host/issue/SEC-1"))
	if err != nil || d.Allowed || d.ApprovalID == "" {
		t.Fatalf("a resource that needs a signature: %+v, %v; want it asked", d, err)
	}
	if approval, _ := f.approvals.Get(ctx, d.ApprovalID); !approval.Signed {
		t.Fatalf("the approval = %+v; want it signed", approval)
	}
}
