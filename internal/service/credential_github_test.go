package service

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/gitrepo"
	"github.com/cpave3/legato/internal/engine/store"
)

// githubFake is GitHub for one App and one repository, cpave3/legato:
// the App endpoints, the REST API and smart-HTTP git.
type githubFake struct {
	mu      sync.Mutex
	srv     *httptest.Server
	bare    string
	tokens  map[string]map[string]any // token -> permissions it was made with
	revoked []string
	pulls   []map[string]any
	next    int
	graphql []string // the mutations it was sent, with the token's permissions
	// appPermissions are what the App's installation was granted.
	appPermissions map[string]any
	// pushes are the permissions of the token each push to GitHub carried.
	pushes []map[string]any
}

func newGitHubFake(t *testing.T) *githubFake {
	t.Helper()
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	root := t.TempDir()
	g := &githubFake{tokens: map[string]map[string]any{}, bare: filepath.Join(root, "cpave3", "legato.git"),
		appPermissions: map[string]any{"contents": "write", "metadata": "read", "pull_requests": "write", "workflows": "write"}}
	ghGit(t, "", "init", "-q", "--bare", "-b", "main", g.bare)
	ghGit(t, g.bare, "config", "http.receivepack", "true")
	backend := &cgi.Handler{Path: gitPath, Args: []string{"http-backend"}, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}}
	g.srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		defer g.mu.Unlock()
		bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		switch {
		case r.URL.Path == "/repos/cpave3/legato/installation":
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 7, "permissions": g.appPermissions})
		case r.URL.Path == "/app/installations/7/access_tokens":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			g.next++
			token := "ghs_" + strings.Repeat("x", 4) + string(rune('a'+g.next))
			g.tokens[token], _ = body["permissions"].(map[string]any)
			w.WriteHeader(201)
			_ = json.NewEncoder(w).Encode(map[string]string{"token": token, "expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339)})
		case r.Method == "DELETE" && r.URL.Path == "/installation/token":
			g.revoked = append(g.revoked, bearer)
			delete(g.tokens, bearer)
			w.WriteHeader(204)
		case r.URL.Path == "/repos/cpave3/legato" && g.tokens[bearer] != nil:
			_, _ = io.WriteString(w, `{"default_branch": "main"}`)
		case r.Method == "POST" && r.URL.Path == "/repos/cpave3/legato/pulls" && g.tokens[bearer]["pull_requests"] == "write":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			g.pulls = append(g.pulls, body)
			w.WriteHeader(201)
			_, _ = io.WriteString(w, `{"number": 1}`)
		case r.Method == "POST" && r.URL.Path == "/graphql" && g.tokens[bearer] != nil:
			var body struct {
				Query     string         `json:"query"`
				Variables map[string]any `json:"variables"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			perms := g.tokens[bearer]
			switch {
			case strings.Contains(body.Query, "markPullRequestReadyForReview") || strings.Contains(body.Query, "convertPullRequestToDraft"):
				if perms["contents"] != "write" || perms["pull_requests"] != "write" {
					_, _ = io.WriteString(w, `{"errors":[{"message":"Resource not accessible by integration"}]}`)
					return
				}
				name := "markPullRequestReadyForReview"
				if strings.Contains(body.Query, "convertPullRequestToDraft") {
					name = "convertPullRequestToDraft"
				}
				g.graphql = append(g.graphql, fmt.Sprintf("%s %v", name, body.Variables["id"]))
				_, _ = io.WriteString(w, `{"data":{"`+name+`":{"pullRequest":{"number":1529}}}}`)
			case strings.Contains(body.Query, "headRefName"):
				_, _ = io.WriteString(w, `{"data":{"repository":{"pullRequests":{"nodes":[{"id":"PR_branch","number":1530,"isDraft":false}]}}}}`)
			default:
				_, _ = io.WriteString(w, `{"data":{"repository":{"pullRequest":{"id":"PR_1529","number":1529,"isDraft":true}}}}`)
			}
		case strings.HasPrefix(r.URL.Path, "/cpave3/legato.git/"):
			user, pass, _ := r.BasicAuth()
			// Fetches need a token that reads code; pushes one that writes it.
			need := "read"
			if r.URL.Query().Get("service") == "git-receive-pack" || strings.HasSuffix(r.URL.Path, "/git-receive-pack") {
				need = "write"
			}
			if have := g.tokens[pass]["contents"]; user != "x-access-token" || (have != "write" && have != need) {
				w.Header().Set("WWW-Authenticate", `Basic realm="GitHub"`)
				w.WriteHeader(401)
				return
			}
			if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/git-receive-pack") {
				g.pushes = append(g.pushes, g.tokens[pass])
			}
			g.mu.Unlock()
			backend.ServeHTTP(w, r)
			g.mu.Lock()
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(g.srv.Close)
	return g
}

// waitWriteTokensRevoked waits for every token that writes code to have been
// made and revoked: the proxy revokes a push's token after it has answered
// the push.
func (g *githubFake) waitWriteTokensRevoked(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		g.mu.Lock()
		live, revoked := "", len(g.revoked)
		for token, perms := range g.tokens {
			if perms["contents"] == "write" || perms["workflows"] == "write" {
				live = token
			}
		}
		g.mu.Unlock()
		if live == "" && revoked > 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("write token %q still live, %d revoked", live, revoked)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func ghGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "HOME="+t.TempDir(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// githubProfileFor writes the shipped github profile with its addresses
// moved to the fake.
func githubProfileFor(t *testing.T, g *githubFake) string {
	t.Helper()
	data, err := shippedProfiles.ReadFile("credential_profiles/github.yaml")
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(string(data), "https://api.github.com", g.srv.URL)
	text = strings.ReplaceAll(text, "https://github.com", g.srv.URL)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "github.yaml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

type githubFixture struct {
	brokerFixture
	channels *CredentialChannels
	github   *githubFake
	proxy    *httptest.Server
	env      map[string]string
}

func newGitHubFixture(t *testing.T) githubFixture {
	t.Helper()
	return newGitHubFixtureWith(t, nil)
}

// newGitHubFixtureWith is newGitHubFixture with its credential changed
// first, to give it rules of its own, say.
func newGitHubFixtureWith(t *testing.T, change func(*config.CredentialConfig)) githubFixture {
	t.Helper()
	g := newGitHubFake(t)
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	t.Setenv("GH_APP_KEY", string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})))
	approvals, db, _ := newApprovalFixture(t)
	approvals.opts.PollInterval = 5 * time.Millisecond
	createTask(t, db, "task-1")
	if err := db.CreateExecution(context.Background(), store.Execution{ID: "ex-1", Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, TaskID: "task-1", ExecutionTaskID: "task-1", StartedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	messenger := &recordingMessenger{}
	cred := config.CredentialConfig{Name: "gh", Secret: "env://GH_APP_KEY", Profile: "github", Type: "keypair",
		Settings: config.CredentialSettings{ClientID: "Iv1.test", Repositories: []string{"cpave3/legato"}}}
	if change != nil {
		change(&cred)
	}
	broker, err := NewCredentialBroker(db, approvals, CredentialBrokerOptions{
		Credentials: []config.CredentialConfig{cred},
		ProfileDirs: []string{githubProfileFor(t, g)},
		Messenger:   messenger, WaitTimeout: 100 * time.Millisecond, HTTPClient: g.srv.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}
	broker.RegisterResolver()
	var proxyURL string
	channels := NewCredentialChannels(broker, CredentialChannelsOptions{ProxyURL: func() string { return proxyURL }, LegatoBin: "/opt/legato"})
	p := channels.Proxy()
	p.Transport = g.srv.Client().Transport
	proxy := httptest.NewServer(p)
	t.Cleanup(proxy.Close)
	proxyURL = proxy.URL
	env, err := channels.SessionEnv(context.Background(), "task-1", "ex-1")
	if err != nil {
		t.Fatal(err)
	}
	return githubFixture{brokerFixture: brokerFixture{broker: broker, approvals: approvals, store: db, messenger: messenger}, channels: channels, github: g, proxy: proxy, env: env}
}

// push makes a commit and pushes it through the proxy, as an agent's git
// would with Legato's helper answering for the proxy.
func (f githubFixture) push(t *testing.T, refspec string) (string, error) {
	t.Helper()
	work := t.TempDir()
	ghGit(t, work, "init", "-q", "-b", "main")
	ghGit(t, work, "-c", "user.name=a", "-c", "user.email=a@b", "commit", "-q", "--allow-empty", "-m", "work")
	helper := "!f() { echo username=x-access-token; echo password=" + f.env["LEGATO_GITHUB_TOKEN"] + "; }; f"
	cmd := exec.Command("git", "-c", "credential.helper=", "-c", "credential.helper="+helper, "push", f.proxy.URL+"/c/gh/git/cpave3/legato.git", refspec)
	cmd.Dir = work
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "HOME="+t.TempDir(), "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (f githubFixture) pending(t *testing.T) Approval {
	t.Helper()
	list, _ := f.approvals.List(context.Background(), store.ApprovalFilter{Status: store.ApprovalPending})
	if len(list) != 1 {
		t.Fatalf("pending approvals = %+v", list)
	}
	return list[0]
}

func TestAListedRepositoryIsReadWithoutAsking(t *testing.T) {
	f := newGitHubFixture(t)
	token := func(repo string) (int, map[string]string) {
		req, _ := http.NewRequest("POST", f.proxy.URL+"/c/gh/token", strings.NewReader(`{"repo":"`+repo+`","operation":"git.read"}`))
		req.Header.Set("Authorization", "Bearer "+f.env["LEGATO_GITHUB_TOKEN"])
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var body map[string]string
		_ = json.NewDecoder(resp.Body).Decode(&body)
		return resp.StatusCode, body
	}
	status, body := token("cpave3/legato")
	if status != 200 || !strings.HasPrefix(body["token"], "ghs_") || f.github.tokens[body["token"]]["contents"] != "read" {
		t.Fatalf("status %d body %v", status, body)
	}
	if second, again := token("cpave3/legato"); second != 200 || again["token"] != body["token"] {
		t.Fatal("a read token was not reused")
	}
	status, body = token("someone/else")
	if status != 403 || !strings.Contains(body["error"], "settings.repositories") {
		t.Fatalf("an unlisted repository: status %d body %v", status, body)
	}
}

// gh's pull request commands get a token that can write pull requests and
// only read code, after the person allows pr.write on the repository for
// the session.
func TestAPullRequestWriteTokenIsAskedOnceASession(t *testing.T) {
	f := newGitHubFixture(t)
	token := func() (int, map[string]string) {
		req, _ := http.NewRequest("POST", f.proxy.URL+"/c/gh/token", strings.NewReader(`{"repo":"cpave3/legato","operation":"pr.write"}`))
		req.Header.Set("Authorization", "Bearer "+f.env["LEGATO_GITHUB_TOKEN"])
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var body map[string]string
		_ = json.NewDecoder(resp.Body).Decode(&body)
		return resp.StatusCode, body
	}
	status, body := token()
	if status != 403 || body["status"] != "pending" {
		t.Fatalf("the first request was not held for the person: %d %v", status, body)
	}
	approval := f.pending(t)
	if approval.Options[0].ID != "session" || !strings.Contains(approval.Summary, "pr.write") {
		t.Fatalf("approval = %+v", approval)
	}
	if _, err := f.approvals.Decide(context.Background(), approval.ID, ApprovalDecision{Decision: ApprovalAllow, Option: "session", By: "web"}); err != nil {
		t.Fatal(err)
	}
	status, body = token()
	perms := f.github.tokens[body["token"]]
	if status != 200 || perms["pull_requests"] != "write" || perms["contents"] != "read" {
		t.Fatalf("after approval: %d %v, permissions %v", status, body, perms)
	}
	again, second := token()
	if again != 200 || second["token"] == body["token"] {
		t.Fatalf("a second command: %d, same token %v", again, second["token"] == body["token"])
	}
}

// gh's issue commands get a token that can write issues and nothing else,
// after the person allows issue.write on the repository for the session.
func TestAnIssueWriteTokenIsAskedOnceASession(t *testing.T) {
	f := newGitHubFixture(t)
	token := func() (int, map[string]string) {
		req, _ := http.NewRequest("POST", f.proxy.URL+"/c/gh/token", strings.NewReader(`{"repo":"cpave3/legato","operation":"issue.write"}`))
		req.Header.Set("Authorization", "Bearer "+f.env["LEGATO_GITHUB_TOKEN"])
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var body map[string]string
		_ = json.NewDecoder(resp.Body).Decode(&body)
		return resp.StatusCode, body
	}
	status, body := token()
	if status != 403 || body["status"] != "pending" {
		t.Fatalf("the first request was not held for the person: %d %v", status, body)
	}
	approval := f.pending(t)
	if approval.Options[0].ID != "session" || !strings.Contains(approval.Summary, "issue.write") {
		t.Fatalf("approval = %+v", approval)
	}
	if _, err := f.approvals.Decide(context.Background(), approval.ID, ApprovalDecision{Decision: ApprovalAllow, Option: "session", By: "web"}); err != nil {
		t.Fatal(err)
	}
	status, body = token()
	perms := f.github.tokens[body["token"]]
	_, prs := perms["pull_requests"]
	if status != 200 || perms["issues"] != "write" || prs || perms["contents"] == "write" {
		t.Fatalf("after approval: %d %v, permissions %v", status, body, perms)
	}
	if again, _ := token(); again != 200 {
		t.Fatalf("a second command was held: %d", again)
	}
}

// gh pr ready needs a token that can write code; Legato marks the pull
// request itself with one, after the person allows pr.ready, and revokes it.
func TestLegatoMarksAPullRequestReadyWithATokenTheAgentNeverHolds(t *testing.T) {
	f := newGitHubFixture(t)
	ready := func(body string) (int, map[string]string) {
		req, _ := http.NewRequest("POST", f.proxy.URL+"/c/gh/pr-ready", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+f.env["LEGATO_GITHUB_TOKEN"])
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]string
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	if status, out := ready(`{"repo":"cpave3/legato","number":1529}`); status != 403 || out["status"] != "pending" {
		t.Fatalf("the first request was not held for the person: %d %v", status, out)
	}
	approval := f.pending(t)
	if _, err := f.approvals.Decide(context.Background(), approval.ID, ApprovalDecision{Decision: ApprovalAllow, Option: "session", By: "web"}); err != nil {
		t.Fatal(err)
	}
	if status, out := ready(`{"repo":"cpave3/legato","number":1529}`); status != 200 || out["number"] != "1529" {
		t.Fatalf("after approval: %d %v", status, out)
	}
	if status, out := ready(`{"repo":"cpave3/legato","branch":"legato/x","undo":true}`); status != 200 || out["number"] != "1530" {
		t.Fatalf("by branch: %d %v", status, out)
	}
	if len(f.github.graphql) != 2 || f.github.graphql[0] != "markPullRequestReadyForReview PR_1529" || f.github.graphql[1] != "convertPullRequestToDraft PR_branch" {
		t.Fatalf("mutations = %v", f.github.graphql)
	}
	for token, perms := range f.github.tokens {
		if perms["contents"] == "write" {
			t.Fatalf("a token that writes code is still live: %s", token)
		}
	}
}

func TestAPushToALegatoBranchIsAskedOnceASession(t *testing.T) {
	f := newGitHubFixture(t)
	out, err := f.push(t, "HEAD:refs/heads/legato/task-1-fix")
	if err == nil || !strings.Contains(out, "pending ap-") {
		t.Fatalf("the first push was not held for the person: %v\n%s", err, out)
	}
	approval := f.pending(t)
	if approval.Options[0].ID != "session" || !strings.Contains(approval.Summary, "github:cpave3/legato@refs/heads/legato/task-1-fix") {
		t.Fatalf("approval = %+v", approval)
	}
	if _, err := f.approvals.Decide(context.Background(), approval.ID, ApprovalDecision{Decision: ApprovalAllow, Option: "session", By: "web"}); err != nil {
		t.Fatal(err)
	}
	if out, err := f.push(t, "HEAD:refs/heads/legato/task-1-fix"); err != nil {
		t.Fatalf("the allowed push failed: %v\n%s", err, out)
	}
	if got := ghGit(t, f.github.bare, "branch", "--list"); !strings.Contains(got, "legato/task-1-fix") {
		t.Fatalf("branches = %q", got)
	}
	// Every write token was revoked; the agent never held one.
	f.github.waitWriteTokensRevoked(t)
	if strings.Contains(out, "ghs_") {
		t.Fatal("git's output holds a token")
	}
}

func TestAPushToTheDefaultBranchIsRefusedWithoutAsking(t *testing.T) {
	f := newGitHubFixture(t)
	out, err := f.push(t, "HEAD:refs/heads/main")
	if err == nil || !strings.Contains(out, "gh does not allow git.push-default") {
		t.Fatalf("err %v\n%s", err, out)
	}
	list, _ := f.approvals.List(context.Background(), store.ApprovalFilter{Status: store.ApprovalPending})
	if len(list) != 0 {
		t.Fatalf("the person was asked: %+v", list)
	}
}

func TestAPullRequestFromAGrantedBranch(t *testing.T) {
	f := newGitHubFixture(t)
	open := func() (int, string) {
		req, _ := http.NewRequest("POST", f.proxy.URL+"/c/gh/api/repos/cpave3/legato/pulls", strings.NewReader(`{"head":"legato/task-1-fix","base":"main","title":"Fix"}`))
		req.Header.Set("Authorization", "Bearer "+f.env["LEGATO_GITHUB_TOKEN"])
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(data)
	}
	f.broker.wait = 50 * time.Millisecond
	if status, body := open(); status != 403 || !strings.Contains(body, "pending") {
		t.Fatalf("status %d %s", status, body)
	}
	approval := f.pending(t)
	_, _ = f.approvals.Decide(context.Background(), approval.ID, ApprovalDecision{Decision: ApprovalAllow, Option: "session", By: "web"})
	if status, body := open(); status != 201 {
		t.Fatalf("status %d %s", status, body)
	}
	if len(f.github.pulls) != 1 || f.github.pulls[0]["head"] != "legato/task-1-fix" {
		t.Fatalf("pulls = %v", f.github.pulls)
	}
	// From a branch outside the convention the person is asked each time.
	req, _ := http.NewRequest("POST", f.proxy.URL+"/c/gh/api/repos/cpave3/legato/pulls", strings.NewReader(`{"head":"feature","base":"main"}`))
	req.Header.Set("Authorization", "Bearer "+f.env["LEGATO_GITHUB_TOKEN"])
	resp, _ := http.DefaultTransport.RoundTrip(req)
	resp.Body.Close()
	list, _ := f.approvals.List(context.Background(), store.ApprovalFilter{Status: store.ApprovalPending})
	if len(list) != 1 || list[0].Options[0].ID != "once" {
		t.Fatalf("pending = %+v", list)
	}
}

func TestASessionsGitSendsPushesToTheProxyAndAsksLegatoForCredentials(t *testing.T) {
	f := newGitHubFixture(t)
	env := f.env
	if env["LEGATO_GITHUB_API_URL"] != f.proxy.URL+"/c/gh/api" || !strings.HasPrefix(env["LEGATO_GITHUB_TOKEN"], "lgk_") {
		t.Fatalf("env = %v", env)
	}
	config := map[string][]string{}
	for i := 0; i < 8; i++ {
		key := env["GIT_CONFIG_KEY_"+string(rune('0'+i))]
		config[key] = append(config[key], env["GIT_CONFIG_VALUE_"+string(rune('0'+i))])
	}
	host := f.github.srv.URL
	if env["GIT_CONFIG_COUNT"] != "8" || len(config["credential."+host+".helper"]) != 2 || config["credential."+host+".helper"][0] != "" ||
		config["credential."+host+".helper"][1] != "!'/opt/legato' credential git gh" {
		t.Fatalf("git config = %v", config)
	}
	if got := config["url."+f.proxy.URL+"/c/gh/git/.pushInsteadOf"]; len(got) != 3 || got[0] != host+"/" {
		t.Fatalf("pushInsteadOf = %v", got)
	}
	_ = base64.StdEncoding
}

func TestGHRunsWithAReadTokenThroughLegatosWrapper(t *testing.T) {
	bin := t.TempDir()
	// The real gh prints the token it was given; legato prints a token.
	_ = os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\necho \"gh $* token=$GH_TOKEN\"\n"), 0o755)
	legato := filepath.Join(t.TempDir(), "legato")
	_ = os.WriteFile(legato, []byte("#!/bin/sh\n[ \"$1 $2 $3\" = \"credential gh-token --\" ] && echo ghs_read_for_gh\n"), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	f := newGitHubFixture(t)
	wrappers := filepath.Join(t.TempDir(), "bin")
	f.channels.opts.WrapperDir = wrappers
	f.channels.opts.LegatoBin = legato
	env, err := f.channels.SessionEnv(context.Background(), "task-1", "ex-1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(env["PATH"], wrappers+string(os.PathListSeparator)) {
		t.Fatalf("PATH = %q", env["PATH"])
	}
	before := os.Getenv("GH_TOKEN")
	// As the agent's shell runs it: gh found on the session's PATH.
	cmd := exec.Command("/bin/sh", "-c", "gh pr list -R cpave3/legato")
	cmd.Env = append(os.Environ(), "PATH="+env["PATH"], "LEGATO_SANDBOXED=1")
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "gh pr list -R cpave3/legato token=ghs_read_for_gh" {
		t.Fatalf("gh through the wrapper: %v %q", err, out)
	}
	if os.Getenv("GH_TOKEN") != before {
		t.Fatal("GH_TOKEN leaked into this process")
	}
}

// Agent tools run commands in the person's shell, whose startup files
// rebuild PATH and may put another gh (Homebrew's) before the wrapper. The
// session's ZDOTDIR and BASH_ENV run those files, then put the wrapper back
// first; what else the files set up (a tool mise adds, say) stays reachable.
func TestTheShellsStartupFilesDoNotPutAnotherGHBeforeLegatos(t *testing.T) {
	// The fixture owns the startup files; do not chain through the shell
	// wrappers of an agent session running this test.
	t.Setenv("BASH_ENV", "")
	t.Setenv("ZDOTDIR", "")
	bin := t.TempDir()
	_ = os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\necho \"gh token=$GH_TOKEN\"\n"), 0o755)
	legato := filepath.Join(t.TempDir(), "legato")
	_ = os.WriteFile(legato, []byte("#!/bin/sh\n[ \"$1 $2 $3\" = \"credential gh-token --\" ] && echo ghs_read_for_gh\n"), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	// The person's startup files: another gh first, and a tool of theirs.
	home := t.TempDir()
	brew, tools := filepath.Join(home, "brew"), filepath.Join(home, "tools")
	_ = os.MkdirAll(brew, 0o755)
	_ = os.MkdirAll(tools, 0o755)
	_ = os.WriteFile(filepath.Join(brew, "gh"), []byte("#!/bin/sh\necho brew gh\n"), 0o755)
	_ = os.WriteFile(filepath.Join(tools, "mytool"), []byte("#!/bin/sh\necho mytool\n"), 0o755)
	prepend := "export PATH=" + brew + ":" + tools + ":$PATH\n"
	zdot := filepath.Join(home, ".config", "zsh")
	_ = os.MkdirAll(zdot, 0o755)
	_ = os.WriteFile(filepath.Join(home, ".zshenv"), []byte("ZDOTDIR=$HOME/.config/zsh\n"), 0o644)
	_ = os.WriteFile(filepath.Join(zdot, ".zprofile"), []byte(prepend), 0o644)
	_ = os.WriteFile(filepath.Join(home, ".bash_profile"), []byte(prepend), 0o644)

	f := newGitHubFixture(t)
	f.channels.opts.WrapperDir = filepath.Join(t.TempDir(), "bin")
	f.channels.opts.LegatoBin = legato
	env, err := f.channels.SessionEnv(context.Background(), "task-1", "ex-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, shell := range [][]string{{"zsh", "-c"}, {"zsh", "-lc"}, {"bash", "-c"}, {"bash", "-lc"}} {
		t.Run(shell[0]+shell[1], func(t *testing.T) {
			path, err := exec.LookPath(shell[0])
			if err != nil {
				t.Skipf("real shell unavailable: %v", err)
			}
			probe := exec.Command(path, shell[1], "exit 0")
			probe.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
			if out, err := probe.CombinedOutput(); err != nil {
				t.Skipf("real %s %s cannot run in this environment: %v\n%s", shell[0], shell[1], err, out)
			}
			cmd := exec.Command(path, shell[1], "gh pr list -R cpave3/legato; mytool || true")
			cmd.Env = []string{"HOME=" + home, "LEGATO_SANDBOXED=1"}
			for k, v := range env {
				cmd.Env = append(cmd.Env, k+"="+v)
			}
			out, err := cmd.Output()
			got := strings.TrimSpace(string(out))
			want := "gh token=ghs_read_for_gh"
			if shell[1] == "-lc" {
				want += "\nmytool" // the login files ran
			}
			if err != nil || got != want {
				t.Errorf("%s %s: %v\n got %q\nwant %q", shell[0], shell[1], err, got, want)
			}
		})
	}
}

func TestOnlyLegatosHelperAnswersForGitHub(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	home := t.TempDir()
	// The person's own helper for github.com, which must not be asked.
	_ = os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[credential \"https://github.com\"]\n\thelper = \"!f() { echo password=PERSONS_TOKEN; }; f\"\n[credential]\n\thelper = \"!f() { echo password=GLOBAL_TOKEN; }; f\"\n"), 0o600)
	legato := filepath.Join(t.TempDir(), "legato")
	_ = os.WriteFile(legato, []byte("#!/bin/sh\ncat >/dev/null\necho username=x-access-token\necho password=LEGATOS_TOKEN\n"), 0o755)
	env := map[string]string{}
	githubEnv(env, legato, "gh", "http://127.0.0.1:7788", "https://github.com")

	cmd := exec.Command("git", "credential", "fill")
	cmd.Stdin = strings.NewReader("protocol=https\nhost=github.com\npath=cpave3/legato.git\n\n")
	cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1"}
	for k, v := range env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "password=LEGATOS_TOKEN") {
		t.Fatalf("git credential fill: %v\n%s", err, out)
	}
}

func TestEveryRepositoryOfAnOwnerCanBeListedAtOnce(t *testing.T) {
	t.Parallel()
	approvals, db, _ := newApprovalFixture(t)
	createTask(t, db, "task-1")
	_ = db.CreateExecution(context.Background(), store.Execution{ID: "ex-1", Kind: store.ExecutionInteractive, Status: store.ExecutionRunning, TaskID: "task-1", ExecutionTaskID: "task-1", StartedAt: time.Now().UTC()})
	broker, err := NewCredentialBroker(db, approvals, CredentialBrokerOptions{
		Credentials: []config.CredentialConfig{{Name: "gh", Secret: "env://GH_APP_KEY", Profile: "github", Type: "keypair",
			Settings: config.CredentialSettings{ClientID: "Iv1", Repositories: []string{"cpave3/*", "autopilot-dev/autopilot"}}}},
		WaitTimeout: 50 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for repo, allowed := range map[string]bool{"cpave3/legato": true, "cpave3/new-thing": true, "autopilot-dev/autopilot": true, "autopilot-dev/other": false} {
		d, _ := broker.Authorize(ctx, CredentialUse{TaskID: "task-1", ExecutionID: "ex-1", Credential: "gh", Operation: "git.read", Resource: "github:" + repo})
		if d.Allowed != allowed {
			t.Errorf("%s: %+v, want allowed %v", repo, d, allowed)
		}
		if !allowed && !strings.Contains(d.Reason, "settings.repositories") {
			t.Errorf("%s: reason %q", repo, d.Reason)
		}
	}
	// A push to a legato/ branch of any cpave3 repository is asked for once.
	d, _ := broker.CheckUse(ctx, CredentialUse{TaskID: "task-1", ExecutionID: "ex-1", Credential: "gh", Operation: "git.push", Resource: "github:cpave3/new-thing@refs/heads/legato/x"})
	approval, _ := approvals.Get(ctx, d.ApprovalID)
	if approval == nil || approval.Options[0].ID != "session" {
		t.Fatalf("approval = %+v", approval)
	}
}

func TestASessionsGHHasAnEmptyConfigurationOfItsOwn(t *testing.T) {
	f := newGitHubFixture(t)
	if _, ok := f.env["GH_CONFIG_DIR"]; ok {
		t.Fatal("GH_CONFIG_DIR set with isolation off")
	}
	if _, ok := f.env["GH_TOKEN"]; ok {
		t.Fatal("GH_TOKEN set with isolation off")
	}
	dir := filepath.Join(t.TempDir(), "gh-config")
	f.channels.opts.GHConfigDir = dir
	env, err := f.channels.SessionEnv(context.Background(), "task-1", "ex-1")
	if err != nil {
		t.Fatal(err)
	}
	if env["GH_CONFIG_DIR"] != dir {
		t.Fatalf("GH_CONFIG_DIR = %q", env["GH_CONFIG_DIR"])
	}
	// gh takes GH_TOKEN before the keyring, where the person's login is.
	if env["GH_TOKEN"] != GHSignedOut {
		t.Fatalf("GH_TOKEN = %q, want the stand-in", env["GH_TOKEN"])
	}
	info, err := os.Stat(dir)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("the directory: %v %v", info, err)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("the directory is not empty: %v", entries)
	}
}

func TestTheWrapperSaysWhyGHHasNoToken(t *testing.T) {
	bin := t.TempDir()
	_ = os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\necho \"token=$GH_TOKEN\"\n"), 0o755)
	legato := filepath.Join(t.TempDir(), "legato")
	_ = os.WriteFile(legato, []byte("#!/bin/sh\necho 'legato: no installation of the App for autopilot-dev/autopilot' >&2\nexit 6\n"), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	wrappers := filepath.Join(t.TempDir(), "bin")
	if err := writeGHWrapper(wrappers, legato); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", "-c", "gh api /user")
	cmd.Env = append(os.Environ(), "PATH="+wrappers+string(os.PathListSeparator)+os.Getenv("PATH"), "GH_TOKEN="+GHSignedOut, "LEGATO_SANDBOXED=1")
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, _ := cmd.Output()
	// Legato's own reason is passed on, not thrown away.
	if strings.TrimSpace(string(out)) != "token="+GHSignedOut || !strings.Contains(stderr.String(), "no installation of the App for autopilot-dev/autopilot") {
		t.Fatalf("out %q stderr %q", out, stderr.String())
	}
}

func TestTheWrapperRunsTheRealGHItIsGiven(t *testing.T) {
	bin := t.TempDir()
	_ = os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\necho first-on-path\n"), 0o755)
	moved := filepath.Join(t.TempDir(), "gh-real")
	_ = os.WriteFile(moved, []byte("#!/bin/sh\necho \"moved $* token=$GH_TOKEN\"\n"), 0o755)
	legato := filepath.Join(t.TempDir(), "legato")
	_ = os.WriteFile(legato, []byte("#!/bin/sh\necho ghs_read\n"), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	wrappers := filepath.Join(t.TempDir(), "bin")
	if err := writeGHWrapper(wrappers, legato); err != nil {
		t.Fatal(err)
	}
	// In a sandbox the real gh's own path is the wrapper, so the real one is
	// reached through LEGATO_GH_REAL.
	cmd := exec.Command(filepath.Join(wrappers, "gh"), "pr", "list")
	cmd.Env = append(os.Environ(), "LEGATO_GH_REAL="+moved, "LEGATO_SANDBOXED=1")
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "moved pr list token=ghs_read" {
		t.Fatalf("%v %q", err, out)
	}
}

// ghWrapperFixture is a real gh that records each call with the token it
// got, a legato whose gh-token answers as given, and the wrapper.
func ghWrapperFixture(t *testing.T, ghToken string) (wrapper, calls, asked string) {
	t.Helper()
	dir := t.TempDir()
	calls, asked = filepath.Join(dir, "calls"), filepath.Join(dir, "asked")
	realGH := filepath.Join(dir, "gh-real")
	_ = os.WriteFile(realGH, []byte("#!/bin/sh\necho \"$* token=$GH_TOKEN\" >> "+calls+"\n"), 0o755)
	legato := filepath.Join(dir, "legato")
	_ = os.WriteFile(legato, []byte("#!/bin/sh\necho asked >> "+asked+"\n"+ghToken+"\n"), 0o755)
	wrappers := filepath.Join(dir, "bin")
	t.Setenv("PATH", filepath.Dir(realGH)+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := writeGHWrapper(wrappers, legato); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LEGATO_GH_REAL", realGH)
	return filepath.Join(wrappers, "gh"), calls, asked
}

func TestInTheSandboxAPullRequestCommandGetsAWriteTokenThatIsRevokedAfterIt(t *testing.T) {
	wrapper, calls, _ := ghWrapperFixture(t, `echo "ghs_WRITE revoke"`)
	cmd := exec.Command(wrapper, "pr", "edit", "1529", "--body-file", "b.md")
	cmd.Env = append(os.Environ(), "LEGATO_SANDBOXED=1", "GH_TOKEN="+GHSignedOut)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	got, _ := os.ReadFile(calls)
	lines := strings.Split(strings.TrimSpace(string(got)), "\n")
	if len(lines) != 2 || lines[0] != "pr edit 1529 --body-file b.md token=ghs_WRITE" || !strings.Contains(lines[1], "api -X DELETE installation/token token=ghs_WRITE") {
		t.Fatalf("calls = %q", lines)
	}
}

func TestOutsideTheSandboxAPullRequestCommandGetsLegatosWriteToken(t *testing.T) {
	wrapper, calls, _ := ghWrapperFixture(t, `echo "ghs_WRITE revoke"`)
	cmd := exec.Command(wrapper, "pr", "create", "--fill")
	cmd.Env = append(os.Environ(), "LEGATO_SANDBOXED=", "GH_TOKEN="+GHSignedOut)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	got, _ := os.ReadFile(calls)
	lines := strings.Split(strings.TrimSpace(string(got)), "\n")
	if len(lines) != 2 || lines[0] != "pr create --fill token=ghs_WRITE" || !strings.Contains(lines[1], "api -X DELETE installation/token token=ghs_WRITE") {
		t.Fatalf("calls = %q", lines)
	}
}

func TestAfterGHOpensAPullRequestTheWrapperTellsLegato(t *testing.T) {
	dir := t.TempDir()
	calls, told := filepath.Join(dir, "calls"), filepath.Join(dir, "told")
	realGH := filepath.Join(dir, "gh-real")
	// The real gh fails the command whose title is "fails".
	_ = os.WriteFile(realGH, []byte("#!/bin/sh\necho \"$*\" >> "+calls+"\ncase \"$*\" in *fails*) exit 1 ;; esac\n"), 0o755)
	legato := filepath.Join(dir, "legato")
	_ = os.WriteFile(legato, []byte("#!/bin/sh\ncase $2 in gh-token) echo \"ghs_WRITE revoke\" ;; *) echo \"$*\" >> "+told+" ;; esac\n"), 0o755)
	wrappers := filepath.Join(dir, "bin")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := writeGHWrapper(wrappers, legato); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LEGATO_GH_REAL", realGH)
	run := func(args ...string) {
		cmd := exec.Command(filepath.Join(wrappers, "gh"), args...)
		cmd.Env = append(os.Environ(), "LEGATO_SANDBOXED=1", "GH_TOKEN="+GHSignedOut)
		_ = cmd.Run()
	}
	run("pr", "create", "--fill")
	run("pr", "create", "--title", "fails")
	got, _ := os.ReadFile(told)
	if strings.TrimSpace(string(got)) != "credential gh-opened -- pr create --fill" {
		t.Fatalf("told %q", got)
	}
}

// With isolate_login off, a session's gh keeps the person's login for what
// Legato gives no token for.
func TestOutsideTheSandboxWithTheLoginNotIsolatedGHFallsBackToThePersonsOwn(t *testing.T) {
	wrapper, calls, _ := ghWrapperFixture(t, `echo "legato: not listed" >&2; exit 4`)
	cmd := exec.Command(wrapper, "pr", "edit", "3")
	cmd.Env = append(os.Environ(), "LEGATO_SANDBOXED=", "GH_TOKEN=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	if got, _ := os.ReadFile(calls); strings.TrimSpace(string(got)) != "pr edit 3 token=" {
		t.Fatalf("calls = %q", got)
	}
}

func TestInTheSandboxGHSaysWhenItWaitsForThePerson(t *testing.T) {
	wrapper, _, _ := ghWrapperFixture(t, `echo "legato: Legato did not give a token for a/b: waiting for the person (pending ap-123)" >&2; exit 4`)
	cmd := exec.Command(wrapper, "pr", "edit", "3")
	cmd.Env = append(os.Environ(), "LEGATO_SANDBOXED=1", "GH_TOKEN="+GHSignedOut)
	out, _ := cmd.CombinedOutput()
	if !strings.Contains(string(out), "pending ap-123") || !strings.Contains(string(out), "[legato approvals]") {
		t.Fatalf("out = %s", out)
	}
}

func TestInTheSandboxGitHubFetchesOverSSHUseHTTPS(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	env := map[string]string{}
	githubEnv(env, "/bin/legato", "gh", "http://127.0.0.1:7788", "https://github.com")
	for k, v := range sandboxGitFetches(env) {
		env[k] = v
	}
	repo := t.TempDir()
	git := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = []string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1"}
		for k, v := range env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	git("remote", "add", "origin", "placeholder")
	for _, remote := range []string{"git@github.com:cpave3/chimera.git", "ssh://git@github.com/cpave3/chimera.git"} {
		git("remote", "set-url", "origin", remote)
		if got := git("remote", "get-url", "origin"); got != "https://github.com/cpave3/chimera.git" {
			t.Errorf("%s: fetch url = %q", remote, got)
		}
		if got := git("remote", "get-url", "--push", "origin"); got != "http://127.0.0.1:7788/c/gh/git/cpave3/chimera.git" {
			t.Errorf("%s: push url = %q", remote, got)
		}
	}
	if extra := sandboxGitFetches(map[string]string{}); len(extra) != 0 {
		t.Fatalf("without a GitHub credential: %v", extra)
	}
}

func TestInTheSandboxGHPRReadyIsDoneByLegatoWithoutRunningGH(t *testing.T) {
	wrapper, calls, _ := ghWrapperFixture(t, `echo 'done ✓ Pull request a/b#3 is marked as "ready for review"'`)
	cmd := exec.Command(wrapper, "pr", "ready", "3")
	cmd.Env = append(os.Environ(), "LEGATO_SANDBOXED=1", "GH_TOKEN="+GHSignedOut)
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != `✓ Pull request a/b#3 is marked as "ready for review"` {
		t.Fatalf("%v %q", err, out)
	}
	if _, err := os.Stat(calls); err == nil {
		t.Fatal("the real gh was run")
	}
}

// Legato's repository cache clones with a read token the GitHub credential
// makes for that one repository.
func TestTheHostGetsAReadTokenForAListedRepository(t *testing.T) {
	f := newGitHubFixture(t)
	token, url, err := f.channels.GitReadToken(context.Background(), "cpave3/legato")
	if err != nil {
		t.Fatalf("GitReadToken: %v", err)
	}
	if perms := f.github.tokens[string(token)]; perms["contents"] != "read" || len(perms) == 0 {
		t.Fatalf("token permissions = %v, want contents read", perms)
	}
	if url != f.github.srv.URL+"/cpave3/legato.git" {
		t.Fatalf("clone address = %s", url)
	}
	if !f.channels.PushesThroughProxy("cpave3/legato") {
		t.Fatal("sessions' pushes to a listed repository do not go to the proxy")
	}

	if _, _, err := f.channels.GitReadToken(context.Background(), "someone/else"); err == nil || !strings.Contains(err.Error(), "settings.repositories") {
		t.Fatalf("an unlisted repository: error = %v", err)
	}
	if err := f.channels.CanRead("cpave3/legato"); err != nil {
		t.Fatalf("CanRead of a listed repository: %v", err)
	}
	if err := f.channels.CanRead("someone/else"); err == nil || !strings.Contains(err.Error(), "someone/*") {
		t.Fatalf("CanRead of an unlisted repository: %v, want a hint at someone/*", err)
	}
	if f.channels.PushesThroughProxy("someone/else") {
		t.Fatal("an unlisted repository's pushes are said to go to the proxy")
	}
}

func TestTheHostGetsNoReadTokenWithoutAGitHubCredential(t *testing.T) {
	t.Parallel()
	approvals, db, _ := newApprovalFixture(t)
	broker, err := NewCredentialBroker(db, approvals, CredentialBrokerOptions{})
	if err != nil {
		t.Fatal(err)
	}
	channels := NewCredentialChannels(broker, CredentialChannelsOptions{})
	if _, _, err := channels.GitReadToken(context.Background(), "cpave3/legato"); err == nil || !strings.Contains(err.Error(), "github") {
		t.Fatalf("error = %v, want one that names a github credential", err)
	}
}

// The cache clones over git's HTTP protocol with that token.
func TestTheRepositoryCacheClonesWithTheCredential(t *testing.T) {
	f := newGitHubFixture(t)
	work := t.TempDir()
	ghGit(t, work, "init", "-q", "-b", "main")
	ghGit(t, work, "-c", "user.name=a", "-c", "user.email=a@b", "commit", "-q", "--allow-empty", "-m", "first")
	ghGit(t, work, "push", "-q", f.github.bare, "main")

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.github.srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_SSL_CAINFO", ca)
	repos := NewRepositoryService(RepositoryServiceOptions{DataDir: t.TempDir(), MaxAge: time.Minute, Tokens: f.channels,
		Git: gitrepo.Runner{AskPass: exe}, Store: f.store})
	path, err := repos.Ensure(context.Background(), "cpave3/legato")
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if out := ghGit(t, "", "--git-dir", path, "rev-parse", "--verify", "refs/heads/main"); strings.TrimSpace(out) == "" {
		t.Fatal("the cache has no main")
	}
}

// In a sandbox the wrapper is mounted over the real gh's own path. A process
// there that has lost LEGATO_GH_REAL (Go's tests clear the session's
// variables) would have the wrapper run itself forever.
func TestTheWrapperNeverRunsItself(t *testing.T) {
	bin := t.TempDir()
	realPath := filepath.Join(bin, "gh")
	_ = os.WriteFile(realPath, []byte("#!/bin/sh\necho real\n"), 0o755)
	legato := filepath.Join(t.TempDir(), "legato")
	_ = os.WriteFile(legato, []byte("#!/bin/sh\nexit 1\n"), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	wrappers := filepath.Join(t.TempDir(), "bin")
	if err := writeGHWrapper(wrappers, legato); err != nil {
		t.Fatal(err)
	}
	// As the sandbox's mount does: the wrapper where the real gh was.
	script, _ := os.ReadFile(filepath.Join(wrappers, "gh"))
	_ = os.WriteFile(realPath, script, 0o755)

	for _, env := range [][]string{{"LEGATO_SANDBOXED=", "LEGATO_GH_REAL="}, {"LEGATO_SANDBOXED=1", "LEGATO_GH_REAL="}} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		cmd := exec.CommandContext(ctx, realPath, "auth", "token")
		cmd.Env = append(os.Environ(), env...)
		out, err := cmd.CombinedOutput()
		looped := errors.Is(ctx.Err(), context.DeadlineExceeded)
		cancel()
		if looped {
			t.Fatalf("%v: the wrapper ran itself until killed", env)
		}
		if err == nil || !strings.Contains(string(out), "LEGATO_GH_REAL") {
			t.Errorf("%v: err %v, out %q; want a failure that says the real gh is missing", env, err, out)
		}
	}
}

// ghToken asks the fixture's proxy for a gh token, as the gh wrapper does.
func (f githubFixture) ghToken(t *testing.T, operation string) (int, map[string]string) {
	t.Helper()
	req, _ := http.NewRequest("POST", f.proxy.URL+"/c/gh/token", strings.NewReader(`{"repo":"cpave3/legato","operation":"`+operation+`"}`))
	req.Header.Set("Authorization", "Bearer "+f.env["LEGATO_GITHUB_TOKEN"])
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body map[string]string
	_ = json.NewDecoder(resp.Body).Decode(&body)
	return resp.StatusCode, body
}

func TestWorkflowRunsAreReadWithoutAsking(t *testing.T) {
	f := newGitHubFixture(t)
	status, body := f.ghToken(t, "actions.read")
	perms := f.github.tokens[body["token"]]
	if status != 200 || perms["actions"] != "read" {
		t.Fatalf("status %d %v, permissions %v", status, body, perms)
	}
	for name, level := range perms {
		if level == "write" {
			t.Errorf("a read of workflow runs can write %s", name)
		}
	}
	if list, _ := f.approvals.List(context.Background(), store.ApprovalFilter{Status: store.ApprovalPending}); len(list) != 0 {
		t.Fatalf("the person was asked: %+v", list)
	}
}

func TestReRunningOrDispatchingWorkflowsIsAskedOnceASession(t *testing.T) {
	f := newGitHubFixture(t)
	status, body := f.ghToken(t, "actions.write")
	if status != 403 || body["status"] != "pending" {
		t.Fatalf("the first request was not held for the person: %d %v", status, body)
	}
	approval := f.pending(t)
	if approval.Options[0].ID != "session" || !strings.Contains(approval.Summary, "actions.write") {
		t.Fatalf("approval = %+v", approval)
	}
	if _, err := f.approvals.Decide(context.Background(), approval.ID, ApprovalDecision{Decision: ApprovalAllow, Option: "session", By: "web"}); err != nil {
		t.Fatal(err)
	}
	status, body = f.ghToken(t, "actions.write")
	perms := f.github.tokens[body["token"]]
	if status != 200 || perms["actions"] != "write" || perms["contents"] == "write" || perms["pull_requests"] == "write" {
		t.Fatalf("after approval: %d %v, permissions %v", status, body, perms)
	}
	if again, _ := f.ghToken(t, "actions.write"); again != 200 {
		t.Fatalf("a second command was held: %d", again)
	}
}
