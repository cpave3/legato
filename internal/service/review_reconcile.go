package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// The review loop reconciler (LEG-732): what a single failed attempt left
// parked, put right. An author that cannot be told now is "not yet", never
// a failure: the loop waits for it to come back, and is stuck only after
// reviewAuthorWait. On the engine's first tick and every reviewReconcileEvery
// after, the reconciler
//
//   - resumes an interrupted author a loop waits for, as Resume does;
//   - lets a loop stuck only because its author could not be told go on,
//     once the author can be;
//   - sends an approved loop back to review when its run is paused at a
//     ready step and a head moved, and retries that step once the loop is
//     approved at the new heads (reconcileReady).
//
// Each thing it does is recorded on the loop (store.ReviewLoopFix), for its
// run page and the Shipping page.

const (
	// reviewAuthorWait is how long a loop waits for an author it could not
	// tell, from the first failure, or from the engine's start when that
	// is later: a restart is what usually took the author away.
	reviewAuthorWait = 10 * time.Minute
	// reviewReconcileEvery is how often the reconciler looks.
	reviewReconcileEvery = time.Minute
)

// reviewAuthorUntold opens the reason of a loop stuck because its author
// could not be told something.
const reviewAuthorUntold = "the author could not be told "

// What an author is told, in a reason and a fix.
const (
	ofFeedback = "of its feedback"
	ofPush     = "to push before review"
)

// authorAwaySummary is what a loop says while it waits for its author to
// come back.
const authorAwaySummary = "Waiting for the author to come back"

// ErrAgentNotBound is an agent that runs and has not bound its native
// endpoint yet: what it is sent now is not delivered.
var ErrAgentNotBound = errors.New("has not bound its native endpoint")

// errAuthorAway is an author that cannot be told now, and may be soon.
var errAuthorAway = errors.New("the author is away")

// reviewAuthorReach is what the engine asks of the agent service about an
// author before it tells it something.
type reviewAuthorReach interface {
	// AgentReachable says, without waiting, why a running agent cannot be
	// told anything now (ErrAgentNotBound); nil when it can.
	AgentReachable(ctx context.Context, taskID string) error
	ListInterruptedAgents(ctx context.Context) ([]InterruptedAgent, error)
	ResumeInterruptedAgent(ctx context.Context, taskID string, fresh bool) error
}

var _ reviewAuthorReach = (*agentService)(nil)

// AgentReachable says why the agent of a task cannot be sent a message now,
// without waiting for it as QueueMessage does; nil when it can.
func (a *agentService) AgentReachable(ctx context.Context, taskID string) error {
	session, err := slotSession(ctx, a.store, taskID)
	if err != nil {
		return err
	}
	if session.ChimeraEndpoint != nil && session.ChimeraSessionID != nil || !a.expectsNative(*session) {
		return nil
	}
	return fmt.Errorf("agent %s %w", taskID, ErrAgentNotBound)
}

func authorAway(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{errAuthorAway}, args...)...)
}

// reachAuthor brings a loop's author to where it can be told something: one
// not running is resumed, an interrupted one as Resume does. An error that
// is errAuthorAway is "not yet"; any other, an author that cannot be brought
// back. A person (no author task) needs nothing. Call with s.mu held.
func (s *ReviewPassService) reachAuthor(ctx context.Context, l ReviewLoop, loop *store.HandoffReview) error {
	if l.AuthorTaskID == "" {
		return nil
	}
	reach, _ := s.opts.Agents.(reviewAuthorReach)
	if _, err := s.opts.Agents.GetAgentSession(ctx, l.AuthorTaskID); err != nil {
		if err := s.bringBack(ctx, l, loop, reach); err != nil {
			return err
		}
	}
	if reach == nil {
		return nil
	}
	if err := reach.AgentReachable(ctx, l.AuthorTaskID); err != nil {
		return authorAway("%w", err)
	}
	return nil
}

// bringBack starts a loop's author that is not running again, interrupted or
// ended, not in a circle: one that was resumed and went again is left for
// reviewAuthorWait.
func (s *ReviewPassService) bringBack(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, reach reviewAuthorReach) error {
	agent, err := interruptedAuthor(ctx, reach, l.AuthorTaskID)
	if err != nil {
		return authorAway("looking for its interrupted agent: %w", err)
	}
	if agent != nil && !agent.Resumable {
		return fmt.Errorf("the author %s %s: it was interrupted, and %s", l.AuthorTaskID, authorUnresumable, agent.Reason)
	}
	if last, ok := s.resumedAt[l.AuthorTaskID]; ok && s.opts.Now().Sub(last) < reviewAuthorWait {
		return authorAway("agent %s was resumed at %s and went again", l.AuthorTaskID, last.UTC().Format("15:04 UTC"))
	}
	if agent != nil {
		return s.resumeInterrupted(ctx, l, loop, reach)
	}
	if err := l.resumeAuthor(ctx); err != nil {
		return err // nothing started
	}
	s.resumed(l)
	return nil
}

// resumed records that a loop's author was resumed now.
func (s *ReviewPassService) resumed(l ReviewLoop) {
	if s.resumedAt == nil {
		s.resumedAt = map[string]time.Time{}
	}
	s.resumedAt[l.AuthorTaskID] = s.opts.Now()
}

// resumeInterrupted resumes a loop's interrupted author as Resume does.
func (s *ReviewPassService) resumeInterrupted(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, reach reviewAuthorReach) error {
	s.resumed(l)
	if err := reach.ResumeInterruptedAgent(ctx, l.AuthorTaskID, false); err != nil {
		if errors.Is(err, ErrAgentNotResumable) || errors.Is(err, ErrAuthorNotResumable) {
			return fmt.Errorf("the author %s %s: %s", l.AuthorTaskID, authorUnresumable, reasonOf(err))
		}
		return authorAway("resuming agent %s: %w", l.AuthorTaskID, err)
	}
	s.fixed(ctx, loop, fmt.Sprintf("Resumed the author %s, which had been interrupted", l.AuthorTaskID))
	return nil
}

// interruptedAuthor is the interrupted agent of a task, nil for none.
func interruptedAuthor(ctx context.Context, reach reviewAuthorReach, taskID string) (*InterruptedAgent, error) {
	if reach == nil {
		return nil, nil
	}
	list, err := reach.ListInterruptedAgents(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].TaskID == taskID {
			return &list[i], nil
		}
	}
	return nil, nil
}

// reachAndTell tells a loop's author a line, reaching it first.
func (s *ReviewPassService) reachAndTell(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, message string) error {
	if err := s.reachAuthor(ctx, l, loop); err != nil {
		return err
	}
	if err := s.tellAuthor(ctx, l, message); err != nil {
		return authorAway("%w", err)
	}
	return nil
}

// notTold is a loop whose author could not be told of something (of its
// feedback, to push before review): it waits for the author to come back,
// and is stuck once reviewAuthorWait has passed, or at once when the author
// cannot be brought back. A loop that is stuck already stays as it is. Call
// with s.mu held.
func (s *ReviewPassService) notTold(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, of string, cause error) error {
	if kept, err := s.db.GetHandoffReview(ctx, l.TaskID); err != nil || kept == nil || kept.Phase == ReviewPhaseStuck {
		return err // the reconciler's try for a stuck loop
	}
	why := strings.TrimPrefix(cause.Error(), errAuthorAway.Error()+": ")
	from := loop.Phase
	if !errors.Is(cause, errAuthorAway) {
		loop.StuckFrom = from
		return s.stuck(ctx, l, loop, why)
	}
	now := s.opts.Now().UTC()
	if loop.AwaySince == "" {
		loop.AwaySince = now.Format(time.RFC3339)
		log.Printf("review passes: %s: waiting for the author %s to come back: %s", l.TaskID, l.AuthorTaskID, why)
	}
	if now.Sub(s.awayFrom(loop)) < reviewAuthorWait {
		if loop.AwayWhy == why {
			return s.save(ctx, loop)
		}
		loop.AwayWhy = why
		return s.saveChanged(ctx, loop)
	}
	loop.StuckFrom = from
	return s.stuck(ctx, l, loop, fmt.Sprintf("%s%s within %s: %s. Start or resume %s's agent: Legato then tells it, and the loop goes on by itself",
		reviewAuthorUntold, of, strings.TrimSuffix(reviewAuthorWait.String(), "0s"), strings.TrimSuffix(why, "."), l.AuthorTaskID))
}

// awayFrom is when a loop's wait for its author began: the first failure, or
// the engine's start when that is later.
func (s *ReviewPassService) awayFrom(loop *store.HandoffReview) time.Time {
	since, err := time.Parse(time.RFC3339, loop.AwaySince)
	if err != nil || s.started.After(since) {
		return s.started
	}
	return since
}

// told is a loop whose author was just told: if the loop waited for it to
// come back, that is recorded and over. Call with s.mu held.
func (s *ReviewPassService) told(ctx context.Context, l ReviewLoop, loop *store.HandoffReview, of string) {
	if loop.AwaySince == "" {
		return
	}
	s.fixed(ctx, loop, fmt.Sprintf("Told the author %s %s once it came back", l.AuthorTaskID, of))
	loop.AwaySince, loop.AwayWhy = "", ""
	if err := s.saveChanged(ctx, loop); err != nil {
		log.Printf("review passes: %s: %v", l.TaskID, err)
	}
}

// fixed records what the reconciler did about a loop, and logs it.
func (s *ReviewPassService) fixed(ctx context.Context, loop *store.HandoffReview, text string) {
	log.Printf("review passes: %s: %s", loop.TaskID, text)
	// codeeval-ignore lost-errors/log-and-continue: the fix is done and logged above; the row is only its note on the loop's page
	if err := s.db.AddReviewLoopFix(ctx, loop.LoopID, s.now(), text); err != nil {
		log.Printf("review passes: %s: recording it: %v", loop.TaskID, err)
	}
	s.changed(loop.TaskID)
}

// reconcileDue says whether the reconciler looks on this tick: the engine's
// first, and one a minute after.
func (s *ReviewPassService) reconcileDue() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.opts.Now()
	if s.started.IsZero() {
		s.started = now.UTC()
	}
	if !s.reconciledAt.IsZero() && now.Sub(s.reconciledAt) < reviewReconcileEvery {
		return false
	}
	s.reconciledAt = now
	return true
}

// owesAuthor says whether a loop still has something to tell its author: a
// pass's round, a routed item, or, waiting for its next pass, a nudge.
func (s *ReviewPassService) owesAuthor(ctx context.Context, loop *store.HandoffReview) bool {
	if loop.Phase == ReviewPhaseReady || (loop.Phase == ReviewPhaseWaitingForAuthor && loop.DeliveredPass < loop.Pass) {
		return true
	}
	items, err := currentItems(ctx, s.db, loop)
	if err != nil {
		return true
	}
	for _, item := range items {
		if routedItem(item.Kind) && !item.Delivered && item.Answer == "" {
			return true
		}
	}
	return false
}

// answers counts the items of a loop's pass its author must answer, nits
// aside: those answered, and those still open.
func (s *ReviewPassService) answers(ctx context.Context, loop *store.HandoffReview) (answered, open int, err error) {
	items, err := currentItems(ctx, s.db, loop)
	if err != nil {
		return 0, 0, err
	}
	for _, item := range items {
		switch {
		case item.Kind == ItemNit:
		case item.Answer == "":
			open++
		default:
			answered++
		}
	}
	return answered, open, nil
}

// settledAway clears a loop's wait for its author to come back once it has
// nothing left to tell it.
func (s *ReviewPassService) settledAway(ctx context.Context, loop *store.HandoffReview) error {
	if loop.AwaySince == "" || s.owesAuthor(ctx, loop) {
		return nil
	}
	loop.AwaySince, loop.AwayWhy = "", ""
	return s.saveChanged(ctx, loop)
}

// reconcileLogged is reconcileLoop, its error logged.
func (s *ReviewPassService) reconcileLogged(ctx context.Context, l ReviewLoop) {
	if err := s.reconcileLoop(ctx, l); err != nil {
		log.Printf("review passes: %s: reconciling: %v", l.TaskID, err)
	}
}

// reconcileLoop puts right what keeps a loop from its author. Call with s.mu
// held.
func (s *ReviewPassService) reconcileLoop(ctx context.Context, l ReviewLoop) error {
	if l.AuthorTaskID == "" {
		return nil
	}
	loop, err := s.db.GetHandoffReview(ctx, l.TaskID)
	if err != nil || loop == nil {
		return err
	}
	if rec := s.stewardRecord(ctx, l.TaskID); rec != nil && rec.Held {
		return nil // Stop watching: nothing is sent
	}
	switch loop.Phase {
	case ReviewPhaseStuck:
		return s.reconcileStuck(ctx, l, loop)
	case ReviewPhaseWaitingForAuthor:
		return s.reconcileFixing(ctx, l, loop)
	}
	return nil
}

// reconcileFixing resumes the author of a loop that waits for its fixes when
// it was interrupted after it was told of them. (One not told yet is brought
// back as it is told.)
func (s *ReviewPassService) reconcileFixing(ctx context.Context, l ReviewLoop, loop *store.HandoffReview) error {
	if loop.DeliveredPass < loop.Pass {
		return nil
	}
	_, open, err := s.answers(ctx, loop)
	if err != nil || open == 0 || !s.resumableAuthor(ctx, l) {
		return err
	}
	reach, _ := s.opts.Agents.(reviewAuthorReach)
	return s.bringBack(ctx, l, loop, reach)
}

// resumableAuthor says a loop's author agent is interrupted and can be
// resumed.
func (s *ReviewPassService) resumableAuthor(ctx context.Context, l ReviewLoop) bool {
	if _, err := s.opts.Agents.GetAgentSession(ctx, l.AuthorTaskID); err == nil {
		return false
	}
	reach, _ := s.opts.Agents.(reviewAuthorReach)
	agent, err := interruptedAuthor(ctx, reach, l.AuthorTaskID)
	return err == nil && agent != nil && agent.Resumable
}

// untoldFrom is the phase a loop stuck only because its author could not be
// told goes on in, "" for one stuck on anything else. A loop from before
// stuck_from was kept is known by its reason.
func (s *ReviewPassService) untoldFrom(ctx context.Context, loop *store.HandoffReview) string {
	if loop.StuckFrom != "" {
		return loop.StuckFrom
	}
	switch {
	case !untoldReason(loop.Reason):
		return ""
	case strings.HasPrefix(loop.Reason, reviewAuthorUntold+ofPush):
		return ReviewPhaseReady
	case s.stewardRecord(ctx, loop.TaskID) != nil && approvalStands(loop):
		return ReviewPhaseClean
	case loop.Pass == 0:
		return ReviewPhaseAuthor
	}
	return ReviewPhaseWaitingForAuthor
}

// untoldReason says a stuck loop's reason is an author that could not be
// told, or brought back to be told.
func untoldReason(reason string) bool {
	for _, opens := range []string{reviewAuthorUntold, ErrAuthorNotResumable.Error(), ErrCannotResumeAuthor.Error()} {
		if strings.HasPrefix(reason, opens) {
			return true
		}
	}
	return strings.HasPrefix(reason, "the author ") && strings.Contains(reason, authorUnresumable)
}

// reconcileStuck lets a loop stuck only because its author could not be
// told go on, once it is told, or answered everything untold. An author that
// ended is the operator's to start again; an interrupted one is resumed.
func (s *ReviewPassService) reconcileStuck(ctx context.Context, l ReviewLoop, stuck *store.HandoffReview) error {
	from := s.untoldFrom(ctx, stuck)
	if from == "" {
		return nil
	}
	loop := *stuck
	loop.Phase, loop.Reason, loop.StuckFrom, loop.AwaySince, loop.AwayWhy = from, "", "", "", ""
	did, err := s.unstick(ctx, l, &loop)
	if err != nil || did == "" {
		return err
	}
	if err := s.saveChanged(ctx, &loop); err != nil {
		return err
	}
	s.fixed(ctx, &loop, fmt.Sprintf(did, l.AuthorTaskID)+": the loop is no longer stuck")
	return nil
}

// unstick does what a loop stuck on its author needs before it goes on in
// loop's phase, and says what that was; "" while it cannot go on yet.
func (s *ReviewPassService) unstick(ctx context.Context, l ReviewLoop, loop *store.HandoffReview) (string, error) {
	if answered, err := s.answeredUntold(ctx, loop); err != nil {
		return "", err
	} else if answered {
		loop.DeliveredPass = loop.Pass
		return "The author %s answered everything, though it was never told", nil
	}
	if !s.authorBack(ctx, l, loop) {
		return "", nil
	}
	if !s.authorIdle(ctx, l.AuthorTaskID) {
		return "The author %s is back and at work, and is told once its turn ends", nil
	}
	if loop.Phase == ReviewPhaseReady {
		return "The author %s is back, and its next pass is due", nil
	}
	if err := s.tellOwed(ctx, l, loop); err != nil || s.owesAuthor(ctx, loop) {
		return "", err
	}
	return "Told the author %s, which could be told again", nil
}

// answeredUntold says a loop's author answered everything its pass asks of
// it: there is nothing left to tell it.
func (s *ReviewPassService) answeredUntold(ctx context.Context, loop *store.HandoffReview) (bool, error) {
	if loop.Phase != ReviewPhaseWaitingForAuthor {
		return false, nil
	}
	answered, open, err := s.answers(ctx, loop)
	return answered > 0 && open == 0, err
}

// authorBack says a stuck loop's author can be told something now, one that
// was interrupted resumed first. Any error is "not yet": the loop keeps its
// reason.
func (s *ReviewPassService) authorBack(ctx context.Context, l ReviewLoop, loop *store.HandoffReview) bool {
	_, err := s.opts.Agents.GetAgentSession(ctx, l.AuthorTaskID)
	if err != nil && !s.resumableAuthor(ctx, l) {
		return false
	}
	return s.reachAuthor(ctx, l, loop) == nil
}

// tellOwed tells a loop's author its round, then its routed items.
func (s *ReviewPassService) tellOwed(ctx context.Context, l ReviewLoop, loop *store.HandoffReview) error {
	if loop.Phase == ReviewPhaseWaitingForAuthor && loop.DeliveredPass < loop.Pass {
		if err := s.deliver(ctx, l, loop); err != nil {
			return err
		}
	}
	return s.deliverComments(ctx, l, loop)
}

// readyReconciler is a caller whose runs mark stacks ready.
type readyReconciler interface {
	reconcileReady(ctx context.Context)
}

// reconcileCallersReady has the callers put right their paused ready steps. Not
// under the engine's lock: it asks GitHub and runs workflows on.
func (s *ReviewPassService) reconcileCallersReady(ctx context.Context) {
	for _, caller := range s.callers {
		if c, ok := caller.(readyReconciler); ok {
			c.reconcileReady(ctx)
		}
	}
}

// reconcileReady puts right the runs paused at a github.pr.ready step that a
// push after the approval refused (not_approved_at_heads): nothing after
// such a step reviews the new head.
func (c *ReviewRunCaller) reconcileReady(ctx context.Context) {
	retry, ok := c.workflows.(stepRetrier)
	if !ok || c.opts.GitHub == nil {
		return
	}
	open, err := c.engine.db.ListOpenReviewLoops(ctx)
	if err != nil {
		log.Printf("review passes: the loops paused at ready: %v", err)
		return
	}
	for i := range open {
		if err := c.retryReady(ctx, &open[i], retry); err != nil && !errors.Is(err, store.ErrWorkflowStateConflict) {
			log.Printf("review passes: the paused ready step of %s, trying again: %v", open[i].RunID, err)
		}
	}
}

// stepRetrier retries a run's paused step (WorkflowService).
type stepRetrier interface {
	Retry(ctx context.Context, runID, stepID string, force bool) (*store.WorkflowRunView, error)
}

// retryReady runs the ready step a loop's run is paused at again, once it
// may (readyAgain), and at most once per approval: the approval is recorded
// as a fix before the step runs again, and an approval already recorded is
// not run again. A new clean pass, or a layer's APPROVE posted once its
// check settled, is a new approval.
func (c *ReviewRunCaller) retryReady(ctx context.Context, rec *store.ReviewLoop, retry stepRetrier) error {
	step, ok := c.pausedAtReady(ctx, rec)
	if !ok {
		return nil
	}
	if again, err := c.readyAgain(ctx, rec, step); err != nil || !again {
		return err
	}
	text := fmt.Sprintf("Approved at pass %d's heads (%s): ran the paused ready step again", rec.CleanPass, c.approvalOf(ctx, rec))
	if c.fixRecorded(ctx, rec.ID, text) {
		return nil // run again once for this approval already
	}
	c.engine.fixed(ctx, &store.HandoffReview{TaskID: rec.HostTask, LoopID: rec.ID}, text)
	_, err := retry.Retry(ctx, rec.RunID, step.Path, false)
	return err
}

// approvalOf names an approval by each layer's review in the clean pass:
// "#21 APPROVE, #22 kept".
func (c *ReviewRunCaller) approvalOf(ctx context.Context, rec *store.ReviewLoop) string {
	pins, _ := c.engine.db.ListHandoffReviewPRs(ctx, rec.HostTask, rec.CleanPass)
	parts := make([]string, 0, len(pins))
	for _, pin := range pins {
		parts = append(parts, fmt.Sprintf("#%d %s", pin.Number, pin.Event))
	}
	return strings.Join(parts, ", ")
}

// fixRecorded says whether a loop's recent fixes hold text.
func (c *ReviewRunCaller) fixRecorded(ctx context.Context, loopID, text string) bool {
	fixes, err := c.engine.db.ListReviewLoopFixes(ctx, loopID, 50)
	if err != nil {
		return true // unknown: not run again on it
	}
	for _, fix := range fixes {
		if fix.Text == text {
			return true
		}
	}
	return false
}

// pausedAtReady is the ready step a loop's run is paused at, refused
// because the stack was not approved at its heads; false for none.
func (c *ReviewRunCaller) pausedAtReady(ctx context.Context, rec *store.ReviewLoop) (store.WorkflowStep, bool) {
	if rec.OwnerKind != store.ReviewLoopOwnerRun || rec.RunID == "" {
		return store.WorkflowStep{}, false
	}
	view, err := c.engine.db.GetWorkflowRun(ctx, rec.RunID)
	if err != nil || view.Run.Status != "waiting" {
		return store.WorkflowStep{}, false
	}
	for _, step := range view.Steps {
		if step.Path == view.Run.CurrentStepID && readyPaused(step) {
			return step, true
		}
	}
	return store.WorkflowStep{}, false
}

// readyPaused says a step is a ready step paused because the stack was not
// approved at its heads.
func readyPaused(step store.WorkflowStep) bool {
	return step.ExecutorType == ReviewReadyStepType && step.Status == WorkflowStepPaused && step.ErrorCode == ReviewRefusalNotApprovedAtHeads
}

// stepReviewsMoved says a stored step's inputs ask for on_moved review.
func stepReviewsMoved(step store.WorkflowStep) bool {
	with := map[string]any{}
	if step.ResolvedInputsJSON != "" && json.Unmarshal([]byte(step.ResolvedInputsJSON), &with) != nil {
		return false
	}
	return reviewsMoved(ResolvedWorkflowStep{With: with})
}

// readyAgain says whether a paused ready step may run again: the loop is
// approved at GitHub's heads. One approved at a head that moved goes back to
// review instead. An approval withheld or held stays paused: the code is the
// same, the heads are not. A gated loop's step stays the operator's only
// when running it again would mark ready heads no brief was about: a pass
// the run has not read, and a step without on_moved review, which would
// not send it through its brief first.
func (c *ReviewRunCaller) readyAgain(ctx context.Context, rec *store.ReviewLoop, step store.WorkflowStep) (bool, error) {
	loop, err := c.engine.db.GetHandoffReview(ctx, rec.HostTask)
	if err != nil || loop == nil || loop.LoopID != rec.ID || !confirmed(loop) {
		return false, err // on its way through review
	}
	moved, err := c.movedLayer(ctx, rec)
	if err != nil {
		return false, err
	}
	if moved != "" {
		if stewarding(rec) {
			return false, nil // its watch goes back to review itself
		}
		// As an on_moved ready step does, its brief stale too.
		if _, err := c.readyMoved(ctx, rec); err != nil {
			return false, err
		}
		c.engine.fixed(ctx, loop, fmt.Sprintf("%s, while the run was paused at ready: sent back for pass %d", moved, loop.Pass+1))
		return false, nil
	}
	if approved, err := c.approvedAtHeads(ctx, rec); err != nil || !approved {
		return false, err
	}
	if rec.Brief && humanGate(rec) == HumanGateReady && c.passUnread(ctx, rec.RunID, rec) && !stepReviewsMoved(step) {
		c.engine.fixed(ctx, loop, "Approved again at the new heads. The brief you worked through is about an earlier head, so marking the stack ready stays yours: Retry the ready step")
		return false, nil
	}
	return true, nil
}

// approvedAtHeads says every open layer is approved at its head; an approval
// withheld or held is not.
func (c *ReviewRunCaller) approvedAtHeads(ctx context.Context, rec *store.ReviewLoop) (bool, error) {
	_, err := c.engine.approvedOpenLayers(ctx, rec, c.github(ctx, rec.Repo))
	var refused *WorkflowStepError
	if errors.As(err, &refused) {
		return false, nil
	}
	return err == nil, err
}

// movedLayer says which open layer's head on GitHub is not the one the loop
// was approved at, "" for none.
func (c *ReviewRunCaller) movedLayer(ctx context.Context, rec *store.ReviewLoop) (string, error) {
	layers, err := c.engine.db.ListReviewLoopPRs(ctx, rec.ID)
	if err != nil {
		return "", err
	}
	for _, layer := range layers {
		pr, state, err := c.github(ctx, rec.Repo).PullRequest(ctx, rec.Repo, layer.Number)
		if err != nil {
			return "", fmt.Errorf("reading #%d: %w", layer.Number, err)
		}
		if state == "open" && pr.HeadSHA != layer.CleanHead {
			return fmt.Sprintf("#%d moved to %s after the approval at %s", layer.Number, short(pr.HeadSHA), short(layer.CleanHead)), nil
		}
	}
	return "", nil
}

// Details is where the ready step's loop stands, with what the reconciler
// did about it, for the run page of a paused one.
func (e reviewReadyExecutor) Details(ctx context.Context, attempt store.WorkflowStepAttempt) any {
	caller := e.steps.current()
	if caller == nil || attempt.Status == "succeeded" {
		return nil
	}
	return caller.loopDetails(ctx, attempt.TaskID)
}
