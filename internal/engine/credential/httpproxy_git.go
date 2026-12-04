package credential

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// GitBackend is what the proxy asks of Legato for pushes.
type GitBackend interface {
	// DefaultBranch is a repository's default branch ("main").
	DefaultBranch(ctx context.Context, credential, repo string) (string, error)
	// AuthorizePush decides every ref update of a push together: a push is
	// all or nothing, so nothing is spent unless every update is allowed.
	// A use that needs the person is pending at once; git cannot wait.
	AuthorizePush(ctx context.Context, execution Execution, credential, repo string, uses []Classified) ([]Decision, error)
	// PushToken makes a write token for one repository and a push's
	// operation (git.push, or git.push-workflows for a push that changes
	// workflows), and revokes it.
	PushToken(ctx context.Context, execution Execution, credential, repo, operation string) ([]byte, func(), error)
}

// GitPushInspector is a GitBackend that reads what a push changes before
// it is decided: a ref whose new commits change a workflow file is pushed
// as git.push-workflows, and with a token for that.
type GitPushInspector interface {
	// InspectsPushes reports whether pushes with a credential are read,
	// and the folder a push is kept in while it is read ("" for the
	// system's temporary directory).
	InspectsPushes(ctx context.Context, credential string) (spoolDir string, ok bool)
	// WorkflowChanges says, by ref, which files under WorkflowsDir each
	// ref's new commits change. open gives the push's pack, afresh at each
	// call. An error leaves the push as it would be unread.
	WorkflowChanges(ctx context.Context, credential, repo string, updates []RefUpdate, open func() (io.ReadCloser, error)) (map[string][]string, error)
}

// GitPushListener is told of each push the proxy passed to the git host
// and the host accepted (a 200 answer), with the refs it carried, so Legato
// can fetch them into its own copy of the repository. A backend need not
// listen.
type GitPushListener interface {
	Pushed(ctx context.Context, execution Execution, credential, repo string, refs []string)
}

// pushTokenLife is how long a write token made for a push's advertisement
// waits for the push itself.
const pushTokenLife = 2 * time.Minute

type pushToken struct {
	operation string
	token     []byte
	release   func()
	timer     *time.Timer
}

var repoPart = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// serveGit takes a push for owner/repo: the receive-pack advertisement and
// the push itself. Fetches do not come here (git fetches from GitHub with a
// read token); anything else is refused.
func (p *HTTPProxy) serveGit(w http.ResponseWriter, r *http.Request, c ProxyCredential, rest string) {
	ctx := r.Context()
	gb, ok := p.Backend.(GitBackend)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "pushes are not served here"})
		return
	}
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) != 3 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "want /git/<owner>/<repo>.git/…"})
		return
	}
	owner, name, tail := parts[0], strings.TrimSuffix(parts[1], ".git"), parts[2]
	if !repoPart.MatchString(owner) || !repoPart.MatchString(name) || owner == "." || owner == ".." || name == "." || name == ".." {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "not a repository name"})
		return
	}
	repo := owner + "/" + name
	push := r.Method == http.MethodPost && tail == "git-receive-pack"
	advertise := r.Method == http.MethodGet && tail == "info/refs" && r.URL.Query().Get("service") == "git-receive-pack"
	if !push && !advertise {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "only pushes go through Legato; fetch from GitHub"})
		return
	}

	_, placeholder, hasAuth := r.BasicAuth()
	owner2, execution, found, err := p.Backend.ResolvePlaceholder(ctx, placeholder)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Legato could not check the key: " + err.Error()})
		return
	}
	if !hasAuth || !found || owner2 != c.Name {
		w.Header().Set("WWW-Authenticate", `Basic realm="Legato"`)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "this push carries no key Legato gave this agent for " + c.Name})
		return
	}
	key := execution.ExecutionID + "\x00" + repo

	if advertise {
		token, err := p.pushTokenFor(ctx, gb, execution, c.Name, repo, OperationGitPush, key, true)
		if err != nil {
			log.Printf("credentials: proxy %s: a write token for %s: %v", c.Name, repo, err)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "Legato could not get a token to push to " + repo})
			return
		}
		p.forwardGit(w, r, c, repo, tail, nil, token)
		return
	}

	pushed, head, err := ReadReceivePack(r.Body, r.Header.Get("Content-Encoding"))
	if err != nil {
		p.dropPushToken(key)
		_, _ = io.Copy(io.Discard, r.Body)
		log.Printf("credentials: proxy %s: reading a push (encoding %q, length %d): %v", c.Name, r.Header.Get("Content-Encoding"), r.ContentLength, err)
		http.Error(w, "Legato: "+err.Error(), http.StatusBadRequest)
		return
	}
	body := io.MultiReader(bytes.NewReader(head), r.Body)
	var workflows map[string][]string
	inspector, inspects := p.Backend.(GitPushInspector)
	spoolDir := ""
	if inspects {
		spoolDir, inspects = inspector.InspectsPushes(ctx, c.Name)
	}
	if inspects {
		spool, err := spoolPush(spoolDir, body)
		if err != nil {
			p.dropPushToken(key)
			_, _ = io.Copy(io.Discard, r.Body)
			log.Printf("credentials: proxy %s: keeping a push to %s: %v", c.Name, repo, err)
			http.Error(w, "Legato could not read this push", http.StatusInternalServerError)
			return
		}
		defer spool.Close()
		workflows = p.inspectPush(ctx, inspector, c.Name, repo, pushed, spool, r.Header.Get("Content-Encoding"))
		if _, err := spool.Seek(0, io.SeekStart); err != nil {
			p.dropPushToken(key)
			http.Error(w, "Legato could not read this push", http.StatusInternalServerError)
			return
		}
		body = spool
	}
	// Without the default branch a push to it would be classified as an
	// ordinary git.push, so the push is refused rather than guessed at.
	defaultBranch, err := gb.DefaultBranch(ctx, c.Name, repo)
	if err != nil {
		p.dropPushToken(key)
		_, _ = io.Copy(io.Discard, r.Body)
		log.Printf("credentials: proxy %s: the default branch of %s: %v", c.Name, repo, err)
		http.Error(w, "Legato could not read the default branch of "+repo+", so it cannot check this push; push again", http.StatusBadGateway)
		return
	}
	reasons := map[string]string{}
	var messages []string
	var uses []Classified
	var useRefs []string
	pushOperation := OperationGitPush
	for _, cmd := range pushed.Commands {
		use, err := ClassifyRefUpdate(repo, defaultBranch, cmd)
		if err != nil {
			reasons[cmd.Ref] = "not a branch or tag"
			messages = append(messages, "Legato: "+err.Error()+"; only branches can be pushed.")
			continue
		}
		if files := workflows[cmd.Ref]; len(files) > 0 && use.Operation == OperationGitPush {
			use.Operation = OperationGitPushWorkflows
			use.Detail = "changes " + strings.Join(files, ", ")
		}
		if use.Operation == OperationGitPushWorkflows {
			pushOperation = OperationGitPushWorkflows
		}
		uses = append(uses, use)
		useRefs = append(useRefs, cmd.Ref)
	}
	if len(reasons) == 0 {
		decisions, err := gb.AuthorizePush(ctx, execution, c.Name, repo, uses)
		if err != nil {
			p.dropPushToken(key)
			_, _ = io.Copy(io.Discard, r.Body)
			http.Error(w, "Legato could not check this push: "+err.Error(), http.StatusInternalServerError)
			return
		}
		for i, d := range decisions {
			if d.Allowed {
				continue
			}
			ref, use := useRefs[i], uses[i]
			if d.Pending {
				reasons[ref] = "pending " + d.ApprovalID
				messages = append(messages,
					fmt.Sprintf("Legato: %s waits for the operator (pending %s).", ref, d.ApprovalID),
					"Legato: push again after the [legato approvals] message that tells you they allowed it.")
				continue
			}
			reasons[ref] = "not allowed"
			if use.Operation == OperationGitPushWorkflows {
				messages = append(messages, fmt.Sprintf("Legato: %s %s, which needs %s: %s.", ref, use.Detail, use.Operation, firstOr(d.Reason, "not allowed")))
			} else {
				messages = append(messages, fmt.Sprintf("Legato: %s is outside your grant (%s).", ref, firstOr(d.Reason, use.Operation+" on "+use.Resource)))
			}
			if use.Operation == OperationGitPush || (use.Operation == OperationGitPushWorkflows && !d.Final) {
				messages = append(messages, fmt.Sprintf("Legato: to push it, ask with request_access (credential %s, operation %s, resource %s), then push again.", c.Name, use.Operation, use.Resource))
			}
		}
	}
	if len(reasons) > 0 {
		p.dropPushToken(key)
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/x-git-receive-pack-result")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(RefusePush(pushed, reasons, messages))
		return
	}

	token, err := p.pushTokenFor(ctx, gb, execution, c.Name, repo, pushOperation, key, false)
	if err != nil {
		_, _ = io.Copy(io.Discard, r.Body)
		log.Printf("credentials: proxy %s: a %s token for %s: %v", c.Name, pushOperation, repo, err)
		http.Error(w, "Legato could not get a token to push to "+repo, http.StatusBadGateway)
		return
	}
	defer p.dropPushToken(key)
	status := p.forwardGit(w, r, c, repo, tail, body, token)
	if listener, ok := p.Backend.(GitPushListener); ok && status == http.StatusOK {
		refs := make([]string, 0, len(pushed.Commands))
		for _, cmd := range pushed.Commands {
			refs = append(refs, cmd.Ref)
		}
		listener.Pushed(context.WithoutCancel(ctx), execution, c.Name, repo, refs)
	}
}

// pushTokenFor makes a write token for a push's operation, or takes the
// one made for its advertisement when that was made for the same
// operation; one made for another is revoked. keep holds it for the push
// that follows.
func (p *HTTPProxy) pushTokenFor(ctx context.Context, gb GitBackend, execution Execution, credential, repo, operation, key string, keep bool) ([]byte, error) {
	p.mu.Lock()
	held, ok := p.pushes[key]
	p.mu.Unlock()
	if ok && held.operation == operation {
		return held.token, nil
	}
	if ok {
		p.dropPushToken(key)
	}
	token, release, err := gb.PushToken(ctx, execution, credential, repo, operation)
	if err != nil {
		return nil, err
	}
	held = &pushToken{operation: operation, token: token, release: release}
	held.timer = time.AfterFunc(pushTokenLife, func() { p.dropPushToken(key) })
	p.mu.Lock()
	if p.pushes == nil {
		p.pushes = map[string]*pushToken{}
	}
	if old, ok := p.pushes[key]; ok && old.operation == operation { // another request made one meanwhile
		p.mu.Unlock()
		held.timer.Stop()
		if release != nil {
			release()
		}
		return old.token, nil
	}
	p.pushes[key] = held
	p.mu.Unlock()
	return token, nil
}

// spoolPush keeps a push's body in a file, so Legato can read its pack and
// then pass the same bytes on. The file is gone once closed.
func spoolPush(dir string, body io.Reader) (*spooled, error) {
	f, err := os.CreateTemp(dir, "legato-push-*")
	if err != nil {
		return nil, err
	}
	if _, err := io.Copy(f, body); err != nil {
		f.Close()
		os.Remove(f.Name())
		return nil, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		f.Close()
		os.Remove(f.Name())
		return nil, err
	}
	return &spooled{File: f}, nil
}

// spooled is a push kept in a file, removed when closed.
type spooled struct{ *os.File }

func (s *spooled) Close() error {
	err := s.File.Close()
	_ = os.Remove(s.File.Name())
	return err
}

// inspectPush asks the backend which workflow files each ref of a push
// changes. Nil when it cannot tell: the push then goes as git.push, with a
// token GitHub refuses workflow changes from.
func (p *HTTPProxy) inspectPush(ctx context.Context, inspector GitPushInspector, credential, repo string, push ReceivePack, spool *spooled, encoding string) map[string][]string {
	open := func() (io.ReadCloser, error) {
		f, err := os.Open(spool.Name())
		if err != nil {
			return nil, err
		}
		pack, err := PackOf(f, encoding)
		if err != nil {
			f.Close()
			return nil, err
		}
		return struct {
			io.Reader
			io.Closer
		}{pack, f}, nil
	}
	changes, err := inspector.WorkflowChanges(ctx, credential, repo, push.Commands, open)
	if err != nil {
		log.Printf("credentials: proxy %s: what a push to %s changes: %v; it goes as an ordinary push", credential, repo, err)
		return nil
	}
	return changes
}

// dropPushToken revokes a push's write token.
func (p *HTTPProxy) dropPushToken(key string) {
	p.mu.Lock()
	held, ok := p.pushes[key]
	delete(p.pushes, key)
	p.mu.Unlock()
	if !ok {
		return
	}
	held.timer.Stop()
	if held.release != nil {
		held.release()
	}
}

// forwardGit sends a push request to the git host with the write token and
// streams the answer back, without the token. It returns the host's status,
// 0 when it was not reached.
func (p *HTTPProxy) forwardGit(w http.ResponseWriter, r *http.Request, c ProxyCredential, repo, tail string, body io.Reader, token []byte) int {
	target := *c.Git
	target.Path = strings.TrimSuffix(c.Git.Path, "/") + "/" + repo + ".git/" + tail
	target.RawQuery = r.URL.RawQuery
	out, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return 0
	}
	if body != nil && r.ContentLength > 0 {
		out.ContentLength = r.ContentLength // the same bytes as they came
	}
	for _, h := range []string{"Content-Type", "Content-Encoding", "Accept", "Accept-Encoding", "Git-Protocol", "User-Agent"} {
		if v := r.Header.Get(h); v != "" {
			out.Header.Set(h, v)
		}
	}
	out.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:"+string(token))))
	transport := p.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	resp, err := transport.RoundTrip(out)
	if err != nil {
		log.Printf("credentials: proxy %s: %v", c.Name, err)
		http.Error(w, "the git host of "+c.Name+" could not be reached", http.StatusBadGateway)
		return 0
	}
	defer resp.Body.Close()
	tokenText := string(token)
	for header, values := range resp.Header {
		if isHop(header) || strings.EqualFold(header, "WWW-Authenticate") {
			continue
		}
		for _, v := range values {
			if !strings.Contains(v, tokenText) {
				w.Header().Add(header, v)
			}
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = copyFlushing(w, resp.Body)
	return resp.StatusCode
}

// serveToken gives the git and gh helpers a token for one repository, after
// the broker allows its operation: a read, pr.write for gh's pull request
// commands, issue.write for its issue commands, or actions.read and
// actions.write for its Actions commands. Pushes never come this way.
func (p *HTTPProxy) serveToken(w http.ResponseWriter, r *http.Request, c ProxyCredential) {
	ctx := r.Context()
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST {repo, operation}"})
		return
	}
	execution, ok := p.agentKey(w, r, c)
	if !ok {
		return
	}
	var in struct {
		Repo      string `json:"repo"`
		Operation string `json:"operation"`
		// Branch is the branch a pull request is opened from, for
		// pr.create-draft and pr.create.
		Branch string `json:"branch"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "want {repo, operation}"})
		return
	}
	if !validRepo(in.Repo) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "repo: want owner/name"})
		return
	}
	resource := "github:" + in.Repo
	switch in.Operation {
	case OperationGitRead, "api.read", OperationPRWrite, OperationIssueWrite, OperationActionsRead, OperationActionsWrite:
	case OperationPRCreateDraft, OperationPRCreate:
		if !validBranchName(in.Branch) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "branch: a pull request token names the branch it is opened from"})
			return
		}
		resource += "@refs/heads/" + in.Branch
	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "only read, pull request, issue and Actions tokens are given out; pushes go through Legato's proxy"})
		return
	}
	use := ProxyUse{Execution: execution, Credential: c.Name, Method: "TOKEN", Path: in.Repo,
		Classified: Classified{Operation: in.Operation, Resource: resource, Amounts: map[string]int64{"requests": 1}}}
	if !p.allowed(w, r, use) {
		return
	}
	token, _, err := p.Backend.Key(ctx, use)
	if err != nil {
		log.Printf("credentials: proxy %s: a %s token for %s: %v", c.Name, in.Operation, in.Repo, err)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "Legato could not get a token for " + in.Repo})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"token": string(token)})
}

// servePROpened is told by Legato's gh wrapper of the branch gh pr create
// opened a pull request from, and passes it to the BranchListener. It asks
// nothing of the broker: it gives out no token and only names a branch on
// the session's own task, whose pull request Legato then reads from GitHub.
func (p *HTTPProxy) servePROpened(w http.ResponseWriter, r *http.Request, c ProxyCredential) {
	ctx := r.Context()
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "POST {repo, branch}"})
		return
	}
	placeholder := c.placeholderIn(r)
	owner, execution, found, err := p.Backend.ResolvePlaceholder(ctx, placeholder)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Legato could not check the key: " + err.Error()})
		return
	}
	if placeholder == "" || !found || owner != c.Name {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "this request carries no key Legato gave this agent for " + c.Name})
		return
	}
	var in struct {
		Repo   string `json:"repo"`
		Branch string `json:"branch"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "want {repo, branch}"})
		return
	}
	repoOwner, repoName, ok := strings.Cut(in.Repo, "/")
	if !ok || !repoPart.MatchString(repoOwner) || !repoPart.MatchString(repoName) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "repo: want owner/name"})
		return
	}
	if !validBranchName(in.Branch) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "branch: not a branch name"})
		return
	}
	if listener, ok := p.Backend.(BranchListener); ok {
		listener.BranchOpened(context.WithoutCancel(ctx), execution, c.Name, in.Repo, in.Branch)
	}
	w.WriteHeader(http.StatusNoContent)
}

// OperationPRReady marks a pull request ready for review, or turns it back
// into a draft. GitHub wants a token that can also write code for it, so
// Legato does it itself and the agent never holds that token.
const OperationPRReady = "pr.ready"

// PRBackend changes a pull request's state with a token only Legato holds.
type PRBackend interface {
	// SetPullRequestReady marks a pull request ready for review (or a draft
	// when undo): the one numbered, or the open one whose head is branch.
	// It returns the pull request's number.
	SetPullRequestReady(ctx context.Context, execution Execution, credential, repo string, number int, branch string, undo bool) (int, error)
}

// servePRReady does gh pr ready for the agent, after the broker allows
// pr.ready on the repository.
func (p *HTTPProxy) servePRReady(w http.ResponseWriter, r *http.Request, c ProxyCredential) {
	ctx := r.Context()
	pb, isPRBackend := p.Backend.(PRBackend)
	if !isPRBackend || r.Method != http.MethodPost {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Legato does not change pull requests for " + c.Name})
		return
	}
	execution, ok := p.agentKey(w, r, c)
	if !ok {
		return
	}
	var in struct {
		Repo   string `json:"repo"`
		Number int    `json:"number"`
		Branch string `json:"branch"`
		Undo   bool   `json:"undo"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&in); err != nil || (in.Number <= 0 && in.Branch == "") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "want {repo, number or branch, undo}"})
		return
	}
	if !validRepo(in.Repo) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "repo: want owner/name"})
		return
	}
	use := ProxyUse{Execution: execution, Credential: c.Name, Method: "READY", Path: in.Repo,
		Classified: Classified{Operation: OperationPRReady, Resource: "github:" + in.Repo, Amounts: map[string]int64{"requests": 1}}}
	if !p.allowed(w, r, use) {
		return
	}
	number, err := pb.SetPullRequestReady(ctx, execution, c.Name, in.Repo, in.Number, in.Branch, in.Undo)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"number": strconv.Itoa(number)})
}

// agentKey is the execution whose key for c the request carries. A request
// with no such key, or one Legato cannot check, is answered here.
func (p *HTTPProxy) agentKey(w http.ResponseWriter, r *http.Request, c ProxyCredential) (Execution, bool) {
	placeholder := c.placeholderIn(r)
	owner, execution, found, err := p.Backend.ResolvePlaceholder(r.Context(), placeholder)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Legato could not check the key: " + err.Error()})
		return Execution{}, false
	}
	if placeholder == "" || !found || owner != c.Name {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "this request carries no key Legato gave this agent for " + c.Name})
		return Execution{}, false
	}
	return execution, true
}

// validRepo reports whether repo is a GitHub owner/name: each part a name
// GitHub allows, and neither . nor .., which name no repository.
func validRepo(repo string) bool {
	owner, name, ok := strings.Cut(repo, "/")
	return ok && repoPart.MatchString(owner) && repoPart.MatchString(name) &&
		owner != "." && owner != ".." && name != "." && name != ".."
}

// allowed asks the broker for a use a helper endpoint makes. A use it
// cannot check or does not allow is answered here: 403 with the reason,
// the operation and resource, and whether the operator was asked.
func (p *HTTPProxy) allowed(w http.ResponseWriter, r *http.Request, use ProxyUse) bool {
	decision, err := p.Backend.Authorize(r.Context(), use)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Legato could not check this use: " + err.Error()})
		return false
	}
	if decision.Allowed {
		return true
	}
	out := map[string]string{"error": firstOr(decision.Reason, "not allowed"), "operation": use.Operation, "resource": use.Resource, "status": "denied"}
	if decision.Pending {
		out["status"] = "pending"
	}
	if decision.ApprovalID != "" {
		out["approval"] = decision.ApprovalID
	}
	writeJSON(w, http.StatusForbidden, out)
	return false
}

// validBranchName reports whether a branch name follows git's rules for a
// branch, as far as a resource needs: nothing a pattern or a ref path could
// hide in.
func validBranchName(name string) bool {
	if name == "" || len(name) > 255 || strings.HasPrefix(name, "-") || strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") ||
		strings.HasSuffix(name, ".") || strings.HasSuffix(name, ".lock") || strings.Contains(name, "..") || strings.Contains(name, "//") ||
		strings.Contains(name, "@{") || strings.HasPrefix(name, "refs/") {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(" ~^:?*[\\", r) {
			return false
		}
	}
	for _, part := range strings.Split(name, "/") {
		if strings.HasPrefix(part, ".") {
			return false
		}
	}
	return true
}
