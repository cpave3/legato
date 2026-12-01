package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/cpave3/legato/internal/engine/gitrepo"
	"github.com/cpave3/legato/internal/engine/store"
)

// ChangesFrom is what an agent's changes are compared with.
type ChangesFrom string

const (
	// ChangesFromBase is where its branch left the repository's base branch.
	ChangesFromBase ChangesFrom = "base"
	// ChangesFromStart is the commit checked out when Legato started it.
	ChangesFromStart ChangesFrom = "start"
)

// Why an agent's changes cannot be read (ChangesUnavailable.Reason).
const (
	ChangesAway       = "away"
	ChangesNoCheckout = "no_checkout"
	ChangesNoBase     = "no_base"
	ChangesNoStart    = "no_start"
)

// ErrBadChangesFrom is a ChangesFrom that is none of the known ones.
var ErrBadChangesFrom = errors.New(`from must be "base" or "start"`)

// AgentChanges is what an agent's work has changed. With Unavailable set,
// nothing after it but Start and PullRequest is filled.
type AgentChanges struct {
	TaskID      string              `json:"task_id"`
	From        ChangesFrom         `json:"from"`
	Unavailable *ChangesUnavailable `json:"unavailable,omitempty"`
	// Start is the commit the agent started on, "" when none is recorded.
	Start       string              `json:"start,omitempty"`
	PullRequest *ChangesPullRequest `json:"pull_request,omitempty"`
	Branch      string              `json:"branch,omitempty"`
	Head        string              `json:"head,omitempty"`
	Base        string              `json:"base,omitempty"`
	// BaseRef is the branch Base was found from, "" for From start.
	BaseRef string `json:"base_ref,omitempty"`
	// Totals counts Committed and Uncommitted together; a file in both is
	// one file.
	Totals      ChangesTotals   `json:"totals"`
	Committed   ChangesList     `json:"committed"`
	Uncommitted ChangesList     `json:"uncommitted"`
	Commits     []ChangesCommit `json:"commits"`
	// Truncated says a list was cut at its limit; the totals count only
	// what is listed.
	Truncated bool `json:"truncated"`
}

type ChangesUnavailable struct {
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

type ChangesPullRequest struct {
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	URL    string `json:"url,omitempty"`
	Branch string `json:"branch,omitempty"`
}

type ChangesTotals struct {
	Files   int `json:"files"`
	Added   int `json:"added"`
	Removed int `json:"removed"`
}

type ChangesList struct {
	ChangesTotals
	Changes []ChangesFile `json:"changes"`
}

type ChangesFile struct {
	Path    string `json:"path"`
	OldPath string `json:"old_path,omitempty"`
	Status  string `json:"status"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Binary  bool   `json:"binary,omitempty"`
}

type ChangesCommit struct {
	SHA     string    `json:"sha"`
	Subject string    `json:"subject"`
	Time    time.Time `json:"time"`
}

// AgentChangesService reads what an agent's work has changed in its
// checkout. Nothing is stored and nothing in the checkout is written: it is
// read each time.
type AgentChangesService struct {
	store *store.Store
	git   gitrepo.Runner
}

func NewAgentChangesService(db *store.Store) *AgentChangesService {
	return &AgentChangesService{store: db}
}

// Changes reads what the agent of taskID changed since from.
func (s *AgentChangesService) Changes(ctx context.Context, taskID string, from ChangesFrom) (*AgentChanges, error) {
	if from == "" {
		from = ChangesFromBase
	}
	if from != ChangesFromBase && from != ChangesFromStart {
		return nil, ErrBadChangesFrom
	}
	out := &AgentChanges{TaskID: taskID, From: from, Commits: []ChangesCommit{},
		Committed: ChangesList{Changes: []ChangesFile{}}, Uncommitted: ChangesList{Changes: []ChangesFile{}}}
	if err := RefuseAway(ctx, s.store, taskID); err != nil {
		var away *TaskAwayError
		if !errors.As(err, &away) {
			return nil, err
		}
		return out.unavailable(ChangesAway, fmt.Sprintf("The task is away on %s, and its files are there. Open the agent on that Legato to see what it changed.", away.Worker)), nil
	}
	place, err := agentPlaceOf(ctx, s.store, taskID)
	if err != nil {
		return nil, err
	}
	if place.Execution != nil {
		out.Start = place.Execution.StartHead
	}
	if place.Dir == "" {
		return out.unavailable(ChangesNoCheckout, "No working directory is recorded for this agent."), nil
	}
	if _, err := os.Stat(place.Dir); errors.Is(err, os.ErrNotExist) {
		return out.unavailable(ChangesNoCheckout, "The agent's working directory is no longer there."), nil
	}
	commit := ""
	if from == ChangesFromStart {
		if commit = out.Start; commit == "" {
			return out.unavailable(ChangesNoStart, "Legato did not record the commit this agent started on."), nil
		}
	}
	changes, err := s.git.Changes(ctx, place.Dir, commit)
	switch {
	case errors.Is(err, gitrepo.ErrNoCheckout):
		return out.unavailable(ChangesNoCheckout, "The agent does not work in a Git checkout."), nil
	case errors.Is(err, gitrepo.ErrNoBase):
		return out.unavailable(ChangesNoBase, "The checkout has no origin/HEAD, main or master to compare with."), nil
	case errors.Is(err, gitrepo.ErrNoCommit) && from == ChangesFromStart:
		return out.unavailable(ChangesNoStart, "The commit this agent started on is no longer in the checkout."), nil
	case errors.Is(err, gitrepo.ErrNoCommit):
		return out.unavailable(ChangesNoBase, "Nothing is committed in the checkout yet."), nil
	case err != nil:
		return nil, err
	}
	out.fill(changes)
	if out.PullRequest, err = s.pullRequest(ctx, place.TaskID, out.Branch); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *AgentChanges) unavailable(reason, message string) *AgentChanges {
	c.Unavailable = &ChangesUnavailable{Reason: reason, Message: message}
	return c
}

func (c *AgentChanges) fill(changes gitrepo.Changes) {
	c.Branch, c.Head, c.Base, c.BaseRef, c.Truncated = changes.Branch, changes.Head, changes.Base, changes.BaseRef, changes.Truncated
	c.Committed, c.Uncommitted = changesList(changes.Committed), changesList(changes.Uncommitted)
	paths := map[string]bool{}
	for _, list := range []ChangesList{c.Committed, c.Uncommitted} {
		for _, file := range list.Changes {
			paths[file.Path] = true
		}
	}
	c.Totals = ChangesTotals{Files: len(paths), Added: c.Committed.Added + c.Uncommitted.Added, Removed: c.Committed.Removed + c.Uncommitted.Removed}
	for _, commit := range changes.Commits {
		c.Commits = append(c.Commits, ChangesCommit{SHA: commit.SHA, Subject: commit.Subject, Time: commit.Time})
	}
}

func changesList(files []gitrepo.ChangedFile) ChangesList {
	list := ChangesList{ChangesTotals: ChangesTotals{Files: len(files)}, Changes: make([]ChangesFile, 0, len(files))}
	for _, f := range files {
		list.Added += f.Added
		list.Removed += f.Removed
		list.Changes = append(list.Changes, ChangesFile{Path: f.Path, OldPath: f.OldPath, Status: string(f.Status), Added: f.Added, Removed: f.Removed, Binary: f.Binary})
	}
	return list
}

// pullRequest is the task's pull request on the branch checked out, else
// its only one.
func (s *AgentChangesService) pullRequest(ctx context.Context, taskID, branch string) (*ChangesPullRequest, error) {
	task, err := s.store.GetTask(ctx, taskID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	branches, err := s.store.ListTaskBranches(ctx, taskID)
	if err != nil {
		return nil, err
	}
	prs := TaskPullRequests(task, branches)
	for _, pr := range prs {
		if pr.Branch != "" && pr.Branch == branch {
			return changesPullRequest(pr), nil
		}
	}
	if len(prs) == 1 {
		return changesPullRequest(prs[0]), nil
	}
	return nil, nil
}

func changesPullRequest(pr PRMetaView) *ChangesPullRequest {
	return &ChangesPullRequest{Repo: pr.Repo, Number: pr.PRNumber, URL: pr.PRURL, Branch: pr.Branch}
}
