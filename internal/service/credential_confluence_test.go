package service

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

func confluenceCredential(settings config.CredentialSettings) config.CredentialConfig {
	return config.CredentialConfig{Name: "confluence", Secret: "env://JIRA_TOKEN_SRC", Profile: ConfluenceProfile, Settings: settings}
}

// Atlassian Cloud serves Confluence on the Jira site, to the same account
// with the same token, so a confluence credential with no settings signs in
// as the Jira integration does.
func TestAConfluencePageReadGoesThroughTheProxyAsTheJiraIntegrationsAccount(t *testing.T) {
	f, channels := jiraFixture(t, JiraDefaults{BaseURL: "https://acme.atlassian.net/", Email: "me@acme.com"}, confluenceCredential(config.CredentialSettings{}))
	ctx := context.Background()
	env, err := channels.SessionEnv(ctx, "task-1", "ex-1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(env["CONFLUENCE_API_TOKEN"], "lgk_") || env["CONFLUENCE_BASE_URL"] != "http://127.0.0.1:7788/c/confluence" || env["CONFLUENCE_EMAIL"] != "me@acme.com" {
		t.Fatalf("env = %v", env)
	}
	site := &fakeJiraUpstream{user: "me@acme.com"}
	proxy := proxyFor(t, channels, "confluence", site.serve(t))

	req := map[string]string{"JIRA_EMAIL": env["CONFLUENCE_EMAIL"], "JIRA_API_TOKEN": env["CONFLUENCE_API_TOKEN"]}
	status, body := asAgent(t, req, "GET", proxy.URL+"/c/confluence/wiki/api/v2/pages/941359136?body-format=storage", "")
	if status != 200 || site.calls != 1 {
		t.Fatalf("status %d body %v calls %d", status, body, site.calls)
	}
	seen := site.seen[0]
	if want := "Basic " + base64.StdEncoding.EncodeToString([]byte("me@acme.com:"+jiraToken)); seen.URL.Path != "/wiki/api/v2/pages/941359136" || seen.Header.Get("Authorization") != want {
		t.Fatalf("upstream saw %s with %q", seen.URL.Path, seen.Header.Get("Authorization"))
	}

	// A change is held for the operator and never reaches Confluence.
	status, body = asAgent(t, req, "PUT", proxy.URL+"/c/confluence/wiki/api/v2/pages/941359136", `{"title":"x"}`)
	proxy.Close()
	if status != 403 || body["status"] != "pending" || site.calls != 1 {
		t.Fatalf("write: status %d body %v calls %d", status, body, site.calls)
	}
	uses, _ := f.store.ListCredentialAudit(ctx, store.CredentialAuditFilter{Event: "use"})
	if len(uses) != 1 || uses[0].Operation != "read" || uses[0].Resource != "acme.atlassian.net/page/941359136" {
		t.Fatalf("audit uses = %+v", uses)
	}
}

func TestAConfluenceCredentialWithNoSiteOrEmailIsRefused(t *testing.T) {
	t.Parallel()
	approvals, db, _ := newApprovalFixture(t)
	for want, jira := range map[string]JiraDefaults{
		"jira.base_url": {Email: "me@acme.com"},
		"jira.email":    {BaseURL: "https://acme.atlassian.net"},
	} {
		_, err := NewCredentialBroker(db, approvals, CredentialBrokerOptions{Jira: jira, Credentials: []config.CredentialConfig{confluenceCredential(config.CredentialSettings{})}})
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "confluence") {
			t.Errorf("without %s: err = %v", want, err)
		}
	}
}
