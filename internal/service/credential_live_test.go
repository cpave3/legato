package service

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

// optionIDs are the choices an approval offers.
func optionIDs(a *Approval) string {
	var ids []string
	for _, o := range a.Options {
		ids = append(ids, o.ID)
	}
	return strings.Join(ids, ",")
}

// onlyEffect checks an Apply made one change and returns it.
func onlyEffect(t *testing.T) func([]SettingEffect, error) SettingEffect {
	return func(effects []SettingEffect, err error) SettingEffect {
		t.Helper()
		return theEffect(t, effects, err)
	}
}

func theEffect(t *testing.T, effects []SettingEffect, err error) SettingEffect {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if len(effects) != 1 {
		t.Fatalf("effects = %+v; want one", effects)
	}
	return effects[0]
}

func TestARuleChangedFromRequestToSessionAsksForTheSessionAtTheNextUse(t *testing.T) {
	f := newBrokerFixture(t, eleven(rule("request", "create")))
	ctx := context.Background()

	d, _ := f.broker.Authorize(ctx, use("create", ""))
	first, err := f.approvals.Get(ctx, d.ApprovalID)
	if err != nil || strings.Contains(optionIDs(first), "session") {
		t.Fatalf("a request rule offered %s, %v", optionIDs(first), err)
	}
	if _, err := f.approvals.Decide(ctx, d.ApprovalID, ApprovalDecision{Decision: ApprovalDeny}); err != nil {
		t.Fatal(err)
	}

	e := onlyEffect(t)(f.broker.Apply(ctx, []config.CredentialConfig{eleven(rule("session", "create"))}, "web"))
	if e.Change != ChangeChanged || e.Applies != AppliesNow || strings.Join(e.Fields, ",") != "policy" {
		t.Fatalf("effect = %+v", e)
	}
	d, _ = f.broker.Authorize(ctx, use("create", ""))
	next, err := f.approvals.Get(ctx, d.ApprovalID)
	if err != nil || !strings.HasPrefix(optionIDs(next), "session") {
		t.Fatalf("after the change it offered %s, %v", optionIDs(next), err)
	}
	if _, err := f.approvals.Decide(ctx, d.ApprovalID, ApprovalDecision{Decision: ApprovalAllow, Option: "session"}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if d, _ := f.broker.Authorize(ctx, use("create", "")); !d.Allowed {
			t.Fatalf("use %d after the session grant: %+v", i, d)
		}
	}
}

// allowReadForSession has the operator allow eleven's read for the session.
func allowReadForSession(t *testing.T, f brokerFixture) {
	t.Helper()
	ctx := context.Background()
	d, _ := f.broker.Authorize(ctx, use("read", ""))
	if _, err := f.approvals.Decide(ctx, d.ApprovalID, ApprovalDecision{Decision: ApprovalAllow, Option: "session"}); err != nil {
		t.Fatal(err)
	}
	if d, _ := f.broker.Authorize(ctx, use("read", "")); !d.Allowed {
		t.Fatalf("after the grant: %+v", d)
	}
}

func liveGrants(t *testing.T, f brokerFixture) []GrantInfo {
	t.Helper()
	grants, err := f.broker.Grants(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return grants
}

func TestARuleChangedToDenyRefusesTheNextUseAndEndsTheStandingGrant(t *testing.T) {
	f := newBrokerFixture(t, eleven(rule("session", "read")))
	ctx := context.Background()
	allowReadForSession(t, f)

	if _, err := f.broker.Apply(ctx, []config.CredentialConfig{eleven(rule("deny", "read"))}, "web"); err != nil {
		t.Fatal(err)
	}
	if d, _ := f.broker.Authorize(ctx, use("read", "")); d.Allowed || !strings.Contains(d.Reason, "does not allow") {
		t.Fatalf("use after deny = %+v", d)
	}
	if grants := liveGrants(t, f); len(grants) != 0 {
		t.Fatalf("standing grants = %+v", grants)
	}
	revokes, _ := f.store.ListCredentialAudit(ctx, store.CredentialAuditFilter{Event: "revoke"})
	if len(revokes) != 1 || revokes[0].DecidedBy != "web" || !strings.Contains(revokes[0].Detail, "settings changed") {
		t.Fatalf("revokes = %+v", revokes)
	}
	auditEvents(t, f.store) // and no secret in the log
}

func TestAGrantARuleStillAllowsStays(t *testing.T) {
	f := newBrokerFixture(t, eleven(rule("session", "read")))
	ctx := context.Background()
	allowReadForSession(t, f)

	if _, err := f.broker.Apply(ctx, []config.CredentialConfig{eleven(rule("request", "read"), rule("deny", "admin"))}, "web"); err != nil {
		t.Fatal(err)
	}
	if grants := liveGrants(t, f); len(grants) != 1 {
		t.Fatalf("standing grants = %+v", grants)
	}
	if d, _ := f.broker.Authorize(ctx, use("read", "")); !d.Allowed {
		t.Fatalf("use = %+v", d)
	}
}

func TestARemovedCredentialStopsAtOnceAndItsGrantsEnd(t *testing.T) {
	f := newBrokerFixture(t, eleven(rule("session", "read")))
	ctx := context.Background()
	allowReadForSession(t, f)

	e := onlyEffect(t)(f.broker.Apply(ctx, nil, "reeve"))
	if e.Change != ChangeRemoved || e.Applies != AppliesNow {
		t.Fatalf("effect = %+v", e)
	}
	if _, err := f.broker.Authorize(ctx, use("read", "")); err == nil || !strings.Contains(err.Error(), "no credential") {
		t.Fatalf("use after removal: %v", err)
	}
	if grants := liveGrants(t, f); len(grants) != 0 {
		t.Fatalf("standing grants = %+v", grants)
	}
}

func TestAnInvalidChangeIsRefusedAndTheRulesStayAsTheyWere(t *testing.T) {
	f := newBrokerFixture(t, eleven(rule("auto", "read")))
	ctx := context.Background()

	bad := eleven(rule("auto", "read"))
	bad.Profile = "no-such-profile"
	if _, err := f.broker.Apply(ctx, []config.CredentialConfig{bad}, "web"); err == nil || !strings.Contains(err.Error(), "no profile") {
		t.Fatalf("apply = %v", err)
	}
	if d, _ := f.broker.Authorize(ctx, use("read", "")); !d.Allowed {
		t.Fatalf("the old rule no longer applies: %+v", d)
	}
}

func TestAChangedProfileWaitsForARestart(t *testing.T) {
	f := newBrokerFixture(t, eleven(rule("auto", "read")))
	ctx := context.Background()

	changed := eleven(rule("auto", "read"))
	changed.Profile = "api-key"
	changed.Settings = config.CredentialSettings{Upstream: "https://api.example.com", Key: config.CredentialKeyPlace{Header: "X-Key"}}
	e := onlyEffect(t)(f.broker.Apply(ctx, []config.CredentialConfig{changed}, "web"))
	if e.Applies != AppliesRestart || !listHas(e.Fields, "profile") {
		t.Fatalf("effect = %+v", e)
	}
	if got := f.broker.Credentials()[0].Profile; got != "secret" {
		t.Fatalf("profile now = %s; want the old one until the restart", got)
	}
	// Saved again unchanged, it is not a change again.
	if effects, err := f.broker.Apply(ctx, []config.CredentialConfig{changed}, "web"); err != nil || len(effects) != 0 {
		t.Fatalf("second apply = %+v, %v", effects, err)
	}
}

func TestTheBrokerReadsTheLiveCredentialsBeforeAUse(t *testing.T) {
	var mu sync.Mutex
	list := []config.CredentialConfig{eleven(rule("deny", "read"))}
	f := newBrokerFixtureWith(t, CredentialBrokerOptions{Live: func(context.Context) ([]config.CredentialConfig, error) {
		mu.Lock()
		defer mu.Unlock()
		return list, nil
	}}, list...)
	ctx := context.Background()

	if d, _ := f.broker.Authorize(ctx, use("read", "")); d.Allowed {
		t.Fatalf("denied use allowed: %+v", d)
	}
	mu.Lock()
	list = []config.CredentialConfig{eleven(rule("auto", "read"))}
	mu.Unlock()
	if d, _ := f.broker.Authorize(ctx, use("read", "")); !d.Allowed {
		t.Fatalf("the changed rule was not read: %+v", d)
	}
}

func TestAChangedSecretReferenceIsReadAtTheNextProxiedRequest(t *testing.T) {
	c := jiraCredential(config.CredentialSettings{Upstream: "https://acme.atlassian.net", Username: "bot@example.com"})
	c.Secret = "env://JIRA_TOKEN_OLD"
	t.Setenv("JIRA_TOKEN_OLD", "atl-OLD")
	f, channels := jiraFixture(t, JiraDefaults{}, c)
	ctx := context.Background()
	env, err := channels.SessionEnv(ctx, "task-1", "ex-1")
	if err != nil {
		t.Fatal(err)
	}
	jira := &fakeJiraUpstream{user: "bot@example.com"}
	proxy := proxyFor(t, channels, "jira", jira.serve(t))
	search := proxy.URL + "/c/jira/rest/api/3/search/jql?jql=project%3DAG"

	if status, _ := asAgent(t, env, "GET", search, ""); status != 401 {
		t.Fatalf("with the old token: %d", status)
	}
	c.Secret = "env://JIRA_TOKEN_SRC"
	e := onlyEffect(t)(f.broker.Apply(ctx, []config.CredentialConfig{c}, "web"))
	if e.Applies != AppliesNow || strings.Join(e.Fields, ",") != "secret" {
		t.Fatalf("effect = %+v", e)
	}
	if status, body := asAgent(t, env, "GET", search, ""); status != 200 {
		t.Fatalf("with the new reference: %d %v", status, body)
	}
}

func TestARemovedProxiedCredentialIsServedNoMore(t *testing.T) {
	f, channels := jiraFixture(t, JiraDefaults{}, jiraCredential(config.CredentialSettings{Upstream: "https://acme.atlassian.net", Username: "bot@example.com"}))
	ctx := context.Background()
	env, _ := channels.SessionEnv(ctx, "task-1", "ex-1")
	jira := &fakeJiraUpstream{user: "bot@example.com"}
	proxy := proxyFor(t, channels, "jira", jira.serve(t))

	if _, err := f.broker.Apply(ctx, nil, "web"); err != nil {
		t.Fatal(err)
	}
	if status, _ := asAgent(t, env, "GET", proxy.URL+"/c/jira/rest/api/3/search/jql?jql=x", ""); status != 404 || jira.calls != 0 {
		t.Fatalf("status %d, upstream calls %d", status, jira.calls)
	}
}

func TestAnAddedCredentialReachesNewSessionsAndTheResultSaysRunningOnesWait(t *testing.T) {
	jira := jiraCredential(config.CredentialSettings{})
	f, channels := jiraFixture(t, JiraDefaults{BaseURL: "https://acme.atlassian.net/", Email: "me@acme.com"}, jira)
	ctx := context.Background()

	e := onlyEffect(t)(f.broker.Apply(ctx, []config.CredentialConfig{jira, confluenceCredential(config.CredentialSettings{})}, "web"))
	if e.Change != ChangeAdded || e.Applies != AppliesNewSessions || !strings.Contains(e.Detail, "resumed or reloaded") {
		t.Fatalf("effect = %+v", e)
	}
	env, err := channels.SessionEnv(ctx, "task-1", "ex-1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(env["CONFLUENCE_API_TOKEN"], "lgk_") || env["CONFLUENCE_BASE_URL"] != "http://127.0.0.1:7788/c/confluence" {
		t.Fatalf("env = %v", env)
	}
}

func TestAddingTheFirstProxiedCredentialNeedsARestart(t *testing.T) {
	f := newBrokerFixture(t, eleven(rule("auto", "read")))
	e := onlyEffect(t)(f.broker.Apply(context.Background(), []config.CredentialConfig{eleven(rule("auto", "read")), elevenProxiedNamed("voices")}, "web"))
	if e.Applies != AppliesRestart || !strings.Contains(e.Detail, "credential proxy") {
		t.Fatalf("effect = %+v", e)
	}
}

func elevenProxiedNamed(name string) config.CredentialConfig {
	c := elevenProxied()
	c.Name = name
	return c
}
