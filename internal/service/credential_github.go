package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/credential"
	"github.com/cpave3/legato/internal/engine/gitrepo"
	"github.com/cpave3/legato/internal/engine/store"
)

// defaultBranchLife is how long a repository's default branch is kept.
const defaultBranchLife = 10 * time.Minute

type knownBranch struct {
	name string
	at   time.Time
}

// githubState is what the channels keep about GitHub repositories.
type githubState struct {
	mu       sync.Mutex
	branches map[string]knownBranch
	// limits are the rate limits App installations wait out, by
	// installation (githubInstallation).
	limits map[string]GitHubRateLimit
}

// repoOf reads owner/name from a resource: github:owner/name[@ref].
func repoOf(resource string) (string, error) {
	rest, ok := strings.CutPrefix(resource, "github:")
	if !ok {
		return "", fmt.Errorf("%q is not a GitHub resource", resource)
	}
	repo, _, _ := strings.Cut(rest, "@")
	if owner, name, ok := strings.Cut(repo, "/"); !ok || owner == "" || name == "" {
		return "", fmt.Errorf("%q names no repository", resource)
	}
	return repo, nil
}

// Key puts a credential's key in a proxied request: the secret itself for
// a static profile, or a token made for the use's repository and operation
// (revoked after the request when it can write).
func (c *CredentialChannels) Key(ctx context.Context, use credential.ProxyUse) ([]byte, func(), error) {
	bc, ok := c.broker.lookup(ctx, use.Credential)
	if !ok {
		return nil, nil, fmt.Errorf("no credential named %q", use.Credential)
	}
	if bc.jwt == nil {
		secret, err := c.broker.readSecret(ctx, use.Credential)
		if err != nil {
			return nil, nil, err
		}
		return []byte(strings.TrimSpace(string(secret.Value))), nil, nil
	}
	repo, err := repoOf(use.Resource)
	if err != nil {
		return nil, nil, err
	}
	return c.githubToken(ctx, bc, repo, use.Operation)
}

// githubToken makes a token for one repository with the permissions the
// profile gives an operation. A read token is cached and shared; a token
// that can write is made for the caller alone and revoked by release.
func (c *CredentialChannels) githubToken(ctx context.Context, bc brokerCredential, repo, operation string) ([]byte, func(), error) {
	permissions := bc.profile.Permissions[operation]
	if len(permissions) == 0 {
		return nil, nil, fmt.Errorf("profile %s gives %s no permissions", bc.profile.Name, operation)
	}
	write := false
	for _, level := range permissions {
		write = write || level == "write"
	}
	owner, name, _ := strings.Cut(repo, "/")
	values := map[string]any{"owner": owner, "repo": name, "permissions": permissions}
	if write {
		nonce := make([]byte, 6)
		_, _ = rand.Read(nonce)
		values["use"] = hex.EncodeToString(nonce) // never shared: its own cache entry
	}
	scope := credential.Scope{Operations: []string{operation}, Resources: []string{"github:" + repo}, Values: values}
	if issued, ok := bc.jwt.Cached(scope); ok {
		return issued.Value, nil, nil
	}
	secret, err := c.broker.readSecret(ctx, bc.config.Name)
	if err != nil {
		return nil, nil, err
	}
	issued, err := bc.jwt.Issue(ctx, secret, scope)
	if err != nil {
		return nil, nil, err
	}
	if !write {
		return issued.Value, nil, nil
	}
	return issued.Value, func() {
		if err := bc.jwt.Revoke(context.Background(), issued); err != nil {
			log.Printf("credentials: %s: a write token for %s was not revoked: %v", bc.config.Name, repo, err)
		}
	}, nil
}

// SetPullRequestReady marks a pull request ready for review, or turns it
// back into a draft (undo), for gh pr ready. GitHub wants a token that can
// also write code for it, so Legato makes one, uses it here and revokes it:
// the agent never holds it. The pull request is the one numbered, or the
// open one whose head is branch.
func (c *CredentialChannels) SetPullRequestReady(ctx context.Context, _ credential.Execution, name, repo string, number int, branch string, undo bool) (int, error) {
	bc, ok := c.broker.lookup(ctx, name)
	if !ok || bc.jwt == nil || bc.upstream == nil {
		return 0, fmt.Errorf("no GitHub credential named %q", name)
	}
	token, release, err := c.githubToken(ctx, bc, repo, credential.OperationPRReady)
	if err != nil {
		return 0, err
	}
	if release != nil {
		defer release()
	}
	number, _, err = c.setReady(ctx, bc, repo, token, number, branch, undo)
	return number, err
}

// MarkReadyAsAuthor marks a pull request ready for review as the author App
// (the github credential that lists the repository), host-side, with a
// token made for it and revoked after, as gh pr ready is: the review
// loop's github.pr.ready step. A pull request that is not a draft is left
// alone (false).
func (c *CredentialChannels) MarkReadyAsAuthor(ctx context.Context, repo string, number int) (bool, error) {
	return c.setReadyAsAuthor(ctx, repo, number, false)
}

// ConvertToDraftAsAuthor turns a pull request back into a draft as the
// author App, host-side, as MarkReadyAsAuthor marks one ready: the review
// loop keeps an agent's pull request a draft while it is under review
// (LEG-712). A draft is left alone (false).
func (c *CredentialChannels) ConvertToDraftAsAuthor(ctx context.Context, repo string, number int) (bool, error) {
	return c.setReadyAsAuthor(ctx, repo, number, true)
}

// setReadyAsAuthor marks a pull request ready, or a draft with undo, as
// the author App (the github credential that lists the repository), with
// a pr.ready token made for it and revoked after: whether it changed.
func (c *CredentialChannels) setReadyAsAuthor(ctx context.Context, repo string, number int, undo bool) (bool, error) {
	bc, err := c.githubCredentialFor(repo)
	if err != nil {
		return false, err
	}
	if err := c.githubBackingOff(bc, repo); err != nil {
		return false, err
	}
	token, release, err := c.githubToken(ctx, bc, repo, credential.OperationPRReady)
	if err != nil {
		return false, err
	}
	if release != nil {
		defer release()
	}
	_, changed, err := c.setReady(ctx, bc, repo, token, number, "", undo)
	return changed, err
}

// setReady finds the pull request (numbered, or the open one whose head is
// branch) and marks it ready, or a draft with undo, unless it is so
// already: its number, and whether it changed.
func (c *CredentialChannels) setReady(ctx context.Context, bc brokerCredential, repo string, token []byte, number int, branch string, undo bool) (int, bool, error) {
	owner, repoName, _ := strings.Cut(repo, "/")
	type pull struct {
		ID      string `json:"id"`
		Number  int    `json:"number"`
		IsDraft bool   `json:"isDraft"`
	}
	var found struct {
		Repository struct {
			PullRequest  *pull `json:"pullRequest"`
			PullRequests struct {
				Nodes []pull `json:"nodes"`
			} `json:"pullRequests"`
		} `json:"repository"`
	}
	vars := map[string]any{"owner": owner, "name": repoName}
	query := `query($owner: String!, $name: String!, $number: Int!) { repository(owner: $owner, name: $name) { pullRequest(number: $number) { id number isDraft } } }`
	if number > 0 {
		vars["number"] = number
	} else {
		vars["head"] = branch
		query = `query($owner: String!, $name: String!, $head: String!) { repository(owner: $owner, name: $name) { pullRequests(headRefName: $head, states: OPEN, first: 1) { nodes { id number isDraft } } } }`
	}
	if err := c.githubGraphQL(ctx, bc, repo, token, query, vars, &found); err != nil {
		return 0, false, err
	}
	target := found.Repository.PullRequest
	if target == nil && len(found.Repository.PullRequests.Nodes) > 0 {
		target = &found.Repository.PullRequests.Nodes[0]
	}
	if target == nil {
		if number > 0 {
			return 0, false, fmt.Errorf("no pull request #%d in %s", number, repo)
		}
		return 0, false, fmt.Errorf("no open pull request in %s has %s as its head", repo, branch)
	}
	if target.IsDraft == undo {
		return target.Number, false, nil // already as asked
	}
	mutation := `mutation($id: ID!) { markPullRequestReadyForReview(input: {pullRequestId: $id}) { pullRequest { number } } }`
	if undo {
		mutation = `mutation($id: ID!) { convertPullRequestToDraft(input: {pullRequestId: $id}) { pullRequest { number } } }`
	}
	if err := c.githubGraphQL(ctx, bc, repo, token, mutation, map[string]any{"id": target.ID}, nil); err != nil {
		return 0, false, err
	}
	return target.Number, true, nil
}

// githubGraphQL runs one GraphQL request about repo against the
// credential's API and decodes its data into out. GitHub reports most
// failures as errors in a 200 response. A rate limit is a
// *GitHubRateLimit, and while the installation backs off nothing is sent;
// another refusal is a *GitHubError.
func (c *CredentialChannels) githubGraphQL(ctx context.Context, bc brokerCredential, repo string, token []byte, query string, vars map[string]any, out any) error {
	if err := c.githubBackingOff(bc, repo); err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]any{"query": query, "variables": vars})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(bc.upstream.String(), "/")+"/graphql", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+string(token))
	req.Header.Set("Content-Type", "application/json")
	client := c.broker.httpClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var answer struct {
		Data    json.RawMessage `json:"data"`
		Message string          `json:"message"`
		Errors  []struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&answer)
	message, limited := answer.Message, false
	for _, e := range answer.Errors {
		limited = limited || e.Type == "RATE_LIMITED"
	}
	if len(answer.Errors) > 0 {
		message = answer.Errors[0].Message
	}
	if message == "" {
		message = resp.Status
	}
	if limit := readRateLimit(resp, message, limited, c.broker.now()); limit != nil {
		return c.githubLimited(bc, repo, limit)
	}
	if resp.StatusCode != http.StatusOK {
		return &GitHubError{Status: resp.StatusCode, Message: message}
	}
	if decodeErr != nil {
		return fmt.Errorf("GitHub answered %s", resp.Status)
	}
	if len(answer.Errors) > 0 {
		return fmt.Errorf("GitHub: %s", answer.Errors[0].Message)
	}
	if out != nil {
		return json.Unmarshal(answer.Data, out)
	}
	return nil
}

// DefaultBranch reads a repository's default branch with a read token, and
// keeps it for ten minutes.
func (c *CredentialChannels) DefaultBranch(ctx context.Context, name, repo string) (string, error) {
	c.github.mu.Lock()
	if known, ok := c.github.branches[name+"\x00"+repo]; ok && c.broker.now().Sub(known.at) < defaultBranchLife {
		c.github.mu.Unlock()
		return known.name, nil
	}
	c.github.mu.Unlock()
	bc, ok := c.broker.lookup(ctx, name)
	if !ok || bc.upstream == nil {
		return "", fmt.Errorf("no GitHub credential named %q", name)
	}
	token, _, err := c.githubToken(ctx, bc, repo, "api.read")
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(bc.upstream.String(), "/")+"/repos/"+repo, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+string(token))
	client := c.broker.httpClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("reading %s: %s", repo, resp.Status)
	}
	var body struct {
		DefaultBranch string `json:"default_branch"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil || body.DefaultBranch == "" {
		return "", fmt.Errorf("reading %s: no default branch", repo)
	}
	c.github.mu.Lock()
	if c.github.branches == nil {
		c.github.branches = map[string]knownBranch{}
	}
	c.github.branches[name+"\x00"+repo] = knownBranch{name: body.DefaultBranch, at: c.broker.now()}
	c.github.mu.Unlock()
	return body.DefaultBranch, nil
}

// AuthorizePush decides a push's ref updates together. Each is checked
// without spending anything; only when every one is allowed are they used
// (a once-grant spent, each recorded). One that needs the person is asked
// for at once and the push refused: git cannot wait.
func (c *CredentialChannels) AuthorizePush(ctx context.Context, execution credential.Execution, name, repo string, uses []credential.Classified) ([]credential.Decision, error) {
	out := make([]credential.Decision, len(uses))
	if i, reason := c.workflowsRefusal(ctx, name, repo, uses); reason != "" {
		for j := range out {
			out[j] = credential.Decision{Reason: "refused with the rest of the push"}
		}
		out[i] = credential.Decision{Reason: reason, Final: true}
		use := c.pushUse(execution, name, uses[i])
		c.broker.audit(ctx, execution.TaskID, execution.ExecutionID, store.CredentialAuditEntry{Event: "refuse", Credential: name,
			Operation: use.Operation, Resource: use.Resource, Detail: withCall(reason, use.Call)})
		return out, nil
	}
	all := true
	for i, u := range uses {
		d, err := c.broker.CheckUse(ctx, c.pushUse(execution, name, u))
		if err != nil {
			return nil, err
		}
		out[i] = c.decision(ctx, d)
		all = all && d.Allowed
	}
	if !all {
		for i := range out {
			if out[i].Allowed {
				out[i] = credential.Decision{Reason: "refused with the rest of the push"}
			}
		}
		return out, nil
	}
	for i, u := range uses {
		d, err := c.broker.Authorize(ctx, c.pushUse(execution, name, u))
		if err != nil {
			return nil, err
		}
		out[i] = c.decision(ctx, d)
	}
	return out, nil
}

func (c *CredentialChannels) pushUse(execution credential.Execution, name string, u credential.Classified) CredentialUse {
	call := "git push " + strings.TrimPrefix(u.Resource, "github:")
	if u.Detail != "" {
		call += " (" + u.Detail + ")"
	}
	return CredentialUse{TaskID: execution.TaskID, ExecutionID: execution.ExecutionID, Credential: name,
		Operation: u.Operation, Resource: u.Resource, Amounts: u.Amounts, Call: call, Detail: u.Detail}
}

func (c *CredentialChannels) decision(ctx context.Context, d UseDecision) credential.Decision {
	out := credential.Decision{Allowed: d.Allowed, ApprovalID: d.ApprovalID, Reason: d.Reason}
	if !d.Allowed && d.ApprovalID != "" {
		if approval, err := c.broker.approvals.Get(ctx, d.ApprovalID); err == nil && approval.Status == "pending" {
			out.Pending = true
		}
	}
	return out
}

// workflowsRefusal refuses a push that changes workflows when the GitHub
// App was not granted the workflows permission on the repository: no
// grant could let it through, so nobody is asked. It returns the use's
// index and why; "" when nothing is refused, or the App's permissions
// cannot be read (GitHub then decides).
func (c *CredentialChannels) workflowsRefusal(ctx context.Context, name, repo string, uses []credential.Classified) (int, string) {
	at := -1
	for i, u := range uses {
		if u.Operation == credential.OperationGitPushWorkflows {
			at = i
			break
		}
	}
	if at < 0 {
		return 0, ""
	}
	bc, ok := c.broker.lookup(ctx, name)
	if !ok || bc.jwt == nil {
		return 0, ""
	}
	secret, err := c.broker.readSecret(ctx, name)
	if err != nil {
		return 0, ""
	}
	owner, repoName, _ := strings.Cut(repo, "/")
	granted, known, err := bc.jwt.Granted(ctx, secret, map[string]any{"owner": owner, "repo": repoName})
	if err != nil || !known {
		// codeeval-ignore lost-errors/log-and-continue: an early refusal only: when the App's permissions cannot be read, GitHub refuses the push itself, as the doc comment says
		if err != nil {
			log.Printf("credentials: %s: what the App may do on %s: %v", name, repo, err)
		}
		return 0, ""
	}
	if granted["workflows"] == "write" {
		return 0, ""
	}
	// Looked up afresh next time, once the person has added it.
	bc.jwt.Forget(owner, repoName)
	return at, fmt.Sprintf("the GitHub App of %s has no Workflows permission on %s. Add Workflows: Read and write to the App "+
		"(GitHub › Settings › Developer settings › GitHub Apps › the App › Permissions & events › Repository permissions), "+
		"accept the new permission on its installation, then push again", name, repo)
}

// PushToken makes a write token for one push, revoked by its release:
// contents: write for git.push, and the workflows permission too for
// git.push-workflows. No other operation gets a push token.
func (c *CredentialChannels) PushToken(ctx context.Context, execution credential.Execution, name, repo, operation string) ([]byte, func(), error) {
	if operation != credential.OperationGitPush && operation != credential.OperationGitPushWorkflows {
		return nil, nil, fmt.Errorf("%s is not a push", operation)
	}
	bc, ok := c.broker.lookup(ctx, name)
	if !ok || bc.jwt == nil {
		return nil, nil, fmt.Errorf("no GitHub credential named %q", name)
	}
	return c.githubToken(ctx, bc, repo, operation)
}

// PushReader reads what a push changes against Legato's copy of the
// repository (RepositoryService).
type PushReader interface {
	PushChanges(ctx context.Context, repo string, updates []gitrepo.RefUpdate, open func() (io.ReadCloser, error), dir string) (map[string][]string, error)
	PushScratchDir() (string, error)
}

// SetPushReader has pushes read before they are decided, so one that
// changes workflows is asked for as git.push-workflows. Without one, every
// push is git.push, and GitHub refuses workflow changes from its token.
func (c *CredentialChannels) SetPushReader(reader PushReader) {
	c.mu.Lock()
	c.pushReader = reader
	c.mu.Unlock()
}

func (c *CredentialChannels) reader() PushReader {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pushReader
}

var _ credential.GitPushInspector = (*CredentialChannels)(nil)

// InspectsPushes reports whether pushes with a credential are read: when a
// push reader is set and the credential's profile has a token for pushes
// that change workflows (credential.GitPushInspector).
func (c *CredentialChannels) InspectsPushes(ctx context.Context, name string) (string, bool) {
	reader := c.reader()
	if reader == nil {
		return "", false
	}
	bc, ok := c.broker.lookup(ctx, name)
	if !ok || len(bc.profile.Permissions[credential.OperationGitPushWorkflows]) == 0 {
		return "", false
	}
	dir, err := reader.PushScratchDir()
	if err != nil {
		log.Printf("credentials: %s: no folder to read pushes in: %v", name, err)
		return "", false
	}
	return dir, true
}

// WorkflowChanges says, by ref, which workflow files a push's new commits
// change (credential.GitPushInspector).
func (c *CredentialChannels) WorkflowChanges(ctx context.Context, _ string, repo string, updates []credential.RefUpdate, open func() (io.ReadCloser, error)) (map[string][]string, error) {
	reader := c.reader()
	if reader == nil {
		return nil, errors.New("no push reader")
	}
	refs := make([]gitrepo.RefUpdate, len(updates))
	for i, u := range updates {
		refs[i] = gitrepo.RefUpdate{Old: u.Old, New: u.New, Ref: u.Ref}
	}
	return reader.PushChanges(ctx, repo, refs, open, credential.WorkflowsDir)
}

// githubEnv is the git configuration an agent session gets for a GitHub
// credential, through GIT_CONFIG_COUNT: Legato's credential helper for
// github.com (and no other helper there), and pushes sent to the proxy.
func githubEnv(env map[string]string, legato, name, base, gitHost string) {
	proxyGit := base + "/c/" + name + "/git/"
	proxyOrigin := base
	helper := "!" + shellQuote(legato) + " credential git " + name
	entries := [][2]string{
		{"credential." + gitHost + ".helper", ""},
		{"credential." + gitHost + ".helper", helper},
		{"credential." + gitHost + ".useHttpPath", "true"},
		{"credential." + proxyOrigin + ".helper", ""},
		{"credential." + proxyOrigin + ".helper", helper},
		{"url." + proxyGit + ".pushInsteadOf", gitHost + "/"},
		{"url." + proxyGit + ".pushInsteadOf", "git@" + strings.TrimPrefix(gitHost, "https://") + ":"},
		{"url." + proxyGit + ".pushInsteadOf", "ssh://git@" + strings.TrimPrefix(gitHost, "https://") + "/"},
	}
	env["GIT_CONFIG_COUNT"] = strconv.Itoa(len(entries))
	for i, e := range entries {
		env["GIT_CONFIG_KEY_"+strconv.Itoa(i)] = e[0]
		env["GIT_CONFIG_VALUE_"+strconv.Itoa(i)] = e[1]
	}
}

// sandboxGitFetches is what a sandboxed session adds to its GitHub git
// settings: fetches from the ssh forms of the host go to its https address,
// where Legato's credential helper gives read tokens. The sandbox has no ssh
// key for them. Pushes from those forms already go to the proxy.
func sandboxGitFetches(env map[string]string) map[string]string {
	count, err := strconv.Atoi(env["GIT_CONFIG_COUNT"])
	if err != nil {
		return nil
	}
	extra := map[string]string{}
	next := count
	for i := 0; i < count; i++ {
		key, value := env["GIT_CONFIG_KEY_"+strconv.Itoa(i)], env["GIT_CONFIG_VALUE_"+strconv.Itoa(i)]
		if !strings.HasPrefix(key, "url.") || !strings.HasSuffix(key, ".pushInsteadOf") {
			continue
		}
		var host string
		switch {
		case strings.HasPrefix(value, "ssh://git@"):
			host = strings.TrimSuffix(strings.TrimPrefix(value, "ssh://git@"), "/")
		case strings.HasPrefix(value, "git@"):
			host = strings.TrimSuffix(strings.TrimPrefix(value, "git@"), ":")
		default:
			continue
		}
		extra["GIT_CONFIG_KEY_"+strconv.Itoa(next)] = "url.https://" + host + "/.insteadOf"
		extra["GIT_CONFIG_VALUE_"+strconv.Itoa(next)] = value
		next++
	}
	if next == count {
		return nil
	}
	extra["GIT_CONFIG_COUNT"] = strconv.Itoa(next)
	return extra
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// GHSignedOut is the GH_TOKEN an agent session's gh starts with when the
// person's login is kept from agents: gh takes GH_TOKEN before its keyring,
// so it never reaches the login. GitHub refuses it as bad credentials.
const GHSignedOut = "legato-signed-out"

// writeGHWrapper writes dir/gh: the real gh, run with a read token for the
// repository the command acts on when Legato gives one. Without a real gh
// there is no wrapper.
func writeGHWrapper(dir, legato string) error {
	real := ""
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		if d == "" || filepath.Clean(d) == filepath.Clean(dir) {
			continue
		}
		candidate := filepath.Join(d, "gh")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			real = candidate
			break
		}
	}
	if real == "" {
		return errors.New("no gh on PATH")
	}
	// In a sandbox the real gh's own path is this wrapper (see
	// sandboxGH), and the real one is at LEGATO_GH_REAL. Outside the sandbox
	// the wrapper is only first on PATH: the guided way, which the sandbox
	// makes the only one. Without a token from Legato, gh falls back to the
	// person's login unless the session is signed out (isolate_login).
	// A token that can write (gh-token prints "<token> revoke", for a pull
	// request command) is revoked when gh exits, and after a command that
	// succeeded gh-opened tells Legato of a pull request it opened. A command Legato does
	// itself (gh pr ready; gh-token prints "done <message>") is not run.
	script := "#!/bin/sh\n" +
		"# Legato: gh with a token for one repository from\n" +
		"# Legato: a read token, or one that writes pull requests once allowed.\n" +
		"real=${LEGATO_GH_REAL:-" + shellQuote(real) + "}\n" +
		// In a sandbox the real gh's path is this wrapper: without
		// LEGATO_GH_REAL it would run itself for ever.
		"if [ \"$real\" -ef \"$0\" ]; then\n" +
		"  echo \"legato: this gh is Legato's wrapper and the real gh is not reachable: LEGATO_GH_REAL is not set.\" >&2\n" +
		"  exit 127\n" +
		"fi\n" +
		"if out=$(" + shellQuote(legato) + " credential gh-token -- \"$@\" 2>&1); then\n" +
		"  case $out in \"done \"*) echo \"${out#done }\"; exit 0 ;; esac\n" +
		"  token=${out%% *}; GH_TOKEN=$token; export GH_TOKEN\n" +
		"  if [ \"$token\" != \"$out\" ]; then\n" +
		"    \"$real\" \"$@\"; status=$?\n" +
		"    \"$real\" api -X DELETE installation/token >/dev/null 2>&1\n" +
		// A pull request gh opened is tracked on the task at once
		// (gh-opened does nothing for other commands).
		"    [ $status -eq 0 ] && " + shellQuote(legato) + " credential gh-opened -- \"$@\" >/dev/null 2>&1\n" +
		"    exit $status\n" +
		"  fi\n" +
		"elif [ \"$GH_TOKEN\" = " + GHSignedOut + " ]; then\n" +
		"  echo \"legato: gh has no GitHub token for this command, so GitHub will refuse it.\" >&2\n" +
		"  [ -n \"$out\" ] && echo \"$out\" >&2\n" +
		"  case $out in *pending*) echo \"legato: the operator has been asked. When they decide you get a [legato approvals] message; run this gh command again then.\" >&2 ;;\n" +
		"  *) echo \"legato: name a listed repository with -R owner/name, or run gh inside a clone. In a Legato session gh does not use the operator's own login.\" >&2 ;; esac\n" +
		"fi\n" +
		"exec \"$real\" \"$@\"\n"
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, "gh")
	if current, err := os.ReadFile(path); err == nil && string(current) == script {
		return nil
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(script), 0o700); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// shellStartupDir is where, beside the gh wrapper, the session's shells
// find the startup files that keep the wrapper first on PATH. Hidden, so
// nothing in it is a command on PATH.
const shellStartupDir = ".shell"

// zshStartupFiles are the files zsh reads from ZDOTDIR.
var zshStartupFiles = []string{".zshenv", ".zprofile", ".zshrc", ".zlogin", ".zlogout"}

// ShellStartup is the environment that keeps the gh wrapper in dir first
// on PATH in the shells agent tools run commands in, whatever the person's
// startup files put before it: ZDOTDIR for zsh and BASH_ENV for bash name
// files that run the person's own (so the tools they set up stay) and then
// put the wrapper back first. A ZDOTDIR or BASH_ENV of the person's own is
// passed on for those files to run.
func ShellStartup(dir string) (map[string]string, error) {
	root := filepath.Join(dir, shellStartupDir)
	zdot := filepath.Join(root, "zsh")
	if err := os.MkdirAll(zdot, 0o700); err != nil {
		return nil, err
	}
	first := shellQuote(dir)
	for _, name := range zshStartupFiles {
		script := "# Legato: the operator's own " + name + ", then Legato's gh wrapper first on PATH.\n" +
			"_legato_zdotdir=$ZDOTDIR\n" +
			"ZDOTDIR=${LEGATO_USER_ZDOTDIR:-$HOME}\n" +
			"[[ -r $ZDOTDIR/" + name + " ]] && source $ZDOTDIR/" + name + "\n"
		if name == ".zshenv" {
			// The person's .zshenv may move the rest of their files.
			script += "LEGATO_USER_ZDOTDIR=$ZDOTDIR\n"
		}
		script += "ZDOTDIR=$_legato_zdotdir\n" +
			"unset _legato_zdotdir\n" + zshToolchainLines(first) +
			"[[ $path[1] == " + first + " ]] || path=(" + first + " $path)\n"
		if err := writeIfChanged(filepath.Join(zdot, name), script, 0o600); err != nil {
			return nil, err
		}
	}
	bashEnv := filepath.Join(root, "bash_env")
	script := "# Legato: bash runs this after its startup files; it puts Legato's gh wrapper first on PATH.\n" +
		"if [ -n \"${LEGATO_USER_BASH_ENV:-}\" ] && [ -r \"$LEGATO_USER_BASH_ENV\" ]; then . \"$LEGATO_USER_BASH_ENV\"; fi\n" +
		shToolchainLines(first) +
		"case $PATH in " + first + "|" + first + ":*) ;; *) PATH=" + first + ":$PATH; export PATH ;; esac\n"
	if err := writeIfChanged(bashEnv, script, 0o600); err != nil {
		return nil, err
	}
	env := map[string]string{"ZDOTDIR": zdot, "BASH_ENV": bashEnv}
	if own := os.Getenv("ZDOTDIR"); own != "" && own != zdot {
		env["LEGATO_USER_ZDOTDIR"] = own
	}
	if own := os.Getenv("BASH_ENV"); own != "" && own != bashEnv {
		env["LEGATO_USER_BASH_ENV"] = own
	}
	return env, nil
}

// zshToolchainLines put back on PATH, after Legato's gh wrapper when it is
// first, each folder of ToolchainPathVar that PATH lacks: a sandbox's
// toolchain folders (mise's shims) that the operator's startup files left
// out. The folders PATH has keep their place.
func zshToolchainLines(first string) string {
	return "if [[ -n ${" + ToolchainPathVar + ":-} ]]; then\n" +
		"  _legato_add=()\n" +
		"  for _legato_dir in ${(s.:.)" + ToolchainPathVar + "}; do (( ${path[(Ie)$_legato_dir]} )) || _legato_add+=($_legato_dir); done\n" +
		"  if [[ $path[1] == " + first + " ]]; then path=($path[1] $_legato_add $path[2,-1]); else path=($_legato_add $path); fi\n" +
		"  unset _legato_add _legato_dir\n" +
		"fi\n"
}

// shToolchainLines are zshToolchainLines for bash (BASH_ENV).
func shToolchainLines(first string) string {
	return "if [ -n \"${" + ToolchainPathVar + ":-}\" ]; then\n" +
		"  _legato_rest=$" + ToolchainPathVar + "; _legato_add=\n" +
		"  while [ -n \"$_legato_rest\" ]; do\n" +
		"    _legato_dir=${_legato_rest%%:*}\n" +
		"    case $_legato_rest in *:*) _legato_rest=${_legato_rest#*:} ;; *) _legato_rest= ;; esac\n" +
		"    case \":$PATH:\" in *\":$_legato_dir:\"*) ;; *) _legato_add=$_legato_add$_legato_dir: ;; esac\n" +
		"  done\n" +
		"  case $PATH in \"\") PATH=${_legato_add%:} ;; " + first + ":*) PATH=" + first + ":$_legato_add${PATH#" + first + ":} ;; *) PATH=$_legato_add$PATH ;; esac\n" +
		"  export PATH; unset _legato_rest _legato_add _legato_dir\n" +
		"fi\n"
}

// writeIfChanged writes a file through a rename, and not at all when it
// already holds content: a running shell may be reading it.
func writeIfChanged(path, content string, mode os.FileMode) error {
	if current, err := os.ReadFile(path); err == nil && string(current) == content {
		return nil
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(content), mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// githubCredentialFor finds the GitHub credential (a token-making one with
// a git host) that lists a repository.
func (c *CredentialChannels) githubCredentialFor(repo string) (brokerCredential, error) {
	var found []string
	for _, bc := range c.broker.all() {
		if bc.jwt == nil || bc.profile.Git == "" {
			continue
		}
		found = append(found, bc.config.Name)
		if repoListed(bc.config.Settings.Repositories, repo) {
			return bc, nil
		}
	}
	if len(found) == 0 {
		return brokerCredential{}, fmt.Errorf("no github credential is configured (credentials in config.yaml, profile github)")
	}
	owner, _, _ := strings.Cut(repo, "/")
	return brokerCredential{}, fmt.Errorf("%s is not one of the repositories of %s (settings.repositories in config.yaml; %s/* lists every repository of %s)", repo, strings.Join(found, ", "), owner, owner)
}

// CanRead says whether a GitHub credential lists a repository, without
// making a token.
func (c *CredentialChannels) CanRead(repo string) error {
	_, err := c.githubCredentialFor(repo)
	return err
}

// GitReadToken makes a read token for one repository with the GitHub
// credential that lists it, for Legato's own clones and fetches, and the
// address to clone it from. Each is recorded in the audit log.
func (c *CredentialChannels) GitReadToken(ctx context.Context, repo string) ([]byte, string, error) {
	bc, err := c.githubCredentialFor(repo)
	if err != nil {
		return nil, "", err
	}
	token, _, err := c.githubToken(ctx, bc, repo, credential.OperationGitRead)
	if err != nil {
		return nil, "", err
	}
	c.broker.audit(ctx, "", "", store.CredentialAuditEntry{Event: "use", Credential: bc.config.Name, Operation: credential.OperationGitRead,
		Resource: "github:" + repo, Detail: "Legato's repository cache"})
	return token, strings.TrimSuffix(bc.profile.Git, "/") + "/" + repo + ".git", nil
}

// PushesThroughProxy reports whether an agent session's pushes to a
// repository go to Legato's proxy: a GitHub credential lists it and a
// proxy serves sessions.
func (c *CredentialChannels) PushesThroughProxy(repo string) bool {
	if c.opts.ProxyURL == nil || c.opts.ProxyURL() == "" {
		return false
	}
	bc, err := c.githubCredentialFor(repo)
	return err == nil && listHas(bc.profile.Channels, ChannelHTTPProxy)
}

// GitPush is one push through the proxy that GitHub accepted: the session
// that made it (its task and execution), the repository (owner/name) and
// the refs it carried.
type GitPush struct {
	TaskID      string
	ExecutionID string
	Repo        string
	Refs        []string
}

// Branches are the branches a push carried, without refs/heads/.
func (p GitPush) Branches() []string {
	var out []string
	for _, ref := range p.Refs {
		if branch, ok := strings.CutPrefix(ref, "refs/heads/"); ok && branch != "" {
			out = append(out, branch)
		}
	}
	return out
}

// AddPushListener is told of each push that went through the proxy and
// that GitHub accepted: the runtime fetches it into the repository cache
// (RepositoryService.FetchPushed) and moves its agent's stage
// (WorkStageService.Pushed). Listeners are called in turn on the proxy's
// goroutine, so each must return quickly.
func (c *CredentialChannels) AddPushListener(listen func(GitPush)) {
	c.mu.Lock()
	c.onPush = append(c.onPush, listen)
	c.mu.Unlock()
}

// The proxy finds the push listener by asserting its backend to
// credential.GitPushListener, so a change to Pushed would otherwise stop the
// cache fetch without a compile error.
var _ credential.GitPushListener = (*CredentialChannels)(nil)

// Pushed passes a push GitHub accepted to the push listener, and each
// legato/ branch it carried to the branch listener
// (credential.GitPushListener).
func (c *CredentialChannels) Pushed(_ context.Context, execution credential.Execution, _, repo string, refs []string) {
	c.mu.Lock()
	listeners, onBranch := append([]func(GitPush){}, c.onPush...), c.onBranch
	c.mu.Unlock()
	push := GitPush{TaskID: execution.TaskID, ExecutionID: execution.ExecutionID, Repo: repo, Refs: append([]string(nil), refs...)}
	for _, listen := range listeners {
		listen(push)
	}
	if onBranch == nil {
		return
	}
	for _, ref := range refs {
		if branch, ok := strings.CutPrefix(ref, "refs/heads/"); ok && strings.HasPrefix(branch, agentBranchPrefix) {
			onBranch(AgentBranch{TaskID: execution.TaskID, ExecutionID: execution.ExecutionID, Repo: repo, Branch: branch})
		}
	}
}

// SetBranchListener is told of each legato/ branch an agent's session
// pushed through the proxy and of each branch it opened a pull request
// from (AgentBranches.Track, which the runtime wires).
func (c *CredentialChannels) SetBranchListener(listen func(AgentBranch)) {
	c.mu.Lock()
	c.onBranch = listen
	c.mu.Unlock()
}

// The proxy finds the branch listener by asserting its backend, as it does
// the push listener.
var _ credential.BranchListener = (*CredentialChannels)(nil)

// BranchOpened passes a branch an agent opened a pull request from to the
// branch listener (credential.BranchListener).
func (c *CredentialChannels) BranchOpened(_ context.Context, execution credential.Execution, _, repo, branch string) {
	c.mu.Lock()
	onBranch := c.onBranch
	c.mu.Unlock()
	if onBranch != nil {
		onBranch(AgentBranch{TaskID: execution.TaskID, ExecutionID: execution.ExecutionID, Repo: repo, Branch: branch, Opened: true})
	}
}
