package service

import (
	"reflect"
	"testing"
)

var testProviders = []TicketProviderInfo{
	{Name: "jira", Label: "Jira", WebOrigin: "https://acme.atlassian.net", KeyPattern: JiraKeyPattern},
	{Name: "burnlite", Label: "Burnlite", WebOrigin: "https://burnlite.dev", KeyPattern: BurnliteKeyPattern},
}

func TestReadPageKnowsGitHubsPages(t *testing.T) {
	t.Parallel()
	for url, want := range map[string]struct {
		kind, id string
		values   []PageValue
	}{
		"https://github.com/cpave3/legato/pull/567/files": {"github.pr", "cpave3/legato #567", []PageValue{
			{Name: "repo", Type: "string", Value: "cpave3/legato"}, {Name: "pr_number", Type: "integer", Value: "567"}}},
		"https://github.com/cpave3/legato/issues/812": {"github.issue", "cpave3/legato #812", []PageValue{
			{Name: "repo", Type: "string", Value: "cpave3/legato"}, {Name: "issue_number", Type: "integer", Value: "812"}}},
		"https://github.com/cpave3/legato":               {"github.repo", "cpave3/legato", []PageValue{{Name: "repo", Type: "string", Value: "cpave3/legato"}}},
		"https://github.com/cpave3/legato/tree/main/web": {"github.repo", "cpave3/legato", []PageValue{{Name: "repo", Type: "string", Value: "cpave3/legato"}}},
		"https://github.com/notifications":               {"site:github.com", "github.com", nil},
		"https://github.com/settings/profile":            {"site:github.com", "github.com", nil},
		"https://github.com/cpave3":                      {"site:github.com", "github.com", nil},
	} {
		got := ReadPage(url, "", testProviders)
		if got.Kind.ID != want.kind || got.ID != want.id || !reflect.DeepEqual(got.Values, want.values) {
			t.Errorf("%s: got %s %q %v, want %s %q %v", url, got.Kind.ID, got.ID, got.Values, want.kind, want.id, want.values)
		}
	}
}

func TestReadPageKnowsTheTicketProvidersLegatoReports(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		url, key, kind, ticket string
	}{
		"jira issue":            {"https://acme.atlassian.net/browse/ag-9804", "", "jira.issue", "AG-9804"},
		"jira board selection":  {"https://acme.atlassian.net/jira/software/projects/AG/boards/3?selectedIssue=AG-12", "", "jira.issue", "AG-12"},
		"burnlite key link":     {"https://burnlite.dev/LEG-795", "", "burnlite.task", "LEG-795"},
		"burnlite drawer query": {"https://burnlite.dev/project/abc?item=LEG-12", "", "burnlite.task", "LEG-12"},
		"burnlite drawer key":   {"https://burnlite.dev/project/abc", "LEG-40", "burnlite.task", "LEG-40"},
		"a key that is not one": {"https://burnlite.dev/project/abc", "<script>", "site:burnlite.dev", ""},
		"jira with no ticket":   {"https://acme.atlassian.net/jira/your-work", "", "site:acme.atlassian.net", ""},
	} {
		got := ReadPage(tc.url, tc.key, testProviders)
		if got.Kind.ID != tc.kind {
			t.Errorf("%s: kind %s, want %s", name, got.Kind.ID, tc.kind)
			continue
		}
		if tc.ticket == "" {
			if got.Ticket != nil {
				t.Errorf("%s: ticket %+v, want none", name, got.Ticket)
			}
			continue
		}
		if got.Ticket == nil || got.Ticket.Key != tc.ticket {
			t.Errorf("%s: ticket %+v, want %s", name, got.Ticket, tc.ticket)
			continue
		}
		want := []PageValue{{Name: "ticket", Type: "string", Value: tc.ticket}, {Name: "provider", Type: "string", Value: got.Ticket.Provider}}
		if !reflect.DeepEqual(got.Values, want) {
			t.Errorf("%s: values %v, want %v", name, got.Values, want)
		}
	}
}

func TestReadPageNamesAnyOtherPageBySite(t *testing.T) {
	t.Parallel()
	got := ReadPage("http://localhost:5173/settings/billing", "", testProviders)
	if got.Kind.ID != "site:localhost:5173" || got.Kind.Site != "localhost:5173" || len(got.Values) != 0 {
		t.Fatalf("got %+v", got)
	}
	if got := ReadPage("chrome://extensions", "", testProviders); got.Kind.ID != "" {
		t.Fatalf("a browser page: got %+v", got)
	}
}

func TestPageKindsListGitHubsAndEachProviders(t *testing.T) {
	t.Parallel()
	var ids []string
	for _, kind := range PageKinds(testProviders) {
		ids = append(ids, kind.ID)
	}
	want := []string{"github.pr", "github.issue", "github.repo", "jira.issue", "burnlite.task", "confluence.page"}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("kinds = %v, want %v", ids, want)
	}
}

func TestReadPageKnowsConfluencePagesOnAJiraSite(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		url, key, id string
		values       []PageValue
	}{
		"a page with its title": {"https://acme.atlassian.net/wiki/spaces/AGENTX/pages/941359136/Agency+-+Default+Team+Roles?focusedCommentId=1#top", "", "Agency - Default Team Roles · Confluence", []PageValue{
			{Name: "page_url", Type: "string", Value: "https://acme.atlassian.net/wiki/spaces/AGENTX/pages/941359136/Agency+-+Default+Team+Roles"},
			{Name: "page_id", Type: "string", Value: "941359136"},
			{Name: "space", Type: "string", Value: "AGENTX"}}},
		"a page with no title": {"https://acme.atlassian.net/wiki/spaces/~5f2a/pages/12", "", "Page 12 · Confluence", []PageValue{
			{Name: "page_url", Type: "string", Value: "https://acme.atlassian.net/wiki/spaces/~5f2a/pages/12"},
			{Name: "page_id", Type: "string", Value: "12"},
			{Name: "space", Type: "string", Value: "~5f2a"}}},
		"an edit address": {"https://acme.atlassian.net/wiki/spaces/AGENTX/pages/edit-v2/941359136", "", "Page 941359136 · Confluence", []PageValue{
			{Name: "page_url", Type: "string", Value: "https://acme.atlassian.net/wiki/spaces/AGENTX/pages/941359136"},
			{Name: "page_id", Type: "string", Value: "941359136"},
			{Name: "space", Type: "string", Value: "AGENTX"}}},
		"a short link the extension read": {"https://acme.atlassian.net/wiki/x/AbCdEf", "941359136", "Page 941359136 · Confluence", []PageValue{
			{Name: "page_url", Type: "string", Value: "https://acme.atlassian.net/wiki/x/AbCdEf"},
			{Name: "page_id", Type: "string", Value: "941359136"}}},
	} {
		got := ReadPage(tc.url, tc.key, testProviders)
		if got.Kind.ID != "confluence.page" || got.Kind.Site != "Confluence" || got.ID != tc.id || !reflect.DeepEqual(got.Values, tc.values) || got.Ticket != nil {
			t.Errorf("%s: got %s %q %v %+v, want confluence.page %q %v", name, got.Kind.ID, got.ID, got.Values, got.Ticket, tc.id, tc.values)
		}
	}
}

func TestReadPageReadsConfluenceOnlyOnAJiraSite(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ url, key, kind string }{
		"another site":              {"https://other.atlassian.net/wiki/spaces/AGENTX/pages/941359136/Roles", "", "site:other.atlassian.net"},
		"a burnlite site":           {"https://burnlite.dev/wiki/spaces/AGENTX/pages/941359136", "", "site:burnlite.dev"},
		"a space's home":            {"https://acme.atlassian.net/wiki/spaces/AGENTX/overview", "", "site:acme.atlassian.net"},
		"an id outside the wiki":    {"https://acme.atlassian.net/jira/your-work", "941359136", "site:acme.atlassian.net"},
		"a jira issue on the site":  {"https://acme.atlassian.net/browse/AG-1", "", "jira.issue"},
		"a page id that is no page": {"https://acme.atlassian.net/wiki/spaces/AGENTX/pages/0", "", "site:acme.atlassian.net"},
	} {
		if got := ReadPage(tc.url, tc.key, testProviders); got.Kind.ID != tc.kind {
			t.Errorf("%s: kind %s, want %s", name, got.Kind.ID, tc.kind)
		}
	}
}
