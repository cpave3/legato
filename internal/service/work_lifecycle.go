package service

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// The stages of one work item (LEG-744): built, each run of review passes,
// brief and ready, merge, from its facts, the state the engine keeps of it
// and the log of its states. They say where the item has been and what each
// stage ahead waits on; which state it is in is Derive's alone.

// Where a stage stands.
const (
	WorkStageDone  = "done"
	WorkStageNow   = "now"
	WorkStageAhead = "ahead"
)

// WorkStage is a stage of an item. Detail is what it came to, what it is
// at, or what it waits on; At when that was.
type WorkStage struct {
	Name   string    `json:"name"`
	Status string    `json:"status"`
	Detail string    `json:"detail,omitempty"`
	At     time.Time `json:"at,omitzero"`
}

// workLifecycle are the stages of an item, none for one that has nothing to
// show of them: away on a worker, or at rest without a pull request.
func workLifecycle(f *WorkFacts, state *WorkState, history []store.WorkStateChange) []WorkStage {
	loops := f.reviewLoops()
	switch {
	case f.Away != nil:
		return nil
	case len(f.PRs)+len(loops) > 0:
		l := &lifecycle{f: f, state: state, history: history, loops: loops}
		before := slices.Concat([]WorkStage{l.built()}, l.review(), l.ready())
		return append(before, l.merge(before[len(before)-1]))
	case state.Lane == "" || state.State == WorkDone:
		return nil
	}
	return []WorkStage{{Name: "Building", Status: WorkStageNow}, {Name: "Review", Status: WorkStageAhead, Detail: "after a pull request"}, {Name: "Merge", Status: WorkStageAhead, Detail: "after the review"}}
}

type lifecycle struct {
	f       *WorkFacts
	state   *WorkState
	history []store.WorkStateChange
	// loops review the item's pull requests, oldest first.
	loops []*WorkLoopFact
}

// reviewLoops are the item's own loops and those that hold one of its pull
// requests, oldest first.
func (f *WorkFacts) reviewLoops() []*WorkLoopFact {
	var out []*WorkLoopFact
	for i := range f.Loops {
		loop := &f.Loops[i]
		holds := func(pr WorkPRFact) bool { return loop.layer(&pr) != nil }
		if loop.Owner == f.TaskID || slices.ContainsFunc(f.PRs, holds) {
			out = append(out, loop)
		}
	}
	slices.SortStableFunc(out, func(a, b *WorkLoopFact) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out
}

func (l *lifecycle) built() WorkStage {
	var numbers []int
	for _, pr := range l.f.PRs {
		numbers = append(numbers, pr.Number)
	}
	stage := WorkStage{Name: "Built", Status: WorkStageDone, Detail: prRange(numbers)}
	if len(l.loops) > 0 {
		stage.At = l.loops[0].CreatedAt
	}
	return stage
}

// review are the runs of passes of its loops: without one, what its required
// reviews stand at.
func (l *lifecycle) review() []WorkStage {
	if len(l.loops) == 0 {
		return l.peopleReview()
	}
	var out []WorkStage
	for _, loop := range l.loops {
		out = append(out, l.passRuns(loop)...)
	}
	return out
}

func (l *lifecycle) peopleReview() []WorkStage {
	stage := WorkStage{Name: "Review", Status: WorkStageDone, Detail: "approved"}
	asked := false
	for _, pr := range l.f.openPRs() {
		asked = asked || pr.RequiredApprovals > 0
		if pr.Verdict.State == PRNeedsReview || pr.Verdict.State == PRChangesRequested {
			stage.Status, stage.Detail = WorkStageNow, pr.Verdict.Label
		} else if stage.Status == WorkStageDone && !pr.ApprovedAtHead {
			stage.Status, stage.Detail = WorkStageAhead, pr.Verdict.Label
		}
	}
	if !asked {
		return nil
	}
	return []WorkStage{stage}
}

// passRuns are a loop's passes, in runs that each end with an approval: the
// next was entered again.
func (l *lifecycle) passRuns(loop *WorkLoopFact) []WorkStage {
	var out []WorkStage
	runs, rest := loop.runs()
	for _, run := range runs {
		out = append(out, l.passStage(out, run, WorkStageDone, "approved"))
	}
	if len(rest) > 0 {
		status, detail := loop.standing()
		return append(out, l.passStage(out, rest, status, detail))
	}
	moved := l.f.movedLayer(loop)
	switch {
	case !loop.Open:
	case len(out) == 0:
		out = append(out, WorkStage{Name: "Review", Status: WorkStageNow, Detail: loop.words()})
	case moved != nil:
		out = append(out, WorkStage{Name: "Re-entry", Status: WorkStageNow, Detail: moved.name() + " was pushed to since the review approved it"})
	}
	return out
}

// runs are a loop's runs of passes that ended with an approval, and those
// after the last; a discarded pass is in none.
// A clean pass not yet an approval on GitHub ends none (LEG-1115).
func (loop *WorkLoopFact) runs() (approved [][]WorkPassFact, rest []WorkPassFact) {
	unapproved := loop.cleanUnapproved()
	for i, pass := range loop.Passes {
		if pass.State == ReviewPassDiscarded {
			continue
		}
		rest = append(rest, pass)
		if pass.Verdict == VerdictClean && pass.State == ReviewPassPosted && !(unapproved && i == len(loop.Passes)-1) {
			approved, rest = append(approved, rest), nil
		}
	}
	return approved, rest
}

// standing is where a run of passes stands that no approval ended.
func (loop *WorkLoopFact) standing() (status, detail string) {
	switch {
	case !loop.Open:
		return WorkStageDone, words(nameOr(loop.Outcome, "ended"))
	case loop.Phase == ReviewPhaseStuck:
		return WorkStageNow, "stopped"
	case loop.Phase == ReviewPhaseReviewing:
		return WorkStageNow, "under way"
	case loop.Phase == ReviewPhaseWaitingForAuthor && loop.AuthorAway == "" && !loop.cleanUnapproved():
		return WorkStageNow, "the author has its findings"
	}
	return WorkStageNow, loop.words()
}

// passStage is a run of passes after those before it, which each ended with
// an approval.
func (l *lifecycle) passStage(before []WorkStage, run []WorkPassFact, status, detail string) WorkStage {
	first, last := run[0], run[len(run)-1]
	stage := WorkStage{Name: "Review pass", Status: status, Detail: detail, At: last.EndedAt}
	if n := len(before); n > 0 {
		stage.Name, stage.Detail = "Re-entry, pass", joined(l.entered(before[n-1].At, first.StartedAt), detail)
	}
	if first.Pass == last.Pass {
		stage.Name += fmt.Sprintf(" %d", first.Pass)
	} else {
		stage.Name += fmt.Sprintf("es %d–%d", first.Pass, last.Pass)
	}
	return stage
}

// entered is why the item was in review again between two times, as the log
// of its states has it.
func (l *lifecycle) entered(after, before time.Time) string {
	for _, change := range l.history {
		at := storeTime(change.At)
		if change.ToState == WorkInReview && change.FromState != WorkInReview && !at.Before(after) && !at.After(before) {
			return change.Reason
		}
	}
	return ""
}

// joined are the parts that say something.
func joined(parts ...string) string {
	out := slices.DeleteFunc(parts, func(part string) bool { return strings.TrimSpace(part) == "" })
	return strings.Join(out, " · ")
}

// ready is the brief, and the pull requests marked ready, of an item with a
// review loop.
func (l *lifecycle) ready() []WorkStage {
	if len(l.loops) == 0 {
		return nil
	}
	stage := WorkStage{Name: "Brief and ready", Status: WorkStageDone}
	open := l.f.openPRs()
	landed := len(open) == 0 && len(l.f.PRs) > 0
	if !landed && (!l.f.approved() || l.moved()) {
		stage.Status, stage.Detail = WorkStageAhead, "after an approval"
		return []WorkStage{stage}
	}
	var pending int
	pending, stage.At = l.f.briefed()
	if pending > 0 {
		stage.Status, stage.Detail = WorkStageNow, fmt.Sprintf("%d of the brief to work through", pending)
	} else if slices.ContainsFunc(open, func(pr *WorkPRFact) bool { return pr.Draft }) {
		stage.Status = WorkStageNow
	}
	return []WorkStage{stage}
}

// briefed is when the newest of the item's current briefs that are ready was
// written, and how much of them waits.
func (f *WorkFacts) briefed() (pending int, at time.Time) {
	for _, brief := range f.Briefs {
		if brief.State != BriefReady || !brief.Current {
			continue
		}
		pending += brief.Pending
		if brief.EndedAt.After(at) {
			at = brief.EndedAt
		}
	}
	return pending, at
}

// moved says an open pull request is past the head that the loop it answers
// to approved: loops before that one are history.
func (l *lifecycle) moved() bool {
	return slices.ContainsFunc(l.f.openPRs(), func(pr *WorkPRFact) bool {
		loop := l.f.loopOf(pr)
		return loop != nil && pr.movedPast(loop)
	})
}

// merge is the last stage, after the one before it.
func (l *lifecycle) merge(before WorkStage) WorkStage {
	stage := WorkStage{Name: "Merge", Status: WorkStageAhead}
	switch {
	case len(l.f.PRs) > 0 && len(l.f.openPRs()) == 0:
		stage.Status, stage.Detail, stage.At = WorkStageDone, l.f.endings(), l.f.endedAt()
	case l.operatorsMerge(before):
		stage.Status, stage.Detail = WorkStageNow, l.state.Decision.Reason
	case len(l.f.waits()) > 0:
		stage.Detail = l.f.waits()[0].inFull()
	case l.state.State == WorkReadyToMerge, l.state.Rule == WorkRuleMergesItself:
		stage.Status, stage.Detail = WorkStageNow, l.state.Reason
	case before.Status == WorkStageDone:
		stage.Detail = l.f.notReady()
	default:
		stage.Detail = "after the " + l.lastBefore()
	}
	return stage
}

// operatorsMerge says the decision that leads is to merge, or to give the
// review the merge waits for and no stage before it is at.
func (l *lifecycle) operatorsMerge(before WorkStage) bool {
	switch d := l.state.Decision; {
	case d == nil:
		return false
	case d.Kind == WorkDecideReview:
		return len(l.loops) > 0 || before.Status != WorkStageNow
	default:
		return d.Kind == WorkDecideMerge
	}
}

// lastBefore is the stage the merge comes after.
func (l *lifecycle) lastBefore() string {
	if len(l.loops) > 0 {
		return "brief and ready"
	}
	return "review"
}

// inFull is what a condition waits for, with whose that is.
func (c *WorkConditionFact) inFull() string {
	if c.OfKey == "" || strings.Contains(c.Label, c.OfKey) {
		return "waits for " + c.Label
	}
	return "waits for " + c.Label + " (" + c.OfKey + ")"
}

// notReady is what the first open pull request that is not ready waits on.
func (f *WorkFacts) notReady() string {
	for _, pr := range f.openPRs() {
		if pr.Verdict.State != PRReady {
			return pr.Verdict.Label
		}
	}
	return ""
}

// prRange is pull requests by number, three or more in a row as a range.
func prRange(numbers []int) string {
	sorted := slices.Compact(slices.Sorted(slices.Values(numbers)))
	var out []string
	for i := 0; i < len(sorted); {
		end := i
		for end+1 < len(sorted) && sorted[end+1] == sorted[end]+1 {
			end++
		}
		if end-i < 2 {
			end = i
		}
		name := fmt.Sprintf("#%d", sorted[i])
		if end > i {
			name += fmt.Sprintf("–#%d", sorted[end])
		}
		out = append(out, name)
		i = end + 1
	}
	return strings.Join(out, ", ")
}
