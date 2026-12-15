package service

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/github"
)

// PRWatch is one layer of a loop as the steward's watch read it: one
// GraphQL read of the loop's pull requests (spec LEG-559 C7).
type PRWatch struct {
	Number int
	// Author is who opened it, by the login REST gives (a bot's ends with
	// "[bot]"), "" when GitHub named none.
	Author string
	// State is open, closed or merged.
	State      string
	Draft      bool
	HeadSHA    string
	HeadBranch string
	BaseBranch string
	// Mergeable is GitHub's word: MERGEABLE, CONFLICTING or UNKNOWN.
	Mergeable string
	// MergeState is GitHub's mergeStateStatus: CLEAN, BLOCKED, BEHIND,
	// DIRTY, DRAFT, HAS_HOOKS, UNSTABLE or UNKNOWN.
	MergeState string
	// ReviewDecision is APPROVED, CHANGES_REQUESTED, REVIEW_REQUIRED, or
	// "" when the base requires no review.
	ReviewDecision string
	// DismissedReviews are the IDs of the pull request's reviews that were
	// dismissed (the newest 50): legato-reviews' approval among them with
	// the head unmoved was dismissed by a person, not by a push.
	DismissedReviews []int64
	// Rollup is the head's check rollup: CheckPassing, CheckFailing,
	// CheckPending, or "" when the head has no checks.
	Rollup string
	// Checks are the rollup's checks, check runs and commit statuses;
	// ChecksTruncated says the head has more than the first 100.
	Checks          []WatchCheck
	ChecksTruncated bool
	// BaseHistory are the checks of the base branch's newest commits,
	// newest first (baseHistoryDepth): whether the base fails a check too.
	BaseHistory [][]WatchCheck
	UpdatedAt   time.Time
	Title, URL  string
	// ApprovedBy are whose approval stands at the head, sorted, and
	// MergeCommit what merged it.
	ApprovedBy  []string
	MergeCommit string
	// AutoMerge says auto-merge is on, InMergeQueue that it is in the merge
	// queue of its base; MergesRead that the credential may read that.
	AutoMerge, InMergeQueue, MergesRead bool
	// MergedAt is when it merged, "" until it has.
	MergedAt string
	// Approvals are the heads of each reviewer's standing approval;
	// RequiredApprovals how many the base's rulesets ask for, and
	// RequiredChecks the checks they require (0 and none when they ask for
	// none or the credential may not read them).
	Approvals []string
	// ApprovalIDs are the review IDs of the approvals that stand.
	ApprovalIDs       []int64
	RequiredApprovals int
	RequiredChecks    []string
}

// WatchCheck is one check of a head's rollup.
type WatchCheck struct {
	Name string
	// Group is the workflow and event that run the check: two workflows may
	// have a job of one name, and each stands for itself.
	Group string
	// State is CheckPending, CheckPassing, CheckFailing or CheckNotRun.
	State string
	// Conclusion is GitHub's: a check run's conclusion, a status's state;
	// "" while a check run has not completed.
	Conclusion string
	// Required says branch protection requires it for this pull request.
	Required bool
	URL      string
	// RunID is a check run's database ID (its annotations), 0 for a status.
	RunID int64
	// SuiteID is the check run's check suite: one to a workflow run, kept by
	// its re-runs, and larger for a newer run. 0 for a status.
	SuiteID int64
	// StartedAt and CompletedAt are a check run's, zero before it did either.
	StartedAt   time.Time
	CompletedAt time.Time
	// description is a commit status's description, as REST reads it.
	description string
}

// ReviewWatchGitHub opens the steward's reads of a loop: ReviewPublisher.
type ReviewWatchGitHub interface {
	WatchSession(repo string) ReviewWatchSession
}

// ReviewWatchSession is one loop's reads in one tick, as the reviewer App,
// with one token: made on the first read, used for every read after it,
// and let go by Close. A read refused for a rate limit is a
// *GitHubRateLimit, and every later read of the installation waits it out
// without asking GitHub.
type ReviewWatchSession interface {
	// Watch reads the pull requests numbers in one GraphQL query, in the
	// order given.
	Watch(ctx context.Context, numbers []int) ([]PRWatch, error)
	// PollComments reads a pull request's comments by ETag, as
	// ReviewPublisher.PollComments does.
	PollComments(ctx context.Context, number int, pages PollPages) (CommentPoll, error)
	// Stacked lists the open pull requests onto base: a layer stacked on
	// the loop's top since it opened.
	Stacked(ctx context.Context, base string) ([]ReviewGitHubPR, error)
	Close()
}

// WatchSession opens one loop's reads for one tick on repo.
func (p *ReviewPublisher) WatchSession(repo string) ReviewWatchSession {
	return &reviewWatchSession{p: p, repo: repo}
}

type reviewWatchSession struct {
	p       *ReviewPublisher
	repo    string
	call    *githubCall
	release func()
}

// open makes the session's token once.
func (s *reviewWatchSession) open(ctx context.Context) (*githubCall, error) {
	if s.call != nil {
		return s.call, nil
	}
	call, release, err := s.p.open(ctx, AsReviewer, s.repo, false)
	if err != nil {
		return nil, err
	}
	s.call, s.release = call, release
	return call, nil
}

func (s *reviewWatchSession) Close() {
	if s.release != nil {
		s.release()
	}
	s.call, s.release = nil, nil
}

func (s *reviewWatchSession) PollComments(ctx context.Context, number int, pages PollPages) (CommentPoll, error) {
	call, err := s.open(ctx)
	if err != nil {
		return CommentPoll{}, err
	}
	return s.p.pollComments(ctx, call, s.repo, number, pages)
}

func (s *reviewWatchSession) Stacked(ctx context.Context, base string) ([]ReviewGitHubPR, error) {
	call, err := s.open(ctx)
	if err != nil {
		return nil, err
	}
	return openPulls(ctx, call, s.repo, PullQuery{Base: base})
}

func (s *reviewWatchSession) Watch(ctx context.Context, numbers []int) ([]PRWatch, error) {
	if len(numbers) == 0 {
		return nil, nil
	}
	call, err := s.open(ctx)
	if err != nil {
		return nil, err
	}
	owner, name, _ := strings.Cut(s.repo, "/")
	pulls, err := github.ReadPulls(func(query string, vars map[string]any, out any) error {
		return call.graphQL(ctx, query, vars, out)
	}, func(err error) bool { return errors.As(err, new(*GitHubRateLimit)) }, owner, name, numbers)
	if err != nil {
		return nil, err
	}
	out := make([]PRWatch, 0, len(pulls))
	for _, pull := range pulls {
		out = append(out, watchOf(pull))
	}
	return out, nil
}

// pullAuthor is a pull request's author by the login REST gives.
func pullAuthor(author *github.PullAuthor) string {
	if author == nil {
		return ""
	}
	if author.Typename == "Bot" {
		return strings.Join(botLogins([]string{author.Login}), "")
	}
	return author.Login
}

// watchOf is a pull request read as Legato keeps it.
func watchOf(pull github.Pull) PRWatch {
	w := PRWatch{Number: pull.Number, State: strings.ToLower(pull.State), Draft: pull.IsDraft, HeadSHA: pull.HeadRefOid,
		HeadBranch: pull.HeadRefName, BaseBranch: pull.BaseRefName, Mergeable: pull.Mergeable, MergeState: pull.MergeStateStatus,
		Title: pull.Title, URL: pull.URL}
	w.Author = pullAuthor(pull.Author)
	if pull.ReviewDecision != nil {
		w.ReviewDecision = *pull.ReviewDecision
	}
	if at, err := time.Parse(time.RFC3339, pull.UpdatedAt); err == nil {
		w.UpdatedAt = at
	}
	for _, review := range pull.Reviews.Nodes {
		if id, err := strconv.ParseInt(review.FullDatabaseID, 10, 64); err == nil {
			w.DismissedReviews = append(w.DismissedReviews, id)
		}
	}
	if pull.MergeCommit != nil {
		w.MergeCommit = pull.MergeCommit.Oid
	}
	w.AutoMerge, w.InMergeQueue, w.MergesRead = pull.AutoMerge != nil, pull.MergeQueueEntry != nil, pull.MergesRead
	w.MergedAt = strValue(pull.MergedAt)
	readApprovals(&w, pull)
	readBase(&w, pull)
	if len(pull.Commits.Nodes) == 0 {
		return w
	}
	head := pull.Commits.Nodes[0].Commit
	if head.Oid != "" && head.Oid != pull.HeadRefOid {
		w.ChecksTruncated = true // a push between GitHub's reads: another head's checks
		return w
	}
	if head.Rollup == nil {
		return w
	}
	w.Rollup = rollupState(head.Rollup.State)
	w.ChecksTruncated = head.Rollup.Contexts.PageInfo.HasNextPage
	w.Checks = watchChecks(head.Rollup.Contexts.Nodes)
	return w
}

// readApprovals keeps the approvals that stand, and whose are at the head.
func readApprovals(w *PRWatch, pull github.Pull) {
	for _, opinion := range pull.Opinions.Nodes {
		if opinion.State != "APPROVED" || opinion.Commit == nil {
			continue
		}
		w.Approvals = append(w.Approvals, opinion.Commit.Oid)
		if id, err := strconv.ParseInt(opinion.FullDatabaseID, 10, 64); err == nil {
			w.ApprovalIDs = append(w.ApprovalIDs, id)
		}
		if login := pullAuthor(opinion.Author); login != "" && opinion.Commit.Oid == pull.HeadRefOid {
			w.ApprovedBy = append(w.ApprovedBy, login)
		}
	}
	slices.Sort(w.ApprovedBy)
}

// readBase keeps what a read says of the base branch: its rulesets' checks
// and approvals, and the checks of its newest commits, newest first.
func readBase(w *PRWatch, pull github.Pull) {
	if pull.BaseRef == nil {
		return
	}
	for _, rule := range pull.BaseRef.Rules.Nodes {
		w.RequiredApprovals = max(w.RequiredApprovals, rule.Parameters.RequiredApprovals)
		for _, check := range rule.Parameters.RequiredChecks {
			w.RequiredChecks = append(w.RequiredChecks, check.Context)
		}
	}
	for _, commit := range pull.BaseRef.Target.History.Nodes {
		var contexts []github.PullCheck
		if commit.Rollup != nil {
			contexts = commit.Rollup.Contexts.Nodes
		}
		w.BaseHistory = append(w.BaseHistory, watchChecks(contexts))
	}
}

// watchChecks are the checks of a rollup's contexts, kinds the watch does
// not know left out.
func watchChecks(contexts []github.PullCheck) []WatchCheck {
	var checks []WatchCheck
	for _, c := range contexts {
		if check, ok := toWatchCheck(c); ok {
			checks = append(checks, check)
		}
	}
	return checks
}

// toWatchCheck is the check the steward keeps of a context: a check run is
// pending until it completes with a conclusion, then as completedCheckState
// says; a commit status takes its state. false for
// a kind of context the watch does not know.
func toWatchCheck(c github.PullCheck) (WatchCheck, bool) {
	check := WatchCheck{Required: c.IsRequired}
	switch c.Typename {
	case "CheckRun":
		check.Name, check.URL, check.RunID, check.State = c.Name, c.DetailsURL, c.DatabaseID, CheckPending
		check.StartedAt, check.CompletedAt = c.StartedAt, c.CompletedAt
		if c.CheckSuite != nil {
			check.SuiteID = c.CheckSuite.DatabaseID
		}
		if c.CheckSuite != nil && c.CheckSuite.WorkflowRun != nil {
			check.Group = c.CheckSuite.WorkflowRun.Workflow.Name + "/" + c.CheckSuite.WorkflowRun.Event
		}
		if c.Status == "COMPLETED" && c.Conclusion != nil {
			check.Conclusion = *c.Conclusion
			check.State = completedCheckState(check.Conclusion)
		}
	case "StatusContext":
		check.Name, check.URL, check.Conclusion = c.Context, c.TargetURL, c.State
		check.State = rollupState(c.State)
	default:
		return WatchCheck{}, false
	}
	return check, true
}

// rollupState maps GitHub's StatusState to a check state.
func rollupState(state string) string {
	switch state {
	case "SUCCESS":
		return CheckPassing
	case "FAILURE", "ERROR":
		return CheckFailing
	case "":
		return ""
	}
	return CheckPending // PENDING, EXPECTED
}
