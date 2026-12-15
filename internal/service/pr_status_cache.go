package service

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// The one cache of where pull requests stand (pr_status, LEG-725). Every
// read of GitHub is kept there, whoever made it (PR tracking, the steward's
// watch, the Shipping page's Refresh, a run waiting for a merge), and every
// surface reports what is kept, so a refresh anywhere is one everywhere.

// recordPRStatuses keeps one read of a repository's pull requests, begun at
// at, and publishes EventPRStatusUpdated when it differs from the last.
func recordPRStatuses(ctx context.Context, db *store.Store, bus *events.Bus, repo string, at time.Time, reads []PRWatch) {
	changed := false
	numbers := make([]int, 0, len(reads))
	for _, read := range reads {
		numbers = append(numbers, read.Number)
		recordCheckRuns(ctx, db, repo, read)
	}
	before := prStatuses(ctx, db, repo, numbers)
	for _, read := range reads {
		status := newPRStatus(repo, read, at)
		// GitHub says UNKNOWN while it works out again whether a pull
		// request merges, as it does after its base moves. What it had
		// settled at this head stands meanwhile, marked rechecking: a
		// conflict still conflicts, and a pull request that merged is
		// rechecking, not ready (LEG-780). Each reader catching GitHub
		// mid-recompute no longer flips it to "working it out".
		if old, ok := before[read.Number]; ok && status.State == "open" && status.Mergeable == githubMergeUnknown &&
			old.Head == status.Head && (old.Mergeable == githubConflicting || old.Mergeable == githubMergeable) {
			status.Mergeable, status.MergeState, status.Rechecking = old.Mergeable, old.MergeState, true
		}
		if status.Author == "" {
			status.Author = before[read.Number].Author
		}
		status.keepMerges(before[read.Number], read.MergesRead)
		raw, err := json.Marshal(status)
		if err != nil {
			continue
		}
		differs, err := db.RecordPRStatus(ctx, store.PRStatusRow{Repo: repo, Number: read.Number, Branch: read.HeadBranch, Head: read.HeadSHA,
			State: read.State, Status: string(raw), Unsettled: status.Unsettled(), ReadAt: store.PRStatusTime(at)})
		if err != nil {
			log.Printf("pull requests: keeping %s#%d: %v", repo, read.Number, err)
			continue
		}
		changed = changed || differs
	}
	if changed {
		publishPRStatuses(bus, at, prRefs(repo, numbers...))
	}
}

// keepMerges keeps whether GitHub merges a pull request by itself, as it was
// last known, where a read did not say, and once it merged: a queue and
// auto-merge are gone by then.
func (s *PRStatus) keepMerges(before PRStatus, read bool) {
	if !read || s.State == PRMerged {
		s.AutoMerge, s.InMergeQueue = s.AutoMerge || before.AutoMerge, s.InMergeQueue || before.InMergeQueue
	}
}

// recordCheckRuns keeps how long a read's check runs took.
func recordCheckRuns(ctx context.Context, db *store.Store, repo string, read PRWatch) {
	if err := db.RecordCheckRuns(ctx, checkRuns(repo, read.Checks)); err != nil {
		log.Printf("pull requests: the check runs of %s#%d: %v", repo, read.Number, err)
	}
}

// checkRuns are the check runs that completed, with how long each took; not
// one that was skipped or cancelled, which says nothing of that.
func checkRuns(repo string, checks []WatchCheck) []store.CheckRun {
	var out []store.CheckRun
	for _, c := range checks {
		if !c.ranFor() {
			continue
		}
		out = append(out, store.CheckRun{Repo: repo, Name: c.Name, RunID: c.RunID, Seconds: int64(c.CompletedAt.Sub(c.StartedAt).Seconds()), CompletedAt: c.CompletedAt.UTC().Format(time.RFC3339)})
	}
	return out
}

// ranFor says a check is a run that ended by itself, with how long it took.
func (c WatchCheck) ranFor() bool {
	ended := c.Conclusion == "SUCCESS" || c.Conclusion == "FAILURE"
	return ended && c.RunID != 0 && !c.StartedAt.IsZero() && !c.CompletedAt.Before(c.StartedAt)
}

// keptStatus is a kept read.
func keptStatus(row store.PRStatusRow) (PRStatus, bool) {
	var status PRStatus
	if json.Unmarshal([]byte(row.Status), &status) != nil {
		return PRStatus{}, false
	}
	status.ReadAt, _ = time.Parse(time.RFC3339, row.ReadAt)
	status.Stale = row.StaleAt != ""
	return status, true
}

// prStatuses are the kept reads of a repository's pull requests, by number.
func prStatuses(ctx context.Context, db *store.Store, repo string, numbers []int) map[int]PRStatus {
	out := map[int]PRStatus{}
	rows, err := db.PRStatuses(ctx, repo, numbers)
	if err != nil {
		log.Printf("pull requests: %s: %v", repo, err)
		return out
	}
	for number, row := range rows {
		if status, ok := keptStatus(row); ok {
			out[number] = status
		}
	}
	return out
}

// InvalidatePRStatuses marks the pull requests of the branches a push
// carried as pushed to: their checks are another commit's until GitHub is
// read again.
func InvalidatePRStatuses(ctx context.Context, db *store.Store, bus *events.Bus, push GitPush) {
	now := time.Now()
	var marked []events.PRRef
	for _, branch := range push.Branches() {
		numbers, err := db.MarkPRStatusStale(ctx, push.Repo, branch, now)
		if err != nil {
			log.Printf("pull requests: %s %s was pushed to: %v", push.Repo, branch, err)
			continue
		}
		marked = append(marked, prRefs(push.Repo, numbers...)...)
	}
	if len(marked) > 0 {
		publishPRStatuses(bus, now, marked)
	}
}

// observePRState keeps what a lighter read (a listing, or one pull request
// without its checks) says of a pull request whose status is kept: its
// state and draft, and that it was pushed to.
func observePRState(ctx context.Context, db *store.Store, bus *events.Bus, repo string, at time.Time, pr *store.PRMeta) {
	rows, err := db.PRStatuses(ctx, repo, []int{pr.PRNumber})
	if err != nil {
		return
	}
	row, ok := rows[pr.PRNumber]
	status, readable := keptStatus(row)
	if !ok || !readable || row.ReadAt >= store.PRStatusTime(at) {
		return
	}
	state := strings.ToLower(pr.State)
	if state == "" {
		state = status.State
	}
	if pr.Head != "" && pr.Head != status.Head && state == "open" {
		numbers, err := db.MarkPRStatusStale(ctx, repo, row.Branch, at)
		if err != nil {
			log.Printf("pull requests: %s#%d: %v", repo, pr.PRNumber, err)
			return
		}
		publishPRStatuses(bus, at, prRefs(repo, numbers...))
		return
	}
	if state == status.State && pr.IsDraft == status.Draft {
		return
	}
	status.State, status.Draft = state, pr.IsDraft
	// The merge state was of the pull request as it was.
	status.MergeState = githubMergeUnknown
	raw, err := json.Marshal(status)
	if err != nil {
		return
	}
	row.State, row.Status, row.Unsettled, row.ReadAt = state, string(raw), status.Unsettled(), store.PRStatusTime(at)
	differs, err := db.RecordPRStatus(ctx, row)
	// codeeval-ignore lost-errors/log-and-continue: the cache only: differs is false, so nothing is published, and the next read of the pull request writes it again
	if err != nil {
		log.Printf("pull requests: %s#%d: %v", repo, pr.PRNumber, err)
	}
	if differs {
		publishPRStatuses(bus, at, prRefs(repo, pr.PRNumber))
	}
}

// publishPRStatuses tells every page that where pull requests stand changed.
func publishPRStatuses(bus *events.Bus, at time.Time, prs []events.PRRef) {
	if bus != nil {
		bus.Publish(events.Event{Type: events.EventPRStatusUpdated, At: at, Payload: events.PRStatusUpdatedPayload{PRs: prs}})
	}
}

// prRefs are a repository's pull requests as events name them.
func prRefs(repo string, numbers ...int) []events.PRRef {
	var out []events.PRRef
	for _, number := range numbers {
		out = append(out, events.PRRef{Repo: strings.ToLower(repo), Number: number})
	}
	return out
}

// PRStatusView is a pull request's status as every API reports it.
type PRStatusView struct {
	PRVerdict
	// Tone is the verdict's: done, live, error, needs or muted.
	Tone string `json:"tone"`
	// Checks is the head's checks in one word (PRStatus.ChecksState).
	Checks  string   `json:"checks,omitempty"`
	Failing []string `json:"failing,omitempty"`
	Pending []string `json:"pending,omitempty"`
	OnBase  []string `json:"on_base,omitempty"`
	// NotRun are the checks that did not run (CheckNotRun).
	NotRun         []string `json:"not_run,omitempty"`
	ReviewDecision string   `json:"review_decision,omitempty"`
	ApprovedAtHead bool     `json:"approved_at_head,omitempty"`
	MergeState     string   `json:"merge_state,omitempty"`
	Head           string   `json:"head,omitempty"`
	// ReadAt is when GitHub was read (RFC 3339), "" before it was.
	ReadAt string `json:"read_at,omitempty"`
}

var verdictTones = map[string]string{
	PRMerged: "done", PRReady: "live", PRRechecking: "live", PRConflicts: "error", PRFailing: "error", PRChangesRequested: "error",
	PRCancelled: "needs", PRRunning: "needs", PRNeedsReview: "needs", PRBehind: "needs", PRBlocked: "needs",
}

func verdictTone(state string) string { return firstNonEmpty(verdictTones[state], "muted") }

// View is a status as every API reports it.
func (s PRStatus) View() PRStatusView {
	view := PRStatusView{PRVerdict: s.Verdict()}
	view.Tone = verdictTone(view.State)
	if s.ReadAt.IsZero() {
		return view
	}
	view.ReadAt = s.ReadAt.UTC().Format(time.RFC3339)
	if s.Stale {
		return view // its checks and reviews are of another head
	}
	view.Checks, view.Failing, view.Pending, view.OnBase = s.ChecksState(), s.named(CheckFailing, false), s.named(CheckPending, false), s.named(CheckFailingOnBase, false)
	view.NotRun = s.named(CheckNotRun, false)
	view.ReviewDecision, view.ApprovedAtHead, view.MergeState, view.Head = s.ReviewDecision, s.ApprovedAtHead, s.MergeState, s.Head
	return view
}

// trackedStatus is the status of a tracked pull request: its kept read,
// else its state alone, not read yet.
func trackedStatus(pr *store.PRMeta, row *store.PRStatusRow) PRStatus {
	if row != nil {
		if status, ok := keptStatus(*row); ok {
			return status
		}
	}
	return PRStatus{Number: pr.PRNumber, State: strings.ToLower(firstNonEmpty(pr.State, "open")), Draft: pr.IsDraft}
}

// CheckWord is the head's checks in the words the API's check_status has
// always had: pass, fail, pending, or "" with none.
func (v PRStatusView) CheckWord() string {
	switch v.Checks {
	case CheckPassing:
		return "pass"
	case CheckFailing:
		return "fail"
	case CheckPending, CheckCancelled, CheckNotRun:
		return "pending"
	}
	return ""
}
