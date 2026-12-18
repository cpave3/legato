package service

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

const jiraHost = "acme.atlassian.net"

// wideJira is a broker with a jira credential whose rules are rules, and a
// clock the test moves.
func wideJira(t *testing.T, opts CredentialBrokerOptions, rules ...config.CredentialRule) brokerFixture {
	t.Helper()
	t.Setenv("JIRA_TOKEN_SRC", jiraToken)
	c := jiraCredential(config.CredentialSettings{Upstream: "https://" + jiraHost, Username: "bot@example.com"})
	c.Policy = rules
	return newBrokerFixtureWith(t, opts, c)
}

func windowRule(resource string, ops ...string) config.CredentialRule {
	r := resourceRule("window", resource, ops...)
	r.WindowDuration = 30 * time.Minute
	return r
}

func jiraUse(op, issue string) CredentialUse {
	return CredentialUse{TaskID: "task-1", ExecutionID: "ex-1", Credential: "jira", Operation: op, Resource: jiraHost + "/issue/" + issue}
}

func wideResourceOf(t *testing.T, a *Approval) string {
	t.Helper()
	var d struct {
		WideResource string `json:"wide_resource"`
	}
	if err := json.Unmarshal(a.Details, &d); err != nil {
		t.Fatal(err)
	}
	return d.WideResource
}

// askFor makes the use and returns the approval it left pending.
func askFor(t *testing.T, f brokerFixture, use CredentialUse) *Approval {
	t.Helper()
	ctx := context.Background()
	d, err := f.broker.Authorize(ctx, use)
	if err != nil || d.Allowed || d.ApprovalID == "" {
		t.Fatalf("%s on %s: %+v, %v; want it asked", use.Operation, use.Resource, d, err)
	}
	approval, err := f.approvals.Get(ctx, d.ApprovalID)
	if err != nil || approval.Status != store.ApprovalPending {
		t.Fatalf("approval = %+v, %v", approval, err)
	}
	return approval
}

func allow(t *testing.T, f brokerFixture, id, option string) {
	t.Helper()
	if _, err := f.approvals.Decide(context.Background(), id, ApprovalDecision{Decision: ApprovalAllow, Option: option, By: "web"}); err != nil {
		t.Fatal(err)
	}
}

func TestAProxiedApprovalOffersTheRulesWholeScope(t *testing.T) {
	cases := []struct {
		name    string
		rule    config.CredentialRule
		options string
		wide    string
	}{
		{"a session rule with no resource", rule("session", "write"), "session,window,once,session-wide,window-wide,deny", "**"},
		{"a session rule on a pattern", resourceRule("session", jiraHost+"/issue/**", "write"), "session,window,once,session-wide,window-wide,deny", jiraHost + "/issue/**"},
		{"a window rule", windowRule("", "write"), "window,once,window-wide,deny", "**"},
		{"a request rule asks each time, so offers no wider scope", rule("request", "write"), "once,deny", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := wideJira(t, CredentialBrokerOptions{}, tc.rule)
			approval := askFor(t, f, jiraUse("write", "AG-1"))
			if got := optionIDs(approval); got != tc.options {
				t.Fatalf("options = %s; want %s", got, tc.options)
			}
			if got := wideResourceOf(t, approval); got != tc.wide {
				t.Fatalf("wide_resource = %q; want %q", got, tc.wide)
			}
		})
	}
}

// The wide options say what they cover in their own label, since most
// clients list an approval's options with nothing beside them.
func TestTheWideOptionsNameWhatTheyCover(t *testing.T) {
	f := wideJira(t, CredentialBrokerOptions{}, windowRule(jiraHost+"/issue/**", "write"))
	approval := askFor(t, f, jiraUse("write", "AG-1"))
	for _, o := range approval.Options {
		if o.ID != "window-wide" {
			continue
		}
		if o.Label != "For 30 minutes, any write" || o.Description != "Any write with jira within "+jiraHost+"/issue/**" || o.Kind != ApprovalAllow {
			t.Fatalf("option = %+v", o)
		}
		return
	}
	t.Fatalf("no window-wide option: %+v", approval.Options)
}

func TestARequestThatAlreadyNamesTheRulesScopeOffersNoWiderOne(t *testing.T) {
	f := wideJira(t, CredentialBrokerOptions{}, resourceRule("session", jiraHost+"/**", "write"))
	ctx := context.Background()
	result, err := f.broker.Request(ctx, AccessRequest{TaskID: "task-1", ExecutionID: "ex-1", Credential: "jira", Operations: []string{"write"}, Resources: []string{jiraHost + "/**"}})
	if err != nil || result.Status != AccessPending {
		t.Fatalf("result = %+v, %v", result, err)
	}
	approval, _ := f.approvals.Get(ctx, result.ApprovalID)
	if got := optionIDs(approval); got != "session,window,once,deny" {
		t.Fatalf("options = %s", got)
	}
}

// GitHub grants are per branch on purpose.
func TestAGitHubApprovalOffersNoWiderScope(t *testing.T) {
	f := newGitHubFixtureWith(t, func(c *config.CredentialConfig) {
		c.Policy = []config.CredentialRule{rule("session", "git.push")}
	})
	ctx := context.Background()
	d, err := f.broker.CheckUse(ctx, CredentialUse{TaskID: "task-1", ExecutionID: "ex-1", Credential: "gh", Operation: "git.push", Resource: "github:cpave3/legato@refs/heads/legato/fix"})
	if err != nil || d.ApprovalID == "" {
		t.Fatalf("decision = %+v, %v", d, err)
	}
	approval, _ := f.approvals.Get(ctx, d.ApprovalID)
	if got := optionIDs(approval); got != "session,window,once,deny" {
		t.Fatalf("options = %s", got)
	}
}

// The ticket's case: one Jira write approved for 30 minutes with the wide
// scope lets the same agent write to other issues for those 30 minutes.
func TestOneWideApprovalCoversTheAgentsWritesToOtherIssuesForItsTime(t *testing.T) {
	now := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	clock := func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	f := wideJira(t, CredentialBrokerOptions{Now: clock}, rule("auto", "read"), windowRule("", "write"))
	ctx := context.Background()

	approval := askFor(t, f, jiraUse("write", "AG-11572"))
	allow(t, f, approval.ID, "window-wide")

	issues := []string{"AG-11572", "AG-11573", "AG-11574", "AG-11575", "AG-11576", "AG-11577"}
	for _, issue := range issues {
		if d, err := f.broker.Authorize(ctx, jiraUse("write", issue)); err != nil || !d.Allowed {
			t.Fatalf("a write to %s: %+v, %v", issue, d, err)
		}
	}
	if pending, _ := f.approvals.Pending(ctx); len(pending) != 0 {
		t.Fatalf("the operator was asked again: %+v", pending)
	}
	uses, _ := f.store.ListCredentialAudit(ctx, store.CredentialAuditFilter{Event: "use"})
	if len(uses) != len(issues) {
		t.Fatalf("uses = %+v", uses)
	}
	for i, u := range uses { // newest first
		if want := jiraHost + "/issue/" + issues[len(issues)-1-i]; u.ApprovalID != approval.ID || u.Resource != want || u.Operation != "write" {
			t.Fatalf("use = %+v; want %s under %s", u, want, approval.ID)
		}
	}
	grants, _ := f.store.ListCredentialAudit(ctx, store.CredentialAuditFilter{Event: "grant"})
	if len(grants) != 1 || grants[0].Resource != "**" || grants[0].ApprovalID != approval.ID ||
		grants[0].Detail != "window 30m0s · wide, asked for "+jiraHost+"/issue/AG-11572" {
		t.Fatalf("grant rows = %+v", grants)
	}

	// Another operation is not covered: the scope widens resources only.
	f2 := f.broker
	if d, _ := f2.CheckUse(ctx, jiraUse("comment", "AG-11573")); d.Allowed {
		t.Fatalf("a comment under a wide write grant: %+v", d)
	}

	mu.Lock()
	now = now.Add(31 * time.Minute)
	mu.Unlock()
	if d, _ := f.broker.Authorize(ctx, jiraUse("write", "AG-11578")); d.Allowed || d.ApprovalID == "" {
		t.Fatalf("a write after the 30 minutes: %+v; want it asked", d)
	}
}

func TestTheNarrowScopeIsUnchanged(t *testing.T) {
	f := wideJira(t, CredentialBrokerOptions{}, windowRule("", "write"))
	ctx := context.Background()
	approval := askFor(t, f, jiraUse("write", "AG-1"))
	// An allow that names no option takes the first one, the narrow window.
	if _, err := f.approvals.Decide(ctx, approval.ID, ApprovalDecision{Decision: ApprovalAllow, By: "web"}); err != nil {
		t.Fatal(err)
	}
	if d, _ := f.broker.Authorize(ctx, jiraUse("write", "AG-1")); !d.Allowed {
		t.Fatalf("the issue asked for: %+v", d)
	}
	if d, _ := f.broker.Authorize(ctx, jiraUse("write", "AG-2")); d.Allowed || d.ApprovalID == "" {
		t.Fatalf("another issue: %+v; want it asked", d)
	}
	grants, _ := f.store.ListCredentialAudit(ctx, store.CredentialAuditFilter{Event: "grant"})
	if len(grants) != 1 || grants[0].Resource != jiraHost+"/issue/AG-1" || grants[0].Detail != "window 30m0s" {
		t.Fatalf("grant rows = %+v", grants)
	}
}

func TestADenyRuleWinsOverAWideGrant(t *testing.T) {
	f := wideJira(t, CredentialBrokerOptions{}, rule("session", "write"), resourceRule("deny", jiraHost+"/issue/SEC-*", "write"))
	ctx := context.Background()
	allow(t, f, askFor(t, f, jiraUse("write", "AG-1")).ID, "session-wide")

	if d, _ := f.broker.Authorize(ctx, jiraUse("write", "AG-2")); !d.Allowed {
		t.Fatalf("another issue: %+v", d)
	}
	d, _ := f.broker.Authorize(ctx, jiraUse("write", "SEC-1"))
	if d.Allowed || d.ApprovalID != "" || !strings.Contains(d.Reason, "does not allow write") {
		t.Fatalf("a denied issue: %+v", d)
	}
}

// A wide grant covers a resource whose own rule needs a signature only when
// the wide decision was signed.
func TestAWideGrantCoversASignedRuleOnlyWhenItsDecisionWasSigned(t *testing.T) {
	yes := true
	signed := resourceRule("session", jiraHost+"/issue/SEC-*", "write")
	signed.Signed = &yes

	t.Run("an unsigned decision", func(t *testing.T) {
		f := wideJira(t, CredentialBrokerOptions{}, rule("session", "write"), signed)
		allow(t, f, askFor(t, f, jiraUse("write", "AG-1")).ID, "session-wide")
		if approval := askFor(t, f, jiraUse("write", "SEC-1")); !approval.Signed {
			t.Fatalf("approval = %+v; want it to need a signature", approval)
		}
	})
	t.Run("a signed decision", func(t *testing.T) {
		wide := rule("session", "write")
		wide.Signed = &yes
		f := wideJira(t, CredentialBrokerOptions{}, wide, signed)
		ctx := context.Background()
		now := time.Now()
		devices := devicesFixture{db: f.store, approvals: f.approvals, now: &now,
			devices: NewDeviceService(f.store, f.approvals, DeviceServiceOptions{Attest: fakeAttest, Now: func() time.Time { return now }})}
		p := newPhone(t)
		devices.enroll(t, p, "Pixel")
		approval := askFor(t, f, jiraUse("write", "AG-1"))
		decision := ApprovalDecision{Decision: ApprovalAllow, Option: "session-wide", By: "phone", Signature: devices.sign(t, p, approval.ID, "session-wide")}
		if _, err := f.approvals.Decide(ctx, approval.ID, decision); err != nil {
			t.Fatal(err)
		}
		if d, err := f.broker.Authorize(ctx, jiraUse("write", "SEC-1")); err != nil || !d.Allowed {
			t.Fatalf("a signed rule's issue under a signed wide grant: %+v, %v", d, err)
		}
	})
}

func TestAWideGrantIsListedAsBroaderAndCanBeRevoked(t *testing.T) {
	f := wideJira(t, CredentialBrokerOptions{}, rule("session", "write"))
	ctx := context.Background()
	allow(t, f, askFor(t, f, jiraUse("write", "AG-1")).ID, "session-wide")

	grants, err := f.broker.Grants(ctx)
	if err != nil || len(grants) != 1 || !grants[0].Broader || len(grants[0].Resources) != 1 || grants[0].Resources[0] != "**" {
		t.Fatalf("grants = %+v, %v", grants, err)
	}
	if err := f.broker.EndGrant(ctx, grants[0].ID, "web"); err != nil {
		t.Fatal(err)
	}
	revokes, _ := f.store.ListCredentialAudit(ctx, store.CredentialAuditFilter{Event: "revoke"})
	if len(revokes) != 1 || revokes[0].Resource != "**" {
		t.Fatalf("revoke rows = %+v", revokes)
	}
	if d, _ := f.broker.Authorize(ctx, jiraUse("write", "AG-2")); d.Allowed || d.ApprovalID == "" {
		t.Fatalf("a write after the revoke: %+v; want it asked", d)
	}
}

func TestANarrowGrantIsNotListedAsBroader(t *testing.T) {
	f := wideJira(t, CredentialBrokerOptions{}, rule("session", "write"))
	allow(t, f, askFor(t, f, jiraUse("write", "AG-1")).ID, "session")
	grants, _ := f.broker.Grants(context.Background())
	if len(grants) != 1 || grants[0].Broader {
		t.Fatalf("grants = %+v", grants)
	}
}

// One request, one approval: a wide grant settles the agent's other pending
// approvals it covers, and their waiting requests go on under it.
func TestAWideApprovalSettlesTheAgentsOtherPendingApprovalsItCovers(t *testing.T) {
	f := wideJira(t, CredentialBrokerOptions{WaitTimeout: 30 * time.Second}, rule("session", "write"), rule("session", "comment"))
	ctx := context.Background()

	type outcome struct {
		use CredentialUse
		d   UseDecision
		err error
	}
	uses := []CredentialUse{jiraUse("write", "AG-1"), jiraUse("write", "AG-2"), jiraUse("write", "AG-3"), jiraUse("comment", "AG-4")}
	done := make(chan outcome, len(uses))
	for _, u := range uses {
		go func() {
			d, err := f.broker.Authorize(ctx, u)
			done <- outcome{u, d, err}
		}()
	}
	var pending []Approval
	for deadline := time.Now().Add(10 * time.Second); len(pending) < len(uses); {
		if time.Now().After(deadline) {
			t.Fatalf("pending = %d; want %d", len(pending), len(uses))
		}
		time.Sleep(5 * time.Millisecond)
		pending, _ = f.approvals.Pending(ctx)
	}
	var chosen, comment Approval
	for _, a := range pending {
		switch {
		case strings.Contains(a.Summary, "comment"):
			comment = a
		case strings.Contains(a.Summary, "AG-1"):
			chosen = a
		}
	}
	allow(t, f, chosen.ID, "session-wide")

	for range 3 {
		o := <-done
		if o.err != nil || !o.d.Allowed || o.use.Operation != "write" {
			t.Fatalf("%s on %s: %+v, %v; want it allowed", o.use.Operation, o.use.Resource, o.d, o.err)
		}
	}
	for _, a := range pending {
		got, _ := f.approvals.Get(ctx, a.ID)
		want := store.ApprovalWithdrawn
		switch a.ID {
		case chosen.ID:
			want = store.ApprovalApproved
		case comment.ID:
			want = store.ApprovalPending
		}
		if got.Status != want {
			t.Fatalf("%s (%s) is %s; want %s", a.ID, a.Summary, got.Status, want)
		}
	}
	audited, _ := f.store.ListCredentialAudit(ctx, store.CredentialAuditFilter{Event: "use"})
	if len(audited) != 3 {
		t.Fatalf("uses = %+v", audited)
	}
	for _, u := range audited {
		if u.ApprovalID != chosen.ID {
			t.Fatalf("use = %+v; want it under %s", u, chosen.ID)
		}
	}
	if len(f.messenger.all()) != 0 {
		t.Fatalf("requests that still waited were also messaged: %v", f.messenger.all())
	}

	// The comment was not covered: it is still the operator's to decide.
	if _, err := f.approvals.Decide(ctx, comment.ID, ApprovalDecision{Decision: ApprovalDeny, By: "web"}); err != nil {
		t.Fatal(err)
	}
	if o := <-done; o.d.Allowed {
		t.Fatalf("the comment: %+v", o.d)
	}
}

// An agent whose requests stopped waiting is told which of them a wide
// approval settled, in one message.
func TestTheAgentIsToldWhichRequestsAWideApprovalSettled(t *testing.T) {
	f := wideJira(t, CredentialBrokerOptions{}, rule("session", "write"))
	ctx := context.Background()
	first := askFor(t, f, jiraUse("write", "AG-1"))
	second := askFor(t, f, jiraUse("write", "AG-2"))
	allow(t, f, first.ID, "session-wide")

	if got, _ := f.approvals.Get(ctx, second.ID); got.Status != store.ApprovalWithdrawn {
		t.Fatalf("the other approval is %s", got.Status)
	}
	messages := f.messenger.all()
	want := "task-1: [legato approvals] " + first.ID + " approved: write on any resource with jira for this session. Carry on with what needed it. It also settles " + second.ID + ": run what they were for again."
	if len(messages) != 1 || messages[0] != want {
		t.Fatalf("messages = %q\nwant %q", messages, want)
	}
}

// A pending approval that needs a signature the wide decision lacked stays
// for the operator.
func TestAWideApprovalLeavesAPendingApprovalThatNeedsASignature(t *testing.T) {
	yes := true
	signed := resourceRule("session", jiraHost+"/issue/SEC-*", "write")
	signed.Signed = &yes
	f := wideJira(t, CredentialBrokerOptions{}, rule("session", "write"), signed)
	ctx := context.Background()
	guarded := askFor(t, f, jiraUse("write", "SEC-1"))
	allow(t, f, askFor(t, f, jiraUse("write", "AG-1")).ID, "session-wide")

	if got, _ := f.approvals.Get(ctx, guarded.ID); got.Status != store.ApprovalPending {
		t.Fatalf("the signed rule's approval is %s; want it pending", got.Status)
	}
}
