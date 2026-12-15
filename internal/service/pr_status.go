package service

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Where a pull request stands (LEG-725): the one model every surface
// reports (board cards, the task panel, Shipping, Attention, away cards, run
// pages, the TUI, the Reeve's API). It is GitHub's word for the pull
// request's current head, read by github.ReadPulls, kept by
// recordPRStatuses and judged by Verdict; nothing else decides whether CI
// fails or a pull request can merge. A review loop adds to it (a finding, a
// hold), and never overrides it.

// A pull request's verdict states.
const (
	PRMerged = "merged"
	PRClosed = "closed"
	// PRUnread is a pull request not read, or pushed to since it was.
	PRUnread           = "unread"
	PRDraft            = "draft"
	PRConflicts        = "conflicts"
	PRFailing          = "failing"
	PRChangesRequested = "changes"
	PRCancelled        = "cancelled"
	PRRunning          = "running"
	PRNeedsReview      = "review"
	PRBehind           = "behind"
	PRBlocked          = "blocked"
	// PRUnknown is GitHub still working it out.
	PRUnknown = "unknown"
	// PRRechecking is a pull request that was ready at this head while
	// GitHub works out again whether it merges, as it does after its base
	// moves (LEG-780). It is not ready: nothing merges it, counts it ready
	// or tells of it as ready until GitHub settles again.
	PRRechecking = "rechecking"
	// PRReady is GitHub letting it merge now, every check done and passing
	// (or failing on the base too).
	PRReady = "ready"
)

// CheckCancelled is a check whose latest run was cancelled: neither passing
// nor failing.
const CheckCancelled = "cancelled"

// PRCheck is one check of a pull request's head: CheckPassing, CheckFailing,
// CheckFailingOnBase, CheckPending, CheckCancelled or CheckNotRun.
type PRCheck struct {
	Name     string `json:"name"`
	State    string `json:"state"`
	Required bool   `json:"required,omitempty"`
	URL      string `json:"url,omitempty"`
	// StartedAt is when a check run that is pending started.
	StartedAt *time.Time `json:"started_at,omitempty"`
}

// PRStatus is a pull request at its current head, as last read.
type PRStatus struct {
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	Title  string `json:"title,omitempty"`
	URL    string `json:"url,omitempty"`
	// Author is the last known, by its REST login.
	Author     string `json:"author,omitempty"`
	State      string `json:"state"` // open, closed or merged
	Draft      bool   `json:"draft,omitempty"`
	Head       string `json:"head"`
	HeadBranch string `json:"head_branch,omitempty"`
	BaseBranch string `json:"base_branch,omitempty"`
	// Mergeable and MergeState are GitHub's words (PRWatch).
	Mergeable      string `json:"mergeable,omitempty"`
	MergeState     string `json:"merge_state,omitempty"`
	ReviewDecision string `json:"review_decision,omitempty"`
	// RequiredApprovals is how many the base's rulesets ask for. Approved
	// says a reviewer's approval stands, ApprovedAtHead at this head.
	RequiredApprovals int  `json:"required_approvals,omitempty"`
	Approved          bool `json:"approved,omitempty"`
	ApprovedAtHead    bool `json:"approved_at_head,omitempty"`
	// ApprovedBy are whose approval stands at this head, and MergeCommit
	// what merged it, "" until it has.
	ApprovedBy  []string  `json:"approved_by,omitempty"`
	MergeCommit string    `json:"merge_commit,omitempty"`
	Checks      []PRCheck `json:"checks,omitempty"`
	// AutoMerge says auto-merge is on, and InMergeQueue that it is in its
	// base's merge queue: GitHub merges it by itself.
	AutoMerge    bool `json:"auto_merge,omitempty"`
	InMergeQueue bool `json:"in_merge_queue,omitempty"`
	// MergedAt is when it merged, "" until it has.
	MergedAt string `json:"merged_at,omitempty"`
	// Rechecking says GitHub works out again whether a pull request it had
	// settled at this head merges: a conflict stands meanwhile, and one that
	// merged is rechecking (PRRechecking), not ready.
	Rechecking bool `json:"rechecking,omitempty"`
	// ChecksUnread says the head's checks were not all read.
	ChecksUnread bool      `json:"checks_unread,omitempty"`
	ReadAt       time.Time `json:"-"`
	// Stale says the branch was pushed to since the read.
	Stale bool `json:"-"`
}

// newPRStatus is a pull request's status from one read of it.
func newPRStatus(repo string, w PRWatch, at time.Time) PRStatus {
	s := PRStatus{Repo: repo, Number: w.Number, Title: w.Title, URL: w.URL, Author: w.Author, State: w.State, Draft: w.Draft, Head: w.HeadSHA,
		HeadBranch: w.HeadBranch, BaseBranch: w.BaseBranch, Mergeable: w.Mergeable, MergeState: w.MergeState,
		ReviewDecision: w.ReviewDecision, RequiredApprovals: w.RequiredApprovals, ChecksUnread: w.ChecksTruncated, ReadAt: at,
		Approved: len(w.Approvals) > 0, ApprovedAtHead: slices.Contains(w.Approvals, w.HeadSHA), ApprovedBy: w.ApprovedBy, MergeCommit: w.MergeCommit, AutoMerge: w.AutoMerge, InMergeQueue: w.InMergeQueue, MergedAt: w.MergedAt}
	required := append(explicitChecks(w.Checks, nil), w.RequiredChecks...)
	onBase := func(name string) bool { return failingOnBase(w.BaseHistory, name) }
	var names []string
	for _, c := range append(slices.Clone(w.Checks), missingChecks(w)...) {
		if slices.Contains(names, c.Name) {
			continue
		}
		names = append(names, c.Name)
		latest, ok := latestRun(w.Checks, c.Name)
		if !ok {
			latest = c
		}
		check := PRCheck{Name: c.Name, State: latest.State, URL: latest.URL, StartedAt: latest.runningSince(), Required: slices.Contains(required, c.Name)}
		switch {
		case cancelled(latest):
			check.State = CheckCancelled
		case latest.State == CheckFailing && !check.Required && onBase(c.Name):
			check.State = CheckFailingOnBase
		}
		s.Checks = append(s.Checks, check)
	}
	return s
}

// runningSince is when a check run that is pending started, nil for another.
func (c WatchCheck) runningSince() *time.Time {
	if c.State != CheckPending || c.StartedAt.IsZero() {
		return nil
	}
	return &c.StartedAt
}

// missingChecks are the checks the base's rulesets require that the head
// has not reported, pending.
func missingChecks(w PRWatch) []WatchCheck {
	var out []WatchCheck
	for _, name := range w.RequiredChecks {
		if _, ok := latestRun(w.Checks, name); !ok {
			out = append(out, WatchCheck{Name: name, State: CheckPending})
		}
	}
	return out
}

// named are the names of the checks in a state; required keeps to those
// branch protection requires.
func (s PRStatus) named(state string, required bool) []string {
	var out []string
	for _, c := range s.Checks {
		if c.State == state && (c.Required || !required) {
			out = append(out, c.Name)
		}
	}
	return out
}

// ChecksState is the head's checks in one word: CheckFailing, CheckPending,
// CheckCancelled (one that is required), CheckNotRun (a required one that
// did not run), CheckPassing, or "" with none.
func (s PRStatus) ChecksState() string {
	switch {
	case len(s.named(CheckFailing, false)) > 0:
		return CheckFailing
	case len(s.named(CheckPending, false)) > 0 || s.ChecksUnread:
		return CheckPending
	case len(s.named(CheckCancelled, true)) > 0:
		return CheckCancelled
	case len(s.named(CheckNotRun, true)) > 0:
		return CheckNotRun
	case len(s.Checks) > 0:
		return CheckPassing
	}
	return ""
}

// PRReason is one thing a pull request's merge waits for: its kind (a
// verdict state) and what it says.
type PRReason struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
}

// PRVerdict is where a pull request stands: its headline, everything its
// merge waits for (headline first), and what is worth knowing besides.
type PRVerdict struct {
	State   string     `json:"state"`
	Label   string     `json:"label"`
	Reasons []PRReason `json:"reasons,omitempty"`
	Notes   []string   `json:"notes,omitempty"`
}

// Has says whether one of the reasons is of a kind.
func (v PRVerdict) Has(kind string) bool {
	return slices.ContainsFunc(v.Reasons, func(r PRReason) bool { return r.Kind == kind })
}

// blockerWords name the kinds of reason that stand until someone acts, as
// the checks running or GitHub working it out do not.
var blockerWords = map[string]string{
	PRConflicts: "conflicts", PRFailing: "CI failing", PRChangesRequested: "changes requested", PRCancelled: "a required check cancelled",
	PRNeedsReview: "needs a required review", PRBehind: "behind its base", PRBlocked: "blocked by branch protection",
}

// Blockers are the reasons that stand until someone acts.
func (v PRVerdict) Blockers() []PRReason {
	var out []PRReason
	for _, r := range v.Reasons {
		if blockerWords[r.Kind] != "" {
			out = append(out, r)
		}
	}
	return out
}

// Kinds are the kinds of the blockers: what changes when someone should
// hear of it, not when one check more finishes.
func (v PRVerdict) Kinds() string {
	var out []string
	for _, r := range v.Blockers() {
		out = append(out, r.Kind)
	}
	return strings.Join(out, "+")
}

// Text is the verdict in one line: the headline and everything else its
// merge waits for.
func (v PRVerdict) Text() string {
	if len(v.Reasons) == 0 {
		return v.Label
	}
	parts := make([]string, 0, len(v.Reasons))
	for _, r := range v.Reasons {
		parts = append(parts, r.Text)
	}
	return strings.Join(parts, " · ")
}

// Verdict judges a status.
func (s PRStatus) Verdict() PRVerdict {
	switch {
	case s.State == "merged":
		return PRVerdict{State: PRMerged, Label: "Merged"}
	case s.State == "closed":
		return PRVerdict{State: PRClosed, Label: "Closed, not merged"}
	case s.ReadAt.IsZero():
		return PRVerdict{State: PRUnread, Label: "Not read yet"}
	case s.Stale:
		return PRVerdict{State: PRUnread, Label: "New commits: not read yet"}
	}
	v := PRVerdict{State: PRReady, Label: "Ready to merge", Reasons: s.reasons(), Notes: s.notes()}
	if len(v.Reasons) > 0 {
		v.State, v.Label = v.Reasons[0].Kind, v.Reasons[0].Text
	}
	return v
}

// reasons are what an open pull request's merge waits for, worst first.
func (s PRStatus) reasons() []PRReason {
	var out []PRReason
	add := func(kind, text string) { out = append(out, PRReason{Kind: kind, Text: text}) }
	if s.Draft {
		add(PRDraft, "Draft")
	}
	if s.conflicts() {
		add(PRConflicts, "Conflicts")
	}
	if names := s.named(CheckFailing, false); len(names) > 0 {
		add(PRFailing, "CI failing: "+someNames(names))
	}
	if s.ReviewDecision == "CHANGES_REQUESTED" {
		add(PRChangesRequested, "Changes requested")
	}
	if names := s.named(CheckCancelled, true); len(names) > 0 {
		add(PRCancelled, "Check cancelled: "+someNames(names))
	}
	if names := s.named(CheckPending, false); len(names) > 0 {
		add(PRRunning, "Checks running ("+someNames(names)+")")
	}
	if names := s.named(CheckNotRun, true); len(names) > 0 && !s.conflicts() {
		add(PRBlocked, "Required check did not run: "+someNames(names)+" ("+s.whyNotRun()+")")
	}
	if !s.Draft && s.needsReview() {
		add(PRNeedsReview, "Blocked: needs a required review")
	}
	if s.MergeState == githubMergeBehind {
		add(PRBehind, "Behind its base")
	}
	if !s.Draft && s.MergeState == "BLOCKED" && !s.blockExplained() {
		add(PRBlocked, "Blocked by branch protection")
	}
	if len(out) == 0 && (s.ChecksUnread || s.unsettledMerge()) {
		text := "GitHub is working out if it merges"
		if s.ChecksUnread {
			text = "Checks not all read"
		}
		add(PRUnknown, text)
	}
	// Rechecking is always a reason, whatever else is, its checks read in
	// full or not: what GitHub would merge is not known now, so nothing
	// may be merged past a failing check on the answer it gave before
	// (failingMergeable).
	if s.Rechecking && s.Mergeable == githubMergeable {
		add(PRRechecking, "Was ready: GitHub is checking again whether it merges")
	}
	return out
}

// conflicts says the branch conflicts with its base.
func (s PRStatus) conflicts() bool {
	return s.Mergeable == githubConflicting || s.MergeState == "DIRTY"
}

// whyNotRun says why a head's checks did not run, as far as a read tells:
// GitHub holds a pull request's workflows while it conflicts with its base;
// otherwise a workflow waits for approval to run, or GitHub marked a run
// stale (LEG-1113).
func (s PRStatus) whyNotRun() string {
	if s.conflicts() {
		return "GitHub held them while the branch conflicts with " + firstNonEmpty(s.BaseBranch, "its base")
	}
	return "GitHub held them: a workflow waits for approval, or they are stale"
}

// notRunNote says once which checks did not run and why (LEG-1113): a
// required one is a reason instead, unless the conflict is the reason. ""
// when every check ran.
func (s PRStatus) notRunNote() string {
	var names []string
	for _, c := range s.Checks {
		if c.State == CheckNotRun && (!c.Required || s.conflicts()) {
			names = append(names, c.Name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return "Checks did not run: " + someNames(names) + " (" + s.whyNotRun() + ")"
}

// needsReview says branch protection asks for a review the pull request
// does not have. GitHub's decision may be empty while a ruleset asks for an
// approval that those given do not satisfy (#2202).
func (s PRStatus) needsReview() bool {
	return s.ReviewDecision == "REVIEW_REQUIRED" ||
		(s.MergeState == "BLOCKED" && s.RequiredApprovals > 0 && s.ReviewDecision == "")
}

// blockExplained says whether another reason is why GitHub says BLOCKED.
func (s PRStatus) blockExplained() bool {
	return s.needsReview() || s.ReviewDecision == "CHANGES_REQUESTED" ||
		len(s.named(CheckFailing, true))+len(s.named(CheckPending, true))+len(s.named(CheckCancelled, true))+len(s.named(CheckNotRun, true)) > 0
}

// unsettledMerge says GitHub has yet to say whether it merges.
func (s PRStatus) unsettledMerge() bool {
	return s.Mergeable == "" || s.Mergeable == githubMergeUnknown || s.MergeState == githubMergeUnknown
}

// notes are what is worth knowing of an open pull request that holds
// nothing up.
func (s PRStatus) notes() []string {
	var out []string
	if names := s.named(CheckFailingOnBase, false); len(names) > 0 {
		out = append(out, fmt.Sprintf("Also failing on %s: %s", firstNonEmpty(s.BaseBranch, "its base"), someNames(names)))
	}
	if note := s.notRunNote(); note != "" {
		out = append(out, note)
	}
	var dropped []string
	for _, c := range s.Checks {
		if c.State == CheckCancelled && !c.Required {
			dropped = append(dropped, c.Name)
		}
	}
	if len(dropped) > 0 {
		out = append(out, "Cancelled: "+someNames(dropped))
	}
	if s.Approved && !s.ApprovedAtHead {
		out = append(out, "Approved at an older commit")
	}
	return out
}

// Unsettled says the next read is likely to differ: checks run, GitHub
// works out the merge, or the branch was pushed to.
func (s PRStatus) Unsettled() bool {
	return s.State == "open" && (s.Stale || s.Rechecking || s.ChecksState() == CheckPending || s.unsettledMerge())
}

// maxNames is how many checks a reason names.
const maxNames = 3

func someNames(names []string) string {
	if len(names) <= maxNames {
		return strings.Join(names, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(names[:maxNames], ", "), len(names)-maxNames)
}
