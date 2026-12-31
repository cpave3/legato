package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/cpave3/legato/config"
	"log"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/stackgraph"
	"github.com/cpave3/legato/internal/engine/store"
)

// HandoffAgents is what a worker asks of its agent service to start a
// handed-off task's agent.
type HandoffAgents interface {
	SpawnAgent(ctx context.Context, taskID string, width, height int, opts ...AgentSpawnOptions) error
	RegisteredAdapters() []string
	DefaultAdapter() string
	// NewWorkDefaults are this worker's own defaults for new work in a
	// repository: its own usage policy, never the main's.
	NewWorkDefaults(ctx context.Context, repo string) (NewWorkDefaults, error)
	AdapterFor(kind string) AIToolAdapter
	GetAgentSession(ctx context.Context, taskID string) (*store.AgentSession, error)
	// KillAgent stops a card's agent, when a return or recall takes the
	// task back.
	KillAgent(ctx context.Context, taskID string) error
	// ReconcileSessions and GetTaskResumeSession bring a handoff's author
	// back (ResumeAuthor).
	ReconcileSessions(ctx context.Context) error
	GetTaskResumeSession(ctx context.Context, taskID, agentKind string) (*TaskResumeSession, error)
}

// HandoffRepositories is what a worker asks of its repository cache: which
// repositories it can clone, and whether GitHub has a branch a handoff
// starts from (RepositoryService).
type HandoffRepositories interface {
	CloneChecker
	// PushedBranch fetches the repository's cache and returns its default
	// branch, or ErrBranchNotOnGitHub when GitHub has no such branch.
	PushedBranch(ctx context.Context, repo, branch string) (base string, err error)
	// Refresh fetches the repository's cache now, whatever its max age.
	Refresh(ctx context.Context, repo string) (string, error)
}

// HandoffGrants is what a worker asks of its credential broker for a
// make-a-change handoff's session.
type HandoffGrants interface {
	GrantBranches(ctx context.Context, g BranchGrant) (int, error)
}

// HandoffWorkerOptions configure a worker's side of handoff.
type HandoffWorkerOptions struct {
	// Agents starts the agents.
	Agents HandoffAgents
	// Repositories says which repositories this worker can clone and
	// which branches GitHub has (the repository service); nil when it can
	// clone none.
	Repositories HandoffRepositories
	// Sandbox says whether agents can run in Legato's sandbox here. A
	// worker without it refuses every handoff.
	Sandbox func() bool
	// Grants allows a make-a-change handoff's session to push its
	// branches and open draft pull requests without asking (the credential
	// broker); nil grants nothing, and the session asks as any other.
	Grants HandoffGrants
	// PullRequests is each repository's pull request mode here, which a
	// make-a-change handoff's brief states; nil: drafts.
	PullRequests PullRequestModeSource
	// Reviews holds a reviewed handoff in progress until its review is
	// clean (ReviewPassService); nil lets Done mean done.
	Reviews HandoffReviews
	// Stacks reads the Staccato stacks of the cards' clones, whose
	// document step 1 of a return gives back (the task stack service); nil
	// gives none back.
	Stacks HandoffStacks
	// Bus hears of new cards and changed handoffs; nil for none.
	Bus *events.Bus
	// Run runs an agent start; the default runs it in its own goroutine.
	Run func(func())
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// StreamRescan is how often an Events stream looks again at its
	// main's handoffs, besides when this process publishes a change: an
	// agent's activity set by another process may tell this one nothing.
	// 5 seconds when zero.
	StreamRescan time.Duration
}

// HandoffMain is the paired main instance a handoff call comes from.
type HandoffMain struct {
	InstanceID string
	Name       string
}

// HandoffWorkerService is a worker instance's side of handoff: it accepts a
// main's Handoff call (a card in the main's workspace, its notes, a durable
// record), then starts the task's agent, sandboxed and unattended, with the
// handoff's brief. The record moves pending → in_progress → done (the card
// in a column named Done), or failed with the reason.
type HandoffWorkerService struct {
	db   *store.Store
	opts HandoffWorkerOptions

	advertMu sync.Mutex
	// carried gives the cards' states (SetWork), under advertMu.
	carried   HandoffWork
	advert    HandoffAdvertSources
	workflows HandoffWorkflowRuns
}

func NewHandoffWorkerService(db *store.Store, opts HandoffWorkerOptions) *HandoffWorkerService {
	if opts.Run == nil {
		opts.Run = func(f func()) { go f() }
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &HandoffWorkerService{db: db, opts: opts}
}

const (
	maxHandoffField = 200
	maxHandoffTitle = 500
	maxHandoffText  = 256 << 10
	maxHandoffNotes = 500
)

// ticketProviderName is a provider's name as a handoff's ticket names it
// ("jira", "burnlite"); its card's provider is that name and "-copy".
// mainTaskID is a main's task ID (a local ID, or a ticket's key such as
// LEG-33): it becomes the agent's LEGATO_HOLDER and is named in the brief's
// own words, so it may hold nothing but a task ID's characters.
var mainTaskID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,199}$`)

var ticketProviderName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,49}$`)

var handoffAccountName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

func validateHandoffCall(call HandoffCall) error {
	if call.Account != "" && (len(call.Account) > maxHandoffField || !handoffAccountName.MatchString(call.Account)) {
		return handoffErr("bad_request", "account must be a logical account name, not a path")
	}
	switch {
	case len(call.HandoffID) == 0 || len(call.HandoffID) > maxHandoffField:
		return handoffErr("bad_request", "handoff_id must be 1 to 200 characters")
	case !mainTaskID.MatchString(call.MainTaskID):
		return handoffErr("bad_request", "main_task_id must be a task ID: letters, digits, '.', '_' and '-', at most 200")
	case strings.TrimSpace(call.Title) == "" || len(call.Title) > maxHandoffTitle:
		return handoffErr("bad_request", "title must be 1 to 500 characters")
	case len(call.Details) > maxHandoffText:
		return handoffErr("bad_request", "details must be at most 256 KiB")
	case len(call.Notes) > maxHandoffNotes:
		return handoffErr("bad_request", "at most 500 notes travel with a task")
	case call.Purpose != HandoffMakeChange && call.Purpose != HandoffFindOut:
		return handoffErr("bad_request", "purpose must be %s or %s", HandoffMakeChange, HandoffFindOut)
	case call.Kind != HandoffNewBranch && call.Kind != HandoffPushedBranch:
		return handoffErr("bad_request", "kind must be %s or %s", HandoffNewBranch, HandoffPushedBranch)
	case call.Ticket != nil && !ticketProviderName.MatchString(call.Ticket.Provider):
		return handoffErr("bad_request", "ticket.provider must name a provider: lowercase letters, digits, - and _, at most 50")
	case call.Ticket != nil && (strings.TrimSpace(call.Ticket.Key) == "" || len(call.Ticket.Key) > maxHandoffField):
		return handoffErr("bad_request", "ticket.key must be 1 to 200 characters")
	case call.Ticket != nil && len(call.Ticket.Text) > maxHandoffText:
		return handoffErr("bad_request", "ticket.text must be at most 256 KiB")
	case call.Ticket != nil && call.Ticket.URL != "" && !webAddress(call.Ticket.URL):
		return handoffErr("bad_request", "ticket.url must be an http or https address")
	case validRepo(call.Repo) != nil:
		return handoffErr("bad_request", "repo must be a GitHub repository, owner/name")
	case !stackgraph.ValidBranchName(call.Branch):
		return handoffErr("bad_request", "branch must name a branch")
	case call.Base != "" && (call.Kind != HandoffNewBranch || !stackgraph.ValidBranchName(call.Base)):
		return handoffErr("bad_request", "base must name a branch, and only for a new branch")
	}
	for _, n := range call.Notes {
		if n.ID == "" || len(n.ID) > maxHandoffField || len(n.Body) > maxHandoffText {
			return handoffErr("bad_request", "each note needs an id and at most 256 KiB of body")
		}
	}
	return nil
}

// Accept takes a main's Handoff call. It checks the handoff can run here
// (the sandbox, a known agent tool that can run unattended, a repository
// this worker can clone) before it makes anything, then makes the card in
// the main's workspace with the main's notes and stores the handoff as
// pending, all in one transaction; the agent starts afterwards. The same
// handoff ID and body again answers with the card already made (created
// false); the same ID with another body is idempotency_conflict.
func (s *HandoffWorkerService) Accept(ctx context.Context, main HandoffMain, call HandoffCall) (HandoffAccepted, bool, error) {
	if err := validateHandoffCall(call); err != nil {
		return HandoffAccepted{}, false, err
	}
	hash := requestHash(call)
	if existing, err := s.db.GetHandoff(ctx, main.InstanceID, call.HandoffID); err == nil {
		if existing.RequestHash != hash {
			return HandoffAccepted{}, false, handoffErr("idempotency_conflict", "handoff %s was made with a different request", call.HandoffID)
		}
		accepted, err := s.accepted(ctx, existing)
		return accepted, false, err
	} else if !errors.Is(err, store.ErrNotFound) {
		return HandoffAccepted{}, false, err
	}

	if s.opts.Sandbox == nil || !s.opts.Sandbox() {
		return HandoffAccepted{}, false, handoffErr("no_sandbox", "this worker cannot run agents in Legato's sandbox, which a handed-off agent needs")
	}
	// The brief asks the agent to record its work with add_task_note, and
	// a reviewer reports through submit_review: Legato's MCP tools.
	if s.mcpToolsOff() {
		return HandoffAccepted{}, false, handoffErr("no_mcp_tools", "this worker's agents get no Legato tools (add_task_note, submit_review), which a handed-off agent needs: turn on agents.mcp.enabled here")
	}
	if s.opts.Agents == nil {
		return HandoffAccepted{}, false, handoffErr("unknown_agent", "this worker cannot start agents")
	}
	var err error
	defaults := NewWorkDefaults{Agent: call.AgentKind, Account: call.Account}
	if defaults.Agent == "" && call.Account != "" {
		defaults.Agent = "claude-code"
	}
	repo, _ := config.NormalizeRepository(call.Repo)
	if defaults.Agent == "" {
		defaults, err = s.opts.Agents.NewWorkDefaults(ctx, repo)
		if err != nil {
			return HandoffAccepted{}, false, err
		}
	} else if call.Account == "" && defaults.Agent == "claude-code" {
		// A main that names Claude Code and no account leaves the account
		// to this worker: its usage profile's, when that is Claude Code's
		// too (LEG-715). "default" is how a main asks for the default login.
		own, err := s.opts.Agents.NewWorkDefaults(ctx, repo)
		if err != nil {
			return HandoffAccepted{}, false, err
		}
		defaults.Account = own.AccountFor(defaults.Agent)
	}
	if call.Account != "" {
		defaults.Account = call.Account
	}
	agentKind, err := s.agentKind(defaults.Agent)
	if err != nil {
		return HandoffAccepted{}, false, err
	}
	model := strings.TrimSpace(call.Model)
	if model != "" {
		// An explicit launch model takes precedence over the worker's usage-profile tier.
		defaults.Tier = ""
		if capAdapter, ok := s.opts.Agents.AdapterFor(agentKind).(ModelCapabilityAdapter); ok {
			if _, err := capAdapter.ResolveLaunchModel(ctx, LaunchModelRequest{Model: model}); err != nil {
				return HandoffAccepted{}, false, handoffErr("invalid_model", "%v", err)
			}
		}
	}
	account, err := s.handoffAccount(ctx, agentKind, defaults.Account)
	if err != nil {
		return HandoffAccepted{}, false, err
	}
	var review *ReviewPassSettings
	if call.Review != nil {
		if s.opts.Reviews == nil {
			return HandoffAccepted{}, false, handoffErr("no_review_passes", "this worker does not run review passes")
		}
		settings, err := s.opts.Reviews.Override(*call.Review)
		if err != nil {
			return HandoffAccepted{}, false, handoffErr("review_override", "%v", err)
		}
		review = &settings
	}
	workflow, err := s.handoffWorkflow(ctx, call)
	if err != nil {
		return HandoffAccepted{}, false, err
	}
	if s.opts.Repositories == nil {
		return HandoffAccepted{}, false, handoffErr("cannot_clone", "this worker cannot clone %s: it has no repository cache", call.Repo)
	}
	if problem := s.opts.Repositories.CloneProblem(call.Repo); problem != "" {
		return HandoffAccepted{}, false, handoffErr("cannot_clone", "this worker cannot clone %s: %s", call.Repo, problem)
	}

	workspaceID, err := s.db.EnsureMainWorkspace(ctx, main.InstanceID, main.Name)
	if err != nil {
		return HandoffAccepted{}, false, err
	}
	column, err := s.newTaskColumn(ctx)
	if err != nil {
		return HandoffAccepted{}, false, err
	}
	now := s.opts.Now().UTC().Format(time.RFC3339)
	task := store.Task{ID: store.GenerateTaskID(), Title: call.Title, Description: call.Details, DescriptionMD: call.Details,
		Status: column, WorkspaceID: &workspaceID, CreatedAt: now, UpdatedAt: now}
	if call.Ticket != nil {
		ticketCopy(&task, *call.Ticket)
	}
	if existing, err := s.db.ListTasksByStatus(ctx, column); err == nil {
		for _, t := range existing {
			if t.SortOrder >= task.SortOrder {
				task.SortOrder = t.SortOrder + 1
			}
		}
	}
	notes := make([]store.TaskNote, 0, len(call.Notes))
	for _, n := range call.Notes {
		notes = append(notes, store.TaskNote{ID: workflowID("tn-"), TaskID: task.ID, Body: n.Body, Source: NoteSourceMain, RemoteID: n.ID})
	}
	record := store.Handoff{MainInstanceID: main.InstanceID, HandoffID: call.HandoffID, MainName: main.Name, MainTaskID: call.MainTaskID,
		TaskID: task.ID, Purpose: call.Purpose, Kind: call.Kind, Repo: call.Repo, Branch: call.Branch, Base: call.Base, AgentKind: agentKind, AgentTier: defaults.Tier, AgentModel: model,
		State: store.HandoffPending, RequestHash: hash, CreatedAt: now, UpdatedAt: now, Workflow: workflow, HooksOff: hooksOffJSON(call.HooksOff)}
	if review != nil {
		// Kept with the handoff: a loop that fails to open now opens with it
		// when retried (OpenWaiting).
		record.ReviewPreset = review.Preset
	}
	if account != nil {
		raw, err := json.Marshal(account)
		if err != nil {
			return HandoffAccepted{}, false, err
		}
		record.AccountIdentity = string(raw)
	}
	if err := s.db.CreateHandoffCard(ctx, task, notes, record); errors.Is(err, store.ErrConflict) {
		// The same handoff arrived twice at once; the first one stands.
		return s.Accept(ctx, main, call)
	} else if err != nil {
		return HandoffAccepted{}, false, err
	}
	switch {
	case review != nil:
		if err := s.opts.Reviews.SetSettings(ctx, task.ID, *review); err != nil {
			log.Printf("handoff %s: keeping its review settings: %v", call.HandoffID, err)
		}
	case s.opts.Reviews != nil:
		// Its review starts now (a review-loop run, LEG-600), so its
		// comments and checks count from the start.
		if err := s.opts.Reviews.StartReview(ctx, task.ID); err != nil {
			log.Printf("handoff %s: starting its review: %v", call.HandoffID, err)
		}
	}
	s.refreshed(task.ID)
	s.publish(events.EventHandoffChanged, task.ID)
	mainID, handoffID := main.InstanceID, call.HandoffID
	s.opts.Run(func() { s.start(context.Background(), mainID, handoffID) })
	accepted, err := s.accepted(ctx, &record)
	return accepted, true, err
}

// ticketCopy makes a worker's card the copy of a provider-backed task: the
// ticket's text kept as a provider's (read only, with the title), under a
// provider no ticket source syncs ("burnlite-copy"). The Legato details
// stay the card's own.
func ticketCopy(task *store.Task, ticket HandoffTicket) {
	provider, key := HandoffCopyProvider(ticket.Provider), ticket.Key
	task.Provider, task.RemoteID, task.RemoteDescriptionMD = &provider, &key, ticket.Text
	if ticket.URL != "" {
		meta, _ := json.Marshal(map[string]string{"url": ticket.URL})
		raw := string(meta)
		task.RemoteMeta = &raw
	}
}

// webAddress says whether s is an http or https address with a host.
func webAddress(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// Note sources of a handed-off task's notes: the main's, which came with the
// handoff, and the worker's own.
const (
	NoteSourceMain = "main"
)

// agentKind is the agent tool a handoff names, checked: one this worker
// knows and can start with its own permission
// prompts off. It never falls back to another tool.
func (s *HandoffWorkerService) agentKind(kind string) (string, error) {
	if s.opts.Agents == nil {
		return "", handoffErr("unknown_agent", "this worker cannot start agents")
	}
	adapter := s.opts.Agents.AdapterFor(kind)
	known := kind != "" && adapter != nil && adapter.Name() == kind
	for _, name := range s.opts.Agents.RegisteredAdapters() {
		known = known || name == kind
	}
	if !known {
		return "", handoffErr("unknown_agent", "this worker does not know the agent tool %q (it knows %s)", kind, strings.Join(s.knownAgents(), ", "))
	}
	if _, ok := s.opts.Agents.AdapterFor(kind).(PromptsOffAdapter); !ok {
		return "", handoffErr("unknown_agent", "this worker cannot start %s with its permission prompts off, which a handed-off agent needs", kind)
	}
	return kind, nil
}

func (s *HandoffWorkerService) knownAgents() []string {
	names := s.opts.Agents.RegisteredAdapters()
	if d := s.opts.Agents.DefaultAdapter(); d != "" && !containsString(names, d) {
		names = append([]string{d}, names...)
	}
	if len(names) == 0 {
		return []string{"none"}
	}
	return names
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// newTaskColumn is where a handed-off card goes: the column named Doing or
// In Progress, else the first column.
func (s *HandoffWorkerService) newTaskColumn(ctx context.Context) (string, error) {
	columns, err := s.db.ListColumnMappings(ctx)
	if err != nil {
		return "", err
	}
	if len(columns) == 0 {
		return "", errors.New("this worker's board has no columns")
	}
	for _, c := range columns {
		if strings.EqualFold(c.ColumnName, "Doing") || strings.EqualFold(c.ColumnName, "In Progress") {
			return c.ColumnName, nil
		}
	}
	return columns[0].ColumnName, nil
}

// Get is a main's handoff as the main sees it, or not_found for a handoff
// of another main or none.
func (s *HandoffWorkerService) Get(ctx context.Context, mainInstanceID, handoffID string) (HandoffAccepted, error) {
	h, err := s.db.GetHandoff(ctx, mainInstanceID, handoffID)
	if errors.Is(err, store.ErrNotFound) {
		return HandoffAccepted{}, handoffErr("not_found", "no handoff %s", handoffID)
	}
	if err != nil {
		return HandoffAccepted{}, err
	}
	return s.accepted(ctx, h)
}

func (s *HandoffWorkerService) accepted(ctx context.Context, h *store.Handoff) (HandoffAccepted, error) {
	id, err := InstanceID(ctx, s.db)
	if err != nil {
		return HandoffAccepted{}, err
	}
	return HandoffAccepted{HandoffID: h.HandoffID, WorkerTaskID: h.TaskID, WorkerInstanceID: id, State: h.State, Failure: h.Failure}, nil
}

// start starts a pending handoff's agent: in a clone of its repository on
// its branch, sandboxed, with the tool's permission prompts off and the
// brief as its assignment. A failure makes the handoff failed, with why.
func (s *HandoffWorkerService) start(ctx context.Context, mainInstanceID, handoffID string) {
	h, err := s.db.GetHandoff(ctx, mainInstanceID, handoffID)
	if err != nil || h.ClosedAt != nil || h.State != store.HandoffPending {
		return
	}
	now := s.opts.Now().UTC()
	claimed, err := s.db.ClaimHandoffStart(ctx, mainInstanceID, handoffID, now.Format(time.RFC3339), now.Add(-handoffStartLease).Format(time.RFC3339))
	if err != nil {
		log.Printf("handoff %s: claiming its start: %v", handoffID, err)
		return
	}
	if !claimed {
		// Being started here or by another Legato on this database.
		return
	}
	move := func(to, failure string) bool {
		moved, err := s.db.SetHandoffState(ctx, mainInstanceID, handoffID, store.HandoffPending, to, failure, s.opts.Now().UTC().Format(time.RFC3339))
		// codeeval-ignore lost-errors/log-and-continue: moved is false, so the caller does not go on as if it moved; the handoff stays pending and ResumePending takes it again once its start claim's lease ends
		if err != nil {
			log.Printf("handoff %s: recording %s: %v", handoffID, to, err)
		}
		if moved {
			s.publish(events.EventHandoffChanged, h.TaskID)
		}
		return moved
	}
	if h.Workflow != "" {
		s.startWithWorkflow(ctx, h, move)
		return
	}
	// Another Legato on this database may have started it already.
	if session, err := s.opts.Agents.GetAgentSession(ctx, h.TaskID); err == nil && session != nil {
		move(store.HandoffInProgress, "")
		return
	}
	opts, failure := s.launchOptions(ctx, h, false)
	if failure != "" {
		move(store.HandoffFailed, failure)
		return
	}
	opts.Start = StartHandoff
	if err := s.opts.Agents.SpawnAgent(ctx, h.TaskID, 0, 0, opts); err != nil {
		move(store.HandoffFailed, startFailure(err))
		return
	}
	if !move(store.HandoffInProgress, "") {
		// Returned or recalled while its agent was starting: the start is
		// cancelled, so the agent stops.
		if now, err := s.db.GetHandoff(ctx, mainInstanceID, handoffID); err == nil && (now.ClosedAt != nil || now.State == store.HandoffReturning) {
			s.stopAgent(ctx, now)
		}
		return
	}
	s.grant(ctx, h)
}

// startWithWorkflow starts a pending handoff's workflow run in place of its
// agent. A run another Legato on this database started counts as started.
func (s *HandoffWorkerService) startWithWorkflow(ctx context.Context, h *store.Handoff, move func(to, failure string) bool) {
	if h.WorkflowRunID == "" {
		if failure := s.startWorkflow(ctx, h); failure != "" {
			s.cancelWorkflow(ctx, h)
			move(store.HandoffFailed, failure)
			return
		}
	}
	if !move(store.HandoffInProgress, "") {
		if now, err := s.db.GetHandoff(ctx, h.MainInstanceID, h.HandoffID); err == nil && (now.ClosedAt != nil || now.State == store.HandoffReturning) {
			s.stopAgent(ctx, now)
		}
	}
}

// launchOptions are how a handoff's agent starts: the brief from the card
// as it is now, on its branch (fetched and checked), sandboxed, unattended,
// with the main's holder and the accepted account. In a workflow the brief
// ends by completing the step, not by moving the card. The failure says why
// it cannot start, as the main shows it.
func (s *HandoffWorkerService) launchOptions(ctx context.Context, h *store.Handoff, inWorkflow bool) (AgentSpawnOptions, string) {
	task, err := s.db.GetTask(ctx, h.TaskID)
	if err != nil {
		return AgentSpawnOptions{}, fmt.Sprintf("the task's card is gone: %v", err)
	}
	notes, err := s.db.ListTaskNotes(ctx, h.TaskID)
	if err != nil {
		return AgentSpawnOptions{}, err.Error()
	}
	in := handoffBriefInput(h, task, notes)
	in.InWorkflow = inWorkflow
	base, failure := s.startingBase(ctx, h)
	if failure != "" {
		return AgentSpawnOptions{}, failure
	}
	in.Base = base
	if s.opts.PullRequests != nil && h.Purpose == HandoffMakeChange {
		in.PullRequests = s.opts.PullRequests.PullRequestMode(ctx, h.Repo)
	}
	opts := AgentSpawnOptions{AgentKind: h.AgentKind, Tier: h.AgentTier, Model: h.AgentModel, Repo: h.Repo, Branch: h.Branch, Assignment: HandoffBrief(in), Unattended: true,
		Branches: handoffSessionBranches(h), PushedBranch: h.Kind == HandoffPushedBranch, Holder: h.MainTaskID, HandoffPurpose: h.Purpose}
	if failure := withAcceptedAccount(h, &opts); failure != "" {
		return AgentSpawnOptions{}, failure
	}
	opts.ChosenHooksOff = handoffHooksOff(h)
	if h.Kind == HandoffNewBranch {
		opts.Ref = h.Base
	}
	return opts, ""
}

// startingBase fetches what a handoff starts from and returns the base the
// brief names: a pushed branch's default branch, or the main's base branch,
// both checked on GitHub; "" for GitHub's default branch, fetched now.
func (s *HandoffWorkerService) startingBase(ctx context.Context, h *store.Handoff) (base, failure string) {
	switch {
	case h.Kind == HandoffPushedBranch:
		return s.pushedBranch(ctx, h)
	case h.Base != "":
		// The main's base branch: fetched now and checked on GitHub, so the
		// new branch is never made at a base that is not there.
		return h.Base, s.baseBranch(ctx, h)
	case s.opts.Repositories != nil:
		// A handoff can start long after the person last pushed: fetch now,
		// whatever the cache's max age, so the new branch starts from
		// GitHub's default branch as it is. The clone then finds the cache
		// fresh and does not fetch again.
		if _, err := s.opts.Repositories.Refresh(ctx, h.Repo); err != nil {
			return "", startFailure(err)
		}
	}
	return "", ""
}

// withAcceptedAccount puts the account a handoff was accepted with on its
// agent's options; the failure says why it cannot be read.
func withAcceptedAccount(h *store.Handoff, opts *AgentSpawnOptions) string {
	snapshot, err := handoffAccountSnapshot(h)
	if err != nil {
		return "reading accepted account: " + err.Error()
	}
	if snapshot != nil {
		opts.AccountIdentity, opts.Account = snapshot, snapshot.Account
	}
	return ""
}

// handoffAccountSnapshot is the account a handoff was accepted with; nil
// for none.
func handoffAccountSnapshot(h *store.Handoff) (*store.AgentAccountIdentity, error) {
	if h.AccountIdentity == "" {
		return nil, nil
	}
	var snapshot store.AgentAccountIdentity
	if err := json.Unmarshal([]byte(h.AccountIdentity), &snapshot); err != nil {
		return nil, err
	}
	return &snapshot, nil
}

// SetReviews holds a reviewed handoff in progress until its review is
// clean.
func (s *HandoffWorkerService) SetReviews(reviews HandoffReviews) {
	s.opts.Reviews = reviews
}

// HandoffReviews is what the handoff side asks of review passes
// (ReviewPassService).
type HandoffReviews interface {
	// DoneAllowed says whether a handoff whose card is in Done is done.
	DoneAllowed(ctx context.Context, h *store.Handoff) bool
	// ReadReviewBlock is the review a summary row carries; nil for none.
	ReadReviewBlock(ctx context.Context, taskID string) (*HandoffReviewBlock, error)
	// ReviewNote sums the passes and open items up for a Return or Recall.
	ReviewNote(ctx context.Context, taskID string) string
	// StopReview ends the review of a handoff that ended (Return or
	// Recall, Drop, unpair): its reviewer stops, a pass in flight is
	// discarded, and its reviewer slot is free.
	StopReview(ctx context.Context, taskID string)
	// Override checks a main's override; SetSettings keeps a handoff's.
	Override(o ReviewPassOverride) (ReviewPassSettings, error)
	SetSettings(ctx context.Context, taskID string, settings ReviewPassSettings) error
	// StartReview starts the review of a handoff accepted with no
	// override, when review passes apply to it: its review-loop run.
	StartReview(ctx context.Context, taskID string) error
	// AnotherPass and MessageAuthor are the main's actions on a stuck
	// review.
	AnotherPass(ctx context.Context, taskID string) error
	MessageAuthor(ctx context.Context, taskID, text string) error
}

// pushedBranch checks the branch a handoff starts from is on GitHub, after
// fetching the worker's copy of the repository, and is not its default
// branch, which an agent never works on. It returns the default branch, or
// why the handoff fails.
func (s *HandoffWorkerService) pushedBranch(ctx context.Context, h *store.Handoff) (base, failure string) {
	if s.opts.Repositories == nil {
		return "", fmt.Sprintf("this worker cannot clone %s: it has no repository cache", h.Repo)
	}
	base, err := s.opts.Repositories.PushedBranch(ctx, h.Repo, h.Branch)
	if err != nil {
		return "", startFailure(err)
	}
	if base == h.Branch {
		return "", fmt.Sprintf("%s is the default branch of %s: hand off a branch of your own", h.Branch, h.Repo)
	}
	return base, ""
}

// baseBranch fetches a new-branch handoff's repository and checks GitHub
// has its base branch; the failure says why not.
func (s *HandoffWorkerService) baseBranch(ctx context.Context, h *store.Handoff) (failure string) {
	if s.opts.Repositories == nil {
		return fmt.Sprintf("this worker cannot clone %s: it has no repository cache", h.Repo)
	}
	if _, err := s.opts.Repositories.PushedBranch(ctx, h.Repo, h.Base); errors.Is(err, ErrBranchNotOnGitHub) {
		return fmt.Sprintf("origin has no branch %s, the base branch %s gave for %s", h.Base, h.MainName, h.Repo)
	} else if err != nil {
		return startFailure(err)
	}
	return ""
}

// startFailure is why a handoff's start failed, as its main shows it: a
// branch GitHub does not have says so first.
func startFailure(err error) string {
	if errors.Is(err, ErrBranchNotOnGitHub) {
		msg := err.Error()
		if i := strings.Index(msg, ErrBranchNotOnGitHub.Error()); i > 0 {
			msg = msg[i:]
		}
		return msg
	}
	return err.Error()
}

// grant allows a make-a-change handoff's new session, without asking the
// person, to push the given branch (when the work starts from one),
// legato/<main task id> and legato/<main task id>-<a few words>, and to open
// draft pull requests from them: handing off was the person's approval. A
// find-out handoff gets nothing. A grant that fails is logged; the session
// then asks as any other would.
func (s *HandoffWorkerService) grant(ctx context.Context, h *store.Handoff) {
	if s.opts.Grants == nil || h.Purpose != HandoffMakeChange {
		return
	}
	session, err := s.opts.Agents.GetAgentSession(ctx, h.TaskID)
	if err != nil || session == nil || session.ExecutionID == "" {
		log.Printf("handoff %s: no session to grant pushes to: %v", h.HandoffID, err)
		return
	}
	given := ""
	if h.Kind == HandoffPushedBranch {
		given = h.Branch
	}
	if _, err := s.opts.Grants.GrantBranches(ctx, BranchGrant{TaskID: h.TaskID, ExecutionID: session.ExecutionID, Repo: h.Repo,
		Branches: HandoffGrantBranches(h.MainTaskID, given), By: "handoff " + h.HandoffID}); err != nil {
		log.Printf("handoff %s: granting its pushes: %v", h.HandoffID, err)
	}
}

// handoffBriefInput is what the brief says of a handoff: its task as the
// worker's card has it now (with its copy of the ticket's text, for a
// provider-backed task), and the main's notes.
func handoffBriefInput(h *store.Handoff, task *store.Task, notes []store.TaskNote) HandoffBriefInput {
	in := HandoffBriefInput{MainName: h.MainName, MainTaskID: h.MainTaskID, Title: task.Title, Details: task.DescriptionMD,
		Purpose: h.Purpose, Kind: h.Kind, Branch: h.Branch, Holder: h.MainTaskID}
	if task.Provider != nil && IsHandoffCopy(*task.Provider) && task.RemoteID != nil {
		in.TicketProvider, in.TicketKey, in.TicketText = TicketProviderLabel(*task.Provider), *task.RemoteID, task.RemoteDescriptionMD
	}
	for _, n := range notes {
		if n.Source == NoteSourceMain {
			in.Notes = append(in.Notes, n.Body)
		}
	}
	return in
}

// handoffStartLease is how long a begun agent start holds its handoff: a
// clone can take minutes. A handoff still pending after it is started again.
const handoffStartLease = 15 * time.Minute

// ResumePending starts the agents of pending handoffs no Legato is starting:
// ones a stopped worker accepted and never started, or began starting and
// died (after handoffStartLease). The runtime calls it at start and every
// minute.
func (s *HandoffWorkerService) ResumePending(ctx context.Context) {
	open, err := s.db.ListOpenHandoffs(ctx)
	if err != nil {
		log.Printf("handoffs: listing pending: %v", err)
		return
	}
	stale := s.opts.Now().UTC().Add(-handoffStartLease).Format(time.RFC3339)
	for _, h := range open {
		if h.State != store.HandoffPending || (h.StartAttemptAt != nil && *h.StartAttemptAt >= stale) {
			continue
		}
		mainID, handoffID := h.MainInstanceID, h.HandoffID
		s.opts.Run(func() { s.start(context.Background(), mainID, handoffID) })
	}
}

// Reconcile brings each running handoff's state in line with its card: done
// while the card is in a column named Done, in progress otherwise.
func (s *HandoffWorkerService) Reconcile(ctx context.Context) error {
	open, err := s.db.ListOpenHandoffs(ctx)
	if err != nil {
		return err
	}
	for _, h := range open {
		if h.State != store.HandoffInProgress && h.State != store.HandoffDone {
			continue
		}
		task, err := s.db.GetTask(ctx, h.TaskID)
		if err != nil {
			continue
		}
		want := store.HandoffInProgress
		if strings.EqualFold(task.Status, "Done") && (s.opts.Reviews == nil || s.opts.Reviews.DoneAllowed(ctx, &h)) {
			want = store.HandoffDone
		}
		if want == h.State {
			continue
		}
		moved, err := s.db.SetHandoffState(ctx, h.MainInstanceID, h.HandoffID, h.State, want, "", s.opts.Now().UTC().Format(time.RFC3339))
		if err != nil {
			return err
		}
		if moved {
			s.publish(events.EventHandoffChanged, h.TaskID)
		}
	}
	return nil
}

// StartEventLoop reconciles handoffs whenever a card moves or changes, and
// every interval besides (a card moved by another process may tell this
// one nothing). stop ends it.
func (s *HandoffWorkerService) StartEventLoop(ctx context.Context, interval time.Duration) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	if s.opts.Bus == nil {
		return cancel
	}
	moved := s.opts.Bus.Subscribe(events.EventCardMoved)
	updated := s.opts.Bus.Subscribe(events.EventCardUpdated)
	refreshed := s.opts.Bus.Subscribe(events.EventCardsRefreshed)
	var tick <-chan time.Time
	var ticker *time.Ticker
	if interval > 0 {
		ticker = time.NewTicker(interval)
		tick = ticker.C
	}
	go func() {
		defer s.opts.Bus.Unsubscribe(moved)
		defer s.opts.Bus.Unsubscribe(updated)
		defer s.opts.Bus.Unsubscribe(refreshed)
		if ticker != nil {
			defer ticker.Stop()
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-moved:
			case <-updated:
			case <-refreshed:
			case <-tick:
			}
			if err := s.Reconcile(ctx); err != nil && ctx.Err() == nil {
				log.Printf("handoffs: %v", err)
			}
		}
	}()
	return cancel
}

// OpenMainHandoffs counts each paired main's open handoffs, by instance ID.
func (s *HandoffWorkerService) OpenMainHandoffs(ctx context.Context) (map[string]int, error) {
	return s.db.CountOpenHandoffsByMain(ctx)
}

func (s *HandoffWorkerService) publish(t events.EventType, payload any) {
	if s.opts.Bus != nil {
		s.opts.Bus.Publish(events.Event{Type: t, At: time.Now(), Payload: payload})
	}
}

// refreshed tells the board of some cards.
func (s *HandoffWorkerService) refreshed(taskIDs ...string) {
	if s.opts.Bus != nil {
		s.opts.Bus.Publish(cardsChanged(events.EventCardsRefreshed, taskIDs))
	}
}

// handoffAccount resolves the worker's local identity before accepting work.
func (s *HandoffWorkerService) handoffAccount(ctx context.Context, kind, account string) (*store.AgentAccountIdentity, error) {
	if account != "" && kind != "claude-code" {
		return nil, handoffErr("unknown_account", "account requires the claude-code agent")
	}
	if resolver, ok := s.opts.Agents.(interface {
		resolveClaudeAccount(context.Context, AgentSpawnOptions, string) (*store.AgentAccountIdentity, error)
	}); ok {
		identity, err := resolver.resolveClaudeAccount(ctx, AgentSpawnOptions{AgentKind: kind, Account: account}, kind)
		if err != nil {
			return nil, handoffErr("unknown_account", "%v", err)
		}
		return identity, nil
	}
	if account != "" {
		return nil, handoffErr("unknown_account", "this worker cannot resolve Claude account %q", account)
	}
	return nil, nil
}
