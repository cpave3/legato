package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/cli"
)

// tokenProxy stands in for Legato's proxy: a read token for cpave3/legato
// to the right placeholder, a refusal for anything else.
func tokenProxy(t *testing.T) (*httptest.Server, *[]map[string]string) {
	t.Helper()
	asked := &[]map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		_ = json.NewDecoder(r.Body).Decode(&in)
		*asked = append(*asked, in)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/c/gh/token" || r.Header.Get("Authorization") != "Bearer lgk_place" {
			w.WriteHeader(401)
			_, _ = w.Write([]byte(`{"error":"no key"}`))
			return
		}
		if in["repo"] != "cpave3/legato" {
			w.WriteHeader(403)
			_, _ = w.Write([]byte(`{"error":"someone/else is not one of the repositories of gh (settings.repositories in config.yaml)","status":"denied"}`))
			return
		}
		_, _ = w.Write([]byte(`{"token":"ghs_read"}`))
	}))
	t.Cleanup(srv.Close)
	return srv, asked
}

func helper(t *testing.T, session cli.GitHubSession, action, input string) (string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	if err := cli.GitCredentialHelper(context.Background(), action, strings.NewReader(input), &out, &errOut, session); err != nil {
		t.Fatal(err)
	}
	return out.String(), errOut.String()
}

func TestTheGitHelperGivesAReadTokenForTheRepositoryGitNames(t *testing.T) {
	t.Parallel()
	srv, asked := tokenProxy(t)
	session := cli.GitHubSession{APIURL: srv.URL + "/c/gh/api", Placeholder: "lgk_place"}
	out, _ := helper(t, session, "get", "protocol=https\nhost=github.com\npath=cpave3/legato.git\n\n")
	if out != "username=x-access-token\npassword=ghs_read\n" {
		t.Fatalf("out = %q", out)
	}
	if (*asked)[0]["operation"] != "git.read" || (*asked)[0]["repo"] != "cpave3/legato" {
		t.Fatalf("asked = %v", *asked)
	}
	out, errOut := helper(t, session, "get", "protocol=https\nhost=github.com\npath=someone/else\n\n")
	if out != "" || !strings.Contains(errOut, "settings.repositories") {
		t.Fatalf("an unlisted repository: out %q err %q", out, errOut)
	}
}

func TestTheGitHelperGivesTheProxyThePlaceholder(t *testing.T) {
	t.Parallel()
	srv, asked := tokenProxy(t)
	host := strings.TrimPrefix(srv.URL, "http://")
	session := cli.GitHubSession{APIURL: srv.URL + "/c/gh/api", Placeholder: "lgk_place"}
	out, _ := helper(t, session, "get", "protocol=http\nhost="+host+"\npath=c/gh/git/cpave3/legato.git\n\n")
	if out != "username=x-access-token\npassword=lgk_place\n" || len(*asked) != 0 {
		t.Fatalf("out = %q asked %v", out, *asked)
	}
	if out, _ := helper(t, session, "store", "protocol=https\nhost=github.com\npassword=x\n\n"); out != "" {
		t.Fatalf("store answered %q", out)
	}
	if out, _ := helper(t, session, "get", "protocol=https\nhost=github.com\n\n"); out != "" {
		t.Fatalf("no path answered %q", out)
	}
}

func TestGHFindsItsRepository(t *testing.T) {
	t.Parallel()
	none := func(string) string { return "" }
	noOrigin := func() string { return "" }
	for _, tc := range []struct {
		args   []string
		env    func(string) string
		origin func() string
		want   string
	}{
		{[]string{"pr", "list", "-R", "cpave3/legato"}, none, noOrigin, "cpave3/legato"},
		{[]string{"pr", "view", "--repo=github.com/cpave3/legato"}, none, noOrigin, "cpave3/legato"},
		{[]string{"issue", "list", "-Rcpave3/legato"}, none, noOrigin, "cpave3/legato"},
		{[]string{"pr", "list"}, func(k string) string {
			if k == "GH_REPO" {
				return "cpave3/chimera"
			}
			return ""
		}, noOrigin, "cpave3/chimera"},
		{[]string{"pr", "list"}, none, func() string { return "git@github.com:cpave3/legato.git" }, "cpave3/legato"},
		{[]string{"pr", "list"}, none, func() string { return "https://github.com/cpave3/legato" }, "cpave3/legato"},
	} {
		got, err := cli.GHRepo(tc.args, tc.env, tc.origin)
		if err != nil || got != tc.want {
			t.Errorf("%v: %q, %v; want %q", tc.args, got, err, tc.want)
		}
	}
	if _, err := cli.GHRepo([]string{"pr", "list"}, none, noOrigin); err == nil {
		t.Error("a repository was found with nothing to find it from")
	}
}

func TestGHOperationSaysWhichCommandsWriteToAPullRequest(t *testing.T) {
	t.Parallel()
	for args, want := range map[string]string{
		"pr edit 1529 -R autopilot-dev/autopilot --body-file b.md": "pr.write",
		"pr create --fill":           "pr.create",
		"pr comment 12 --body hi":    "pr.write",
		"pr review 12 --approve":     "pr.write",
		"pr close 12":                "pr.write",
		"pr reopen 12":               "pr.write",
		"pr ready 12":                "pr.ready",
		"pr ready 12 --undo":         "pr.ready",
		"-R cpave3/legato pr edit 3": "pr.write",
		"pr view 1529 --json body":   "api.read",
		"pr list":                    "api.read",
		"pr checks 12":               "api.read",
		"pr merge 12":                "api.read",
		"repo view":                  "api.read",
		"api /repos/a/b":             "api.read",
		"api repos/a/b/pulls/1/comments --jq .[].id":                             "api.read",
		"api -X POST repos/a/b/pulls/1529/comments/4419474170/replies -f body=x": "pr.write",
		"api --method PATCH repos/a/b/pulls/3 -f title=y":                        "pr.write",
		"api -XPOST repos/a/b/pulls/1/reviews":                                   "pr.write",
		"api -X GET repos/a/b/pulls -f state=open":                               "api.read",
		"api graphql -f query=query{viewer{login}}":                              "api.read",
		"api graphql -f query=mutation{addComment(input:{}){clientMutationId}}":  "pr.write",
		"": "api.read",
	} {
		if got := cli.GHOperation(strings.Fields(args)); got != want {
			t.Errorf("gh %s: %s, want %s", args, got, want)
		}
	}
}

// gh pr create --draft opens a draft pull request from one branch, which a
// make-a-change handoff allows without asking; without --draft it is
// pr.create, also from one branch, which a handoff allows in a repository
// whose pull request mode is ready.
func TestGHOperationTellsADraftPullRequestApart(t *testing.T) {
	t.Parallel()
	for args, want := range map[string]string{
		"pr create --draft --fill":              "pr.create-draft",
		"pr create -d -t Fix -b body":           "pr.create-draft",
		"pr create --draft=true --fill":         "pr.create-draft",
		"-R cpave3/legato pr create --draft":    "pr.create-draft",
		"pr create --draft=false --fill":        "pr.create",
		"pr create --fill":                      "pr.create",
		"pr edit 3 --title draft":               "pr.write",
		"pr create --title --draft --body text": "pr.create", // --draft is the title
	} {
		if got := cli.GHOperation(strings.Fields(args)); got != want {
			t.Errorf("gh %s: %s, want %s", args, got, want)
		}
	}
}

func TestGHPRCreateHeadIsTheBranchNamedOrNone(t *testing.T) {
	t.Parallel()
	for args, want := range map[string]string{
		"pr create --draft --head legato/k7q2-fix":     "legato/k7q2-fix",
		"pr create --draft -H cpave3:legato/k7q2":      "legato/k7q2",
		"pr create --draft --head=legato/k7q2 --fill":  "legato/k7q2",
		"pr create --draft --fill":                     "",
		"-R cpave3/legato pr create -d -B main -t Fix": "",
	} {
		if got := cli.GHPRCreateHead(strings.Fields(args)); got != want {
			t.Errorf("gh %s: head %q, want %q", args, got, want)
		}
	}
}

func TestGHOperationSaysWhichCommandsWriteToAnIssue(t *testing.T) {
	t.Parallel()
	for args, want := range map[string]string{
		"issue create --title t --body b":                   "issue.write",
		"issue edit 5 --add-assignee cpave3":                "issue.write",
		"-R cpave3/legato issue comment 5 --body-file r.md": "issue.write",
		"issue close 5":                                 "issue.write",
		"issue reopen 5":                                "issue.write",
		"issue delete 5 --yes":                          "issue.write",
		"issue lock 5":                                  "issue.write",
		"issue unlock 5":                                "issue.write",
		"issue pin 5":                                   "issue.write",
		"issue unpin 5":                                 "issue.write",
		"issue transfer 5 cpave3/other":                 "issue.write",
		"issue develop 5 --name legato/x":               "issue.write",
		"issue view 5 --json body":                      "api.read",
		"issue list --label wayfinder:map":              "api.read",
		"issue status":                                  "api.read",
		"api repos/a/b/issues/3/comments -f body=hello": "issue.write",
		"api --method POST repos/a/b/issues/2/sub_issues -F sub_issue_id=7":    "issue.write",
		"api -X POST repos/a/b/issues/6/dependencies/blocked_by -F issue_id=9": "issue.write",
		"api -X PATCH /repos/a/b/issues/6 -f state=closed":                     "issue.write",
		"api repos/a/b/issues/2/sub_issues":                                    "api.read",
		"api -X POST repos/a/b/pulls/1/reviews":                                "pr.write",
	} {
		if got := cli.GHOperation(strings.Fields(args)); got != want {
			t.Errorf("gh %s: %s, want %s", args, got, want)
		}
	}
}

func TestGHReadyTargetFindsThePullRequestAndWhetherToUndo(t *testing.T) {
	t.Parallel()
	for args, want := range map[string]struct {
		number int
		undo   bool
	}{
		"pr ready 1529 -R autopilot-dev/autopilot":                      {1529, false},
		"pr ready #12 --undo":                                           {12, true},
		"pr ready https://github.com/autopilot-dev/autopilot/pull/1531": {1531, false},
		"-R a/b pr ready":                                               {0, false},
		"pr ready --undo":                                               {0, true},
	} {
		number, undo := cli.GHReadyTarget(strings.Fields(args))
		if number != want.number || undo != want.undo {
			t.Errorf("gh %s: %d %v, want %d %v", args, number, undo, want.number, want.undo)
		}
	}
}

func TestGHRepoReadsTheRepositoryFromAnAPIPath(t *testing.T) {
	t.Parallel()
	none := func(string) string { return "" }
	origin := func() string { return "git@github.com:someone/else.git" }
	for args, want := range map[string]string{
		"api -X POST repos/autopilot-dev/autopilot/pulls/1529/comments/1/replies": "autopilot-dev/autopilot",
		"api /repos/cpave3/legato/issues/3/comments":                              "cpave3/legato",
		"api repos/{owner}/{repo}/pulls":                                          "someone/else",
	} {
		got, err := cli.GHRepo(strings.Fields(args), none, origin)
		if err != nil || got != want {
			t.Errorf("gh %s: %q %v, want %q", args, got, err, want)
		}
	}
}

func TestGHOperationSaysWhichCommandsUseActions(t *testing.T) {
	t.Parallel()
	for args, want := range map[string]string{
		"run list":                                   "actions.read",
		"run view 123 --log-failed":                  "actions.read",
		"-R cpave3/legato run watch 123":             "actions.read",
		"run download 123 -n dist":                   "actions.read",
		"workflow list":                              "actions.read",
		"workflow view ci.yml --yaml":                "actions.read",
		"cache list":                                 "actions.read",
		"api repos/a/b/actions/runs":                 "actions.read",
		"api repos/a/b/actions/runs/1/logs":          "actions.read",
		"run rerun 123 --failed":                     "actions.write",
		"run cancel 123":                             "actions.write",
		"run delete 123":                             "actions.write",
		"workflow run ci.yml -f target=main":         "actions.write",
		"workflow enable ci.yml":                     "actions.write",
		"workflow disable ci.yml":                    "actions.write",
		"cache delete key":                           "actions.write",
		"api -X POST repos/a/b/actions/runs/1/rerun": "actions.write",
		"api -X POST repos/a/b/actions/workflows/ci.yml/dispatches -f ref=main": "actions.write",
		"pr checks 12": "api.read",
	} {
		if got := cli.GHOperation(strings.Fields(args)); got != want {
			t.Errorf("gh %s: %s, want %s", args, got, want)
		}
	}
}

func TestOnlyATokenThatCanWriteIsRevokedAfterGH(t *testing.T) {
	t.Parallel()
	for op, revoked := range map[string]bool{
		"api.read": false, "actions.read": false,
		"pr.write": true, "issue.write": true, "actions.write": true,
	} {
		if got := cli.GHTokenRevokedAfter(op); got != revoked {
			t.Errorf("%s: revoked %v, want %v", op, got, revoked)
		}
	}
}

func TestGHOpenedPRSaysWhichCommandsOpenAPullRequestAndFromWhere(t *testing.T) {
	t.Parallel()
	type opened struct {
		ok   bool
		head string
	}
	for _, tc := range []struct {
		args []string
		want opened
	}{
		{[]string{"pr", "create", "--fill"}, opened{true, ""}},
		{[]string{"pr", "create", "--draft", "--head", "legato/k7q2-rail"}, opened{true, "legato/k7q2-rail"}},
		{[]string{"-R", "cpave3/legato", "pr", "create", "-H", "cpave3:legato/k7q2"}, opened{true, "legato/k7q2"}},
		{[]string{"pr", "edit", "3", "--title", "x"}, opened{}},
		{[]string{"pr", "list"}, opened{}},
		{[]string{"api", "repos/cpave3/legato/pulls", "-f", "head=legato/k7q2", "-f", "base=main"}, opened{true, "legato/k7q2"}},
		{[]string{"api", "-X", "POST", "/repos/cpave3/legato/pulls", "-F", "head=cpave3:legato/k7q2"}, opened{true, "legato/k7q2"}},
		{[]string{"api", "repos/cpave3/legato/pulls"}, opened{}}, // a read
		{[]string{"api", "repos/cpave3/legato/pulls/3", "-X", "PATCH", "-f", "title=x"}, opened{}},
		{[]string{"api", "graphql", "-f", `query=mutation { createPullRequest(input: {repositoryId: "R", baseRefName: "main", headRefName: "legato/k7q2-gql", title: "x"}) { pullRequest { number } } }`}, opened{true, "legato/k7q2-gql"}},
		{[]string{"api", "graphql", "-f", "query=mutation($h: String!) { createPullRequest(input: {headRefName: $h}) { pullRequest { number } } }", "-f", "h=legato/k7q2-var"}, opened{true, "legato/k7q2-var"}},
		{[]string{"api", "graphql", "-f", "query=query { viewer { login } }"}, opened{}},
	} {
		ok, head := cli.GHOpenedPR(tc.args)
		if (opened{ok, head}) != tc.want {
			t.Errorf("gh %q: %v %q, want %+v", tc.args, ok, head, tc.want)
		}
	}
}

func TestGHTellsTheProxyOfTheBranchItOpenedAPullRequestFrom(t *testing.T) {
	t.Parallel()
	var got map[string]string
	var path, auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path, auth = r.URL.Path, r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(204)
	}))
	t.Cleanup(srv.Close)
	session := cli.GitHubSession{APIURL: srv.URL + "/c/gh/api", Placeholder: "lgk_place"}
	if err := session.PROpened(context.Background(), "cpave3/legato", "legato/k7q2-rail"); err != nil {
		t.Fatal(err)
	}
	if path != "/c/gh/pr-opened" || auth != "Bearer lgk_place" || got["repo"] != "cpave3/legato" || got["branch"] != "legato/k7q2-rail" {
		t.Fatalf("%s %s %v", path, auth, got)
	}
}

func TestGHOpenedPRReadsTheRequestFromAFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write := func(name, text string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	rest := write("pr.json", `{"head":"cpave3:legato/k7q2-file","base":"main","title":"x"}`)
	mutation := write("create.graphql", `mutation { createPullRequest(input: {repositoryId: "R", baseRefName: "main", headRefName: "legato/k7q2-gqlfile"}) { pullRequest { number } } }`)
	body := write("gql.json", `{"query":"mutation($h: String!) { createPullRequest(input: {headRefName: $h}) { pullRequest { number } } }","variables":{"h":"legato/k7q2-gqlbody"}}`)
	for _, tc := range []struct {
		args []string
		ok   bool
		head string
	}{
		{[]string{"api", "repos/cpave3/legato/pulls", "--method", "POST", "--input", rest}, true, "legato/k7q2-file"},
		{[]string{"api", "graphql", "-F", "query=@" + mutation}, true, "legato/k7q2-gqlfile"},
		{[]string{"api", "graphql", "--input", body}, true, "legato/k7q2-gqlbody"},
		{[]string{"api", "repos/cpave3/legato/pulls", "--method", "POST", "--input", "-"}, false, ""}, // stdin is gone
		{[]string{"api", "repos/cpave3/legato/pulls", "--method", "POST", "--input", filepath.Join(dir, "missing.json")}, false, ""},
	} {
		ok, head := cli.GHOpenedPR(tc.args)
		if ok != tc.ok || head != tc.head {
			t.Errorf("gh %q: %v %q, want %v %q", tc.args, ok, head, tc.ok, tc.head)
		}
	}
}
