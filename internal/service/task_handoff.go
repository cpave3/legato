package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/stackgraph"
	"github.com/cpave3/legato/internal/engine/store"
)

var (
	// ErrHandoffInput: the handoff asked for cannot be made as asked (an
	// unknown purpose, no repository, a task that cannot travel).
	ErrHandoffInput = errors.New("cannot hand off that task")
	// ErrHandoffAgentRunning: the task's agent is running on this main.
	ErrHandoffAgentRunning = errors.New("the task's agent is running here")
)

// TaskHandoffRequest is a person handing off a task: to which worker (its
// instance ID), for what purpose, where the work starts, in which
// repository and with which agent tool (empty for the worker's default).
type TaskHandoffRequest struct {
	TaskID  string
	Worker  string
	Purpose string
	Kind    string // HandoffNewBranch when empty
	// Branch is the branch already on GitHub that a HandoffPushedBranch
	// handoff starts from; a new branch is always legato/<task id>.
	Branch    string
	Repo      string
	AgentKind string
	Model     string
	Account   string
	// Review overrides the worker's review passes; nil keeps its defaults.
	Review *ReviewPassOverride
	// Workflow names the worker's handoff workflow the task runs there;
	// empty for the worker's default, or its built-in process.
	Workflow string
	// HooksOff names the worker's managed hooks its agent is not given.
	HooksOff []string
}

// AwayTask is a task of this main away on a worker: where it went, how,
// and what the worker last said of it.
type AwayTask struct {
	TaskID           string `json:"task_id"`
	WorkerInstanceID string `json:"worker_instance_id"`
	WorkerName       string `json:"worker_name"`
	HandoffID        string `json:"handoff_id"`
	WorkerTaskID     string `json:"worker_task_id"`
	Purpose          string `json:"purpose"`
	Kind             string `json:"kind"`
	Repo             string `json:"repo"`
	Branch           string `json:"branch"`
	AgentKind        string `json:"agent_kind,omitempty"`
	LeftColumn       string `json:"left_column"`
	HandedOffAt      string `json:"handed_off_at"`
	// State is the worker's state of the handoff as last heard (pending,
	// in_progress, done, failed, returning), with Failure its reason when
	// failed and StateAt when it was heard; empty when nothing was.
	State   string `json:"state,omitempty"`
	Failure string `json:"failure,omitempty"`
	StateAt string `json:"state_at,omitempty"`
	// WorkerURL opens the task on the worker's web UI: the address the
	// worker gave, else its board with the card picked out.
	WorkerURL string `json:"worker_url,omitempty"`
	// Activity is the worker's agent as last heard (working, waiting,
	// idle, ended); WorkerColumn, WorkerTitle and Branches are the card's
	// column and title there and the branches pushed, in stack order.
	Activity     string   `json:"activity,omitempty"`
	WorkerColumn string   `json:"worker_column,omitempty"`
	WorkerTitle  string   `json:"worker_title,omitempty"`
	Branches     []string `json:"branches,omitempty"`
	// Review is the handoff's review passes as last heard, nil without.
	Review *HandoffReviewBlock `json:"review,omitempty"`
	// Stage and StageReason are the worker agent's stage as last heard
	// (see docs/ai/agent-states.md § Stages); empty from a worker that
	// sends none.
	Stage       string `json:"stage,omitempty"`
	StageReason string `json:"stage_reason,omitempty"`
	// Work is the state the worker derived, as last heard; nil for none, or
	// once the task is lost there. The work item API serves it.
	Work *WorkerWork `json:"-"`
	// Account and AccountLabel are the Claude account the worker's agent
	// launches with, as last heard ("default" for the default login), so a
	// wrong account is seen; AgentKind is then the worker's tool, not the
	// one asked for. Empty from a worker that sends none.
	Account      string `json:"account,omitempty"`
	AccountLabel string `json:"account_label,omitempty"`
	// Lost says why the worker no longer has the task, since LostAt; empty
	// while it has it.
	Lost   string `json:"lost,omitempty"`
	LostAt string `json:"lost_at,omitempty"`
	// WorkerUnreachableSince is when the worker went down, once it has been
	// down for longer than the grace; WorkerRefusedAt is when it stopped
	// accepting this main.
	WorkerUnreachableSince string `json:"worker_unreachable_since,omitempty"`
	WorkerRefusedAt        string `json:"worker_refused_at,omitempty"`
	// View is what the main shows of the task: one of the AwayView
	// constants, from the worker's state and activity and the main's own
	// view of the worker.
	View string `json:"view"`
}

// HandoffSummary is what a worker last said of a handoff, kept as the away
// task's last summary: first the state it accepted the handoff in, then
// each summary row it sends.
type HandoffSummary struct {
	HandoffID    string `json:"handoff_id"`
	WorkerTaskID string `json:"worker_task_id"`
	State        string `json:"state"`
	Failure      string `json:"failure,omitempty"`
	// URL opens the task on the worker: an address, or a path on the
	// worker's web UI (/board?highlight_task=...) the main puts after the
	// worker's address; empty for the main to make one.
	URL string `json:"url,omitempty"`
	// Activity is the agent's (HandoffActivityWorking, Waiting, Idle,
	// Ended); empty while the handoff is pending.
	Activity string `json:"activity,omitempty"`
	// Column is the card's column on the worker, Title its title there.
	Column string `json:"column,omitempty"`
	Title  string `json:"title,omitempty"`
	// Branches are the branches pushed for the task, in stack order.
	Branches []string `json:"branches,omitempty"`
	// Review is the handoff's review passes, on a worker that runs them.
	Review *HandoffReviewBlock `json:"review,omitempty"`
	// Stage and StageReason are the main slot agent's stage on the worker,
	// empty for none. Optional both ways: an older main ignores them, and
	// an older worker sends none.
	Stage       string `json:"stage,omitempty"`
	StageReason string `json:"stage_reason,omitempty"`
	// AgentKind is the agent tool the worker chose for the handoff, and
	// Account the Claude account it launches with ("default" for the
	// default login; empty for another tool), AccountLabel its label on
	// the worker (LEG-715). Optional both ways, like Stage.
	AgentKind    string `json:"agent_kind,omitempty"`
	Account      string `json:"account,omitempty"`
	AccountLabel string `json:"account_label,omitempty"`
	// Work is the state the worker's state engine derived for the card
	// (LEG-739), nil when it has none. Optional both ways, like Stage.
	Work *WorkerWork `json:"work,omitempty"`
}

func awayTaskFromRow(a store.AwayTask) AwayTask {
	away := AwayTask{TaskID: a.TaskID, WorkerInstanceID: a.WorkerInstanceID, WorkerName: a.WorkerName, HandoffID: a.HandoffID,
		WorkerTaskID: a.WorkerTaskID, Purpose: a.Purpose, Kind: a.Kind, Repo: a.Repo, Branch: a.Branch, AgentKind: a.AgentKind,
		LeftColumn: a.LeftColumn, HandedOffAt: a.CreatedAt}
	var summary HandoffSummary
	if a.LastSummary != nil && json.Unmarshal([]byte(*a.LastSummary), &summary) == nil {
		away.State, away.Failure, away.WorkerURL = summary.State, summary.Failure, summary.URL
		away.Activity, away.WorkerColumn, away.WorkerTitle, away.Branches = summary.Activity, summary.Column, summary.Title, summary.Branches
		away.Review = summary.Review
		away.Stage, away.StageReason = summary.Stage, summary.StageReason
		away.Work = summary.Work
		if summary.AgentKind != "" {
			away.AgentKind = summary.AgentKind
		}
		away.Account, away.AccountLabel = summary.Account, summary.AccountLabel
		if a.LastSummaryAt != nil {
			away.StateAt = *a.LastSummaryAt
		}
	}
	if strings.HasPrefix(away.WorkerURL, "/") && a.WorkerAddress != "" {
		away.WorkerURL = strings.TrimRight(a.WorkerAddress, "/") + away.WorkerURL
	}
	if away.WorkerURL == "" && a.WorkerAddress != "" && a.WorkerTaskID != "" {
		away.WorkerURL = strings.TrimRight(a.WorkerAddress, "/") + "/board?highlight_task=" + url.QueryEscape(a.WorkerTaskID)
	}
	awayReach(&away, a)
	return away
}

// WorkerHistoryURL is the session history of an away task on its worker:
// the worker's web UI at /agents/history, filtered to the worker's copy of
// the task. "" when the main does not know the worker's address.
func WorkerHistoryURL(a store.AwayTask) string {
	address := awayTaskFromRow(a).WorkerURL
	parsed, err := url.Parse(address)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || a.WorkerTaskID == "" {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host + "/agents/history?task=" + url.QueryEscape(a.WorkerTaskID)
}

// TaskHandoffOptions configure a main's handoffs.
type TaskHandoffOptions struct {
	// Workers reaches the paired workers.
	Workers *WorkerService
	// Bus hears that a task went away; nil for none.
	Bus *events.Bus
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// BaseBranch is this main's preset base_branch for a repository, ""
	// for none: a new branch on the worker starts from it.
	BaseBranch func(ctx context.Context, repo string) string
}

// TaskHandoffService is a main instance's side of handing tasks to workers:
// it sends the Handoff call and keeps the tasks it sent as away. While a
// task is away, the board refuses to change it (RefuseAway).
type TaskHandoffService struct {
	db   *store.Store
	opts TaskHandoffOptions
	// returning holds a *sync.Mutex per handoff being brought home.
	returning sync.Map
}

func NewTaskHandoffService(db *store.Store, opts TaskHandoffOptions) *TaskHandoffService {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &TaskHandoffService{db: db, opts: opts}
}

// HandOff hands a task to a worker. It checks the task can travel and the
// worker can take it (reachable, new enough, with the sandbox) before
// anything is sent, sends the Handoff call, and records the task as away.
// A call the worker never answered leaves the task here, not away; handing
// it to the same worker again reuses the handoff ID, so a worker that did
// get the first call makes no second card.
func (s *TaskHandoffService) HandOff(ctx context.Context, req TaskHandoffRequest) (AwayTask, error) {
	if s.opts.Workers == nil {
		return AwayTask{}, errors.New("this Legato has no workers")
	}
	if req.Kind == "" {
		req.Kind = HandoffNewBranch
	}
	if req.Account != "" && (len(req.Account) > maxHandoffField || !handoffAccountName.MatchString(req.Account)) {
		return AwayTask{}, fmt.Errorf("%w: account must be a logical account name, not a path", ErrHandoffInput)
	}
	req.Repo = strings.TrimSpace(req.Repo)
	req.Branch = strings.TrimSpace(req.Branch)
	switch {
	case req.Purpose != HandoffMakeChange && req.Purpose != HandoffFindOut:
		return AwayTask{}, fmt.Errorf("%w: the purpose is %s or %s", ErrHandoffInput, HandoffMakeChange, HandoffFindOut)
	case req.Kind == HandoffPushedBranch && req.Branch == "":
		return AwayTask{}, fmt.Errorf("%w: name the pushed branch the work starts from", ErrHandoffInput)
	case req.Kind == HandoffPushedBranch && !stackgraph.ValidBranchName(req.Branch):
		return AwayTask{}, fmt.Errorf("%w: %q is not a branch name", ErrHandoffInput, req.Branch)
	case req.Kind != HandoffNewBranch && req.Kind != HandoffPushedBranch:
		return AwayTask{}, fmt.Errorf("%w: the work starts on %s or %s", ErrHandoffInput, HandoffNewBranch, HandoffPushedBranch)
	case !strings.Contains(req.Repo, "/"):
		return AwayTask{}, fmt.Errorf("%w: name the repository as owner/name", ErrHandoffInput)
	}
	task, err := s.db.GetTask(ctx, req.TaskID)
	if errors.Is(err, store.ErrNotFound) {
		return AwayTask{}, fmt.Errorf("%w: no task %s", ErrHandoffInput, req.TaskID)
	}
	if err != nil {
		return AwayTask{}, err
	}
	switch {
	case task.ArchivedAt != nil:
		return AwayTask{}, fmt.Errorf("%w: task %s is archived", ErrHandoffInput, task.ID)
	case task.Ephemeral:
		return AwayTask{}, fmt.Errorf("%w: task %s is not on the board", ErrHandoffInput, task.ID)
	case task.Provider != nil && (task.RemoteID == nil || *task.RemoteID == ""):
		return AwayTask{}, fmt.Errorf("%w: task %s has no %s key to hand off with", ErrHandoffInput, task.ID, TicketProviderLabel(*task.Provider))
	}
	if err := RefuseAway(ctx, s.db, task.ID); err != nil {
		return AwayTask{}, err
	}
	if _, err := s.db.GetAgentSessionByTaskID(ctx, task.ID); err == nil {
		return AwayTask{}, fmt.Errorf("%w: stop task %s's agent before handing it off", ErrHandoffAgentRunning, task.ID)
	} else if !errors.Is(err, store.ErrNotFound) {
		return AwayTask{}, err
	}

	client, err := s.opts.Workers.Client(ctx, req.Worker)
	if err != nil {
		return AwayTask{}, err
	}
	name := client.Worker.Name
	meta, err := client.Meta(ctx)
	if errors.Is(err, ErrWorkerUnreachable) {
		s.opts.Workers.MarkUnreachable(ctx, client.Worker.InstanceID)
		return AwayTask{}, &handoffWorkerError{ErrWorkerUnreachable, fmt.Sprintf("%s did not answer, so nothing was sent", name)}
	}
	if err != nil {
		return AwayTask{}, refusedBy(name, err)
	}
	if meta.Handoff < HandoffProtocolVersion {
		return AwayTask{}, &handoffWorkerError{ErrWorkerTooOld, fmt.Sprintf("update the worker: %s runs Legato %s, which cannot take a handoff from this one", name, orUnknown(meta.Version))}
	}
	// What the worker can do is read again now: a worker that holds none
	// of this main's tasks has no connection to refresh it, and an advert
	// from pairing may refuse what the worker now takes. A failed read
	// keeps the stored one.
	// codeeval-ignore lost-errors/log-and-continue: documented above: a failed read keeps the stored advert, which the checks below use
	if err := s.opts.Workers.RefreshAdvert(ctx, client); err != nil {
		log.Printf("handoff: %s's advert: %v", name, err)
	}
	// The worker's definition decides access: a repository its advert does
	// not list is refused here, in the words the Hand off form uses.
	if advert := client.Worker.Advert; advert != nil && !advert.MCPTools {
		return AwayTask{}, &handoffWorkerError{ErrWorkerRefused, fmt.Sprintf("turn on agents.mcp.enabled on %s: its agents get no Legato tools (add_task_note, submit_review), which a handed-off agent needs", name)}
	}
	if !client.Worker.Advert.CanClone(req.Repo) {
		return AwayTask{}, &handoffWorkerError{ErrWorkerRefused, fmt.Sprintf("%s can't clone %s: its GitHub credentials do not list it", name, req.Repo)}
	}
	if meta.Sandbox == nil || !*meta.Sandbox {
		return AwayTask{}, &handoffWorkerError{ErrWorkerRefused, fmt.Sprintf("%s cannot run agents in Legato's sandbox, which a handed-off agent needs", name)}
	}
	meta.HandoffFeatures = workerFeatures(meta)
	// Review passes turned off, to a worker that runs none, is what the
	// worker does anyway: the override is left out.
	if req.Review != nil && meta.ReviewPasses == nil && req.Review.OnlyOff() {
		req.Review = nil
	}
	if req.Review != nil && meta.ReviewPasses == nil {
		return AwayTask{}, &handoffWorkerError{ErrWorkerRefused, fmt.Sprintf("%s does not run review passes", name)}
	}
	// What the call carries beyond a local task on a new branch is sent
	// only to a worker that lists its feature: an older worker would drop
	// it and answer 201 all the same.
	if req.Review != nil && !slices.Contains(meta.HandoffFeatures, HandoffFeatureReviewOverride) && req.Review.OnlyOff() {
		req.Review = nil
	}
	base := ""
	if req.Kind != HandoffPushedBranch && s.opts.BaseBranch != nil {
		base = s.opts.BaseBranch(ctx, req.Repo)
	}
	req.Model = strings.TrimSpace(req.Model)
	for _, need := range []struct {
		feature string
		used    bool
	}{
		{HandoffFeatureTicket, task.Provider != nil},
		{HandoffFeaturePushedBranch, req.Kind == HandoffPushedBranch},
		{HandoffFeatureReviewOverride, req.Review != nil},
		{HandoffFeatureReviewPreset, req.Review != nil && strings.TrimSpace(req.Review.Preset) != ""},
		{HandoffFeatureBase, base != ""},
		{HandoffFeatureAccount, req.Account != ""},
		{HandoffFeatureModel, req.Model != ""},
		{HandoffFeatureWorkflow, req.Workflow != ""},
		{HandoffFeatureManagedHooks, len(req.HooksOff) > 0},
	} {
		if need.used && !slices.Contains(meta.HandoffFeatures, need.feature) {
			return AwayTask{}, &handoffWorkerError{ErrWorkerTooOld, fmt.Sprintf("%s is too old for %s: update it (it runs Legato %s)", name, need.feature, orUnknown(meta.Version))}
		}
	}
	req.Workflow = strings.TrimSpace(req.Workflow)
	if err := checkHandoffWorkflow(name, client.Worker.Advert, req); err != nil {
		return AwayTask{}, err
	}

	notes, err := s.db.ListTaskNotes(ctx, task.ID)
	if err != nil {
		return AwayTask{}, err
	}
	now := s.opts.Now().UTC().Format(time.RFC3339)
	branch := HandoffBranchBase(task.ID)
	if req.Kind == HandoffPushedBranch {
		branch = req.Branch
	}
	row := store.AwayTask{TaskID: task.ID, WorkerInstanceID: client.Worker.InstanceID, State: store.AwaySending, Purpose: req.Purpose,
		Kind: req.Kind, Repo: req.Repo, Branch: branch, AgentKind: req.AgentKind, LeftColumn: task.Status,
		CreatedAt: now, UpdatedAt: now}
	// An earlier attempt to this worker that was never answered: its ID
	// again, so the worker answers with the card it made, if it made one.
	if earlier, err := s.db.OpenAwayTask(ctx, task.ID); err == nil && earlier.State == store.AwaySending && earlier.WorkerInstanceID == row.WorkerInstanceID {
		row.HandoffID = earlier.HandoffID
		row.CreatedAt = earlier.CreatedAt
		if err := s.db.DeleteAwayTask(ctx, earlier.HandoffID); err != nil {
			return AwayTask{}, err
		}
	} else if err == nil {
		// A handoff to another worker that was never answered is given up.
		if err := s.db.DeleteAwayTask(ctx, earlier.HandoffID); err != nil {
			return AwayTask{}, err
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		return AwayTask{}, err
	}
	if row.HandoffID == "" {
		row.HandoffID = newHandoffID()
	}
	if err := s.db.InsertAwayTask(ctx, row); errors.Is(err, store.ErrConflict) {
		return AwayTask{}, fmt.Errorf("%w: task %s is being handed off already", ErrHandoffInput, task.ID)
	} else if err != nil {
		return AwayTask{}, err
	}

	call := HandoffCall{HandoffID: row.HandoffID, MainTaskID: task.ID, Title: task.Title, Details: task.DescriptionMD, Notes: []HandoffCallNote{},
		Repo: row.Repo, Purpose: row.Purpose, Kind: row.Kind, Branch: row.Branch, AgentKind: row.AgentKind, Model: req.Model, Account: req.Account}
	for _, n := range notes {
		call.Notes = append(call.Notes, HandoffCallNote{ID: n.ID, Body: n.Body, CreatedAt: n.CreatedAt})
	}
	call.Ticket = handoffTicket(task)
	call.Review = req.Review
	call.Base = base
	call.Workflow = req.Workflow
	call.HooksOff = req.HooksOff
	var accepted HandoffAccepted
	if err := client.Call(ctx, http.MethodPost, HandoffCallPath, call, &accepted); err != nil {
		if errors.Is(err, ErrWorkerUnreachable) {
			s.opts.Workers.MarkUnreachable(ctx, client.Worker.InstanceID)
			return AwayTask{}, &handoffWorkerError{ErrWorkerUnreachable, fmt.Sprintf("%s did not answer; handing the task to %s again is safe", name, name)}
		}
		// The worker answered and made nothing.
		_ = s.db.DeleteAwayTask(ctx, row.HandoffID)
		return AwayTask{}, refusedBy(name, err)
	}
	if accepted.WorkerInstanceID != client.Worker.InstanceID || accepted.WorkerTaskID == "" {
		_ = s.db.DeleteAwayTask(ctx, row.HandoffID)
		return AwayTask{}, &handoffWorkerError{ErrWorkerRefused, fmt.Sprintf("%s answers as %s, not %s", name, orUnknown(accepted.WorkerInstanceID), client.Worker.InstanceID)}
	}
	at := s.opts.Now().UTC().Format(time.RFC3339)
	if err := s.db.SetAwayTaskAway(ctx, row.HandoffID, accepted.WorkerTaskID, at); err != nil {
		return AwayTask{}, err
	}
	// The state it was accepted in is the first thing known of it.
	summary, _ := json.Marshal(HandoffSummary{HandoffID: row.HandoffID, WorkerTaskID: accepted.WorkerTaskID, State: accepted.State, Failure: accepted.Failure})
	// A row heard on the worker's connection meanwhile is newer.
	if err := s.db.SetAwayTaskSummaryIfNone(ctx, row.HandoffID, string(summary), at); err != nil {
		return AwayTask{}, err
	}
	s.publish(events.EventCardsRefreshed, task.ID)
	away, err := s.Away(ctx, task.ID)
	if err != nil {
		return AwayTask{}, err
	}
	return *away, nil
}

// checkHandoffWorkflow refuses a workflow the worker does not advertise,
// or one that does not take the handoff's purpose, before anything is
// sent; the worker checks again. No workflow is always allowed: the worker
// runs its default, or its built-in process.
func checkHandoffWorkflow(name string, advert *HandoffAdvert, req TaskHandoffRequest) error {
	if req.Workflow == "" || advert == nil {
		return nil
	}
	var names []string
	for _, w := range advert.Workflows {
		if w.Name != req.Workflow {
			names = append(names, w.Name)
			continue
		}
		if len(w.Purposes) > 0 && !slices.Contains(w.Purposes, req.Purpose) {
			return &handoffWorkerError{ErrWorkerRefused, fmt.Sprintf("%s's workflow %s takes only %s handoffs, not %s", name, w.Name, strings.Join(w.Purposes, " and "), req.Purpose)}
		}
		return nil
	}
	has := "it has none"
	if len(names) > 0 {
		has = "it has " + strings.Join(names, ", ")
	}
	return &handoffWorkerError{ErrWorkerRefused, fmt.Sprintf("%s has no handoff workflow %q (%s)", name, req.Workflow, has)}
}

// handoffTicket is what travels of a provider-backed task's ticket, whatever
// its provider: its key, its text as last synced and its address. Its
// Legato details travel as the call's details, and the link to the provider
// and its sync stay here. A copy handed on names the provider it came from.
// Nil for a local task.
func handoffTicket(task *store.Task) *HandoffTicket {
	if task.Provider == nil || task.RemoteID == nil {
		return nil
	}
	provider := *task.Provider
	if from := HandoffCopyOf(provider); from != "" {
		provider = from
	}
	return &HandoffTicket{Provider: provider, Key: *task.RemoteID, Text: task.RemoteDescriptionMD, URL: parseRemoteMeta(task.RemoteMeta).URL}
}

// Away is a task's handoff while it is away, or nil when it is not away.
func (s *TaskHandoffService) Away(ctx context.Context, taskID string) (*AwayTask, error) {
	row, err := s.db.OpenAwayTask(ctx, taskID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && row.State != store.AwayAway) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	away := awayTaskFromRow(*row)
	return &away, nil
}

// ListAway lists the tasks away on workers, oldest handoff first.
func (s *TaskHandoffService) ListAway(ctx context.Context) ([]AwayTask, error) {
	rows, err := s.db.ListAwayTasks(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]AwayTask, 0, len(rows))
	for _, r := range rows {
		out = append(out, awayTaskFromRow(r))
	}
	return out, nil
}

// handoffWorkerError is a handoff that failed at the worker, in words that
// name it; errors.Is matches Kind (ErrWorkerUnreachable, ErrWorkerRefused,
// ErrWorkerTooOld).
type handoffWorkerError struct {
	Kind    error
	Message string
}

func (e *handoffWorkerError) Error() string { return e.Message }
func (e *handoffWorkerError) Unwrap() error { return e.Kind }

// refusedBy is a worker's refusal of a handoff, in its own words.
func refusedBy(name string, err error) error {
	var refusal *WorkerRefusal
	if errors.As(err, &refusal) {
		return &handoffWorkerError{ErrWorkerRefused, fmt.Sprintf("%s refused the handoff: %s", name, refusal.Message)}
	}
	return err
}

func newHandoffID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "ho-" + hex.EncodeToString(b)
}
