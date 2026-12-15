package github

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The one read of where pull requests stand (LEG-725): the query, its answer
// and its paging. Legato reads with two credentials, the operator's token
// (Client.ReadPulls) and its GitHub Apps', and both run ReadPulls below, so
// every surface that reports a pull request's state reports the same facts.

// maxPullsPerRead is the most pull requests one query names.
const maxPullsPerRead = 20

// maxCheckPages bounds how many pages of a head's checks are read.
const maxCheckPages = 10

// baseHistoryDepth is how many of the base's newest commits are read for
// the newest completed run of a check (the newest may still be running).
const baseHistoryDepth = 3

// Pull is a pull request as the query reads it, at its current head.
type Pull struct {
	Number           int     `json:"number"`
	Title            string  `json:"title"`
	URL              string  `json:"url"`
	State            string  `json:"state"`
	IsDraft          bool    `json:"isDraft"`
	HeadRefOid       string  `json:"headRefOid"`
	HeadRefName      string  `json:"headRefName"`
	BaseRefName      string  `json:"baseRefName"`
	Mergeable        string  `json:"mergeable"`
	MergeStateStatus string  `json:"mergeStateStatus"`
	ReviewDecision   *string `json:"reviewDecision"`
	UpdatedAt        string  `json:"updatedAt"`
	MergedAt         *string `json:"mergedAt"`
	// MergeCommit is what merged it, nil until it has.
	MergeCommit *PullCommit `json:"mergeCommit"`
	// AutoMerge is nil while auto-merge is off, and MergeQueueEntry while it
	// is in no merge queue.
	AutoMerge       *struct{} `json:"autoMergeRequest"`
	MergeQueueEntry *struct{} `json:"mergeQueueEntry"`
	// MergesRead says those two were read: nil says nothing otherwise.
	MergesRead bool `json:"-"`
	// Author is nil for an account that is gone.
	Author *PullAuthor `json:"author"`
	// Reviews are the newest dismissed reviews.
	Reviews struct {
		Nodes []struct {
			FullDatabaseID string `json:"fullDatabaseId"`
		} `json:"nodes"`
	} `json:"reviews"`
	// Opinions are each reviewer's latest approval or request for changes.
	Opinions struct {
		Nodes []PullOpinion `json:"nodes"`
	} `json:"latestOpinionatedReviews"`
	BaseRef *struct {
		Rules struct {
			Nodes []PullRule `json:"nodes"`
		} `json:"rules"`
		Target struct {
			History struct {
				Nodes []struct {
					Rollup *PullRollup `json:"statusCheckRollup"`
				} `json:"nodes"`
			} `json:"history"`
		} `json:"target"`
	} `json:"baseRef"`
	Commits struct {
		Nodes []struct {
			Commit struct {
				Oid    string      `json:"oid"`
				Rollup *PullRollup `json:"statusCheckRollup"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"commits"`
}

// PullCommit is a commit.
type PullCommit struct {
	Oid string `json:"oid"`
}

// PullAuthor is who opened or reviewed a pull request. GraphQL names a bot
// without the "[bot]" its REST login ends with.
type PullAuthor struct {
	Typename string `json:"__typename"`
	Login    string `json:"login"`
}

// PullOpinion is a reviewer's latest approval or request for changes.
// CanPush says the reviewer may write to the repository, so that branch
// protection counts the review.
type PullOpinion struct {
	// FullDatabaseID is the review's ID, as REST names it.
	FullDatabaseID string      `json:"fullDatabaseId"`
	State          string      `json:"state"`
	CanPush        bool        `json:"authorCanPushToRepository"`
	Commit         *PullCommit `json:"commit"`
	// Author is nil for an account that is gone.
	Author *PullAuthor `json:"author"`
}

// PullRule is a ruleset's rule on the base branch.
type PullRule struct {
	Type       string `json:"type"`
	Parameters struct {
		RequiredApprovals int `json:"requiredApprovingReviewCount"`
		RequiredChecks    []struct {
			Context string `json:"context"`
		} `json:"requiredStatusChecks"`
	} `json:"parameters"`
}

// PullRollup are a commit's checks.
type PullRollup struct {
	State    string `json:"state"`
	Contexts struct {
		PageInfo struct {
			HasNextPage bool   `json:"hasNextPage"`
			EndCursor   string `json:"endCursor"`
		} `json:"pageInfo"`
		Nodes []PullCheck `json:"nodes"`
	} `json:"contexts"`
}

// PullCheck is a check run or a commit status.
type PullCheck struct {
	Typename   string  `json:"__typename"`
	Name       string  `json:"name"`
	Status     string  `json:"status"`
	Conclusion *string `json:"conclusion"`
	DetailsURL string  `json:"detailsUrl"`
	DatabaseID int64   `json:"databaseId"`
	Context    string  `json:"context"`
	State      string  `json:"state"`
	TargetURL  string  `json:"targetUrl"`
	IsRequired bool    `json:"isRequired"`
	// StartedAt and CompletedAt are a check run's, zero before it did either.
	StartedAt   time.Time `json:"startedAt"`
	CompletedAt time.Time `json:"completedAt"`
	// CheckSuite says which workflow, for which event, ran a check run. Its
	// ID is one to a workflow run, kept by re-runs.
	CheckSuite *struct {
		DatabaseID  int64 `json:"databaseId"`
		WorkflowRun *struct {
			Event    string `json:"event"`
			Workflow struct {
				Name string `json:"name"`
			} `json:"workflow"`
		} `json:"workflowRun"`
	} `json:"checkSuite"`
}

const checkFields = `__typename
... on CheckRun { name status conclusion detailsUrl databaseId startedAt completedAt checkSuite { databaseId workflowRun { event workflow { name } } } isRequired(pullRequestNumber: $%[1]s) }
... on StatusContext { context state targetUrl isRequired(pullRequestNumber: $%[1]s) }`

const baseCheckFields = `__typename
... on CheckRun { name status conclusion databaseId checkSuite { databaseId workflowRun { event workflow { name } } } }
... on StatusContext { context state }`

const ruleFields = `rules(first: 50) { nodes { type parameters {
... on PullRequestParameters { requiredApprovingReviewCount }
... on RequiredStatusChecksParameters { requiredStatusChecks { context } } } } }`

// mergesFields say whether GitHub merges a pull request by itself.
const mergesFields = `autoMergeRequest { enabledAt } mergeQueueEntry { position }`

// What a query asks for that a credential may lack: the base's rules,
// whether GitHub merges a pull request by itself, both or neither.
const (
	asksLeast  = 0
	asksRules  = 1
	asksMerges = 2
	asksAll    = asksRules | asksMerges
)

// pullAsks is what is asked for, until the credential may read it.
var pullAsks = []int{asksAll, asksRules, asksMerges, asksLeast}

// pullsQuery reads n pull requests of a repository; asks says how much it
// asks for: the base's rules, and whether GitHub merges it by itself.
func pullsQuery(n, asks int) string {
	var params, fields []string
	for i := range n {
		number := "n" + strconv.Itoa(i)
		ruleset, merges := "", ""
		if asks&asksRules != 0 {
			ruleset = ruleFields
		}
		if asks&asksMerges != 0 {
			merges = mergesFields
		}
		params = append(params, "$"+number+": Int!")
		fields = append(fields, fmt.Sprintf(`p%d: pullRequest(number: $%s) { number title url state isDraft headRefOid headRefName baseRefName
mergeable mergeStateStatus reviewDecision updatedAt mergedAt mergeCommit { oid } author { __typename login } %s
reviews(last: 50, states: [DISMISSED]) { nodes { fullDatabaseId } }
latestOpinionatedReviews(first: 50) { nodes { fullDatabaseId state authorCanPushToRepository author { __typename login } commit { oid } } }
baseRef { %s target { ... on Commit { history(first: %d) { nodes { statusCheckRollup { contexts(first: 100) { nodes { %s } } } } } } } }
commits(last: 1) { nodes { commit { oid statusCheckRollup { state contexts(first: 100) { pageInfo { hasNextPage endCursor }
nodes { %s } } } } } } }`, i, number, merges, ruleset, baseHistoryDepth, baseCheckFields, fmt.Sprintf(checkFields, number)))
	}
	return "query($owner: String!, $name: String!, " + strings.Join(params, ", ") + ") { repository(owner: $owner, name: $name) { " +
		strings.Join(fields, "\n") + " } }"
}

// pullChecksQuery reads the next page of one pull request's head checks.
var pullChecksQuery = `query($owner: String!, $name: String!, $n0: Int!, $after: String!) { repository(owner: $owner, name: $name) {
pullRequest(number: $n0) { commits(last: 1) { nodes { commit { oid statusCheckRollup { state contexts(first: 100, after: $after) { pageInfo { hasNextPage endCursor }
nodes { ` + fmt.Sprintf(checkFields, "n0") + ` } } } } } } } } }`

// readQueries are the only documents the read-only transport posts.
var readQueries = func() map[string]bool {
	out := map[string]bool{pullChecksQuery: true}
	for n := 1; n <= maxPullsPerRead; n++ {
		for _, asks := range pullAsks {
			out[pullsQuery(n, asks)] = true
		}
	}
	return out
}()

// readVariables are the variables each of readQueries declares, with their
// types.
var readVariables = func() map[string]map[string]string {
	declared := regexp.MustCompile(`\$(\w+): (String!|Int!)`)
	out := map[string]map[string]string{}
	for query := range readQueries {
		vars := map[string]string{}
		for _, match := range declared.FindAllStringSubmatch(query, -1) {
			vars[match[1]] = match[2]
		}
		out[query] = vars
	}
	return out
}()

// GraphQL runs one query and decodes its data into out; any error GitHub
// lists is the call's error.
type GraphQL func(query string, vars map[string]any, out any) error

// ReadPulls reads pull requests of owner/name, in the order given, every
// page of their heads' checks. rateLimited tells a run's rate limit from a
// refusal, which is tried again without what GitHub merges by itself, without
// the base's rules, then without either: a credential may lack one alone.
func ReadPulls(run GraphQL, rateLimited func(error) bool, owner, name string, numbers []int) ([]Pull, error) {
	out := make([]Pull, 0, len(numbers))
	for start := 0; start < len(numbers); start += maxPullsPerRead {
		batch := numbers[start:min(start+maxPullsPerRead, len(numbers))]
		vars := map[string]any{"owner": owner, "name": name}
		for i, n := range batch {
			vars["n"+strconv.Itoa(i)] = n
		}
		var found struct {
			Repository map[string]*Pull `json:"repository"`
		}
		var err error
		read := asksLeast
		for _, asks := range pullAsks {
			found.Repository, read = nil, asks
			if err = run(pullsQuery(len(batch), asks), vars, &found); err == nil || !refused(err) || rateLimited(err) {
				break
			}
		}
		if err != nil {
			return nil, err
		}
		for i, n := range batch {
			pull := found.Repository["p"+strconv.Itoa(i)]
			if pull == nil {
				return nil, &APIError{Kind: ErrorNotFound, Message: fmt.Sprintf("GitHub has no pull request %s/%s#%d", owner, name, n)}
			}
			pull.MergesRead = read&asksMerges != 0
			if err := readMoreChecks(run, owner, name, n, pull); err != nil {
				return nil, err
			}
			out = append(out, *pull)
		}
	}
	return out, nil
}

// refused says GitHub answered a read with a permission error, or does not
// have a field it asks for (an older GitHub Enterprise Server).
func refused(err error) bool {
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "not accessible") || strings.Contains(text, "forbidden") || strings.Contains(text, "permission") ||
		strings.Contains(text, "doesn't exist on type")
}

// readMoreChecks reads the rest of a pull request's head checks. A head
// that moves meanwhile leaves them marked unfinished (HasNextPage).
func readMoreChecks(run GraphQL, owner, name string, number int, pull *Pull) error {
	if len(pull.Commits.Nodes) == 0 || pull.Commits.Nodes[0].Commit.Rollup == nil {
		return nil
	}
	head := &pull.Commits.Nodes[0].Commit
	for range maxCheckPages {
		page := &head.Rollup.Contexts
		if !page.PageInfo.HasNextPage || page.PageInfo.EndCursor == "" {
			return nil
		}
		var next struct {
			Repository struct {
				PullRequest Pull `json:"pullRequest"`
			} `json:"repository"`
		}
		vars := map[string]any{"owner": owner, "name": name, "n0": number, "after": page.PageInfo.EndCursor}
		if err := run(pullChecksQuery, vars, &next); err != nil {
			return err
		}
		nodes := next.Repository.PullRequest.Commits.Nodes
		if len(nodes) == 0 || nodes[0].Commit.Oid != head.Oid || nodes[0].Commit.Rollup == nil {
			return nil
		}
		more := nodes[0].Commit.Rollup.Contexts
		page.Nodes = append(page.Nodes, more.Nodes...)
		page.PageInfo = more.PageInfo
	}
	return nil
}

// ReadPulls reads pull requests with this client's token.
func (c *Client) ReadPulls(owner, name string, numbers []int) ([]Pull, error) {
	return ReadPulls(c.graphQL, func(err error) bool {
		var apiErr *APIError
		return errors.As(err, &apiErr) && apiErr.Kind == ErrorRateLimit
	}, owner, name, numbers)
}

// graphQL posts one of readQueries; the transport refuses any other.
func (c *Client) graphQL(query string, vars map[string]any, out any) error {
	body, err := json.Marshal(map[string]any{"query": query, "variables": vars})
	if err != nil {
		return err
	}
	request, err := http.NewRequest(http.MethodPost, c.baseURL+"/graphql", bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+c.token)
	request.Header.Set("Content-Type", "application/json")
	response, err := c.httpClient.Do(request)
	if err != nil {
		return fmt.Errorf("GitHub API request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return decodeAPIError(response)
	}
	var answer struct {
		Data   json.RawMessage `json:"data"`
		Errors []struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.NewDecoder(response.Body).Decode(&answer); err != nil {
		return &APIError{Kind: ErrorResponse, StatusCode: response.StatusCode, Message: "invalid JSON response"}
	}
	if len(answer.Errors) > 0 {
		kind := ErrorResponse
		switch answer.Errors[0].Type {
		case "RATE_LIMITED":
			kind = ErrorRateLimit
		case "FORBIDDEN":
			kind = ErrorAuthorization
		case "NOT_FOUND":
			kind = ErrorNotFound
		}
		return &APIError{Kind: kind, StatusCode: response.StatusCode, Message: answer.Errors[0].Message}
	}
	return json.Unmarshal(answer.Data, out)
}

// TokenMark tells this client's token from another, and tells nothing of it.
func (c *Client) TokenMark() string {
	sum := sha256.Sum256([]byte("legato operator token " + c.token))
	return hex.EncodeToString(sum[:8])
}

// Login is whose token this client has.
func (c *Client) Login() (string, error) {
	var user struct {
		Login string `json:"login"`
	}
	err := c.get("/user", nil, &user)
	return user.Login, err
}

// CommitOnBranch says whether a branch already has a commit.
func (c *Client) CommitOnBranch(owner, repo, branch, sha string) (bool, error) {
	var compared struct {
		AheadBy int `json:"ahead_by"`
	}
	path := fmt.Sprintf("/repos/%s/%s/compare/%s...%s", url.PathEscape(owner), url.PathEscape(repo), url.PathEscape(branch), url.PathEscape(sha))
	if err := c.get(path, url.Values{"per_page": {"1"}}, &compared); err != nil {
		return false, err
	}
	return compared.AheadBy == 0, nil
}

// checkedVariables are a status query's variables, written again, when they
// are exactly those it declares: text for a String!, a pull request's number
// for an Int!.
func checkedVariables(query string, raw json.RawMessage) (json.RawMessage, bool) {
	given := map[string]json.RawMessage{}
	if json.Unmarshal(raw, &given) != nil || len(given) != len(readVariables[query]) {
		return nil, false
	}
	checked := map[string]any{}
	for name, kind := range readVariables[query] {
		var text *string
		var number *int
		switch {
		case kind == "String!" && json.Unmarshal(given[name], &text) == nil && text != nil:
			checked[name] = *text
		case kind == "Int!" && json.Unmarshal(given[name], &number) == nil && number != nil && *number > 0:
			checked[name] = *number
		default:
			return nil, false
		}
	}
	out, err := json.Marshal(checked)
	return out, err == nil
}

// statusRead says whether a request is one of readQueries posted to the
// GraphQL endpoint, with the variables it declares. What is sent is the
// query and variables it checked, written again, so a body two decoders
// would read differently cannot pass.
func statusRead(request *http.Request) bool {
	if request.Method != http.MethodPost || !strings.HasSuffix(request.URL.Path, "/graphql") || request.Body == nil {
		return false
	}
	raw, err := io.ReadAll(io.LimitReader(request.Body, 1<<20))
	_ = request.Body.Close()
	if err != nil {
		return false
	}
	fields := map[string]json.RawMessage{}
	var query string
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 2 ||
		json.Unmarshal(fields["query"], &query) != nil || !readQueries[query] {
		return false
	}
	variables, ok := checkedVariables(query, fields["variables"])
	if !ok {
		return false
	}
	fields["variables"] = variables
	raw, err = json.Marshal(fields)
	if err != nil {
		return false
	}
	request.Body, request.ContentLength = io.NopCloser(bytes.NewReader(raw)), int64(len(raw))
	return true
}
