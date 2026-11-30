package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

type prAttentionSource interface {
	ListPRTrackedTasks(context.Context) ([]store.Task, error)
}

type PRAttentionAdapter struct {
	tasks prAttentionSource
}

func NewPRAttentionAdapter(tasks prAttentionSource) *PRAttentionAdapter {
	return &PRAttentionAdapter{tasks: tasks}
}

const prAttentionProducer = "pull_requests"

func (a *PRAttentionAdapter) Producer() string { return prAttentionProducer }

// argusCaseSource lists Argus's open cases. A PR one of them targets is
// Argus's to report as failing CI.
type argusCaseSource interface {
	ListOpenIntegrationAttention(ctx context.Context, integration string) ([]store.IntegrationAttention, error)
}

func (a *PRAttentionAdapter) Snapshot(ctx context.Context) ([]AttentionInput, error) {
	tasks, err := a.tasks.ListPRTrackedTasks(ctx)
	if err != nil {
		return nil, err
	}
	argusPRs, err := a.argusPRs(ctx)
	if err != nil {
		return nil, err
	}
	branches, err := a.trackedBranches(ctx)
	if err != nil {
		return nil, err
	}
	items := make([]AttentionInput, 0)
	for i := range tasks {
		task := &tasks[i]
		if _, err := store.ParsePRMeta(task.PRMeta); err != nil {
			return nil, fmt.Errorf("parsing PR metadata for task %s: %w", task.ID, err)
		}
		// One item per PR of the task, in stack order.
		for _, pr := range TaskPullRequests(task, branches[task.ID]) {
			if item, ok := prMergeBlocker(task, pr, argusPRs, func() bool { return a.handled(ctx, task, pr) }); ok {
				items = append(items, item)
			}
		}
	}
	return items, nil
}

// trackedBranches lists every task's tracked branches, when the source
// keeps them.
func (a *PRAttentionAdapter) trackedBranches(ctx context.Context) (map[string][]store.TaskBranch, error) {
	source, ok := a.tasks.(interface {
		ListTrackedTaskBranches(context.Context) (map[string][]store.TaskBranch, error)
	})
	if !ok {
		return nil, nil
	}
	return source.ListTrackedTaskBranches(ctx)
}

// prMergeBlocker is the Merge blocker item of one of a task's PRs: an open,
// ready PR with something that stands in its way until someone acts, as its
// verdict says it. It needs the operator when it waits for nothing of its
// author, or for what nobody handles (handled).
func prMergeBlocker(task *store.Task, meta PRMetaView, argusPRs map[string]bool, handled func() bool) (AttentionInput, bool) {
	if meta.PRNumber == 0 || !strings.EqualFold(meta.State, "OPEN") || meta.IsDraft {
		return AttentionInput{}, false
	}
	verdict := meta.Status.PRVerdict
	argusHasIt := verdict.Has(PRFailing) && argusPRs[argusPRKey(meta.Repo, meta.PRNumber)]
	if argusHasIt {
		verdict.Reasons = slices.DeleteFunc(slices.Clone(verdict.Reasons), func(r PRReason) bool { return r.Kind == PRFailing })
	}
	if len(verdict.Blockers()) == 0 {
		return AttentionInput{}, false
	}
	revision := fmt.Sprintf("%d:%s", meta.PRNumber, verdict.Kinds())
	if argusHasIt {
		revision += ":argus"
	}
	signal := AttentionSignalPRNeedsYou
	if slices.ContainsFunc(verdict.Blockers(), authorsWork) && handled() {
		signal = AttentionSignalPRMergeBlocked
	}
	return AttentionInput{
		SignalKind:     signal,
		SourceKey:      fmt.Sprintf("%s:%d", task.ID, meta.PRNumber),
		SourceRevision: revision,
		TaskID:         task.ID,
		WorkspaceID:    task.WorkspaceID,
		Title:          fmt.Sprintf("PR #%d · %s", meta.PRNumber, task.Title),
		Reason:         verdict.Text(),
		Detail:         meta.PRURL,
		Category:       "pull_request",
		Urgency:        "high",
		Navigation:     AttentionNavigation{Kind: "task", Target: task.ID},
		Actions:        []AttentionAction{{ID: "open", Label: "Open task", Kind: "navigate"}, openPullRequest(meta, verdict)},
	}, true
}

// openPullRequest is the action that opens a blocked pull request: Review
// PR while it needs one.
func openPullRequest(meta PRMetaView, verdict PRVerdict) AttentionAction {
	action := AttentionAction{ID: "open_pr", Label: "Open PR", Kind: "navigate", Href: meta.PRURL, Intent: "primary"}
	if verdict.Has(PRNeedsReview) {
		action.Label = "Review PR"
	}
	if action.Href == "" {
		action.Href = fmt.Sprintf("https://github.com/%s/pull/%d", meta.Repo, meta.PRNumber)
	}
	return action
}

// authorsWork says whether a blocker is for the pull request's author to
// fix, not for a reviewer.
func authorsWork(reason PRReason) bool {
	switch reason.Kind {
	case PRConflicts, PRFailing, PRChangesRequested, PRCancelled, PRBehind:
		return true
	}
	return false
}

// prHandlerSource says who is on a pull request, when the source knows.
type prHandlerSource interface {
	ActiveReviewLoop(ctx context.Context, repo string, pr int) (*store.ReviewLoop, error)
	GetAgentSessionByTaskID(ctx context.Context, taskID string) (*store.AgentSession, error)
	OpenAwayTask(ctx context.Context, taskID string) (*store.AwayTask, error)
}

// handled says whether a task's pull request is being worked on: a review
// loop has it (a stuck loop says so itself), its worker does, or its task's
// agent works, or waits on the operator in an item of its own.
func (a *PRAttentionAdapter) handled(ctx context.Context, task *store.Task, meta PRMetaView) bool {
	source, ok := a.tasks.(prHandlerSource)
	if !ok {
		return false
	}
	if loop, err := source.ActiveReviewLoop(ctx, meta.Repo, meta.PRNumber); err == nil && loop != nil {
		return true
	}
	if away, err := source.OpenAwayTask(ctx, task.ID); err == nil && away.State == store.AwayAway {
		return true
	}
	session, err := source.GetAgentSessionByTaskID(ctx, task.ID)
	if err != nil {
		return false
	}
	switch session.Activity {
	case store.ActivityWorking, store.ActivityBackground, store.ActivityWaiting:
		return true
	}
	return false
}

// argusPRs is the set of PRs Argus has an open case on, when the source
// knows Argus's cases.
func (a *PRAttentionAdapter) argusPRs(ctx context.Context) (map[string]bool, error) {
	cases, ok := a.tasks.(argusCaseSource)
	if !ok {
		return nil, nil
	}
	rows, err := cases.ListOpenIntegrationAttention(ctx, caseAttentionProducer)
	if err != nil {
		return nil, err
	}
	prs := map[string]bool{}
	for _, row := range rows {
		var target CaseTarget
		if json.Unmarshal([]byte(row.Target), &target) == nil && target.Repo != "" && target.PR > 0 {
			prs[argusPRKey(target.Repo, target.PR)] = true
		}
	}
	return prs, nil
}

func argusPRKey(repo string, pr int) string { return fmt.Sprintf("%s#%d", strings.ToLower(repo), pr) }
