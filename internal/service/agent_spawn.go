package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

// agentSpawn is one SpawnAgent call: what was decided about the agent, then
// what has been made for it so far, which a failure takes back (unwind,
// discard). Its phases run in the order SpawnAgent calls them.
type agentSpawn struct {
	a      *agentService
	taskID string
	opt    AgentSpawnOptions

	// Decided by planSpawn.
	adapter       AIToolAdapter // nil for a shell
	agentKind     string        // the adapter's name, or "shell"
	rawModel      string        // caller's trimmed model before adapter normalization
	modelProvider string        // optional provider override resolved by the adapter (Codex)
	account       *store.AgentAccountIdentity
	profile       string
	slot          string
	named         bool
	reeve         bool
	executionID   string
	sessionName   string
	// agentKey names the agent's own folder of prompt files, one per slot.
	agentKey string
	// nativeResume is a resumed Claude Code or Codex conversation, which
	// takes no launch prompt.
	nativeResume bool

	// Where the agent works, and who already does.
	workDir     string
	clone       *cloneSetup
	cloneRepo   string
	launchPeers []AgentPeer

	engram *spawnedEngram
	// engramRecorded says the engram's session ends with the execution.
	engramRecorded bool

	// env is the session's environment; the adapter's launch command reads
	// it too, so it stays a map until tmux takes it (envVars).
	env     map[string]string
	envVars []string

	// The launch prompt, and what was found composing it.
	peersInPrompt    bool
	repositoryKey    string
	resources        []Resource // the chosen ones and the repository's, usable
	repoResources    []Resource
	promptManifestID string
	// firstMessage is the prompt sent once the tool can take a message.
	firstMessage string

	// What exists so far, for unwind.
	execution       store.Execution
	executionMade   bool
	tmuxStarted     bool
	sessionRecorded bool

	brokerMissing     error // why the session has no broker, nil when it has
	hookMounts        []Resource
	chimeraSecret     string
	chimeraSecretPath string
	sandboxed         bool
	sandboxPrefix     string
	sandboxSockets    []string // bound by the sandbox, opened by the channel host
}

func (a *agentService) SpawnAgent(ctx context.Context, taskID string, width, height int, opts ...AgentSpawnOptions) (spawnErr error) {
	var opt AgentSpawnOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	s, err := a.planSpawn(ctx, taskID, opt)
	if err != nil {
		return err
	}
	if err := s.freeSlot(ctx); err != nil {
		return err
	}
	if err := s.openClone(ctx); err != nil {
		return err
	}
	if s.wantsClone() && s.rawModel != "" {
		if err := s.checkModel(ctx); err != nil {
			return err
		}
	}
	s.findPeers(ctx)
	// Kill any orphaned tmux session with the same name
	a.tmux.Kill(s.sessionName)

	// An engram boots on the host, where the agent will work, before its
	// launch prompt is written. A boot that fails leaves the agent to start
	// without it.
	if s.engram, err = a.bootEngram(ctx, taskID, s.executionID, s.adapter, s.agentKind, s.workDir, s.opt); err != nil {
		return err
	}
	defer func() {
		if spawnErr != nil {
			s.discard(ctx)
		}
	}()
	s.env = s.sessionEnv()
	if err := s.preparePrompts(ctx); err != nil {
		return err
	}
	if err := s.start(ctx, width, height); err != nil {
		s.unwind(ctx)
		return err
	}
	return s.started(ctx)
}

// planSpawn decides what the spawn starts and refuses one that may not
// start, before anything is made for it.
func (a *agentService) planSpawn(ctx context.Context, taskID string, opt AgentSpawnOptions) (*agentSpawn, error) {
	if err := RefuseAway(ctx, a.store, taskID); err != nil {
		return nil, err
	}
	if err := ValidateAgentSlot(opt.Slot); err != nil {
		return nil, err
	}
	s := &agentSpawn{a: a, taskID: taskID, opt: opt, rawModel: strings.TrimSpace(opt.Model)}
	s.reeve = IsReeveTask(ctx, a.store, taskID)
	if s.rawModel != "" && s.opt.SessionPolicy == "resume" && !s.reeve && s.opt.Start != StartReview {
		return nil, fmt.Errorf("%w: cannot set a launch model when resuming a saved session; start a new session or switch models inside the session", ErrModelConflict)
	}
	if err := s.chooseAgent(ctx); err != nil {
		return nil, err
	}
	if err := s.checkTool(ctx); err != nil {
		return nil, err
	}
	s.slot = s.opt.Slot
	if s.slot == "" {
		s.slot = store.SlotMain
	}
	s.named = IsNamedSlot(s.slot)
	s.executionID = "ex-" + store.GenerateTaskID()
	s.sessionName = AgentTmuxSession(taskID, s.slot)
	s.agentKey = AgentSlotKey(taskID, s.slot)
	s.workDir = s.opt.WorkingDir
	if s.workDir == "" {
		s.workDir = a.workDir
	}
	if err := s.checkModel(ctx); err != nil {
		return nil, err
	}
	if err := s.checkAllowed(); err != nil {
		return nil, err
	}
	if err := s.trialEngram(ctx); err != nil {
		return nil, err
	}
	if err := s.checkScope(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// chooseAgent settles the agent tool, its account and its tier: what the
// caller named, else the conversation it resumes, else the usage profile.
func (s *agentSpawn) chooseAgent(ctx context.Context) error {
	a, opt := s.a, &s.opt
	if opt.Account != "" && opt.AgentKind == "" && opt.SessionPolicy != "resume" {
		opt.AgentKind = "claude-code"
	}
	named := opt.UsageProfile != ""
	profiled := named || s.followsProfile(ctx)
	switch {
	case named:
		if err := s.takeProfile(ctx); err != nil {
			return err
		}
	case profiled:
		if err := s.followProfile(ctx); err != nil {
			return err
		}
	}
	if err := a.prepareTaskResume(ctx, s.taskID, opt); err != nil {
		return err
	}
	if opt.accountMove != nil {
		opt.Prompt = a.withAccountMove(opt.Prompt, opt.accountMove)
	}
	if !profiled {
		taken, err := a.keepProfileAccount(ctx, s.taskID, opt)
		if err != nil {
			return err
		}
		s.profile = taken
	}
	kind := opt.AgentKind
	s.agentKind = "shell"
	if s.adapter = a.resolveAdapter(opt.AgentKind); s.adapter != nil {
		kind = s.adapter.Name()
		s.agentKind = kind
	}
	s.nativeResume = opt.SessionPolicy == "resume" && (s.agentKind == "claude-code" || s.agentKind == "codex" || isACPAgentKind(s.agentKind) || isPiAgentKind(s.agentKind))
	var err error
	s.account, err = a.resolveClaudeAccount(ctx, *opt, kind)
	return err
}

// followsProfile says whether the usage profile chooses the agent: new work
// that names no tool, outside a swarm and the Reeve.
func (s *agentSpawn) followsProfile(ctx context.Context) bool {
	opt := s.opt
	return opt.AgentKind == "" && opt.SessionPolicy != "resume" && opt.Role == "" && opt.ParentTaskID == "" && !IsReeveTask(ctx, s.a.store, s.taskID)
}

func (s *agentSpawn) followProfile(ctx context.Context) error {
	defaults, err := s.a.NewWorkDefaultsFor(ctx, s.taskID, s.opt)
	if err != nil {
		return err
	}
	s.opt.AgentKind = defaults.Agent
	s.opt.Account = defaults.Account
	s.profile = defaults.Profile
	if s.opt.Tier == "" && strings.TrimSpace(s.opt.Model) == "" {
		s.opt.Tier = defaults.Tier
	}
	return nil
}

// takeProfile takes the tool, tier and account of the usage profile the
// spawn names, ahead of the active one: an eval's profile variant.
func (s *agentSpawn) takeProfile(ctx context.Context) error {
	name := s.opt.UsageProfile
	if s.a.usageProfile == nil {
		return fmt.Errorf("usage profile %q: usage profiles are not known here", name)
	}
	defaults, err := s.a.usageProfile(ctx, name)
	if err != nil {
		return fmt.Errorf("usage profile %q: %w", name, err)
	}
	if defaults.Agent == "" {
		return fmt.Errorf("usage profile %q names no agent tool", name)
	}
	s.opt.AgentKind, s.opt.Tier, s.opt.Account = defaults.Agent, defaults.Tier, defaults.Account
	s.profile = name
	if defaults.Profile != "" {
		s.profile = defaults.Profile
	}
	return nil
}

// checkTool refuses a tool that cannot run here, or not with these options.
func (s *agentSpawn) checkTool(ctx context.Context) error {
	if s.a.toolCheck != nil && s.adapter != nil {
		if err := s.a.toolCheck(ctx, s.adapter.Name()); err != nil {
			return err
		}
	}
	if validator, ok := s.adapter.(LaunchValidator); ok {
		return validator.ValidateLaunch(ctx, s.opt.Tier, s.opt.LaunchArgs)
	}
	return nil
}

// checkAllowed refuses what this Legato, or the kind of agent, does not
// allow.
func (s *agentSpawn) checkAllowed() error {
	a := s.a
	if s.opt.DockerHostNetwork {
		if err := a.checkDockerHostNetwork(s.reeve, s.named, s.opt); err != nil {
			if !s.opt.hostNetworkKept {
				return err
			}
			s.opt.DockerHostNetwork = false
		}
	}
	opt := s.opt
	if opt.Unattended {
		if a.sandbox == nil {
			return errors.New("Legato's sandbox is off here, and an unattended agent runs only in it")
		}
		if _, ok := a.resolveAdapter(opt.AgentKind).(PromptsOffAdapter); !ok {
			return fmt.Errorf("%s cannot be started with its permission prompts off", orUnknown(opt.AgentKind))
		}
	}
	// A Reeve session runs only in Legato's sandbox.
	if s.reeve && opt.Unsandboxed {
		return ErrReeveSandboxed
	}
	if s.reeve && a.sandbox == nil {
		return fmt.Errorf("%w, which is off here (agents.sandbox.enabled)", ErrReeveSandboxed)
	}
	if s.wantsClone() && opt.WorkingDir != "" {
		return fmt.Errorf("an agent works in a job clone or in %s, not both", opt.WorkingDir)
	}
	if opt.EvalMark != "" {
		if err := s.checkTrial(); err != nil {
			return err
		}
	}
	if opt.Blind {
		return s.checkBlind()
	}
	return nil
}

// checkTrial refuses a trial's agent (LEG-921) what would let it change
// what is real, be asked, or be watched: it fails closed.
// ErrTrialNeedsSandbox refuses a trial's agent with Legato's sandbox off:
// its step fails with code sandbox_off (trialSpawnError).
var ErrTrialNeedsSandbox = errors.New("a trial's agent runs only in Legato's sandbox, which is off here (agents.sandbox.enabled)")

func (s *agentSpawn) checkTrial() error {
	if plan := s.opt.EvalSession; plan != nil {
		if s.opt.EvalMark != store.ExecutionEvalTrial || !SupportsEvalSession(s.adapter) {
			return fmt.Errorf("adapter does not support controlled pure trials")
		}
		if err := plan.Validate(); err != nil {
			return err
		}
	}
	a, opt := s.a, s.opt
	switch {
	case opt.EvalMark != store.ExecutionEvalShadow && opt.EvalMark != store.ExecutionEvalTrial:
		return fmt.Errorf("an agent's eval mark is %s or %s, not %q", store.ExecutionEvalShadow, store.ExecutionEvalTrial, opt.EvalMark)
	case a.sandbox == nil:
		return ErrTrialNeedsSandbox
	case opt.EvalMark == store.ExecutionEvalTrial:
		return nil
	case !opt.Unattended:
		return errors.New("a shadow's agent is started unattended: no one is asked anything for it")
	case !opt.ReadOnlyCheckout || !opt.ThrowawayCheckout:
		return errors.New("a shadow's agent works on a read-only, throwaway checkout: nothing it writes reaches the host")
	case (opt.SessionPolicy == "resume" || opt.ResumeSessionID != "") && !IsShadowReviewerSlot(s.opt.Slot):
		// A shadow reviewer resumes the conversation its own slot saved,
		// which only shadow reviewers run in (LEG-1092).
		return errors.New("a shadow's agent never resumes a conversation")
	case s.isSwarm() || s.reeve:
		return errors.New("a shadow's agent is neither a swarm's nor the Reeve")
	}
	return nil
}

// trialEngram points a trial's engram at its trial's copy (LEG-922): the
// engram boots there, and its session writes there, never in the
// operator's store. A trial whose copy cannot be found is refused, and a
// trial's engram is never issued.
func (s *agentSpawn) trialEngram(ctx context.Context) error {
	if s.opt.EvalMark == "" || s.opt.Engram == "" {
		return nil
	}
	if s.opt.EngramSeed != "" {
		return errors.New("a trial's engram is never issued: it boots only in its trial's copy")
	}
	homes := s.a.evalEngramHomes()
	if homes == nil {
		return errors.New("a trial's engram boots only in its trial's copy, and none can be found here")
	}
	home, err := homes.EngramHomeForRun(ctx, s.opt.WorkflowRunID)
	if err != nil {
		return fmt.Errorf("a trial's engram boots only in its trial's copy: %w", err)
	}
	s.opt.EngramHome = home
	return nil
}

// checkBlind refuses a blind spawn that would carry context in, or that
// Legato cannot isolate (LEG-762).
func (s *agentSpawn) checkBlind() error {
	a, opt := s.a, s.opt
	switch {
	case a.sandbox == nil:
		return ErrBlindNeedsSandbox
	case !BlindSupported(s.agentKind):
		return fmt.Errorf("%s: %w", orUnknown(s.agentKind), ErrBlindUnsupported)
	case opt.LaunchPrompt == "":
		return errors.New("a blind agent is told only its caller's own prompt, and none was given")
	case strings.TrimSpace(opt.WorkingDir) == "":
		return errors.New("a blind agent works in the folder it is given, and none was")
	case s.wantsClone():
		return errors.New("a blind agent works in the folder it is given, never in a clone")
	case opt.Engram != "":
		return errors.New("a blind agent is never started as an engram, which would bring its memory")
	case len(opt.Resources) > 0:
		return errors.New("a blind agent is given no resources")
	case opt.SessionPolicy == "resume" || opt.ResumeSessionID != "":
		return errors.New("a blind agent never resumes a conversation")
	case s.isSwarm() || s.reeve:
		return errors.New("a blind agent is neither a swarm's nor the Reeve")
	}
	return nil
}

// checkScope collects a worker's scope overlaps with active siblings (status
// `dispatched` or `in_progress`). When StrictScope is set, hard-refuse;
// otherwise the conflict is advisory and surfaced to the caller.
func (s *agentSpawn) checkScope(ctx context.Context) error {
	s.a.setLastConflicts(nil)
	if s.opt.ParentTaskID == "" || len(s.opt.Scope) == 0 {
		return nil
	}
	conflicts, err := s.a.collectSiblingConflicts(ctx, s.opt, s.workDir)
	if err != nil {
		return fmt.Errorf("listing siblings: %w", err)
	}
	if len(conflicts) > 0 && s.opt.StrictScope {
		return fmt.Errorf("scope conflict with active sibling sub-task %s", conflicts[0].SiblingSubtaskID)
	}
	s.a.setLastConflicts(conflicts)
	return nil
}

// freeSlot refuses a slot whose agent is running and clears one whose agent
// is gone.
func (s *agentSpawn) freeSlot(ctx context.Context) error {
	a := s.a
	existing, err := a.store.GetAgentSessionInSlot(ctx, s.taskID, s.slot)
	if err == nil {
		// DB says "running" — verify the tmux session is actually alive
		alive, aliveErr := a.tmux.IsAlive(existing.TmuxSession)
		if aliveErr == nil && alive {
			if s.named {
				return fmt.Errorf("agent already running in the %s slot of task %s", s.slot, s.taskID)
			}
			return fmt.Errorf("agent already running for task %s", s.taskID)
		}
		// Tmux session is gone — terminalize its durable execution before
		// marking the operational session dead so reporting cannot leak.
		if existing.ExecutionID != "" {
			_ = a.EndExecution(ctx, existing.ExecutionID, store.ExecutionLost)
		}
		s.markSessionDead(ctx)
	}
	// Clean up dead sessions so UNIQUE constraint doesn't block re-spawn
	_ = a.store.DeleteDeadAgentSessionsInSlot(ctx, s.taskID, s.slot)
	return nil
}

func (s *agentSpawn) wantsClone() bool { return s.opt.Repo != "" || s.opt.Clone != 0 }

// openClone makes or joins the clone the agent works in, before anything
// starts. One whose spawn fails later is swept with the other idle clones.
func (s *agentSpawn) openClone(ctx context.Context) error {
	if !s.wantsClone() {
		return nil
	}
	a, opt := s.a, s.opt
	repos := a.repositories()
	if repos == nil {
		return fmt.Errorf("%s: Legato clones repositories for agents with a github credential, and none is configured", opt.Repo)
	}
	// A named slot's agent (a workflow's triage agent) gets a clone of
	// its own on a branch of its own, so it never pushes the card's.
	fresh := "legato/" + strings.ToLower(s.taskID)
	if s.named {
		fresh += "-" + s.slot
	}
	clone, err := repos.JobClone(ctx, JobCloneRequest{ExecutionID: s.executionID, TaskID: s.taskID, Repo: opt.Repo, Ref: opt.Ref,
		Branch: opt.Branch, FreshBranch: fresh, CloneID: opt.Clone, Own: opt.OwnClone, PushedBranch: opt.PushedBranch, Slot: s.slot})
	if err != nil {
		return err
	}
	s.workDir, s.cloneRepo = clone.Path, clone.Repo
	if opt.SessionPolicy == "resume" && opt.ResumeWorkingDir != "" && !samePath(clone.Path, opt.ResumeWorkingDir) {
		return fmt.Errorf("%w: the saved conversation is in %s, not in the clone at %s", ErrTaskResumeConflict, opt.ResumeWorkingDir, clone.Path)
	}
	// The operator's hook first, on the host: the files it gives (.env)
	// are there before the setup's commands run in the sandbox.
	isFresh := clone.ExecutionID == s.executionID
	hook, refused := a.hooks().ForSpawn(ctx, clone, isFresh, CloneHookRun{TaskID: s.taskID, ExecutionID: s.executionID})
	s.clone = a.prepareFreshClone(clone, isFresh || hook.setupDue(), opt.Ref)
	if hook != nil && s.clone == nil {
		s.clone = &cloneSetup{}
	}
	if s.clone != nil {
		s.clone.hook = hook
	}
	// On the card, so the operator (and a main, on Return) sees why the
	// agent lacks what it should have been given.
	for _, note := range []string{hook.note(), s.clone.note()} {
		if note == "" {
			continue
		}
		if _, err := AddTaskNote(ctx, a.store, s.taskID, note, "legato"); err != nil {
			log.Printf("noting the clone setup of %s: %v", s.taskID, err)
		}
	}
	return refused
}

// findPeers finds the agents already in the worktree. An agent in a
// read-only named slot (a reviewer) cannot change the tree: it is not
// announced to the worktree's peers, and is told none.
func (s *agentSpawn) findPeers(ctx context.Context) {
	quietSlot := s.named && s.opt.ReadOnlyCheckout
	if !s.a.peerAwareness || quietSlot || s.opt.Blind {
		return
	}
	if peers, err := s.a.ListPeers(ctx, s.taskID, "", s.workDir); err == nil {
		s.launchPeers = peers
	}
}

// start makes the agent: a moving conversation's copy, its execution, what its session reaches Legato and
// its credentials through, its sandbox, its tmux session, and the launch.
// What it has made when it fails, unwind takes back.
func (s *agentSpawn) start(ctx context.Context, width, height int) error {
	if err := s.moveConversation(); err != nil {
		return err
	}
	if err := s.recordExecution(ctx); err != nil {
		return err
	}
	if err := s.recordEngram(ctx); err != nil {
		return err
	}
	if err := s.connect(ctx); err != nil {
		return err
	}
	if err := s.useAccount(); err != nil {
		return err
	}
	s.giveCapabilities(ctx)
	if err := s.writeChimeraSecret(); err != nil {
		return err
	}
	// Decided and checked before any tmux session exists, so a sandbox that
	// cannot be built never leaves an unsandboxed agent.
	if err := s.buildSandbox(ctx); err != nil {
		return err
	}
	if err := s.openTmux(ctx, width, height); err != nil {
		return err
	}
	if err := s.recordSession(ctx); err != nil {
		return err
	}
	return s.launch(ctx)
}

// unwind takes back what a spawn that could not start its agent had made:
// nothing is left running, and the failure is recorded even when the caller
// has gone (a spawn cancelled while it waits for its sockets).
func (s *agentSpawn) unwind(ctx context.Context) {
	ctx = context.WithoutCancel(ctx)
	if s.tmuxStarted {
		s.a.tmux.Kill(s.sessionName)
	}
	if s.sessionRecorded {
		s.markSessionDead(ctx)
	}
	if s.executionMade {
		_ = s.a.EndExecution(ctx, s.executionID, store.ExecutionFailed)
	}
}

// discard drops what a failed spawn leaves outside its execution. Once
// recorded on the execution, an engram session is ended with it.
func (s *agentSpawn) discard(ctx context.Context) {
	if s.chimeraSecretPath != "" {
		_ = os.Remove(s.chimeraSecretPath)
	}
	if !s.engramRecorded {
		s.engram.endIfFresh(ctx, s.a.engramBooter(), s.workDir)
	}
}

func (s *agentSpawn) markSessionDead(ctx context.Context) {
	_ = s.a.store.UpdateAgentSessionStatusInSlot(ctx, s.taskID, s.slot, "dead")
}

// executionKind is the kind the caller names, else the one its place in a
// swarm gives.
func (s *agentSpawn) executionKind() string {
	switch {
	case s.opt.ExecutionKind != "":
		return s.opt.ExecutionKind
	case s.opt.SubtaskID != "":
		return store.ExecutionSwarmWorker
	case s.opt.Role == "conductor" || s.opt.ParentTaskID != "":
		return store.ExecutionSwarmConductor
	default:
		return store.ExecutionInteractive
	}
}

// recordExecution records the execution, with its account, its usage span,
// whether its checkout is read-only, and its place's stage.
func (s *agentSpawn) recordExecution(ctx context.Context) error {
	a, opt := s.a, s.opt
	kind := s.executionKind()
	attributionTaskID := opt.AttributionTaskID
	if attributionTaskID == "" && kind != store.ExecutionWorkflowAgent {
		attributionTaskID = s.taskID
	}
	taskTitle, tier := "", opt.Tier
	if task, err := a.store.GetTask(ctx, attributionTaskID); err == nil {
		taskTitle = task.Title
	}
	s.execution = store.Execution{
		ID: s.executionID, Kind: kind, Status: store.ExecutionRunning,
		TaskID: attributionTaskID, ExecutionTaskID: s.taskID, TaskTitle: taskTitle,
		WorkflowRunID: opt.WorkflowRunID, WorkflowAttemptID: opt.WorkflowAttemptID,
		SwarmID: opt.SwarmID, SwarmSubtaskID: opt.SubtaskID,
		AgentKind: s.agentKind, Role: opt.Role, WorkingDir: s.workDir, StartedAt: time.Now().UTC(),
		SubagentTelemetry: reportsSubagents(s.adapter), Label: strings.TrimSpace(opt.Label),
		StartKind: string(recordedStart(s.taskID, opt.Start)), StartHead: startHead(s.workDir), Slot: s.slot,
		LaunchTier: &tier, ToolVersion: s.toolVersion(ctx),
	}
	// A channel host reads an execution as soon as it is recorded.
	preparer, _ := a.credentialEnv().(sessionPreparer)
	if preparer != nil {
		preparer.PrepareSession(s.executionID)
	}
	if err := a.store.CreateExecution(ctx, s.execution); err != nil {
		if preparer != nil {
			preparer.DropSession(s.executionID)
		}
		return fmt.Errorf("creating execution: %w", err)
	}
	s.executionMade = true
	// Whether its tool calls can be captured: by its adapter's capability.
	if err := a.store.RecordToolCapture(ctx, s.executionID, reportsToolCalls(s.adapter)); err != nil {
		return fmt.Errorf("recording the tool-call capture: %w", err)
	}
	if s.account != nil {
		if err := a.store.PutExecutionAccount(ctx, s.executionID, *s.account); err != nil {
			return fmt.Errorf("recording Claude account identity: %w", err)
		}
	}
	a.spawnUsage(ctx, s.taskID, s.slot, s.profile, opt, s.execution)
	if err := s.markExecution(ctx); err != nil {
		return err
	}
	s.env["LEGATO_EXECUTION_ID"] = s.executionID
	s.resetStage(ctx)
	return nil
}

// toolVersion is the version of the execution's agent tool at spawn, nil
// when it is not known.
func (s *agentSpawn) toolVersion(ctx context.Context) *string {
	if s.a.toolVersion == nil || s.adapter == nil {
		return nil
	}
	if version := strings.TrimSpace(s.a.toolVersion(ctx, s.adapter.Name())); version != "" {
		return &version
	}
	return nil
}

// markExecution marks the execution read-only (a checkout that may only be
// looked at, a blind agent, a shadow's), blind, and with its eval mark.
func (s *agentSpawn) markExecution(ctx context.Context) error {
	if s.opt.EvalMark != "" {
		if err := s.a.store.SetExecutionEvalMark(ctx, s.executionID, s.opt.EvalMark); err != nil {
			return fmt.Errorf("marking the execution a trial's: %w", err)
		}
	}
	if p := s.opt.EvalSession; p != nil {
		if len(p.Verify) > 0 {
			already, err := verifyFixture(s.workDir, p.Verify)
			if err != nil {
				return err
			}
			if already {
				return errors.New("trial fixture already passes verification")
			}
		}
		if err := s.a.store.BeginEvalSession(ctx, s.executionID, *p); err != nil {
			return err
		}
	}
	if s.opt.ReadOnlyCheckout || s.opt.Blind || s.opt.EvalMark == store.ExecutionEvalShadow {
		if err := s.a.store.SetExecutionReadOnly(ctx, s.executionID); err != nil {
			return fmt.Errorf("marking the execution read-only: %w", err)
		}
	}
	if s.opt.Blind {
		if err := s.a.store.SetExecutionBlind(ctx, s.executionID); err != nil {
			return fmt.Errorf("marking the execution blind: %w", err)
		}
	}
	return nil
}

// resetStage starts the stage of the agent's place again for a new
// conversation; a resumed one (Resume, Reload, the sandbox switch) keeps
// where it stood.
func (s *agentSpawn) resetStage(ctx context.Context) {
	if s.opt.SessionPolicy == "resume" {
		return
	}
	place := TaskPlace(s.taskID, s.slot)
	if executionPlace(s.execution.Kind, s.execution.TaskID, s.taskID) {
		place.PlaceExecutionID = s.executionID
	}
	if err := s.a.workStages.Start(ctx, place, s.executionID); err != nil {
		log.Printf("resetting the stage of %s: %v", s.agentKey, err)
	}
}

// recordEngram records on the execution the engram that booted, or why the
// one asked for did not.
func (s *agentSpawn) recordEngram(ctx context.Context) error {
	if s.engram == nil {
		return nil
	}
	db := s.a.store
	if !s.engram.booted() {
		// codeeval-ignore lost-errors/log-and-continue: the agent starts without the engram either way; the row only says why on the execution
		if err := db.SetExecutionEngramFailure(ctx, s.executionID, s.engram.name, s.engram.failed); err != nil {
			log.Printf("engram: recording that %s did not boot for %s: %v", s.engram.name, s.taskID, err)
		}
		return nil
	}
	s.addEnv(s.engram.Env)
	if err := db.SetExecutionEngram(ctx, s.executionID, s.engram.name, s.engram.session); err != nil {
		return fmt.Errorf("recording the engram: %w", err)
	}
	if s.engram.home != "" {
		if err := db.SetExecutionEngramHome(ctx, s.executionID, s.engram.home); err != nil {
			return fmt.Errorf("recording the engram's store: %w", err)
		}
	}
	s.engramRecorded = true
	return nil
}

// recordSession records the agent session and ties to it what the spawn made
// before it existed.
func (s *agentSpawn) recordSession(ctx context.Context) error {
	a, opt := s.a, s.opt
	sess := store.AgentSession{
		TaskID:      s.taskID,
		ExecutionID: s.executionID,
		TmuxSession: s.sessionName,
		Command:     "shell",
		AgentKind:   s.agentKind,
		Status:      "running",
		Role:        opt.Role,
		Sandboxed:   s.sandboxed,
		Slot:        s.slot,
		// Checked by checkAllowed when asked for (or kept), granted by
		// the repository's default in buildSandbox otherwise.
		DockerHostNetwork: opt.DockerHostNetwork,
	}
	if opt.ParentTaskID != "" {
		sess.ParentTaskID = &opt.ParentTaskID
	}
	if opt.SubtaskID != "" {
		sess.SubtaskID = &opt.SubtaskID
	}
	sessionID, err := a.store.InsertAgentSessionReturningID(ctx, sess)
	if err != nil {
		return fmt.Errorf("recording agent session: %w", err)
	}
	s.sessionRecorded = true
	if s.chimeraSecret != "" {
		if err := a.store.SetChimeraLaunchSecret(ctx, sessionID, s.chimeraSecret, s.chimeraSecretPath); err != nil {
			return fmt.Errorf("recording Chimera launch authentication: %w", err)
		}
	}
	if err := a.store.LinkExecutionAgentSession(ctx, s.executionID, sessionID); err != nil {
		return fmt.Errorf("linking execution to agent session: %w", err)
	}
	s.recordResources(ctx)
	if s.promptManifestID != "" {
		if err := a.store.BindLearningPromptManifestSession(ctx, s.promptManifestID, sessionID); err != nil {
			return fmt.Errorf("binding learning prompt manifest: %w", err)
		}
	}
	return nil
}

func (s *agentSpawn) recordResources(ctx context.Context) {
	if len(s.opt.Resources) > 0 {
		if err := s.a.store.AddExecutionResources(ctx, s.executionID, resourceNames(s.opt.Resources)); err != nil {
			log.Printf("recording the resources of %s: %v", s.executionID, err)
		}
	}
	if len(s.repoResources) > 0 {
		if err := s.a.store.AddExecutionRepositoryResources(ctx, s.executionID, resourceNames(s.repoResources)); err != nil {
			log.Printf("recording the repository resources of %s: %v", s.executionID, err)
		}
	}
}

// started tells whoever follows agents that this one is running.
func (s *agentSpawn) started(ctx context.Context) error {
	a, opt := s.a, s.opt
	if s.execution.Kind == store.ExecutionInteractive && !s.named && !opt.Ephemeral && opt.Role == "" && opt.ParentTaskID == "" && opt.SubtaskID == "" {
		if err := a.rememberAgentWorkingDir(ctx, s.taskID, s.workDir); err != nil {
			return fmt.Errorf("remembering agent working directory: %w", err)
		}
	}
	// Capture repository identity from the exact agent working directory after
	// remembering it, so asynchronous enrichment always merges from the latest
	// task context. Agent startup remains successful when local Git inspection or
	// GitHub synchronization is unavailable.
	if a.checkoutInspector != nil && !s.named {
		go a.captureAgentCodeContext(s.taskID, s.workDir)
	}
	if a.bus != nil {
		a.bus.PublishAgentStarted(s.taskID)
	}
	if len(s.launchPeers) > 0 {
		go a.notifyPeerJoin(s.taskID, s.executionID, s.workDir, s.adapter, s.launchPeers, !s.peersInPrompt)
	}
	return nil
}
