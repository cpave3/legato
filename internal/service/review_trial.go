package service

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Review steps in pure eval trials (LEG-1088, spec LEG-1055 phase 3). A
// pure trial's review loop reviews its fixture's pull requests, never
// GitHub's: its open step names the loop's repository with a trial
// repository (TrialReviewRepo), which no GitHub account can have, and
// every GitHub seam of the review engine and the run caller is routed by
// the loop's repository (ReviewPassService.github, ReviewRunCaller.github
// and clones). For a trial repository it is the fixture's stand-ins, built
// from the trial's world: the pull requests and their heads, moved by the
// scripted pushes, read from the trial's eval and its world's clone, and
// every write captured on the run's step as a captured effect
// (CaptureWorkflowStepEffect). ReviewPublisher refuses a trial repository
// before it makes any request, so a seam left unrouted fails instead of
// reaching GitHub. See docs/ai/evals.md § Review evals.

// trialReviewOwner opens a trial repository's owner. GitHub's logins are
// letters, digits and hyphens: one with a dot names no account.
const trialReviewOwner = "eval."

// TrialReviewRepo is the repository a pure trial's review loop names in
// place of its fixture's (owner/name): eval.<run>/<name>, where run is the
// run that opens the loop.
func TrialReviewRepo(runID, repo string) string {
	name := repo
	if _, after, ok := strings.Cut(repo, "/"); ok {
		name = after
	}
	return trialReviewOwner + runID + "/" + name
}

// TrialReviewRun is the run of a trial repository (TrialReviewRepo); ok is
// false for any other repository.
func TrialReviewRun(repo string) (runID string, ok bool) {
	rest, found := strings.CutPrefix(strings.TrimSpace(repo), trialReviewOwner)
	if !found {
		return "", false
	}
	runID, _, found = strings.Cut(rest, "/")
	return runID, found && runID != ""
}

// ErrTrialRepo is a GitHub call for a trial repository: a pure trial's
// review loop is never read from or written to GitHub.
var ErrTrialRepo = errors.New("a pure trial's review loop never calls GitHub")

// trialRepoRefused refuses a call to GitHub for a trial repository.
func trialRepoRefused(repo string) error {
	if _, ok := TrialReviewRun(repo); ok {
		return fmt.Errorf("%w: %s is a trial's", ErrTrialRepo, repo)
	}
	return nil
}

// ReviewFixtureGit is the git a review fixture's stand-ins run in the
// trial's world: GitReviewCheckout.
type ReviewFixtureGit interface {
	// ResolveFixtureRef is the commit a fixture's ref is at in the world's
	// clone, as EvalWorlds fetched it (gitrepo.Runner.FetchRefs).
	ResolveFixtureRef(ctx context.Context, dir, ref string) (string, error)
	// Changed is the line ranges of to that changed from from.
	Changed(ctx context.Context, dir, from, to string) (map[string][][2]int, error)
	// CloneLocal makes a clone of src at dest with objects of its own.
	CloneLocal(ctx context.Context, src, dest string) error
}

// ResolveFixtureRef reads where a fixture's ref is in a world's clone: a
// full ref under its own name, a branch as origin's, a tag, or a commit.
func (c GitReviewCheckout) ResolveFixtureRef(ctx context.Context, dir, ref string) (string, error) {
	if ref == "" || strings.HasPrefix(ref, "-") {
		return "", fmt.Errorf("%q is not a ref", ref)
	}
	candidates := []string{ref}
	if !strings.HasPrefix(ref, "refs/") {
		candidates = []string{"refs/remotes/origin/" + ref, "refs/tags/" + ref, ref}
	}
	for _, name := range candidates {
		// codeeval-ignore lost-errors/error-to-success: a name the clone does not have is tried as the next; none at all is the error below
		if out, err := c.git(ctx, dir, "rev-parse", "--verify", "--quiet", "--end-of-options", name+"^{commit}"); err == nil {
			return strings.TrimSpace(out), nil
		}
	}
	return "", fmt.Errorf("the trial's clone has no %s", ref)
}

// CloneLocal clones src to dest with nothing checked out: a reviewer's
// clone of a trial's world. Its objects are its own (hard links where the
// file system allows), never borrowed from src, which its sandbox does not
// show; what src borrows (a job clone's repository cache, which the sandbox
// shows read-only) it borrows too.
func (c GitReviewCheckout) CloneLocal(ctx context.Context, src, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return err
	}
	_, err := c.git(ctx, filepath.Dir(dest), "clone", "--quiet", "--local", "--no-checkout", "--", src, dest)
	return err
}

// trialFixture is a trial's review fixture, as its loop reads it: the
// pull requests, the scripted pushes, and the commit of every ref, in the
// world's clone.
type trialFixture struct {
	runID, repo string
	trial       store.EvalTrial
	fixture     workflowengine.Fixture
	dir         string
	commits     map[string]string
}

// reviewFixtures reads trials' fixtures, keeping each run's once read: a
// fixture never changes while its trial runs. A run's is forgotten when the
// run ends (ReviewRunCaller.RunEnded); a later read reads it again.
type reviewFixtures struct {
	db  *store.Store
	git ReviewFixtureGit
	mu  sync.Mutex
	got map[string]*trialFixture
}

func newReviewFixtures(db *store.Store, git ReviewFixtureGit) *reviewFixtures {
	if git == nil {
		git = GitReviewCheckout{Store: db}
	}
	return &reviewFixtures{db: db, git: git, got: map[string]*trialFixture{}}
}

// of is the fixture of a trial repository's run. The repository must be
// exactly the one its run names its fixture's with (TrialReviewRepo): no
// other name reads a trial's fixture. The refs are resolved outside the
// lock, so one trial's read never waits on another's git.
func (f *reviewFixtures) of(ctx context.Context, repo string) (*trialFixture, error) {
	runID, ok := TrialReviewRun(repo)
	if !ok {
		return nil, fmt.Errorf("%s is no trial's repository", repo)
	}
	f.mu.Lock()
	got, ok := f.got[runID]
	f.mu.Unlock()
	if !ok {
		read, err := f.read(ctx, runID)
		if err != nil {
			return nil, err
		}
		f.mu.Lock()
		if got, ok = f.got[runID]; !ok {
			got = read
			f.got[runID] = got
		}
		f.mu.Unlock()
	}
	if want := TrialReviewRepo(runID, got.fixture.Repo); repo != want {
		return nil, fmt.Errorf("%w: %s is not run %s's; its fixture is reviewed only as %s", errNotTrialRepoName, repo, runID, want)
	}
	return got, nil
}

// errNotTrialRepoName is a trial repository under a name other than the
// one its run reviews its fixture as.
var errNotTrialRepoName = errors.New("not the trial's repository")

// forget drops a run's fixture: its trial has ended.
func (f *reviewFixtures) forget(runID string) {
	f.mu.Lock()
	delete(f.got, runID)
	f.mu.Unlock()
}

// read reads a run's fixture from its trial and its world's clone.
func (f *reviewFixtures) read(ctx context.Context, runID string) (*trialFixture, error) {
	trial, err := trialOfRun(ctx, f.db, runID)
	if err != nil {
		return nil, fmt.Errorf("the trial of run %s: %w", runID, err)
	}
	if trial.Mode != store.TrialPure {
		return nil, fmt.Errorf("run %s is a %s trial's: only a pure trial reviews a fixture", runID, trial.Mode)
	}
	var e workflowengine.Eval
	if err := json.Unmarshal([]byte(trial.EvalJSON), &e); err != nil {
		return nil, fmt.Errorf("trial %s's eval: %w", trial.ID, err)
	}
	c, ok := caseNamed(&e, trial.CaseName)
	if !ok {
		return nil, fmt.Errorf("trial %s's eval has no case %s", trial.ID, trial.CaseName)
	}
	if len(c.Fixture.Pulls) == 0 || trial.WorldDir == "" || c.Fixture.Repo == "" {
		return nil, fmt.Errorf("trial %s's fixture has no pull requests in a repository", trial.ID)
	}
	got := &trialFixture{runID: runID, repo: TrialReviewRepo(runID, c.Fixture.Repo), trial: trial, fixture: c.Fixture, dir: trial.WorldDir, commits: map[string]string{}}
	for _, ref := range c.Fixture.Refs() {
		commit, err := f.git.ResolveFixtureRef(ctx, trial.WorldDir, ref)
		if err != nil {
			return nil, fmt.Errorf("trial %s's fixture: %w", trial.ID, err)
		}
		got.commits[ref] = commit
	}
	return got, nil
}

// pull is the fixture's pull request number.
func (x *trialFixture) pull(number int) (workflowengine.FixturePull, bool) {
	for _, p := range x.fixture.Pulls {
		if p.Number == number {
			return p, true
		}
	}
	return workflowengine.FixturePull{}, false
}

// fixtureBranch is a fixture ref as a pull request's branch: the ref
// itself when it is a branch's name, else one of Legato's.
func fixtureBranch(ref string) string {
	if strings.HasPrefix(ref, "refs/") || isCommitID(ref) || validBranchName(ref) != nil {
		sum := sha256.Sum256([]byte(ref))
		return fmt.Sprintf("legato-eval/%x", sum[:6])
	}
	return ref
}

// validBranchName refuses what git would not take as a branch's name.
func validBranchName(name string) error {
	if name == "" || strings.HasPrefix(name, "-") || strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") ||
		strings.HasSuffix(name, ".lock") || strings.HasSuffix(name, ".") || strings.Contains(name, "..") ||
		strings.Contains(name, "//") || strings.Contains(name, "@{") || strings.ContainsAny(name, " ~^:?*[\\\t\n") {
		return fmt.Errorf("%q is not a branch's name", name)
	}
	return nil
}

// passes are the loop's passes posted so far, by number, with their
// verdicts: what the scripted author has seen.
func (x *trialFixture) passes(ctx context.Context, db *store.Store) (map[int]string, error) {
	loop, err := db.NewestReviewLoopOfRun(ctx, x.runID)
	if err != nil || loop == nil {
		return map[int]string{}, err
	}
	passes, err := db.ListReviewLoopPasses(ctx, loop.ID)
	if err != nil {
		return nil, err
	}
	out := map[int]string{}
	for _, p := range passes {
		if p.State == ReviewPassPosted {
			out[p.Pass] = p.Verdict
		}
	}
	return out, nil
}

// head is a pull request's head now: its head_ref, moved by each scripted
// push of a posted pass, in pass order. A push follows its pass whatever
// the verdict: after a clean pass the confirm finds the head moved and a
// new pass reviews it, as a steward would after a push, so a case whose
// pass 1 approves still tests what its push brings.
func (x *trialFixture) head(p workflowengine.FixturePull, posted map[int]string) string {
	head := x.commits[p.HeadRef]
	for _, push := range x.pushesMade(p, posted) {
		head = x.commits[push.HeadRef]
	}
	return head
}

// base is a pull request's base now: its base_ref, moved by each of those
// pushes that is a rebase (gives a base_ref; LEG-1102).
func (x *trialFixture) base(p workflowengine.FixturePull, posted map[int]string) string {
	base := x.commits[p.BaseRef]
	for _, push := range x.pushesMade(p, posted) {
		if push.BaseRef != "" {
			base = x.commits[push.BaseRef]
		}
	}
	return base
}

// pushesMade are the scripted pushes to p made so far: each after a posted
// pass, whatever its verdict, in pass order.
func (x *trialFixture) pushesMade(p workflowengine.FixturePull, posted map[int]string) []workflowengine.FixturePush {
	pushes := slices.Clone(x.fixture.Pushes)
	slices.SortStableFunc(pushes, func(a, b workflowengine.FixturePush) int { return a.AfterPass - b.AfterPass })
	return slices.DeleteFunc(pushes, func(push workflowengine.FixturePush) bool {
		_, made := posted[push.AfterPass]
		return push.Pull != p.Number || !made
	})
}

// pushLeft says a scripted push for one of pulls, the loop's pull
// requests, follows pass: the author has more to do. A push for a pull
// request the loop does not review moves nothing it reads.
func (x *trialFixture) pushLeft(pass int, pulls []int) bool {
	return slices.ContainsFunc(x.fixture.Pushes, func(p workflowengine.FixturePush) bool {
		return p.AfterPass == pass && slices.Contains(pulls, p.Pull)
	})
}

// fixtureReviewGitHub is a trial's GitHub: its fixture's pull requests,
// read, and every write captured on the step of the loop's run it belongs
// to. It never calls GitHub.
type fixtureReviewGitHub struct {
	db      *store.Store
	git     ReviewFixtureGit
	fixture *trialFixture
}

// refusedReviewGitHub is a trial repository whose fixture cannot be read:
// every call fails with why, and nothing reaches GitHub.
type refusedReviewGitHub struct{ err error }

// trialReviewGitHub is the GitHub of a trial repository: its fixture's, or
// one that refuses every call.
func trialReviewGitHub(ctx context.Context, db *store.Store, fixtures *reviewFixtures, repo string) ReviewTrialGitHub {
	got, err := fixtures.of(ctx, repo)
	if err != nil {
		return refusedReviewGitHub{err: err}
	}
	return fixtureReviewGitHub{db: db, git: fixtures.git, fixture: got}
}

// ReviewTrialGitHub is every GitHub seam a review loop asks of: the
// engine's, the run caller's, and the writes beside them.
type ReviewTrialGitHub interface {
	ReviewGitHub
	ReviewRunGitHub
	ReviewReadyGitHub
	ReviewDraftGitHub
	ReviewBriefGitHub
}

func (g fixtureReviewGitHub) pr(ctx context.Context, p workflowengine.FixturePull) (ReviewGitHubPR, error) {
	posted, err := g.fixture.passes(ctx, g.db)
	if err != nil {
		return ReviewGitHubPR{}, err
	}
	return ReviewGitHubPR{Number: p.Number, Branch: fixtureBranch(p.HeadRef), Base: fixtureBranch(p.BaseRef), BaseSHA: g.fixture.base(p, posted),
		Title: p.Title, Body: p.Body, URL: StandIn(g.fixture.runID, "pulls/"+strconv.Itoa(p.Number)), HeadSHA: g.fixture.head(p, posted),
		Author: "eval-author", AuthorAssociation: "MEMBER", HeadRepo: g.fixture.repo}, nil
}

func (g fixtureReviewGitHub) Installed(context.Context, string) error { return nil }

func (g fixtureReviewGitHub) PullRequests(ctx context.Context, _ string, branches []string) ([]ReviewGitHubPR, error) {
	var out []ReviewGitHubPR
	for _, branch := range branches {
		for _, p := range g.fixture.fixture.Pulls {
			if fixtureBranch(p.HeadRef) == branch {
				pr, err := g.pr(ctx, p)
				if err != nil {
					return nil, err
				}
				out = append(out, pr)
			}
		}
	}
	return out, nil
}

func (g fixtureReviewGitHub) OpenPulls(ctx context.Context, _ string, q PullQuery) ([]ReviewGitHubPR, error) {
	var out []ReviewGitHubPR
	for _, p := range g.fixture.fixture.Pulls {
		if q.Head != "" && fixtureBranch(p.HeadRef) != q.Head || q.Base != "" && fixtureBranch(p.BaseRef) != q.Base {
			continue
		}
		pr, err := g.pr(ctx, p)
		if err != nil {
			return nil, err
		}
		out = append(out, pr)
	}
	return out, nil
}

// PullRequest is a fixture pull request, always open: a trial ends at a
// verdict, never by a merge.
func (g fixtureReviewGitHub) PullRequest(ctx context.Context, _ string, number int) (ReviewGitHubPR, string, error) {
	p, ok := g.fixture.pull(number)
	if !ok {
		return ReviewGitHubPR{}, "", &GitHubError{Status: 404, Message: fmt.Sprintf("the trial's fixture has no pull request #%d", number)}
	}
	pr, err := g.pr(ctx, p)
	return pr, "open", err
}

// PullDiff is the pull request's diff at its head, against its base, read
// in the world's clone.
func (g fixtureReviewGitHub) PullDiff(ctx context.Context, repo string, number int) (map[string][][2]int, error) {
	pr, _, err := g.PullRequest(ctx, repo, number)
	if err != nil {
		return nil, err
	}
	return g.git.Changed(ctx, g.fixture.dir, pr.BaseSHA, pr.HeadSHA)
}

// PostReview refuses: a trial's reviews go through its loop's Publisher,
// which is capture in a trial (captureReviewPublisher).
func (g fixtureReviewGitHub) PostReview(context.Context, ReviewPost) (PostedReview, error) {
	return PostedReview{}, fmt.Errorf("%w: a trial's reviews are captured by the capture publisher", ErrTrialRepo)
}

func (g fixtureReviewGitHub) FindReview(context.Context, ReviewPost) (PostedReview, bool, error) {
	return PostedReview{}, false, nil
}

func (g fixtureReviewGitHub) PostIssueComment(ctx context.Context, who GitHubIdentity, repo string, number int, body string, marker CommentMarker) (int64, error) {
	key := marker.Kind + ":" + marker.Key
	err := g.capture(ctx, ReviewEffectComment+":"+key, number, map[string]any{"as": identityName(who), "pr": number, "body": body, "marker": key})
	return standInID(g.fixture.runID, "comment", key), err
}

func (g fixtureReviewGitHub) UpdateIssueComment(ctx context.Context, who GitHubIdentity, _ string, commentID int64, body string, marker CommentMarker) error {
	key := marker.Kind + ":" + marker.Key
	return g.capture(ctx, ReviewEffectCommentUpdate+":"+key, 0, map[string]any{"as": identityName(who), "comment_id": commentID, "body": body, "marker": key})
}

// PollComments are the fixture's comments on the pull request, never
// changed by the loop: what the reviewer wrote is captured, not posted.
func (g fixtureReviewGitHub) PollComments(_ context.Context, _ string, number int, _ PollPages) (CommentPoll, error) {
	p, ok := g.fixture.pull(number)
	if !ok {
		return CommentPoll{}, nil
	}
	poll := CommentPoll{Comments: []PRComment{}}
	for i, c := range p.Comments {
		kind, line := "issue", 0
		if c.Path != "" {
			kind, line = "inline", c.Line
		}
		id := standInID(g.fixture.runID, "fixture-comment", fmt.Sprintf("%d/%d", number, i))
		poll.Comments = append(poll.Comments, PRComment{Kind: kind, ID: id, ThreadRoot: id, Author: c.Author, Association: c.Association,
			Body: c.Body, Path: c.Path, Line: line})
	}
	return poll, nil
}

func (g fixtureReviewGitHub) Reply(ctx context.Context, who GitHubIdentity, _ string, number int, commentID int64, body string, marker CommentMarker) error {
	key := marker.Kind + ":" + marker.Key
	return g.capture(ctx, ReviewEffectReply+":"+key, number, map[string]any{"as": identityName(who), "pr": number, "comment_id": commentID, "body": body, "marker": key})
}

func (g fixtureReviewGitHub) ResolveThread(ctx context.Context, _ string, number int, commentID int64) error {
	return g.capture(ctx, ReviewEffectResolve+":"+strconv.FormatInt(commentID, 10), number, map[string]any{"pr": number, "comment_id": commentID})
}

// Checks are the fixture's checks of the pull request whose head is head;
// none on a base.
func (g fixtureReviewGitHub) Checks(ctx context.Context, _, _, head string, _ []string) ([]CheckResult, error) {
	posted, err := g.fixture.passes(ctx, g.db)
	if err != nil {
		return nil, err
	}
	out := []CheckResult{}
	for _, p := range g.fixture.fixture.Pulls {
		if g.fixture.head(p, posted) != head {
			continue
		}
		for _, c := range p.Checks {
			out = append(out, CheckResult{Name: c.Name, State: "completed", Conclusion: c.Conclusion})
		}
	}
	return out, nil
}

// MarkReady is captured; a fixture pull request is never a draft.
func (g fixtureReviewGitHub) MarkReady(ctx context.Context, _ string, number int) (bool, error) {
	return false, g.capture(ctx, ReviewEffectReady+":"+strconv.Itoa(number), number, map[string]any{"pr": number})
}

// MarkDraft is captured; the pull request stays as the fixture has it.
func (g fixtureReviewGitHub) MarkDraft(ctx context.Context, _ string, number int) (bool, error) {
	return false, g.capture(ctx, ReviewEffectDraft+":"+strconv.Itoa(number), number, map[string]any{"pr": number})
}

func (g fixtureReviewGitHub) capture(ctx context.Context, effect string, number int, payload map[string]any) error {
	return captureReviewEffect(ctx, g.db, g.fixture.runID, effect, g.fixture.repo, number, payload)
}

// The effects a trial's review loop captures, each followed by ":" and
// what makes it one of its kind on its step (the pull request, a marker).
const (
	ReviewEffectReview        = "github.pr.review"
	ReviewEffectReply         = "github.pr.reply"
	ReviewEffectResolve       = "github.pr.resolve_thread"
	ReviewEffectComment       = "github.pr.comment"
	ReviewEffectCommentUpdate = "github.pr.comment_update"
	ReviewEffectReady         = "github.pr.mark_ready"
	ReviewEffectDraft         = "github.pr.mark_draft"
)

// captureReviewEffect records what a review loop of run would have sent
// to GitHub, on the run's newest review step: the pass step that waits
// for the loop, else the newest review step that ran.
func captureReviewEffect(ctx context.Context, db *store.Store, runID, effect, repo string, number int, payload map[string]any) error {
	path, attempt, err := reviewEffectStep(ctx, db, runID)
	if err != nil {
		return err
	}
	return captureReviewEffectAt(ctx, db, runID, path, attempt, effect, repo, number, "", payload)
}

// captureReviewEffectAt records a captured write on a run's step, with its
// key (a review's marker).
func captureReviewEffectAt(ctx context.Context, db *store.Store, runID, path, attempt, effect, repo string, number int, key string, payload map[string]any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	target := repo
	if number > 0 {
		target += "#" + strconv.Itoa(number)
	}
	return db.CaptureWorkflowStepEffect(ctx, store.WorkflowStepEffect{RunID: runID, Path: path, Effect: effect, AttemptID: attempt,
		Provider: "github", Target: target, Key: key, Payload: string(data)})
}

// reviewEffectSteps are the review loop steps a captured write belongs to,
// the first named first when several wait.
var reviewEffectSteps = []string{ReviewPassStepType, ReviewConfirmStepType, ReviewReadyStepType, ReviewWaitStepType, ReviewBriefStepType, ReviewCloseStepType, ReviewOpenStepType}

// reviewEffectStep is the step of run a captured write is recorded on: a
// waiting review step (a pass before a confirm), else the newest review
// step started.
func reviewEffectStep(ctx context.Context, db *store.Store, runID string) (path, attempt string, err error) {
	view, err := db.GetWorkflowRun(ctx, runID)
	if err != nil {
		return "", "", err
	}
	best, bestRank := -1, len(reviewEffectSteps)
	newest := -1
	for i, step := range view.Steps {
		rank := slices.Index(reviewEffectSteps, step.ExecutorType)
		if rank < 0 || step.LatestAttempt == 0 {
			continue
		}
		newest = i
		if step.Status == WorkflowStepWaiting && rank < bestRank {
			best, bestRank = i, rank
		}
	}
	if best < 0 {
		best = newest
	}
	if best < 0 {
		return "", "", fmt.Errorf("run %s has no review step to record a captured write on", runID)
	}
	step := view.Steps[best]
	for _, a := range view.Attempts {
		if a.Path == step.Path && a.AttemptNumber == step.LatestAttempt {
			attempt = a.ID
		}
	}
	return step.Path, attempt, nil
}

// standInID is a stand-in for an ID GitHub would have given: stable for
// what it stands for, positive.
func standInID(parts ...string) int64 {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return int64(binary.BigEndian.Uint64(sum[:8]) >> 2)
}

func (r refusedReviewGitHub) Installed(context.Context, string) error { return r.err }
func (r refusedReviewGitHub) PullRequests(context.Context, string, []string) ([]ReviewGitHubPR, error) {
	return nil, r.err
}
func (r refusedReviewGitHub) OpenPulls(context.Context, string, PullQuery) ([]ReviewGitHubPR, error) {
	return nil, r.err
}
func (r refusedReviewGitHub) PullRequest(context.Context, string, int) (ReviewGitHubPR, string, error) {
	return ReviewGitHubPR{}, "", r.err
}
func (r refusedReviewGitHub) PullDiff(context.Context, string, int) (map[string][][2]int, error) {
	return nil, r.err
}
func (r refusedReviewGitHub) PostReview(context.Context, ReviewPost) (PostedReview, error) {
	return PostedReview{}, r.err
}
func (r refusedReviewGitHub) FindReview(context.Context, ReviewPost) (PostedReview, bool, error) {
	return PostedReview{}, false, r.err
}
func (r refusedReviewGitHub) PostIssueComment(context.Context, GitHubIdentity, string, int, string, CommentMarker) (int64, error) {
	return 0, r.err
}
func (r refusedReviewGitHub) UpdateIssueComment(context.Context, GitHubIdentity, string, int64, string, CommentMarker) error {
	return r.err
}
func (r refusedReviewGitHub) PollComments(context.Context, string, int, PollPages) (CommentPoll, error) {
	return CommentPoll{}, r.err
}
func (r refusedReviewGitHub) Reply(context.Context, GitHubIdentity, string, int, int64, string, CommentMarker) error {
	return r.err
}
func (r refusedReviewGitHub) ResolveThread(context.Context, string, int, int64) error { return r.err }
func (r refusedReviewGitHub) Checks(context.Context, string, string, string, []string) ([]CheckResult, error) {
	return nil, r.err
}
func (r refusedReviewGitHub) MarkReady(context.Context, string, int) (bool, error) {
	return false, r.err
}
func (r refusedReviewGitHub) MarkDraft(context.Context, string, int) (bool, error) {
	return false, r.err
}

// identityName names who a write is made as.
func identityName(who GitHubIdentity) string {
	if who == AsAuthor {
		return "author"
	}
	return "reviewer"
}

// trialReviewClones are a pure trial's review clones: the reviewer's is a
// local clone of the trial's world (every ref of the fixture is there),
// beside the world's scratch folder, which the loop's end and the world's
// teardown remove; resetting it is the run's own Reset, a local git.
// Nothing is fetched.
type trialReviewClones struct {
	fixture *trialFixture
	err     error
	git     ReviewFixtureGit
	reset   ReviewRunClones
	scratch string
}

// trialReviewDir is where a trial's reviewer clone for an attempt is made:
// <eval-scratch>/<trial>-review-<attempt>, a folder of eval-scratch itself,
// which is what the sandbox admits as a working directory there
// (workflowScratchDir).
func trialReviewDir(scratch, trial, attempt string) string {
	return filepath.Join(scratch, trial+trialReviewInfix+attempt)
}

// trialReviewInfix joins a trial's ID and an attempt's in the name of its
// reviewer's clone.
const trialReviewInfix = "-review-"

func (t trialReviewClones) PullHead(context.Context, string, int) error { return t.err }

func (t trialReviewClones) JobClone(ctx context.Context, req JobCloneRequest) (store.JobClone, error) {
	if t.err != nil {
		return store.JobClone{}, t.err
	}
	if t.scratch == "" {
		return store.JobClone{}, errors.New("this Legato has no folder for a trial's reviewer clone")
	}
	if !scratchName.MatchString(req.ExecutionID) {
		return store.JobClone{}, fmt.Errorf("%q is not an attempt", req.ExecutionID)
	}
	dest := trialReviewDir(t.scratch, t.fixture.trial.ID, req.ExecutionID)
	if err := os.RemoveAll(dest); err != nil {
		return store.JobClone{}, err
	}
	if err := t.git.CloneLocal(ctx, t.fixture.dir, dest); err != nil {
		return store.JobClone{}, fmt.Errorf("cloning the trial's world for its reviewer: %w", err)
	}
	branch := req.FreshBranch
	if branch == "" {
		branch = req.Branch
	}
	return store.JobClone{ExecutionID: req.ExecutionID, TaskID: req.TaskID, Repo: req.Repo, Ref: req.Ref, Branch: branch, Path: dest}, nil
}

// RemoveJobClone has nothing to remove: a trial's reviewer clone has no
// job clone row (removeTrialClone removes its folder).
func (t trialReviewClones) RemoveJobClone(context.Context, int64) error { return nil }

func (t trialReviewClones) Reset(ctx context.Context, dir, branch, sha string) error {
	if t.err != nil {
		return t.err
	}
	return t.reset.Reset(ctx, dir, branch, sha)
}

// removeTrialClone removes a trial's reviewer clone, only from under the
// trial's scratch folder.
func removeTrialClone(scratch, dir string) error {
	if scratch == "" || dir == "" || !insideFolder(scratch, dir) || filepath.Clean(scratch) == filepath.Clean(dir) {
		return nil
	}
	return os.RemoveAll(dir)
}

// trialAuthorDone is AuthorDone for a pure trial's loop, whose author is
// the fixture's scripted pushes: done once a push moved a head past the
// last pass's pins, with no quiet time (a script pushes once). A pass with
// blocking findings that no push follows ends the loop stuck: the trial
// ends at that pass's verdict.
func (c *ReviewRunCaller) trialAuthorDone(ctx context.Context, l ReviewLoop, run *reviewRun) bool {
	fixture, err := c.engine.fixtures.of(ctx, l.Repo)
	if err != nil {
		return false
	}
	loop, err := c.engine.db.GetHandoffReview(ctx, l.TaskID)
	if err != nil || loop == nil {
		return false
	}
	if loop.Pass == 0 {
		return true // nothing reviewed yet: pass 1 reviews the fixture's heads
	}
	if c.consumedPass(ctx, run.RunID, run.loopID(ctx, c.engine.db, l.TaskID)) < loop.Pass {
		// The script pushes at once, so the run reads each pass before
		// the next starts: its pass step reports this one first.
		return false
	}
	if pass, err := c.engine.db.GetHandoffReviewPass(ctx, l.TaskID, loop.Pass); err == nil && pass != nil &&
		pass.State == ReviewPassPosted && pass.Verdict == VerdictChanges && !fixture.pushLeft(loop.Pass, run.numbers()) {
		c.finish(ctx, l.TaskID, ReviewOutcomeStuck)
		return false
	}
	open, err := c.openRunPRs(ctx, run)
	if err != nil {
		return false
	}
	return moved(open, c.pinnedHeads(ctx, l.TaskID))
}

// endStuckTrial ends a pure trial's loop that went stuck (its pass limit):
// no operator is there to end it. It returns the loop as it is now, or nil
// when it did nothing.
func (c *ReviewRunCaller) endStuckTrial(ctx context.Context, rec *store.ReviewLoop) (*store.ReviewLoop, error) {
	if _, trial := TrialReviewRun(rec.Repo); !trial || rec.State != store.ReviewLoopOpenState {
		return nil, nil
	}
	loop, err := c.engine.db.GetHandoffReview(ctx, rec.HostTask)
	if err != nil || loop == nil || loop.LoopID != rec.ID || loop.Phase != ReviewPhaseStuck {
		return nil, err
	}
	log.Printf("review passes: %s: a pure trial's loop went stuck (%s), and no operator ends it: it ends stuck", rec.ID, loop.Reason)
	c.finish(ctx, rec.HostTask, ReviewOutcomeStuck)
	return c.engine.db.GetReviewLoop(ctx, rec.ID)
}

// loopID is the ID of the loop a run's task hosts now.
func (r *reviewRun) loopID(ctx context.Context, db *store.Store, taskID string) string {
	rec, err := db.CurrentReviewLoop(ctx, taskID)
	if err != nil || rec == nil {
		return ""
	}
	return rec.ID
}
