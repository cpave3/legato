package github

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func pullServer(t *testing.T, answer func(query string, vars map[string]any) string) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/graphql" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		_, _ = w.Write([]byte(answer(body.Query, body.Variables)))
	}))
	t.Cleanup(server.Close)
	client, err := New(Options{Token: "t", BaseURL: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// Several pull requests are read in one request, in the order asked for.
func TestPullsAreReadInOneRequest(t *testing.T) {
	t.Parallel()
	requests := 0
	client := pullServer(t, func(string, map[string]any) string {
		requests++
		return `{"data":{"repository":{"p0":{"number":7,"state":"OPEN","headRefOid":"aaa"},"p1":{"number":3,"state":"MERGED","headRefOid":"bbb"}}}}`
	})
	pulls, err := client.ReadPulls("acme", "widget", []int{7, 3})
	if err != nil || requests != 1 {
		t.Fatalf("%d requests, %v", requests, err)
	}
	if len(pulls) != 2 || pulls[0].HeadRefOid != "aaa" || pulls[1].State != "MERGED" {
		t.Fatalf("pulls %+v", pulls)
	}
}

// A head with more checks than a page holds is read to its last page, so a
// failing check on page two is never missed.
func TestEveryPageOfAHeadsChecksIsRead(t *testing.T) {
	t.Parallel()
	client := pullServer(t, func(query string, vars map[string]any) string {
		if vars["after"] == "page-2" {
			return `{"data":{"repository":{"pullRequest":{"commits":{"nodes":[{"commit":{"oid":"aaa","statusCheckRollup":{"state":"FAILURE","contexts":{"pageInfo":{"hasNextPage":false},"nodes":[{"__typename":"CheckRun","name":"late","status":"COMPLETED","conclusion":"FAILURE"}]}}}}]}}}}}`
		}
		return `{"data":{"repository":{"p0":{"number":7,"state":"OPEN","headRefOid":"aaa","commits":{"nodes":[{"commit":{"oid":"aaa","statusCheckRollup":{"state":"FAILURE","contexts":{"pageInfo":{"hasNextPage":true,"endCursor":"page-2"},"nodes":[{"__typename":"CheckRun","name":"early","status":"COMPLETED","conclusion":"SUCCESS"}]}}}}]}}}}}`
	})
	pulls, err := client.ReadPulls("acme", "widget", []int{7})
	if err != nil {
		t.Fatal(err)
	}
	checks := pulls[0].Commits.Nodes[0].Commit.Rollup.Contexts
	if len(checks.Nodes) != 2 || checks.Nodes[1].Name != "late" || checks.PageInfo.HasNextPage {
		t.Fatalf("checks %+v", checks)
	}
}

// A credential that may not read the base's rules still reads the rest.
func TestPullsAreReadWithoutTheBasesRulesWhenGitHubRefusesThem(t *testing.T) {
	t.Parallel()
	client := pullServer(t, func(query string, _ map[string]any) string {
		if strings.Contains(query, "rules(") {
			return `{"data":{"repository":{"p0":null}},"errors":[{"type":"FORBIDDEN","message":"Resource not accessible by integration"}]}`
		}
		return `{"data":{"repository":{"p0":{"number":7,"state":"OPEN","headRefOid":"aaa"}}}}`
	})
	pulls, err := client.ReadPulls("acme", "widget", []int{7})
	if err != nil || len(pulls) != 1 || pulls[0].HeadRefOid != "aaa" {
		t.Fatalf("pulls %+v, %v", pulls, err)
	}
}

// One that may not read whether GitHub merges a pull request by itself, or a
// GitHub without the field, keeps the base's rules.
func TestPullsAreReadWithoutWhatMergesThemWhenGitHubRefusesIt(t *testing.T) {
	t.Parallel()
	const whole = `{"data":{"repository":{"p0":{"number":7,"state":"OPEN","autoMergeRequest":{"enabledAt":"2026-11-30T05:00:00Z"},"mergeQueueEntry":null,"baseRef":{"rules":{"nodes":[{"type":"PULL_REQUEST"}]}}}}}}`
	for name, refusal := range map[string]string{
		"granted": "", "refused": "Resource not accessible by integration", "no such field": "Field 'mergeQueueEntry' doesn't exist on type 'PullRequest'",
	} {
		client := pullServer(t, func(query string, _ map[string]any) string {
			if refusal != "" && strings.Contains(query, "mergeQueueEntry") {
				return `{"data":{"repository":{"p0":null}},"errors":[{"message":"` + refusal + `"}]}`
			}
			if !strings.Contains(query, "mergeQueueEntry") {
				return strings.Replace(whole, `"autoMergeRequest":{"enabledAt":"2026-11-30T05:00:00Z"},"mergeQueueEntry":null,`, "", 1)
			}
			return whole
		})
		pulls, err := client.ReadPulls("acme", "widget", []int{7})
		if err != nil || len(pulls) != 1 || len(pulls[0].BaseRef.Rules.Nodes) != 1 || (pulls[0].AutoMerge != nil) != (refusal == "") || pulls[0].MergeQueueEntry != nil {
			t.Errorf("%s: %+v, %v", name, pulls, err)
		}
	}
}

func TestAPullGitHubDoesNotHaveIsAnError(t *testing.T) {
	t.Parallel()
	client := pullServer(t, func(string, map[string]any) string { return `{"data":{"repository":{"p0":null}}}` })
	_, err := client.ReadPulls("acme", "widget", []int{9})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != ErrorNotFound || !strings.Contains(err.Error(), "acme/widget#9") {
		t.Fatalf("error %v", err)
	}
}

// A token's mark tells it from another and holds nothing of it.
func TestATokensMarkTellsItFromAnother(t *testing.T) {
	t.Parallel()
	mark := func(token string) string {
		client, err := New(Options{Token: token})
		if err != nil {
			t.Fatal(err)
		}
		return client.TokenMark()
	}
	if a := mark("gho_secret"); a == "" || a != mark("gho_secret") || a == mark("gho_other") || strings.Contains(a, "secret") {
		t.Errorf("mark %q", a)
	}
}

func TestARateLimitedReadIsTyped(t *testing.T) {
	t.Parallel()
	client := pullServer(t, func(string, map[string]any) string {
		return `{"errors":[{"type":"RATE_LIMITED","message":"API rate limit exceeded"}]}`
	})
	_, err := client.ReadPulls("acme", "widget", []int{9})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Kind != ErrorRateLimit {
		t.Fatalf("error %v", err)
	}
}

// The transport lets through the status read and nothing else that is not a
// GET: not a mutation, another query, another path, or a read with extra
// operations beside it.
func TestReadOnlyTransportAllowsOnlyThePullStatusRead(t *testing.T) {
	t.Parallel()
	underlying := &recordingRoundTripper{}
	transport := NewReadOnlyTransport(underlying)
	send := func(path, body string) error {
		request, err := http.NewRequest(http.MethodPost, "https://api.github.com"+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		_, err = transport.RoundTrip(request)
		return err
	}
	body := func(query string) string {
		vars := map[string]any{}
		for name, kind := range readVariables[query] {
			vars[name] = any("x")
			if kind == "Int!" {
				vars[name] = 1
			}
		}
		raw, _ := json.Marshal(map[string]any{"query": query, "variables": vars})
		return string(raw)
	}
	quoted := func(query string) string {
		raw, _ := json.Marshal(query)
		return string(raw)
	}
	for name, refused := range map[string][2]string{
		"mutation":                {"/graphql", body(`mutation { mergePullRequest(input: {}) { clientMutationId } }`)},
		"another query":           {"/graphql", body(`query { viewer { login } }`)},
		"a read and one":          {"/graphql", body(pullsQuery(1, asksAll) + ` mutation m { x }`)},
		"another path":            {"/user/repos", body(pullsQuery(1, asksAll))},
		"extra field":             {"/graphql", fmt.Sprintf(`{"query":%q,"operationName":"x"}`, pullsQuery(1, asksAll))},
		"a second case":           {"/graphql", fmt.Sprintf(`{"query":"mutation { x }","Query":%q,"variables":{}}`, pullsQuery(1, asksAll))},
		"not JSON":                {"/graphql", "query"},
		"a variable not declared": {"/graphql", `{"query":` + quoted(pullsQuery(1, asksAll)) + `,"variables":{"owner":"a","name":"b","n0":1,"extra":"x"}}`},
		"a variable missing":      {"/graphql", `{"query":` + quoted(pullsQuery(2, asksAll)) + `,"variables":{"owner":"a","name":"b","n0":1}}`},
		"a number as text":        {"/graphql", `{"query":` + quoted(pullsQuery(1, asksAll)) + `,"variables":{"owner":"a","name":"b","n0":"1"}}`},
		"an object as a name":     {"/graphql", `{"query":` + quoted(pullsQuery(1, asksAll)) + `,"variables":{"owner":{"x":1},"name":"b","n0":1}}`},
		"a number below one":      {"/graphql", `{"query":` + quoted(pullsQuery(1, asksAll)) + `,"variables":{"owner":"a","name":"b","n0":0}}`},
		"no variables":            {"/graphql", `{"query":` + quoted(pullsQuery(1, asksAll)) + `,"variables":null}`},
	} {
		if err := send(refused[0], refused[1]); !errors.Is(err, ErrReadOnlyViolation) {
			t.Errorf("%s: error %v", name, err)
		}
	}
	if len(underlying.methods) != 0 {
		t.Fatalf("refused requests reached the network: %v", underlying.methods)
	}
	for _, query := range []string{pullsQuery(1, asksAll), pullsQuery(maxPullsPerRead, asksLeast), pullChecksQuery} {
		if err := send("/graphql", body(query)); err != nil {
			t.Errorf("the status read was refused: %v", err)
		}
	}
}

// A commit its pull request's base already has says nothing of whose work
// it is (LEG-725: #493's branch pushed to main's head).
func TestCommitOnBranch(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		ahead int
		want  bool
	}{{0, true}, {2, false}} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/repos/acme/widget/compare/main...abc" {
				t.Errorf("%s %s", r.Method, r.URL.Path)
			}
			_, _ = fmt.Fprintf(w, `{"ahead_by":%d}`, c.ahead)
		}))
		client, err := New(Options{Token: "t", BaseURL: server.URL})
		if err != nil {
			t.Fatal(err)
		}
		got, err := client.CommitOnBranch("acme", "widget", "main", "abc")
		server.Close()
		if err != nil || got != c.want {
			t.Fatalf("ahead %d: %v, %v", c.ahead, got, err)
		}
	}
}

// Whose token it is.
func TestLogin(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/user" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"login":"cameron"}`))
	}))
	defer srv.Close()
	client, err := New(Options{Token: "t", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	if login, err := client.Login(); err != nil || login != "cameron" {
		t.Errorf("%q, %v", login, err)
	}
}
