package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	gh "github.com/cpave3/legato/internal/engine/github"
	"github.com/cpave3/legato/internal/engine/store"
)

// PRWaitStepType is the step that waits for a pull request to merge, or
// close (LEG-540).
const PRWaitStepType = "github.pr.wait"

// A pull request's states, as the wait step reads them.
const (
	PRStateOpen   = "open"
	PRStateClosed = "closed"
	PRStateMerged = "merged"
)

// errPRClosedUnmerged is a pull request a wait for its merge can never see
// merge.
var errPRClosedUnmerged = errors.New("closed without merging")

// PRState is where a pull request stands.
type PRState struct {
	// State is PRStateOpen, PRStateClosed or PRStateMerged.
	State    string
	MergedAt string
	URL      string
	// Read is the whole read, which the wait keeps as where the pull
	// request stands (recordPRStatuses).
	Read *PRWatch
}

// PRStateReader reads a pull request's state from GitHub.
type PRStateReader interface {
	PullRequestState(ctx context.Context, repo string, number int) (PRState, error)
}

// GitHubPRStates reads pull requests' states with Legato's read-only GitHub
// client.
type GitHubPRStates struct{ Client *gh.Client }

func (g GitHubPRStates) PullRequestState(_ context.Context, repo string, number int) (PRState, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" {
		return PRState{}, fmt.Errorf("repository %q is not owner/name", repo)
	}
	pulls, err := g.Client.ReadPulls(owner, name, []int{number})
	if err != nil {
		return PRState{}, err
	}
	read := watchOf(pulls[0])
	state := PRState{State: read.State, URL: read.URL, Read: &read}
	if pulls[0].MergedAt != nil {
		state.MergedAt = *pulls[0].MergedAt
	}
	return state, nil
}

// PRWaitExecutor is github.pr.wait: it reads the pull request when the step
// starts, and waits on WorkflowService.CheckPRWaits when it is still open.
// What a read said is kept as where the pull request stands, for every
// surface (pr_status); the kinds of what blocked it last are kept in memory,
// to tell a change.
type PRWaitExecutor struct {
	reader PRStateReader
	// db keeps the reads; the workflow service gives it its store.
	db *store.Store
	mu sync.Mutex
	// bus hears of a read that differs (StartPRWaitLoop).
	bus  *events.Bus
	seen map[string]string
	// now is the clock an orphaned attempt's age is read by.
	now func() time.Time
}

// NewPRWaitExecutor waits on the pull requests reader reads.
func NewPRWaitExecutor(reader PRStateReader) *PRWaitExecutor {
	return &PRWaitExecutor{reader: reader, seen: map[string]string{}, now: time.Now}
}

// SetClock replaces the clock an orphaned attempt's age is read by.
func (e *PRWaitExecutor) SetClock(now func() time.Time) { e.now = now }

// remember keeps what blocks an attempt's pull request, and says whether
// that changes what its needs-you item says: a first read, or a blocker
// that starts or ends.
func (e *PRWaitExecutor) remember(ctx context.Context, attemptID string, target prWait) bool {
	kinds := ""
	if e.db != nil {
		if status, ok := prStatuses(ctx, e.db, target.repo, []int{target.number})[target.number]; ok {
			kinds = status.Verdict().Kinds()
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	old, ok := e.seen[attemptID]
	e.seen[attemptID] = kinds
	return !ok || old != kinds
}

func (e *PRWaitExecutor) forget(attemptID string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.seen, attemptID)
}

func (e *PRWaitExecutor) Type() string { return PRWaitStepType }

func (e *PRWaitExecutor) Cancel(context.Context, store.WorkflowStepAttempt) error { return nil }

func (e *PRWaitExecutor) Start(ctx context.Context, step ResolvedWorkflowStep) (WorkflowExecutionResult, error) {
	target, err := prWaitTarget(step.With)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	outputs, done, err := e.check(ctx, target)
	if err != nil {
		return WorkflowExecutionResult{}, err
	}
	if done {
		return WorkflowExecutionResult{Status: "succeeded", Outputs: outputs}, nil
	}
	if step.AttemptID != "" {
		e.remember(ctx, step.AttemptID, target)
	}
	return WorkflowExecutionResult{Status: WorkflowStepWaiting}, nil
}

// prWait is what a step waits for.
type prWait struct {
	repo   string
	number int
	until  string
}

func prWaitTarget(with map[string]any) (prWait, error) {
	repo, err := workflowString(with, "repo", true)
	if err != nil {
		return prWait{}, err
	}
	number, err := strconv.Atoi(fmt.Sprint(with["pr_number"]))
	if err != nil || number <= 0 {
		return prWait{}, fmt.Errorf("pr_number must be a pull request's number, not %v", with["pr_number"])
	}
	until, _ := workflowString(with, "until", false)
	switch until = strings.TrimSpace(until); until {
	case "":
		until = PRStateMerged
	case PRStateMerged, PRStateClosed:
	default:
		return prWait{}, fmt.Errorf("until must be merged or closed, not %q", until)
	}
	return prWait{repo: strings.TrimSpace(repo), number: number, until: until}, nil
}

// check reads the pull request and keeps the read: its outputs and true
// when the wait is over, an error when it can never be (closed without merging,
// waiting for the merge).
func (e *PRWaitExecutor) check(ctx context.Context, target prWait) (map[string]any, bool, error) {
	if e.reader == nil {
		return nil, false, errors.New("waiting for a pull request needs Legato's GitHub access")
	}
	at := time.Now()
	state, err := e.reader.PullRequestState(ctx, target.repo, target.number)
	if err != nil {
		return nil, false, fmt.Errorf("reading %s#%d: %w", target.repo, target.number, err)
	}
	if state.Read != nil && e.db != nil {
		e.mu.Lock()
		bus := e.bus
		e.mu.Unlock()
		recordPRStatuses(ctx, e.db, bus, target.repo, at, []PRWatch{*state.Read})
	}
	switch state.State {
	case PRStateMerged:
	case PRStateClosed:
		if target.until == PRStateMerged {
			return nil, false, fmt.Errorf("pull request %s#%d %w", target.repo, target.number, errPRClosedUnmerged)
		}
	default:
		return nil, false, nil
	}
	return map[string]any{
		"state": state.State, "merged": state.State == PRStateMerged, "merged_at": state.MergedAt, "url": state.URL,
	}, true, nil
}

// CheckPRWaits reads the pull request of every github.pr.wait step that
// waits, and completes (or fails) the steps whose wait is over, stopping
// the agent Resume agent started for the run (stopResumedAgent). A read
// that fails leaves the step waiting for the next check.
func (s *WorkflowService) CheckPRWaits(ctx context.Context) error {
	_, err := s.checkPRWaits(ctx)
	return err
}

// PRWaitChangedKind marks the EventWorkflowChanged of a waiting pull
// request whose state changed what its needs-you item says, or ended its
// wait (merged or closed), so Attention drops the item.
const PRWaitChangedKind = "pr_wait"

// checkPRWaits is CheckPRWaits, and the runs whose waiting pull request
// changed what their needs-you item says or whose wait ended. CompleteWaiting
// and FailWaiting publish the step's own change (workflow_events.go); a
// change to the item while the step still waits is only this.
func (s *WorkflowService) checkPRWaits(ctx context.Context) ([]string, error) {
	executor, ok := s.executors[PRWaitStepType].(*PRWaitExecutor)
	if !ok {
		return nil, nil
	}
	s.adoptOrphanedPRWaits(ctx, executor)
	attempts, err := s.WaitingAttempts(ctx, PRWaitStepType)
	if err != nil {
		return nil, err
	}
	var errs []error
	var changed []string
	for _, attempt := range attempts {
		with, err := s.attemptWith(ctx, attempt)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		target, err := prWaitTarget(with)
		if err == nil {
			var outputs map[string]any
			var done bool
			outputs, done, err = executor.check(ctx, target)
			if err == nil && !done {
				if executor.remember(ctx, attempt.ID, target) {
					changed = append(changed, attempt.RunID)
				}
				continue
			}
			if err == nil {
				_, err = s.CompleteWaiting(ctx, attempt.RunID, attempt.Path, attempt.ID, outputs)
				if errors.Is(err, store.ErrWorkflowStateConflict) {
					continue // another Legato completed it
				}
				var recorded *StepRecordedError
				if err == nil || errors.As(err, &recorded) {
					executor.forget(attempt.ID)
					s.stopResumedAgent(ctx, attempt)
					changed = append(changed, attempt.RunID)
				}
				errs = append(errs, err)
				continue
			}
			// A read that failed is tried again; a PR that can never
			// satisfy the wait fails the step.
			if !errors.Is(err, errPRClosedUnmerged) {
				log.Printf("workflows: %s: %v", attempt.Path, err)
				continue
			}
		}
		_, failErr := s.FailWaiting(ctx, attempt.RunID, attempt.Path, attempt.ID, err.Error())
		if failErr != nil && !errors.Is(failErr, store.ErrWorkflowStateConflict) {
			errs = append(errs, failErr)
		}
		if failErr == nil {
			executor.forget(attempt.ID)
			s.stopResumedAgent(ctx, attempt)
			changed = append(changed, attempt.RunID)
		}
	}
	return changed, errors.Join(errs...)
}

// prWaitOrphanAge is how long a github.pr.wait attempt may stay running
// before a check takes it for one no process will finish. Its start is
// one read of GitHub, bounded by the client's 30-second timeout, so a live
// start never lasts this long.
const prWaitOrphanAge = advanceClaimStale

// adoptOrphanedPRWaits makes every github.pr.wait attempt left running
// longer than prWaitOrphanAge wait, so the check after it reads its pull
// request again (LEG-790). An attempt is written running before its
// start reads GitHub, and every outcome of that read is written after it:
// a process that stops, or whose context ends, mid-read writes none, and
// only waiting attempts are checked. The start only reads, so treating
// the attempt as waiting loses nothing.
func (s *WorkflowService) adoptOrphanedPRWaits(ctx context.Context, executor *PRWaitExecutor) {
	if s.recordOnly {
		return
	}
	running, err := s.store.ListWorkflowAttemptsByExecutor(ctx, PRWaitStepType, "running")
	if err != nil {
		log.Printf("workflows: running pull request waits: %v", err)
		return
	}
	for _, attempt := range running {
		started, ok := parseStoreTime(attempt.StartedAt)
		if !ok || executor.now().Sub(started) < prWaitOrphanAge {
			continue
		}
		if err := s.store.WaitWorkflowStepOnService(ctx, attempt.RunID, attempt.Path, attempt.ID); err != nil {
			if !errors.Is(err, store.ErrWorkflowStateConflict) {
				log.Printf("workflows: taking up %s of %s, left running: %v", attempt.Path, attempt.RunID, err)
			}
			continue
		}
		log.Printf("workflows: %s of %s was left running since %s: checking its pull request again", attempt.Path, attempt.RunID, attempt.StartedAt)
		s.changed(ctx, attempt.RunID, attempt.Path, WorkflowChangeStepWaiting)
	}
}

// attemptWith is the resolved with of an attempt's step.
func (s *WorkflowService) attemptWith(ctx context.Context, attempt store.WorkflowStepAttempt) (map[string]any, error) {
	view, err := s.store.GetWorkflowRun(ctx, attempt.RunID)
	if err != nil {
		return nil, err
	}
	for _, step := range view.Steps {
		if step.Path == attempt.Path {
			var with map[string]any
			if err := json.Unmarshal([]byte(step.ResolvedInputsJSON), &with); err != nil {
				return nil, fmt.Errorf("step %s: %w", step.Path, err)
			}
			return with, nil
		}
	}
	return nil, fmt.Errorf("run %s has no step %s", attempt.RunID, attempt.Path)
}

// prWaitEventGap is the least time between two checks a PR refresh starts:
// a sync that refreshes many cards publishes many events.
const prWaitEventGap = 30 * time.Second

// StartPRWaitLoop checks the waiting github.pr.wait steps at once, after
// each refresh of a card's pull requests (EventPRStatusUpdated, at most every
// prWaitEventGap), and every interval. It returns a function that stops it.
func (s *WorkflowService) StartPRWaitLoop(ctx context.Context, bus *events.Bus, every time.Duration) func() {
	ctx, cancel := context.WithCancel(ctx)
	var refreshed <-chan events.Event
	if bus != nil {
		refreshed = bus.Subscribe(events.EventPRStatusUpdated)
		if executor, ok := s.executors[PRWaitStepType].(*PRWaitExecutor); ok {
			executor.mu.Lock()
			executor.bus = bus
			executor.mu.Unlock()
		}
	}
	var once sync.Once
	done := make(chan struct{})
	check := func() {
		changed, err := s.checkPRWaits(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("workflows: pull request waits: %v", err)
		}
		if bus == nil {
			return
		}
		for _, runID := range changed {
			bus.Publish(events.Event{Type: events.EventWorkflowChanged, At: time.Now(), Payload: events.WorkflowChangedPayload{RunID: runID, Kind: PRWaitChangedKind}})
		}
	}
	go func() {
		defer close(done)
		check()
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		var last time.Time
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				check()
				last = time.Now()
			case <-refreshed:
				if time.Since(last) >= prWaitEventGap {
					check()
					last = time.Now()
				}
			}
		}
	}()
	return func() {
		once.Do(func() {
			cancel()
			if bus != nil {
				bus.Unsubscribe(refreshed)
			}
			<-done
		})
	}
}
