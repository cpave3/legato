package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// GitHubSession is what an agent session's environment says about its
// GitHub credential: the proxy's API address and the placeholder key.
type GitHubSession struct {
	APIURL      string // LEGATO_GITHUB_API_URL: http://127.0.0.1:<port>/c/<credential>/api
	Placeholder string // LEGATO_GITHUB_TOKEN
	Client      *http.Client
}

// GitHubSessionFromEnv reads the session's variables. ok is false outside a
// session with a GitHub credential.
func GitHubSessionFromEnv(getenv func(string) string) (GitHubSession, bool) {
	s := GitHubSession{APIURL: getenv("LEGATO_GITHUB_API_URL"), Placeholder: getenv("LEGATO_GITHUB_TOKEN")}
	return s, s.APIURL != "" && s.Placeholder != ""
}

func (s GitHubSession) base() string { return strings.TrimSuffix(s.APIURL, "/api") }

// Token asks Legato's proxy for a token for one repository and operation:
// a read token, or one that writes pull requests (pr.write).
func (s GitHubSession) Token(ctx context.Context, repo, operation string) (string, error) {
	return s.BranchToken(ctx, repo, operation, "")
}

// BranchToken asks for a token for an operation on one branch of a
// repository: pr.create-draft or pr.create, a draft pull request or one
// that is not a draft, opened from branch.
func (s GitHubSession) BranchToken(ctx context.Context, repo, operation, branch string) (string, error) {
	fields := map[string]string{"repo": repo, "operation": operation}
	if branch != "" {
		fields["branch"] = branch
	}
	body, _ := json.Marshal(fields)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base()+"/token", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+s.Placeholder)
	req.Header.Set("Content-Type", "application/json")
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 90 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("Legato's proxy did not answer: %w", err)
	}
	defer resp.Body.Close()
	var out map[string]string
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&out)
	if resp.StatusCode != http.StatusOK || out["token"] == "" {
		reason := out["error"]
		if out["status"] == "pending" {
			reason += " (pending " + out["approval"] + ")"
		}
		return "", fmt.Errorf("Legato did not give a token for %s: %s", repo, firstNonEmptyString(reason, resp.Status))
	}
	return out["token"], nil
}

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

var repoPath = regexp.MustCompile(`^([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+?)(\.git)?/?$`)

// GitCredentialHelper answers git's credential helper protocol (action get,
// store or erase) for an agent session: for the proxy's own address, the
// placeholder (pushes); for the GitHub host, a read token for the one
// repository git names (fetches). Store and erase are ignored: Legato
// keeps nothing git hands back. Anything else gets no answer.
func GitCredentialHelper(ctx context.Context, action string, in io.Reader, out, errOut io.Writer, session GitHubSession) error {
	fields := map[string]string{}
	scanner := bufio.NewScanner(in)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			break
		}
		if key, value, ok := strings.Cut(line, "="); ok {
			fields[key] = value
		}
	}
	if action != "get" {
		return nil
	}
	proxy, err := url.Parse(session.APIURL)
	// codeeval-ignore lost-errors/error-to-success: a credential helper answers nothing for a host it does not serve, and a session with no proxy address serves none: git then asks its next helper or refuses
	if err != nil {
		return nil
	}
	if fields["host"] == proxy.Host {
		_, err := fmt.Fprintf(out, "username=x-access-token\npassword=%s\n", session.Placeholder)
		return err
	}
	m := repoPath.FindStringSubmatch(fields["path"])
	if m == nil {
		fmt.Fprintln(errOut, "legato: git did not name a repository; set credential.useHttpPath")
		return nil
	}
	token, err := session.Token(ctx, m[1]+"/"+m[2], "git.read")
	if err != nil {
		fmt.Fprintln(errOut, "legato: "+err.Error())
		return nil
	}
	_, err = fmt.Fprintf(out, "username=x-access-token\npassword=%s\n", token)
	return err
}

// prWrites are the gh pr commands that write to a pull request. Merging is
// not one: it writes code, which a pr.write token cannot. Nor is ready (see
// GHOperation).
var prWrites = map[string]bool{"create": true, "edit": true, "comment": true, "review": true, "close": true, "reopen": true}

// issueWrites are the gh issue commands that write to an issue.
var issueWrites = map[string]bool{"create": true, "edit": true, "comment": true, "close": true, "reopen": true, "delete": true,
	"lock": true, "unlock": true, "pin": true, "unpin": true, "transfer": true, "develop": true}

// GHTokenRevokedAfter reports whether the gh wrapper revokes the token of
// an operation when gh exits: a token that can write, made for that one
// command. A read token is cached and shared, so it is never revoked.
func GHTokenRevokedAfter(operation string) bool {
	return operation != "api.read" && operation != "actions.read"
}

// actionsReads and actionsWrites are the gh commands that read and act on
// GitHub Actions, by group and command.
var (
	actionsReads = map[string]map[string]bool{
		"run":      {"list": true, "view": true, "watch": true, "download": true},
		"workflow": {"list": true, "view": true},
		"cache":    {"list": true},
	}
	actionsWrites = map[string]map[string]bool{
		"run":      {"rerun": true, "cancel": true, "delete": true},
		"workflow": {"run": true, "enable": true, "disable": true},
		"cache":    {"delete": true},
	}
)

// apiActionsPath is a REST path under a repository's Actions.
var apiActionsPath = regexp.MustCompile(`^/?repos/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+/actions(/|$)`)

// apiIssuePath is a REST path under a repository's issues, which also holds
// the comments of pull requests.
var apiIssuePath = regexp.MustCompile(`^/?repos/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+/issues(/|$)`)

// GHOperation is the operation a gh command needs: pr.create-draft for gh
// pr create --draft, which opens a draft from one branch; pr.create for gh
// pr create without it, which opens a pull request that is not a draft from
// one branch; pr.write for any
// other command that writes to a pull request; issue.write for one that writes to an
// issue, a gh api write under repos/<owner>/<repo>/issues included; pr.ready
// for gh pr ready, which GitHub allows only a token that can also write
// code, so Legato does it itself; actions.read and actions.write for the
// run, workflow and cache commands and gh api calls under
// repos/<owner>/<repo>/actions; api.read for everything else.
func GHOperation(args []string) string {
	var words []string
	for i := 0; i < len(args) && len(words) < 2; i++ {
		a := args[i]
		if a == "-R" || a == "--repo" {
			i++
			continue
		}
		if strings.HasPrefix(a, "-") {
			continue
		}
		words = append(words, a)
	}
	if len(words) > 0 && words[0] == "api" {
		endpoint, _, _ := ghAPICall(args)
		writes := ghAPIWrites(args)
		switch {
		case apiActionsPath.MatchString(endpoint) && writes:
			return "actions.write"
		case apiActionsPath.MatchString(endpoint):
			return "actions.read"
		case writes && apiIssuePath.MatchString(endpoint):
			return "issue.write"
		case writes:
			return "pr.write"
		}
	}
	if len(words) == 2 && actionsWrites[words[0]][words[1]] {
		return "actions.write"
	}
	if len(words) == 2 && actionsReads[words[0]][words[1]] {
		return "actions.read"
	}
	if len(words) == 2 && words[0] == "issue" && issueWrites[words[1]] {
		return "issue.write"
	}
	if len(words) == 2 && words[0] == "pr" && words[1] == "ready" {
		return "pr.ready"
	}
	if len(words) == 2 && words[0] == "pr" && words[1] == "create" {
		if ghPRCreateDraft(args) {
			return "pr.create-draft"
		}
		return "pr.create"
	}
	if len(words) == 2 && words[0] == "pr" && prWrites[words[1]] {
		return "pr.write"
	}
	return "api.read"
}

// ghPRCreateValueFlags are gh pr create's flags that take a value.
var ghPRCreateValueFlags = map[string]bool{"-t": true, "--title": true, "-b": true, "--body": true, "-F": true, "--body-file": true,
	"-B": true, "--base": true, "-H": true, "--head": true, "-a": true, "--assignee": true, "-l": true, "--label": true,
	"-m": true, "--milestone": true, "-p": true, "--project": true, "-r": true, "--reviewer": true, "-T": true, "--template": true,
	"--recover": true, "-R": true, "--repo": true}

// ghPRCreateFlags reads gh pr create's flags: whether it opens a draft, and
// the branch --head names ("" when none). A flag's value is never read as
// a flag, as gh reads it.
func ghPRCreateFlags(args []string) (draft bool, head string) {
	for i := 0; i < len(args); i++ {
		name, value, inline := strings.Cut(args[i], "=")
		switch {
		case name == "--draft" || name == "-d":
			draft = !inline || value == "true"
		case ghPRCreateValueFlags[name]:
			if !inline && i+1 < len(args) {
				i++
				value = args[i]
			}
			if name == "-H" || name == "--head" {
				head = value
			}
		}
	}
	// --head may name the branch of a fork's owner: owner:branch.
	if _, branch, ok := strings.Cut(head, ":"); ok {
		head = branch
	}
	return draft, head
}

func ghPRCreateDraft(args []string) bool {
	draft, _ := ghPRCreateFlags(args)
	return draft
}

// GHPRCreateHead is the branch gh pr create --head names, "" when it names
// none (gh then opens the pull request from the current branch).
func GHPRCreateHead(args []string) string {
	_, head := ghPRCreateFlags(args)
	return head
}

// ghAPIValueFlags are gh api's flags that take a value.
var ghAPIValueFlags = map[string]bool{"-X": true, "--method": true, "-f": true, "--raw-field": true, "-F": true, "--field": true,
	"-H": true, "--header": true, "--input": true, "-q": true, "--jq": true, "-t": true, "--template": true, "--hostname": true,
	"--cache": true, "-p": true, "--preview": true}

// ghAPICall is what a gh api command does: its endpoint, its method (gh
// sends POST when fields are given and no method), and its fields' values.
func ghAPICall(args []string) (endpoint, method string, values []string) {
	afterAPI, fields := false, false
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, value, inline := strings.Cut(a, "=")
		switch {
		case !afterAPI:
			afterAPI = a == "api"
		case strings.HasPrefix(a, "-X") && len(a) > 2:
			method = a[2:]
		case strings.HasPrefix(a, "-") && ghAPIValueFlags[name]:
			if !inline && i+1 < len(args) {
				i++
				value = args[i]
			}
			switch name {
			case "-X", "--method":
				method = value
			case "-f", "--raw-field", "-F", "--field", "--input":
				fields = true
				values = append(values, value)
			}
		case strings.HasPrefix(a, "-"):
		case endpoint == "":
			endpoint = a
		}
	}
	method = strings.ToUpper(method)
	if method == "" && (fields || endpoint == "graphql") {
		method = "POST"
	}
	return endpoint, method, values
}

// ghAPIWrites says whether a gh api command writes: a REST call with a
// writing method, or a GraphQL mutation. What it may write is limited by the
// pr.write token it gets: one repository's pull requests.
func ghAPIWrites(args []string) bool {
	endpoint, method, values := ghAPICall(args)
	if endpoint == "graphql" {
		for _, v := range values {
			query := strings.TrimPrefix(v, "query=")
			if strings.HasPrefix(query, "@") {
				if data, err := os.ReadFile(strings.TrimPrefix(query, "@")); err == nil {
					query = string(data)
				}
			}
			if strings.Contains(query, "mutation") {
				return true
			}
		}
		return false
	}
	switch method {
	case "POST", "PATCH", "PUT", "DELETE":
		return true
	}
	return false
}

var apiRepoPath = regexp.MustCompile(`^/?repos/([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+)(/|$)`)

var pullNumber = regexp.MustCompile(`^#?(\d+)$|/pull/(\d+)/?$`)

// GHReadyTarget is the pull request gh pr ready names (0 for the current
// branch's) and whether --undo turns it back into a draft.
func GHReadyTarget(args []string) (number int, undo bool) {
	seenReady := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-R" || a == "--repo":
			i++
		case a == "--undo":
			undo = true
		case a == "ready":
			seenReady = true
		case seenReady && number == 0 && !strings.HasPrefix(a, "-"):
			if m := pullNumber.FindStringSubmatch(a); m != nil {
				number, _ = strconv.Atoi(m[1] + m[2])
			}
		}
	}
	return number, undo
}

// SetPullRequestReady asks Legato to mark a pull request ready for review
// (or a draft, when undo): the one numbered, or the open one whose head is
// branch. It returns the pull request's number.
func (s GitHubSession) SetPullRequestReady(ctx context.Context, repo string, number int, branch string, undo bool) (int, error) {
	body, _ := json.Marshal(map[string]any{"repo": repo, "number": number, "branch": branch, "undo": undo})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base()+"/pr-ready", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+s.Placeholder)
	req.Header.Set("Content-Type", "application/json")
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 90 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("Legato's proxy did not answer: %w", err)
	}
	defer resp.Body.Close()
	var out map[string]string
	_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&out)
	if resp.StatusCode != http.StatusOK {
		reason := out["error"]
		if out["status"] == "pending" {
			reason += " (pending " + out["approval"] + ")"
		}
		return 0, fmt.Errorf("Legato did not change the pull request: %s", firstNonEmptyString(reason, resp.Status))
	}
	n, _ := strconv.Atoi(out["number"])
	return n, nil
}

var githubRemote = regexp.MustCompile(`github\.com[:/]([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+?)(\.git)?/?$`)

// GHRepo finds the repository a gh command acts on: -R/--repo, then
// GH_REPO, then the origin remote of the current directory.
func GHRepo(args []string, getenv func(string) string, origin func() string) (string, error) {
	// gh api names the repository in its path, not with -R.
	if endpoint, _, _ := ghAPICall(args); endpoint != "" {
		if m := apiRepoPath.FindStringSubmatch(endpoint); m != nil {
			return m[1] + "/" + m[2], nil
		}
	}
	for i, a := range args {
		var value string
		switch {
		case a == "-R" || a == "--repo":
			if i+1 < len(args) {
				value = args[i+1]
			}
		case strings.HasPrefix(a, "--repo="):
			value = strings.TrimPrefix(a, "--repo=")
		case strings.HasPrefix(a, "-R") && len(a) > 2:
			value = a[2:]
		}
		if value != "" {
			return normalizeGHRepo(value)
		}
	}
	if v := getenv("GH_REPO"); v != "" {
		return normalizeGHRepo(v)
	}
	if o := origin(); o != "" {
		if m := githubRemote.FindStringSubmatch(strings.TrimSpace(o)); m != nil {
			return m[1] + "/" + m[2], nil
		}
	}
	return "", errors.New("no repository: give -R owner/name, set GH_REPO, or run inside a clone of a GitHub repository")
}

func normalizeGHRepo(value string) (string, error) {
	value = strings.TrimPrefix(strings.TrimPrefix(value, "https://"), "github.com/")
	if m := repoPath.FindStringSubmatch(value); m != nil {
		return m[1] + "/" + m[2], nil
	}
	return "", fmt.Errorf("%q is not owner/name on github.com", value)
}

// apiPullsPath is the REST path that opens a pull request.
var apiPullsPath = regexp.MustCompile(`^/?repos/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+/pulls/?$`)

// graphQLHead is the head branch a createPullRequest mutation names: a
// string, or a variable.
var graphQLHead = regexp.MustCompile(`headRefName\s*:\s*(?:"([^"]+)"|\$([A-Za-z_][A-Za-z0-9_]*))`)

// GHOpenedPR says whether a gh command opens a pull request, and the
// branch it names as the head ("" when it names none: gh pr create then
// opens it from the current branch). It knows gh pr create, gh api's POST
// to repos/<owner>/<repo>/pulls with a head field, and gh api graphql's
// createPullRequest mutation with a headRefName.
func GHOpenedPR(args []string) (bool, string) {
	var words []string
	for i := 0; i < len(args) && len(words) < 2; i++ {
		a := args[i]
		if a == "-R" || a == "--repo" {
			i++
			continue
		}
		if !strings.HasPrefix(a, "-") {
			words = append(words, a)
		}
	}
	if len(words) == 2 && words[0] == "pr" && words[1] == "create" {
		return true, GHPRCreateHead(args)
	}
	if len(words) == 0 || words[0] != "api" {
		return false, ""
	}
	endpoint, method, values := ghAPICall(args)
	// The request body gh sends: its fields, then those of the --input file
	// (a JSON object, as gh reads it; stdin is gh's and is gone by now).
	fields := map[string]string{}
	for _, v := range values {
		if key, value, ok := strings.Cut(v, "="); ok {
			fields[key] = value
		}
	}
	var variables map[string]any
	if input := ghAPIInput(args); input != "" && input != "-" {
		var body map[string]any
		if data, err := os.ReadFile(input); err == nil && json.Unmarshal(data, &body) == nil {
			for key, value := range body {
				if text, ok := value.(string); ok {
					fields[key] = text
				}
			}
			variables, _ = body["variables"].(map[string]any)
		}
	}
	head := ""
	switch {
	case endpoint == "graphql":
		query := fields["query"]
		if path, ok := strings.CutPrefix(query, "@"); ok {
			data, err := os.ReadFile(path)
			if err != nil {
				return false, ""
			}
			query = string(data)
		}
		if !strings.Contains(query, "createPullRequest") {
			return false, ""
		}
		m := graphQLHead.FindStringSubmatch(query)
		if m == nil {
			return false, ""
		}
		head = m[1]
		if m[2] != "" {
			head = fields[m[2]]
			if text, ok := variables[m[2]].(string); ok && head == "" {
				head = text
			}
		}
	case method == "POST" && apiPullsPath.MatchString(endpoint):
		head = fields["head"]
	default:
		return false, ""
	}
	if _, branch, ok := strings.Cut(head, ":"); ok {
		head = branch
	}
	return head != "", head
}

// ghAPIInput is the file gh api's --input names, "" when none.
func ghAPIInput(args []string) string {
	for i := 0; i < len(args); i++ {
		name, value, inline := strings.Cut(args[i], "=")
		if name != "--input" {
			continue
		}
		if !inline && i+1 < len(args) {
			value = args[i+1]
		}
		return value
	}
	return ""
}

// PROpened tells Legato's proxy the branch a gh command opened a pull
// request from, so Legato tracks it on the session's task and finds the
// pull request at once.
func (s GitHubSession) PROpened(ctx context.Context, repo, branch string) error {
	body, _ := json.Marshal(map[string]string{"repo": repo, "branch": branch})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base()+"/pr-opened", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+s.Placeholder)
	req.Header.Set("Content-Type", "application/json")
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("Legato's proxy did not answer: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		var out map[string]string
		_ = json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&out)
		return fmt.Errorf("Legato did not take the pull request's branch: %s", firstNonEmptyString(out["error"], resp.Status))
	}
	return nil
}
