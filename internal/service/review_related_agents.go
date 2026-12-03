package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/cpave3/legato/internal/engine/store"
)

// Roles of a review loop's related agent, as the other side sees it.
const (
	// RelatedRoleReviewer is the loop's reviewer, seen by its author.
	RelatedRoleReviewer = "reviewer"
	// RelatedRoleAuthor is the loop's author agent, seen by its reviewer.
	RelatedRoleAuthor = "author"
	// RelatedRoleLinkedTask is the board task of a run's pull request, seen
	// by its reviewer when no agent authors the loop.
	RelatedRoleLinkedTask = "linked_task"
)

// Kinds of review loop a related agent comes from.
const (
	RelatedLoopHandoff  = "handoff"
	RelatedLoopWorkflow = "workflow"
)

// Statuses of a related agent.
const (
	RelatedAgentRunning = "running"
	RelatedAgentEnded   = "ended"
	// RelatedAgentNone is a related task with no agent in its slot.
	RelatedAgentNone = "none"
)

// RelatedAgent is an agent on the other side of a review loop from the agent
// asked about: its reviewer, its author, or the run's linked board task.
type RelatedAgent struct {
	// AgentID is the agent to open (<task> for a main slot, <task>_<slot>
	// for a named one); "" for a linked task with no agent.
	AgentID string `json:"agent_id,omitempty"`
	TaskID  string `json:"task_id"`
	Slot    string `json:"slot"`
	Title   string `json:"title"`
	Role    string `json:"role"`
	// Pass is the loop's pass, for a reviewer.
	Pass      int    `json:"pass,omitempty"`
	Status    string `json:"status"`
	Activity  string `json:"activity,omitempty"`
	AgentKind string `json:"agent_kind,omitempty"`
	// Loop is the loop the two agents share.
	Loop RelatedLoop `json:"loop"`
}

// RelatedLoop is a review loop as a related agent row names it.
type RelatedLoop struct {
	Kind string `json:"kind"`
	// TaskID keys the loop: the handed-off card, or the workflow run's task.
	TaskID string `json:"task_id"`
	// Phase is the loop's state (ReviewPhase*, "author" for the author's
	// turn).
	Phase string `json:"phase"`
	RunID string `json:"run_id,omitempty"`
	Link  string `json:"link"`
}

// RelatedAgentsService finds the agents on the other side of the review
// loops an agent takes part in. The link comes from the loops' own records
// and whose work they are (openReviewLoops), never from folders: the
// reviewer works in a clone of its own.
type RelatedAgentsService struct {
	db *store.Store
}

// NewRelatedAgentsService reads loops and agents from db.
func NewRelatedAgentsService(db *store.Store) *RelatedAgentsService {
	return &RelatedAgentsService{db: db}
}

// RelatedAgents are the agents related to agentID (an agent ID) through an
// open review loop: a reviewer's author (or linked task), an author's
// reviewers. A loop drops out once it has ended: the handoff closed or the
// loop ended, no step of its run waiting on it.
func (s *RelatedAgentsService) RelatedAgents(ctx context.Context, agentID string) ([]RelatedAgent, error) {
	taskID, slot := SplitAgentID(agentID)
	if IsNamedSlot(slot) && slot != SlotReviewer {
		return nil, nil
	}
	loops, err := openReviewLoops(ctx, s.db)
	if err != nil {
		return nil, err
	}
	var out []RelatedAgent
	for i := range loops {
		loop := &loops[i]
		var row RelatedAgent
		ok := false
		switch {
		case slot == SlotReviewer && loop.ReviewerTask() == taskID:
			row, ok, err = s.authorRow(ctx, loop)
		case slot == store.SlotMain && loop.author() == taskID:
			row, ok, err = s.reviewerRow(ctx, loop)
		}
		if err != nil {
			return nil, err
		}
		if ok {
			row.Loop = relatedLoop(loop)
			out = append(out, row)
		}
	}
	return out, nil
}

// authorRow is what a loop's reviewer relates to: its author's main slot,
// or the board task it is linked to when no agent authors the loop.
func (s *RelatedAgentsService) authorRow(ctx context.Context, loop *openReviewLoop) (RelatedAgent, bool, error) {
	author := loop.author()
	if author == "" {
		return RelatedAgent{}, false, nil
	}
	if loop.handoff() || (loop.AgentAuthor && loop.Owner.Via == WorkViaAuthorTask) {
		row, err := s.agentRow(ctx, author, store.SlotMain, RelatedRoleAuthor)
		return row, err == nil, err
	}
	task, err := s.db.GetTask(ctx, author)
	if errors.Is(err, store.ErrNotFound) {
		return RelatedAgent{}, false, nil
	}
	if err != nil {
		return RelatedAgent{}, false, err
	}
	return RelatedAgent{TaskID: task.ID, Slot: store.SlotMain, Title: task.Title, Role: RelatedRoleLinkedTask, Status: RelatedAgentNone}, true, nil
}

// reviewerRow is a loop's reviewer: the reviewer slot's newest agent, which
// stays (marked ended) while the loop is open. None before a first pass.
func (s *RelatedAgentsService) reviewerRow(ctx context.Context, loop *openReviewLoop) (RelatedAgent, bool, error) {
	row, err := s.agentRow(ctx, loop.ReviewerTask(), SlotReviewer, RelatedRoleReviewer)
	if err != nil {
		return RelatedAgent{}, false, err
	}
	if row.Status == RelatedAgentNone {
		if loop.Pass == 0 {
			return RelatedAgent{}, false, nil
		}
		// A reviewer that ran a pass has ended once its session is gone
		// (a stopped agent's row is removed).
		row.Status = RelatedAgentEnded
	}
	row.Pass = loop.Pass
	return row, true, nil
}

// agentRow is a task slot's newest agent as a row.
func (s *RelatedAgentsService) agentRow(ctx context.Context, taskID, slot, role string) (RelatedAgent, error) {
	row := RelatedAgent{TaskID: taskID, Slot: slot, Role: role, AgentID: AgentSlotKey(taskID, slot), Status: RelatedAgentNone}
	if task, err := s.db.GetTask(ctx, taskID); err == nil {
		row.Title = task.Title
	} else if !errors.Is(err, store.ErrNotFound) {
		return RelatedAgent{}, err
	}
	session, err := s.db.LatestAgentSessionInSlot(ctx, taskID, slot)
	if errors.Is(err, store.ErrNotFound) {
		return row, nil
	}
	if err != nil {
		return RelatedAgent{}, err
	}
	row.AgentKind = session.AgentKind
	if session.Status == "running" {
		row.Status, row.Activity = RelatedAgentRunning, session.Activity
	} else {
		row.Status = RelatedAgentEnded
	}
	return row, nil
}

// relatedLoop is a loop as a related agent row names it.
func relatedLoop(loop *openReviewLoop) RelatedLoop {
	out := RelatedLoop{Kind: RelatedLoopWorkflow, TaskID: loop.HostTask, Phase: relatedPhase(loop.Phase), RunID: loop.RunID,
		Link: fmt.Sprintf("/workflows/runs/%s", loop.RunID)}
	if loop.handoff() {
		out.Kind, out.RunID, out.Link = RelatedLoopHandoff, "", "/board?highlight_task="+loop.HostTask
	}
	return out
}

// relatedPhase names the author's turn, which the loop record keeps as "".
func relatedPhase(phase string) string {
	if phase == ReviewPhaseAuthor {
		return "author"
	}
	return phase
}
