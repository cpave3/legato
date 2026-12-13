package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// Phases of a card's review loop. Ready, an internal phase, means a pass
// starts once the author is idle and its checkout matches GitHub.
const (
	ReviewPhaseAuthor             = ""
	ReviewPhaseReady              = "ready"
	ReviewPhaseWaitingForReviewer = "waiting_for_reviewer"
	ReviewPhaseReviewing          = "reviewing"
	ReviewPhaseWaitingForAuthor   = "waiting_for_author"
	ReviewPhaseClean              = "clean"
	ReviewPhaseStuck              = "stuck"
	ReviewPhaseSkipped            = "skipped"
)

// States of one pass.
const (
	ReviewPassReviewing = "reviewing"
	ReviewPassSubmitted = "submitted"
	ReviewPassPosted    = "posted"
	ReviewPassDiscarded = "discarded"
	ReviewPassUnable    = "unable"
)

// Severities and verdicts.
const (
	SeverityBlocking = "blocking"
	SeverityNit      = "nit"
	VerdictClean     = "clean"
	VerdictChanges   = "changes"
)

// ReviewTag opens every line Legato sends the author about review passes.
const ReviewTag = "[legato review pass]"

// ReviewPassConfig is an instance's review settings (config review_passes).
type ReviewPassConfig struct {
	Enabled       bool
	Defaults      ReviewPassSettings
	PassTimeout   time.Duration
	MaxConcurrent int
	ReviewColumn  string
	// DoneColumn and WorkColumn are where a clean pass puts the card and
	// where it goes while the author works on feedback.
	DoneColumn string
	WorkColumn string
	// PollInterval is how often pull requests are polled for comments,
	// QuietTime how long new comments wait for more; CountedBots are the
	// bot logins whose comments count.
	PollInterval time.Duration
	QuietTime    time.Duration
	CountedBots  []string
	// RequiredChecks count when branch protection on a pull request's
	// base names none.
	RequiredChecks []string
	// BriefPost posts each review brief to its pull requests once it is
	// written (review_passes.brief_post).
	BriefPost bool
	// AppLogins are the bot logins of Legato's own GitHub Apps that the
	// configuration names (github.app_logins), beside those learned from
	// Legato's own posts.
	AppLogins []string
}

// ReviewGitHubPR is an open pull request of a loop's branch.
type ReviewGitHubPR struct {
	Number int
	Branch string
	Base   string
	// BaseSHA is GitHub's tip of the base branch, as PullRequest reads it
	// (base.sha); "" where it was not read.
	BaseSHA string
	Title   string
	Body    string
	URL     string
	HeadSHA string
	// Author is the pull request's author (the author App's login), as
	// REST names it: an App is "<slug>[bot]" (compare with sameLogin,
	// which keeps the suffix).
	Author string
	// AuthorAssociation is the author's association with the repository
	// (OWNER, MEMBER, COLLABORATOR, CONTRIBUTOR, FIRST_TIME_CONTRIBUTOR,
	// FIRST_TIMER, NONE). The author App's pull requests read NONE
	// (LEG-604).
	AuthorAssociation string
	// HeadRepo is the repository (owner/name) its head branch is in; ""
	// when not read.
	HeadRepo string
	// Draft says the pull request is a draft (as read by PullRequest).
	Draft bool
	// Fetched says the author's checkout has no local branch of this
	// name: Legato fetched its head for review, and its tip is not
	// compared.
	Fetched bool
	// LocalBranch is the branch of the checkout the pull request is put
	// on when it is not Branch (a run's reviewer clone: GitHub's head
	// branch, or legato-review/pr-<n> for a fork's); "" means Branch.
	LocalBranch string
}

// checkoutBranch is the branch of the checkout that holds the pull
// request's head.
func (pr ReviewGitHubPR) checkoutBranch() string {
	if pr.LocalBranch != "" {
		return pr.LocalBranch
	}
	return pr.Branch
}

// ReviewGitHub is what a review pass asks of GitHub: ReviewPublisher, as
// the reviewer App.
type ReviewGitHub interface {
	// PullRequests are the open pull requests whose heads are branches, in
	// the order of branches.
	PullRequests(ctx context.Context, repo string, branches []string) ([]ReviewGitHubPR, error)
	// OpenPulls are the open pull requests with a head or a base branch
	// (FindReviewStack follows them).
	OpenPulls(ctx context.Context, repo string, q PullQuery) ([]ReviewGitHubPR, error)
	// PullRequest is one pull request and its state (open, closed or
	// merged): its head is read again before a pass's reviews are
	// posted.
	PullRequest(ctx context.Context, repo string, number int) (ReviewGitHubPR, string, error)
	// PullDiff is the pull request's own diff at its head (GitHub's,
	// against its base): the head's changed lines, first and last, by
	// file. nil when GitHub could not say.
	PullDiff(ctx context.Context, repo string, number int) (map[string][][2]int, error)
	PostReview(ctx context.Context, post ReviewPost) (PostedReview, error)
	// FindReview finds the review with the post's marker, with its inline
	// comments: a post whose outcome was not known is looked for before
	// it is tried again.
	FindReview(ctx context.Context, post ReviewPost) (PostedReview, bool, error)
	// PostIssueComment and Reply post once by marker: a comment GitHub
	// already has with the marker is taken for it.
	PostIssueComment(ctx context.Context, who GitHubIdentity, repo string, number int, body string, marker CommentMarker) (int64, error)
	PollComments(ctx context.Context, repo string, number int, pages PollPages) (CommentPoll, error)
	Reply(ctx context.Context, who GitHubIdentity, repo string, number int, commentID int64, body string, marker CommentMarker) error
	ResolveThread(ctx context.Context, repo string, number int, commentID int64) error
	// Checks are the counted checks of a pull request's head.
	Checks(ctx context.Context, repo, base, head string, configured []string) ([]CheckResult, error)
}

// ReviewCheckout is the author's checkout, read on the host.
type ReviewCheckout interface {
	// Branches are the card's clone and the branches of its pull
	// requests, bottom of the stack first.
	Branches(ctx context.Context, taskID, repo string) (dir string, branches []string, err error)
	// Tip is a local branch's commit.
	Tip(ctx context.Context, dir, branch string) (string, error)
	// State is HEAD's commit and whether the working tree is clean
	// (ignored files aside).
	State(ctx context.Context, dir string) (head string, clean bool, err error)
	// Pin keeps a commit under a ref of Legato's, so a later pass can diff
	// against it after a force-push.
	Pin(ctx context.Context, dir, ref, sha string) error
	// Lines is how many lines a file has at a commit; false when it is not
	// there.
	Lines(ctx context.Context, dir, sha, path string) (int, bool, error)
	// Changed is what changed from one commit to another: the line ranges
	// of the later one, first and last, by file.
	Changed(ctx context.Context, dir, from, to string) (map[string][][2]int, error)
	// Numstat is how many lines each file gains and loses from one commit
	// to another, and which files the later one deletes (the review
	// brief's weakened tests).
	Numstat(ctx context.Context, dir, from, to string) ([]FileStat, error)
	// Excerpt is lines start to end of a file at a commit, at most 40.
	Excerpt(ctx context.Context, dir, sha, path string, start, end int) (string, error)
	// Rebased compares a layer's commits before and after a push: whether
	// it only rebased them (review_rebase.go).
	Rebased(ctx context.Context, dir string, q RebaseQuery) (RebaseComparison, error)
}

// ReviewAgents is what a review pass asks of the agent service.
type ReviewAgents interface {
	SpawnAgent(ctx context.Context, taskID string, width, height int, opts ...AgentSpawnOptions) error
	GetAgentSession(ctx context.Context, taskID string) (*store.AgentSession, error)
	QueueMessage(ctx context.Context, taskID, message string) error
	ReconcileSessions(ctx context.Context) error
	SlotAgents
}

// ReviewPassOptions configure the review-pass engine.
type ReviewPassOptions struct {
	// ReviewerDefaults resolves live policy at the start of a new pass.
	// A retry uses the pass's persisted settings instead.
	// repo is the loop's repository (host/owner/name; "" when unknown).
	ReviewerDefaults func(ctx context.Context, repo string, defaults ReviewPassSettings) (ReviewPassSettings, error)
	Config           func() ReviewPassConfig
	Agents           ReviewAgents
	GitHub           ReviewGitHub
	Checkout         ReviewCheckout
	Bus              *events.Bus
	Now              func() time.Time
	// Run runs posting in the background; the caller's goroutine when nil.
	Run func(func())
	// Overlay says whether the reviewer's checkout gets a throwaway layer
	// (CheckoutOverlayProber); nil means it does not.
	Overlay func() bool
	// HoldApproval is the sign-off seam (spec LEG-559, LEG-555): it says
	// legato-reviews' approval of a loop's pull request is held for the
	// operator, so every path that would approve it later posts nothing
	// (approveSettled), and github.pr.ready does not count it approved.
	// Nil holds nothing; v1 sets none outside tests.
	HoldApproval func(ctx context.Context, loopID string, pr int) bool
	// WatchCadence is how often the steward's watch reads a loop
	// (ReviewWatchCadence); zero fields are DefaultReviewWatchCadence's.
	// The watch runs when GitHub is also a ReviewWatchGitHub.
	WatchCadence ReviewWatchCadence
	// Advert is this instance's review passes as /api/meta says them,
	// which a main's override is checked against; nil refuses every
	// override.
	Advert func() *ReviewPassesAdvert
	// ReviewModules are the review modules a loop's frozen preset runs
	// from (review_pass_stages.go); BuiltinReviewModules when nil.
	ReviewModules *ReviewModuleRegistry
	// Presets resolves the review preset a loop opens with, by name; ""
	// is review_passes.preset (ReviewPresetCatalog.Resolve). Nil knows
	// the built-in presets only.
	Presets func(ctx context.Context, name string) (ResolvedReviewPreset, error)
	// SkillHash hashes the files of a pass's reviewer skill, for its
	// configuration fingerprint (ReviewSkillHash): "" for a skill not on
	// this machine. Nil records no hash.
	SkillHash func(ctx context.Context, settings ReviewPassSettings) (string, error)

	// FixtureGit is the git a pure trial's review fixture is read with in
	// its world (review_trial.go); GitReviewCheckout when nil.
	FixtureGit ReviewFixtureGit
}

// ReviewPassService is the review-pass engine. For each review loop its
// callers have (ReviewCaller), it notices the author finished, pins the
// pull requests' heads, starts a reviewer in the loop task's reviewer slot,
// takes its submit_review, posts it to GitHub as the reviewer App, and
// tells the loop what comes next. It knows nothing of who started a loop.
// Tick drives it; the runtime calls it on card events and on a timer.
type ReviewPassService struct {
	db      *store.Store
	opts    ReviewPassOptions
	mu      sync.Mutex // one Tick or submission at a time
	callers []ReviewCaller
	// briefMu keeps a briefer's submission and the tick's watch of it
	// apart (review_brief_step.go), so a briefer that submitted and ended
	// is never taken for one that died.
	briefMu sync.Mutex

	// waitMu guards lastErr: the last GitHub error each loop logged. In
	// memory: a restart learns it again on the next tick.
	waitMu  sync.Mutex
	lastErr map[string]string
	// lastStepErr is the last error each loop's step logged, under
	// waitMu: one line per loop until it changes or clears (LEG-1040).
	lastStepErr map[string]string

	// schemaOnce logs, once, that the tick stopped on a schema newer than
	// this binary knows.
	schemaOnce sync.Once

	// The steward's watch (review_watch.go): when each loop's is due,
	// one tick's watch at a time, and each loop's last read. In memory.
	watchSchedule *ReviewWatchSchedule
	watchRun      sync.Mutex
	watchMu       sync.Mutex
	watched       map[string]ReviewLoopWatch
	// watchRouted is when each stewarding loop's watch read was last
	// routed (routeWatch): each read is routed once.
	watchRouted map[string]time.Time

	// The reconciler (review_reconcile.go): the engine's first tick, the
	// last look, and when it last resumed each author. In memory, under mu.
	started      time.Time
	reconciledAt time.Time
	resumedAt    map[string]time.Time

	// fixtures are pure trials' review fixtures, read once each.
	fixtures *reviewFixtures
}

// What a ready loop waits on before its next pass starts (ReviewLoopBlock's
// WaitingOn).
const (
	// ReviewWaitingOnAuthorWorking: the author is in a turn.
	ReviewWaitingOnAuthorWorking = "author_working"
	// ReviewWaitingOnAuthorWaiting: the author waits for an answer.
	ReviewWaitingOnAuthorWaiting = "author_waiting"
	// ReviewWaitingOnAuthorPush: the author was told to push or discard.
	ReviewWaitingOnAuthorPush = "author_push"
	// ReviewWaitingOnAuthorReturn: the author could not be told, and is
	// waited for (review_reconcile.go).
	ReviewWaitingOnAuthorReturn = "author_return"
	// ReviewWaitingOnGitHub: GitHub did not answer.
	ReviewWaitingOnGitHub = "github"
	// ReviewWaitingOnReviewerSlot: every reviewer slot is taken.
	ReviewWaitingOnReviewerSlot = "reviewer_slot"
	// ReviewWaitingOnStart: nothing; the pass starts on the next tick.
	ReviewWaitingOnStart = "start"
)

// setWaiting records what a loop waits on, with since when: kept on the
// loop, so that a restart resets no clock; "" clears it.
func (s *ReviewPassService) setWaiting(taskID, on string) {
	if err := s.db.SetReviewLoopWaiting(context.Background(), taskID, on, s.opts.Now()); err != nil {
		log.Printf("review passes: %s: keeping what it waits on: %v", taskID, err)
	}
}

func (s *ReviewPassService) waitingOn(taskID string) string {
	on, err := s.db.ReviewLoopWaiting(context.Background(), taskID)
	// codeeval-ignore lost-errors/log-and-continue: what a loop waits on is shown on its block only; a failed read shows nothing until the next read
	if err != nil {
		log.Printf("review passes: %s: what it waits on: %v", taskID, err)
	}
	return on
}

// logGitHubError logs a loop's GitHub error once, until it changes or
// clears (err nil).
func (s *ReviewPassService) logGitHubError(taskID string, err error) {
	s.logOnce(&s.lastErr, taskID, err, "reading its pull requests from GitHub, trying again: ")
}

// logStep logs the error a loop's step ended with once, until it changes
// or the loop moves on without one (err nil): a loop stuck on the same
// error is one line, not one every tick (LEG-1040).
func (s *ReviewPassService) logStep(taskID string, err error) {
	s.logOnce(&s.lastStepErr, taskID, err, "")
}

// logOnce logs err for a loop once in seen, until it changes; nil forgets
// it.
func (s *ReviewPassService) logOnce(seen *map[string]string, taskID string, err error, prefix string) {
	s.waitMu.Lock()
	defer s.waitMu.Unlock()
	if *seen == nil {
		*seen = map[string]string{}
	}
	if err == nil {
		delete(*seen, taskID)
		return
	}
	if (*seen)[taskID] == err.Error() {
		return
	}
	(*seen)[taskID] = err.Error()
	log.Printf("review passes: %s: %s%v", taskID, prefix, err)
}

// NewReviewPassService makes the review-pass engine. It does nothing until a
// caller (AddCaller) has a loop.
func NewReviewPassService(db *store.Store, opts ReviewPassOptions) *ReviewPassService {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Run == nil {
		opts.Run = func(f func()) { f() }
	}
	if db != nil {
		// A loop the store opens itself (a handed-off card's) freezes
		// legato-v1 too.
		db.SetReviewLoopPreset(frozenReviewPreset(legatoV1Resolved()))
	}
	return &ReviewPassService{db: db, opts: opts, watchSchedule: NewReviewWatchSchedule(opts.WatchCadence),
		fixtures: newReviewFixtures(db, opts.FixtureGit)}
}

// github is GitHub for a loop's repository: the reviewer App's
// (ReviewPassOptions.GitHub), or for a pure trial's repository its
// fixture's stand-ins, which never call GitHub (review_trial.go).
func (s *ReviewPassService) github(ctx context.Context, repo string) ReviewGitHub {
	if _, ok := TrialReviewRun(repo); ok {
		return trialReviewGitHub(ctx, s.db, s.fixtures, repo)
	}
	return s.opts.GitHub
}

func (s *ReviewPassService) config() ReviewPassConfig {
	cfg := s.opts.Config()
	if cfg.DoneColumn == "" {
		cfg.DoneColumn = "Done"
	}
	if cfg.WorkColumn == "" {
		cfg.WorkColumn = "Doing"
	}
	if cfg.ReviewColumn == "" {
		cfg.ReviewColumn = "Review"
	}
	if cfg.MaxConcurrent <= 0 {
		cfg.MaxConcurrent = 1
	}
	return cfg
}

func (s *ReviewPassService) now() string { return s.opts.Now().UTC().Format(time.RFC3339) }

// Review is a card's review loop as the main sees it.
func (s *ReviewPassService) Review(ctx context.Context, taskID string) (*store.HandoffReview, error) {
	return s.db.GetHandoffReview(ctx, taskID)
}

// settings are a loop's review settings.
func loopSettings(loop *store.HandoffReview, defaults ReviewPassSettings) ReviewPassSettings {
	settings := defaults
	if loop != nil && loop.Settings != "" && loop.Settings != "{}" {
		_ = json.Unmarshal([]byte(loop.Settings), &settings)
	}
	return settings
}

// SetSettings records the review settings of a card's handoff (a main's
// override, or the worker's defaults) before its loop starts.
func (s *ReviewPassService) SetSettings(ctx context.Context, taskID string, settings ReviewPassSettings) error {
	loop, err := s.db.GetHandoffReview(ctx, taskID)
	if err != nil {
		return err
	}
	if loop == nil {
		loop = &store.HandoffReview{TaskID: taskID}
	}
	data, _ := json.Marshal(settings)
	loop.Settings, loop.UpdatedAt = string(data), s.now()
	return s.db.SaveHandoffReview(ctx, *loop)
}

func encodeJSON(v any) (string, error) {
	data, err := json.Marshal(v)
	return string(data), err
}

// Tick moves every caller's review loops on: a finished author starts a
// pass, a reviewer past its time or gone is unable, and queued passes start
// as reviewers free up.
func (s *ReviewPassService) Tick(ctx context.Context) {
	if !s.config().Enabled {
		return
	}
	if !s.schemaKnown(ctx) {
		return
	}
	// Steps any process started open here first (spec LEG-559 D9), and
	// the handoff caller's sweep adopts the loops handoffs own and closes
	// those of ended handoffs (LEG-601). Not under the lock: opening asks
	// GitHub and makes clones, as a start did.
	s.openWaiting(ctx)
	s.sweepClosed(ctx)
	// The steward's reads (spec LEG-559 C7). Not under the lock: they ask
	// GitHub; moveLoops routes what they found (routeWatch).
	s.watchLoops(ctx)
	reconcile := s.reconcileDue()
	s.moveLoops(ctx, reconcile)
	// Then the steps waiting on loops (close, and the rest): outside the
	// lock, since ending one runs the workflow on.
	s.settleSteps(ctx)
	if reconcile {
		s.reconcileCallersReady(ctx)
	}
}

// moveLoops moves every caller's loops on, under the engine's lock, with
// reconcile after the reconciler looked at each.
func (s *ReviewPassService) moveLoops(ctx context.Context, reconcile bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	loops := s.loops(ctx)
	if len(loops) == 0 {
		return // no caller has a loop: nothing to move on
	}
	_ = s.opts.Agents.ReconcileSessions(ctx)
	for _, l := range loops {
		if reconcile {
			s.reconcileLogged(ctx, l)
		}
		s.postAnswers(ctx, l)
		if rec := s.stewardRecord(ctx, l.TaskID); rec != nil {
			// The steward's watch read is its polls (LEG-590).
			if s.routeWatch(ctx, l, rec) {
				continue // closed
			}
		} else {
			if l.CountComments {
				s.pollComments(ctx, l)
			}
			if l.CountChecks {
				s.pollChecks(ctx, l)
			}
		}
		s.logStep(l.TaskID, s.step(ctx, l))
	}
	s.startQueued(ctx)
}

// step moves one loop on.
func (s *ReviewPassService) step(ctx context.Context, l ReviewLoop) error {
	loop, err := s.db.GetHandoffReview(ctx, l.TaskID)
	if err != nil {
		return err
	}
	if loop == nil {
		loop = &store.HandoffReview{TaskID: l.TaskID, Settings: "{}"}
	}
	if err := s.settledAway(ctx, loop); err != nil {
		return err
	}
	// A pass left in flight whose reviewer ended while the loop was
	// elsewhere holds the loop's one in-flight row: it ends here (LEG-1040).
	if _, err := s.settleStrayPasses(ctx, l, loop); err != nil {
		return err
	}
	if loop.Phase == ReviewPhaseClean && !confirmed(loop) {
		// A clean pass whose heads GitHub has yet to confirm: nothing is
		// approved until it does (invariant 9).
		return s.confirmLoop(ctx, l, loop.LoopID)
	}
	if rec := s.stewardRecord(ctx, l.TaskID); rec != nil && approvalStands(loop) {
		// The steward's watch, held or stuck there too: seven quiet days
		// end it idle (LEG-592).
		if s.idlePast(rec) {
			return s.endSteward(ctx, rec, StewardWokeIdle)
		}
		if loop.Phase == ReviewPhaseClean {
			return s.watching(ctx, l, loop, rec)
		}
	}
	if moved, err := s.movedWhileGated(ctx, l, loop); moved || err != nil {
		return err
	}
	inDone := l.caller.AuthorDone(ctx, l)
	// AuthorDone may have ended the loop (a run's pull request closed):
	// the phase read before it is stale.
	if fresh, err := s.db.GetHandoffReview(ctx, l.TaskID); err == nil && fresh != nil && fresh.Phase != loop.Phase {
		return nil
	}
	switch loop.Phase {
	case ReviewPhaseAuthor:
		if err := s.deliverComments(ctx, l, loop); err != nil {
			return err
		}
		if !inDone || (l.CountComments && RefuseUnansweredReview(ctx, s.db, l.TaskID) != nil) {
			return nil
		}
		loop.Phase = ReviewPhaseReady
		return s.ready(ctx, l, loop)
	case ReviewPhaseReady:
		return s.ready(ctx, l, loop)
	case ReviewPhaseReviewing:
		return s.watchReviewer(ctx, l, loop)
	case ReviewPhaseWaitingForAuthor:
		if err := s.deliverComments(ctx, l, loop); err != nil {
			return err
		}
		return s.feedback(ctx, l, loop, inDone)
	case ReviewPhaseClean:
		if !l.CountChecks {
			return nil
		}
		// codeeval-ignore lost-errors/log-and-continue: the loop stays clean, so the next tick calls approveSettled again
		if err := s.approveSettled(ctx, l, loop); err != nil {
			log.Printf("review passes: %s: %v", l.TaskID, err)
		}
		return s.checksReopen(ctx, l, loop)
	}
	return nil
}

// authorIdle says whether the author is between turns: idle, not running,
// or with only background jobs running (which may never end; the tip and
// clean-tree check catches work they leave unpushed). A person (no author
// task) always is.
func (s *ReviewPassService) authorIdle(ctx context.Context, taskID string) bool {
	return s.authorBusy(ctx, taskID) == ""
}

// authorBusy is what the author is doing that holds a pass back:
// ReviewWaitingOnAuthorWorking, ReviewWaitingOnAuthorWaiting, or "" when it
// holds nothing back.
func (s *ReviewPassService) authorBusy(ctx context.Context, taskID string) string {
	if taskID == "" {
		return ""
	}
	session, err := s.opts.Agents.GetAgentSession(ctx, taskID)
	if err != nil || session == nil {
		return ""
	}
	switch session.Activity {
	case "working":
		return ReviewWaitingOnAuthorWorking
	case "waiting":
		return ReviewWaitingOnAuthorWaiting
	}
	return ""
}

// ready starts a pass when the author is idle and its checkout is what
// GitHub has: each pull request's branch at its head, the tree clean.
func (s *ReviewPassService) ready(ctx context.Context, l ReviewLoop, loop *store.HandoffReview) error {
	if loop.Mismatches > 0 && !loop.AuthorBusySinceNudge {
		// The author was told to push or discard; wait until it has
		// worked on it, or for a while when it does not answer.
		s.setWaiting(l.TaskID, ReviewWaitingOnAuthorPush)
		if !s.authorIdle(ctx, l.AuthorTaskID) {
			loop.AuthorBusySinceNudge = true
			return s.save(ctx, loop)
		}
		if nudged, err := time.Parse(time.RFC3339, loop.NudgedAt); err == nil && s.opts.Now().Sub(nudged) < 10*time.Minute {
			return s.save(ctx, loop)
		}
	}
	if busy := s.authorBusy(ctx, l.AuthorTaskID); busy != "" {
		s.setWaiting(l.TaskID, busy)
		return s.save(ctx, loop)
	}
	dir, prs, err := l.caller.Checkout(ctx, l)
	var checkoutErr *ReviewCheckoutError
	if errors.As(err, &checkoutErr) {
		s.setWaiting(l.TaskID, "")
		return s.stuck(ctx, l, loop, "Legato could not read the author's checkout: "+checkoutErr.Err.Error())
	}
	if err != nil {
		s.setWaiting(l.TaskID, ReviewWaitingOnGitHub)
		s.logGitHubError(l.TaskID, err)
		return s.save(ctx, loop) // GitHub may answer next time
	}
	s.logGitHubError(l.TaskID, nil)
	s.setWaiting(l.TaskID, ReviewWaitingOnStart)
	if len(prs) == 0 {
		// Nothing to review: the loop is done as without review passes.
		loop.Phase = ReviewPhaseSkipped
		if err := s.save(ctx, loop); err != nil {
			return err
		}
		l.stage(ctx, ReviewStageNone)
		return nil
	}
	var mismatch []string
	for _, pr := range prs {
		if pr.Fetched {
			continue // no local branch to compare: reviewed at GitHub's head
		}
		tip, err := s.opts.Checkout.Tip(ctx, dir, pr.checkoutBranch())
		if err != nil || tip != pr.HeadSHA {
			mismatch = append(mismatch, fmt.Sprintf("%s is at %s here and %s on GitHub (#%d)", pr.checkoutBranch(), short(tip), short(pr.HeadSHA), pr.Number))
		}
	}
	if _, clean, err := s.opts.Checkout.State(ctx, dir); err != nil || !clean {
		mismatch = append(mismatch, "the working tree has changes that are not committed")
	}
	if len(mismatch) > 0 {
		return s.mismatch(ctx, l, loop, mismatch)
	}
	loop.Mismatches, loop.AuthorBusySinceNudge, loop.NudgedAt = 0, false, ""
	settings := loopSettings(loop, s.config().Defaults)
	if settings.MaxPasses > 0 && loop.Pass-s.windowStart(ctx, loop.LoopID) >= settings.MaxPasses {
		reason := fmt.Sprintf("the review reached its limit of %d passes", settings.MaxPasses)
		if findings, err := s.db.ListHandoffReviewFindings(ctx, l.TaskID); err == nil && notConverging(findings, loop.Pass) {
			reason = fmt.Sprintf("passes %d and %d each found new blocking problems in the author's fixes, so the review stopped before pass %d for you to decide", loop.Pass-1, loop.Pass, loop.Pass+1)
		}
		return s.stuck(ctx, l, loop, reason)
	}
	// One loop per pull request: a pass does not start on one another loop
	// reviews (a run started before a handoff's first pass, say).
	for _, pr := range prs {
		if active := s.activeLoopOn(ctx, l.Repo, pr.Number, l.TaskID); active != nil {
			return s.stuck(ctx, l, loop, fmt.Sprintf("another review loop reviews #%d: %s (%s)%s", pr.Number, active.Name, active.Link, loopNamed(active.LoopID)))
		}
	}
	// An earlier pass still in flight ends, or the next waits for it: it
	// holds a slot and the loop's one in-flight row (LEG-1040).
	if err := s.clearForPass(ctx, l, loop); err != nil {
		return err
	}
	// A push to an approved loop that only rebased it needs no reviewer
	// (LEG-1039); what it did to each layer otherwise goes to the brief.
	done, skip, err := s.carryRebase(ctx, l, loop, dir, prs)
	if done || err != nil {
		return err
	}
	if s.slotsFull(ctx) {
		return s.waitForReviewer(ctx, loop)
	}
	return s.startPass(ctx, l, loop, dir, prs, skip)
}

// waitForReviewer queues a loop whose pass found every reviewer slot taken.
func (s *ReviewPassService) waitForReviewer(ctx context.Context, loop *store.HandoffReview) error {
	if loop.Phase != ReviewPhaseWaitingForReviewer {
		loop.Phase, loop.QueuedAt = ReviewPhaseWaitingForReviewer, s.now()
		return s.saveChanged(ctx, loop)
	}
	return nil
}

// mismatch tells the author once to push or discard; a second miss is
// stuck.
func (s *ReviewPassService) mismatch(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, why []string) error {
	if loop.Mismatches > 0 {
		return s.stuck(ctx, l, loop, "the checkout still does not match GitHub after the author was told: "+strings.Join(why, "; "))
	}
	message := ReviewTag + " Push or discard before review: " + strings.Join(why, "; ") + ". Then end your turn; the review starts when your branches on GitHub match your checkout."
	if err := s.reachAndTell(ctx, l, loop, message); err != nil {
		if loop.Phase != ReviewPhaseReady {
			loop.Phase = ReviewPhaseReady
		}
		return s.notTold(ctx, l, loop, ofPush, err)
	}
	s.told(ctx, l, loop, ofPush)
	loop.Phase, loop.Mismatches, loop.NudgedAt, loop.AuthorBusySinceNudge = ReviewPhaseReady, 1, s.now(), false
	return s.saveChanged(ctx, loop)
}

// slotsFull says whether every reviewer slot looks taken: the in-flight
// passes of open loops. It spares a queued loop the checkout and pins of a
// start that would be refused; the start takes its slot atomically
// (StartHandoffReviewPass), which is what decides.
func (s *ReviewPassService) slotsFull(ctx context.Context) bool {
	n, err := s.db.ReviewPassesInFlight(ctx)
	return err == nil && n >= s.config().MaxConcurrent
}

// startQueued starts the passes waiting for a reviewer, oldest first, while
// there is room.
func (s *ReviewPassService) startQueued(ctx context.Context) {
	loops, err := s.db.ListHandoffReviews(ctx)
	if err != nil {
		return
	}
	for i := range loops {
		loop := &loops[i]
		if loop.Phase != ReviewPhaseWaitingForReviewer || s.slotsFull(ctx) {
			continue
		}
		l, err := s.loop(ctx, loop.TaskID)
		if err != nil {
			continue
		}
		loop.Phase = ReviewPhaseReady
		s.logStep(loop.TaskID, s.ready(ctx, l, loop))
	}
}

// startPass pins the heads, tells the caller a pass started, and starts a
// fresh reviewer in the loop task's reviewer slot. skip is what the Skip
// stage decided: its comparisons (what the push since the approval did to
// each layer that moved) go to the brief. The pass records its manifest
// and, once written, its prompt (LEG-1075).
func (s *ReviewPassService) startPass(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, dir string, prs []ReviewGitHubPR, skip passSkip) error {
	cfg := s.config()
	pass := loop.Pass + 1
	settings, err := s.newPassSettings(ctx, loop, pass, l.Repo)
	if err != nil {
		return s.stuck(ctx, l, loop, "Legato could not choose the reviewer: "+err.Error())
	}
	head, _, err := s.opts.Checkout.State(ctx, dir)
	if err != nil {
		return s.stuck(ctx, l, loop, "Legato could not read the author's checkout: "+err.Error())
	}
	record := store.HandoffReviewPass{TaskID: l.TaskID, Pass: pass, State: ReviewPassReviewing, Checkout: dir, HeadSHA: head, StartedAt: s.now()}
	if record.ReviewerSettings, err = encodePassSettings(settings); err != nil {
		return err
	}
	var pinned []store.HandoffReviewPR
	for _, pr := range prs {
		if err := s.opts.Checkout.Pin(ctx, dir, pinRef(l.TaskID, pass, pr.Number), pr.HeadSHA); err != nil {
			return s.stuck(ctx, l, loop, "Legato could not pin the head of #"+fmt.Sprint(pr.Number)+": "+err.Error())
		}
		pinned = append(pinned, store.HandoffReviewPR{TaskID: l.TaskID, Pass: pass, Repo: l.Repo, Number: pr.Number, Branch: pr.Branch,
			Base: pr.Base, Title: pr.Title, Body: pr.Body, URL: pr.URL, HeadSHA: pr.HeadSHA, BaseSHA: s.pinBase(ctx, l, dir, pr),
			Author: pr.Author, LocalBranch: pr.LocalBranch, HeadRepo: pr.HeadRepo})
	}
	// The review stages a pass starts with, through the loop's frozen
	// preset: Baseline, decided once and recorded with the pass, then
	// Widening, File annotators and Partition. legato-v1 widens and
	// annotates nothing, and its one group is the whole pass.
	preset, err := s.passPreset(ctx, l.TaskID)
	if err != nil {
		return s.stuck(ctx, l, loop, "Legato could not start the review pass: "+err.Error())
	}
	in := s.stageInput(l, pass, pinned, settings, dir)
	// Fingerprints are read now only for a Baseline that compares them;
	// otherwise once the pass is written, so a refused start reads none.
	var fingerprints []store.ReviewPassFingerprint
	readFirst := baselineReadsFingerprints(preset)
	fingerprinted := false
	if readFirst {
		fingerprints, fingerprinted = s.pinFingerprints(ctx, l, dir, pass, pinned)
	}
	baseline, err := s.decideBaseline(ctx, preset, in, fingerprints)
	if err != nil {
		return s.stuck(ctx, l, loop, "Legato could not start the review pass: "+err.Error())
	}
	record.BaselinePass = &baseline.Pass
	fingerprint := s.configFingerprint(ctx, preset, settings)
	if record.ConfigFingerprint, err = encodeConfigFingerprint(fingerprint); err != nil {
		return err
	}
	widen, err := s.wideningInput(ctx, in, baseline, fingerprint)
	if err != nil {
		return s.stuck(ctx, l, loop, "Legato could not start the review pass: "+err.Error())
	}
	plan, err := planReviewPass(ctx, preset, widen)
	if err != nil {
		return s.stuck(ctx, l, loop, "Legato could not start the review pass: "+err.Error())
	}
	manifest := s.startManifest(ctx, preset, l.TaskID, skip, plan)
	if record.Manifest, err = encodeManifest(manifest); err != nil {
		return err
	}
	before := *loop
	loop.Pass, loop.Phase, loop.QueuedAt, loop.Reason = pass, ReviewPhaseReviewing, "", ""
	if l.CountChecks && loop.ChecksHeads != checkHeads(pinned) {
		// The checks of the heads this pass reviews, read now.
		s.readChecks(ctx, l, loop, pinned)
	}
	// The pass and the loop that names it are written together: a crash
	// between them would leave a pass the loop does not know, pinned again
	// under its number on every tick.
	loop.UpdatedAt = s.now()
	if err := s.db.StartHandoffReviewPass(ctx, record, pinned, *loop, cfg.MaxConcurrent); err != nil {
		*loop = before
		return s.passRefused(ctx, l, loop, pass, err)
	}
	s.setWaiting(l.TaskID, "")
	if !readFirst {
		s.recordFingerprints(ctx, l, dir, pass, pinned)
	} else if fingerprinted {
		s.storeFingerprints(ctx, l, pass, fingerprints)
	}
	// A new pass: its reviewer has not died yet.
	// codeeval-ignore lost-errors/log-and-continue: the pass has started; a death count not reset only brings the stuck limit nearer, and the next pass resets it
	if _, err := s.db.UpdateHostedReviewLoop(ctx, l.TaskID, func(t *store.ReviewLoopTx) error {
		t.Loop.PassDeaths = 0
		return nil
	}); err != nil {
		log.Printf("review passes: %s: %v", l.TaskID, err)
	}
	s.changed(l.TaskID)
	l.stage(ctx, ReviewStagePass)
	s.keepDraft(ctx, l, nil, draftWhyPass)
	// The author's work is up for review; the reviewer reviews again, a
	// resumed one that finished the pass before included.
	publishMilestone(s.opts.Bus, events.WorkMilestonePayload{TaskID: l.AuthorTaskID,
		Stage: store.WorkStageReviewing, Reason: fmt.Sprintf("review pass %d", pass)})
	publishMilestone(s.opts.Bus, events.WorkMilestonePayload{TaskID: s.reviewerTask(ctx, l.TaskID), Slot: SlotReviewer,
		Stage: store.WorkStageReviewing, Reason: fmt.Sprintf("pass %d", pass), Back: true})
	brief, err := s.brief(ctx, l, pass, pinned, settings, skip.Decision.Rebases)
	if err != nil {
		return s.unable(ctx, l, loop, record, "Legato could not write the reviewer's brief: "+err.Error())
	}
	// The prompt is recorded before the reviewer is given it: a re-brief
	// sends exactly these bytes.
	if err := s.recordPrompt(ctx, l.TaskID, pass, manifest, brief); err != nil {
		return s.unable(ctx, l, loop, record, "Legato could not record the reviewer's brief: "+err.Error())
	}
	// The reviewer runs in the reviewer slot of the loop's card: the work's
	// own card when it has one (LEG-774), else the loop's host task.
	handle, err := runReviewer(ctx, preset, ReviewRunnerInput{ReviewStageInput: in, Group: plan.Group, Brief: brief.Text,
		Card: s.reviewerTask(ctx, l.TaskID), Usage: s.passUsage(ctx, loop.LoopID, pass), Agents: s.opts.Agents})
	if err != nil {
		return s.unable(ctx, l, loop, record, "the reviewer could not start: "+err.Error())
	}
	if handle.ExecutionID != "" {
		record.ExecutionID = handle.ExecutionID
		_ = s.db.UpdateHandoffReviewPass(ctx, record)
	}
	return nil
}

// passRefused is a pass start the store refused: every reviewer slot
// taken since the check (the loop waits), a pull request another loop
// claimed since (stuck, naming it; a layer added later is claimed when it
// is added), or a pass in flight.
func (s *ReviewPassService) passRefused(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, pass int, err error) error {
	if errors.Is(err, store.ErrReviewSlotsFull) {
		return s.waitForReviewer(ctx, loop)
	}
	var active *ReviewLoopActiveError
	if errors.As(s.refusal(ctx, err), &active) {
		return s.stuck(ctx, l, loop, fmt.Sprintf("another review loop reviews #%d: %s (%s)%s", active.PR, active.Name, active.Link, loopNamed(active.LoopID)))
	}
	return s.startRefused(ctx, loop, pass, err)
}

// watchReviewer makes a reviewer that ran past its time, or ended without
// submitting, unable.
func (s *ReviewPassService) watchReviewer(ctx context.Context, l ReviewLoop, loop *store.HandoffReview) error {
	pass, err := s.db.GetHandoffReviewPass(ctx, l.TaskID, loop.Pass)
	if err != nil {
		return err
	}
	if pass.State == ReviewPassSubmitted {
		return s.post(ctx, l.TaskID) // a post that failed, tried again
	}
	if pass.State != ReviewPassReviewing {
		return nil
	}
	started, _ := time.Parse(time.RFC3339, pass.StartedAt)
	if limit := s.config().PassTimeout; limit > 0 && s.opts.Now().Sub(started) > limit {
		return s.unable(ctx, l, loop, *pass, fmt.Sprintf("the reviewer ran past %s", limit))
	}
	if session, err := s.opts.Agents.GetAgentSessionInSlot(ctx, s.reviewerTask(ctx, l.TaskID), SlotReviewer); err != nil || session == nil {
		return s.reviewerDied(ctx, l, loop, *pass)
	}
	return nil
}

// reviewerDied runs a pass whose reviewer exited without submitting once
// more, at the same pins and under the same number, so it uses no pass (a
// crash, or Legato restarting mid-pass), on exactly the prompt the pass
// recorded (one written again for a pass from before LEG-1075); a second
// death of the same pass makes the loop stuck, so a broken reviewer never
// loops (spec LEG-559 D1).
func (s *ReviewPassService) reviewerDied(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, pass store.HandoffReviewPass) error {
	rec, err := s.db.GetReviewLoop(ctx, loop.LoopID)
	if err != nil {
		return err
	}
	if rec.PassDeaths > 0 {
		return s.unable(ctx, l, loop, pass, fmt.Sprintf("the reviewer of pass %d exited twice without submitting", pass.Pass))
	}
	if _, err := s.db.UpdateReviewLoop(ctx, rec.ID, rec.Rev, func(t *store.ReviewLoopTx) error {
		t.Loop.PassDeaths = 1
		return nil
	}); err != nil {
		return err
	}
	log.Printf("review passes: %s: the reviewer of pass %d exited without submitting; running the pass once more at the same pins", l.TaskID, pass.Pass)
	pinned, err := s.db.ListHandoffReviewPRs(ctx, l.TaskID, pass.Pass)
	if err != nil {
		return err
	}
	settings, err := passSettings(pass, loopSettings(loop, s.config().Defaults))
	if err != nil {
		return err
	}
	var brief string
	if pass.Prompt != nil {
		brief = *pass.Prompt
	} else {
		written, err := s.brief(ctx, l, pass.Pass, pinned, settings, nil)
		if err != nil {
			return s.unable(ctx, l, loop, pass, "Legato could not write the reviewer's brief: "+err.Error())
		}
		brief = written.Text
	}
	preset, err := s.passPreset(ctx, l.TaskID)
	if err != nil {
		return s.unable(ctx, l, loop, pass, "the reviewer could not start again: "+err.Error())
	}
	in := ReviewRunnerInput{ReviewStageInput: s.stageInput(l, pass.Pass, pinned, settings, pass.Checkout), Group: reviewGroupOf(pinned), Brief: brief,
		Card: s.reviewerTask(ctx, l.TaskID), Again: true, Usage: s.passUsage(ctx, loop.LoopID, pass.Pass), Agents: s.opts.Agents}
	handle, err := runReviewer(ctx, preset, in)
	if err != nil {
		return s.unable(ctx, l, loop, pass, "the reviewer could not start again: "+err.Error())
	}
	// The pass's time starts again, and the new reviewer is the one that
	// submits it.
	pass.StartedAt = s.now()
	if handle.ExecutionID != "" {
		pass.ExecutionID = handle.ExecutionID
	}
	if err := s.db.UpdateHandoffReviewPass(ctx, pass); err != nil {
		return err
	}
	s.changed(l.TaskID)
	return nil
}

// windowStart is the pass a loop's current pass window began at: its pass
// limit counts the passes since (spec LEG-559: the window resets at each
// approval, and Another pass raises only the current window). 0 for a loop
// with no record.
func (s *ReviewPassService) windowStart(ctx context.Context, loopID string) int {
	if loopID == "" {
		return 0
	}
	rec, err := s.db.GetReviewLoop(ctx, loopID)
	if err != nil {
		return 0
	}
	return rec.WindowStart
}

// unable ends a pass and makes the review stuck: nothing more of it is
// posted (a pass GitHub refused keeps the reviews of layers posted before),
// and it no longer holds a reviewer slot.
func (s *ReviewPassService) unable(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, pass store.HandoffReviewPass, reason string) error {
	_ = s.opts.Agents.KillAgentInSlot(ctx, s.reviewerTask(ctx, l.TaskID), SlotReviewer)
	pass.State, pass.Reason, pass.EndedAt = ReviewPassUnable, reason, s.now()
	s.setWaiting(l.TaskID, "")
	loop.Phase, loop.Reason, loop.QueuedAt, loop.UpdatedAt = ReviewPhaseStuck, reason, "", s.now()
	if err := s.db.UpdateHandoffReviewPassWithLoop(ctx, pass, *loop); err != nil {
		return err
	}
	s.changed(l.TaskID)
	return nil
}

// stuck stops the loop for the person, who decides what comes next.
func (s *ReviewPassService) stuck(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, reason string) error {
	s.setWaiting(l.TaskID, "")
	loop.Phase, loop.Reason, loop.QueuedAt = ReviewPhaseStuck, reason, ""
	return s.saveChanged(ctx, loop)
}

func (s *ReviewPassService) save(ctx context.Context, loop *store.HandoffReview) error {
	loop.UpdatedAt = s.now()
	return s.db.SaveHandoffReview(ctx, *loop)
}

// saveChanged saves a loop whose phase changed, and says so.
func (s *ReviewPassService) saveChanged(ctx context.Context, loop *store.HandoffReview) error {
	if err := s.save(ctx, loop); err != nil {
		return err
	}
	s.changed(loop.TaskID)
	return nil
}

// changed tells the callers a loop changed.
func (s *ReviewPassService) changed(taskID string) {
	for _, caller := range s.callers {
		caller.Changed(taskID)
	}
}

// passReviewMarker is the marker of a pass's review of a pull request,
// keyed by its loop's marker key: the loop's own ID, or a converted loop's
// old task ID, so two loops on one task never share a marker. A pass
// pinned again after a discard (Attempt > 0) has markers of its own, so a
// review a discarded attempt left on GitHub is never taken for its own.
func passReviewMarker(pass store.HandoffReviewPass, number int) string {
	if pass.Attempt > 0 {
		return fmt.Sprintf("%s/pass-%d.%d/pr-%d", pass.MarkerKey, pass.Pass, pass.Attempt, number)
	}
	return fmt.Sprintf("%s/pass-%d/pr-%d", pass.MarkerKey, pass.Pass, number)
}

// rulingMarker is the marker of a pass's ruling replied in a finding's
// thread. Like passReviewMarker, a pass pinned again after a discard has
// markers of its own, so a reply a discarded attempt left is never taken
// for the ruling of the attempt that replaced it.
func rulingMarker(pass store.HandoffReviewPass, findingID string) CommentMarker {
	if pass.Attempt > 0 {
		return CommentMarker{Kind: MarkerRuling, Key: fmt.Sprintf("%s/pass-%d.%d/%s", pass.MarkerKey, pass.Pass, pass.Attempt, findingID)}
	}
	return CommentMarker{Kind: MarkerRuling, Key: fmt.Sprintf("%s/pass-%d/%s", pass.MarkerKey, pass.Pass, findingID)}
}

// Later reviews of a pass's pull request, each with a marker of its own in
// the legato-review-pass space, apart from the pass's review: the publisher
// matches a marker's whole line, so one kind is never taken for another.
const (
	// LaterApprove is the APPROVE posted once a clean pass's failing
	// checks settle (approveSettled).
	LaterApprove = "checks"
	// LaterHeldComment is the COMMENT a clean pass posts in place of an
	// APPROVE that is held for the operator's sign-off (a later spec).
	LaterHeldComment = "held"
)

// laterReviewMarker is the marker of a later review of a pass's pull
// request: kind is LaterApprove or LaterHeldComment.
func laterReviewMarker(pass store.HandoffReviewPass, number int, kind string) string {
	return passReviewMarker(pass, number) + "/" + kind
}

// pinRef is the ref a pass's pinned head is kept under.
func pinRef(taskID string, pass, number int) string {
	return fmt.Sprintf("refs/legato/review/%s/%d/%d", taskID, pass, number)
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	if sha == "" {
		return "nothing"
	}
	return sha
}

// ErrNotTheReviewer refuses a submission from a session that is not the
// loop's running reviewer.
var ErrNotTheReviewer = errors.New("only the card's reviewer submits a review")

// tellAuthor queues a line for the loop's author agent; a person (no author
// task) is told on GitHub only, so there is nothing to queue.
func (s *ReviewPassService) tellAuthor(ctx context.Context, l ReviewLoop, message string) error {
	if l.AuthorTaskID == "" {
		return nil
	}
	if err := s.opts.Agents.QueueMessage(ctx, l.AuthorTaskID, message); err != nil {
		return err
	}
	if rec, err := s.db.CurrentReviewLoop(ctx, l.TaskID); err == nil {
		noteAuthorUsage(ctx, s.db, rec)
	}
	return nil
}

// approvalHeld says the sign-off seam holds legato-reviews' approval of a
// loop's pull request (ReviewPassOptions.HoldApproval).
func (s *ReviewPassService) approvalHeld(ctx context.Context, loopID string, pr int) bool {
	return s.opts.HoldApproval != nil && s.opts.HoldApproval(ctx, loopID, pr)
}
