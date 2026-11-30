package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/managedhooks"
	"github.com/cpave3/legato/internal/engine/store"
)

// The managed-hooks policy (spec LEG-687, "Policy: the HookSource"): which
// of the managed hooks an agent is given, and why each other one is off.
// Every layer is evaluated and every off reason recorded, so a hook can be
// off for several; any off wins. See docs/ai/managed-hooks.md § The policy.

// ManagedHookOff is why a managed hook is off for an agent. One vocabulary
// everywhere: records, API, panel and notes.
type ManagedHookOff string

// The off reasons. Repository and yields-to are not recorded yet
// (Phase 3).
const (
	OffGlobal          ManagedHookOff = "off:global"
	OffInvalid         ManagedHookOff = "off:invalid"
	OffUnsupportedTool ManagedHookOff = "off:unsupported-tool"
	OffRepository      ManagedHookOff = "off:repository"
	OffWorkflowStep    ManagedHookOff = "off:workflow-step"
	OffWorkflow        ManagedHookOff = "off:workflow"
	OffSpawn           ManagedHookOff = "off:spawn"
	OffHandoff         ManagedHookOff = "off:handoff"
	OffReadOnly        ManagedHookOff = "off:read-only"
	OffReviewer        ManagedHookOff = "off:reviewer"
	OffReeve           ManagedHookOff = "off:reeve"
	OffFindOut         ManagedHookOff = "off:find-out"
	OffYieldsTo        ManagedHookOff = "off:yields-to"
	OffMissingResource ManagedHookOff = "off:missing-resource"
)

// The sources of a chosen off: what execution_managed_hooks_off records,
// and what a relaunch carries. A source's off reason is "off:" and its name.
const (
	// ChosenOffStep is a workflow step's with.hooks_off, ChosenOffWorkflow
	// its workflow's managed_hooks.off.
	ChosenOffStep     = "workflow-step"
	ChosenOffWorkflow = "workflow"
	ChosenOffSpawn    = "spawn"
	ChosenOffHandoff  = "handoff"
)

// AllManagedHooks, among the names of a ManagedHookOffChoice, is every
// hook: hooks_off: all. No hook may have the name.
const AllManagedHooks = managedhooks.AllHooks

// ManagedHookOffChoice is the hooks one source chose to turn off.
type ManagedHookOffChoice struct {
	Source string
	Names  []string
}

func (c ManagedHookOffChoice) covers(hook string) bool {
	return slices.Contains(c.Names, hook) || slices.Contains(c.Names, AllManagedHooks)
}

// hooksOffJSON keeps names as JSON; "" for none.
func hooksOffJSON(names []string) string {
	if len(names) == 0 {
		return ""
	}
	encoded, _ := json.Marshal(names)
	return string(encoded)
}

// handoffHooksOff is what a handoff's main turned off for its agent.
func handoffHooksOff(h *store.Handoff) []ManagedHookOffChoice {
	var names []string
	if json.Unmarshal([]byte(h.HooksOff), &names) != nil {
		return nil
	}
	return []ManagedHookOffChoice{{Source: ChosenOffHandoff, Names: names}}
}

// hookOffChoices are what a spawn turns off, in layer order.
func hookOffChoices(spawn []string, chosen []ManagedHookOffChoice) []ManagedHookOffChoice {
	var ordered []ManagedHookOffChoice
	for _, source := range []string{ChosenOffStep, ChosenOffWorkflow, ChosenOffSpawn, ChosenOffHandoff} {
		for _, choice := range append([]ManagedHookOffChoice{{Source: ChosenOffSpawn, Names: spawn}}, chosen...) {
			if choice.Source == source && len(choice.Names) > 0 {
				ordered = append(ordered, choice)
			}
		}
	}
	return ordered
}

// HookSource decides an agent's managed hooks from the same request the
// capability source gets. It is separate from the CapabilitySource
// (skills): different layers, different records.
type HookSource interface {
	ManagedHooks(ctx context.Context, req CapabilityRequest) (ManagedHookSet, error)
}

// ManagedHookSet is a HookSource's decision for one agent.
type ManagedHookSet struct {
	// Hooks is every hook in the managed-hooks folder, sorted by name,
	// each on or off with its reasons.
	Hooks []ManagedHookDecision
	// UnknownOffs are the names the spawn or the handoff turned off that
	// are no managed hook: ignored, with a note. A workflow file's unknown
	// names are its own warnings.
	UnknownOffs []string
	// Choices are the offs asked for, recorded so that a relaunch carries
	// them even for a hook added since.
	Choices []ManagedHookOffChoice
}

// On is what the agent is given: the hooks with no off reason.
func (s ManagedHookSet) On() []ManagedHook {
	var on []ManagedHook
	for _, d := range s.Hooks {
		if d.On() {
			on = append(on, d.Hook)
		}
	}
	return on
}

// Skipped names the hooks that would have applied but for a tool that
// cannot run managed hooks: what the skip note names.
func (s ManagedHookSet) Skipped() []string {
	var names []string
	for _, d := range s.Hooks {
		if d.ToolSkipped {
			names = append(names, d.Hook.Name)
		}
	}
	return names
}

// ManagedHookDecision is one hook for one agent.
type ManagedHookDecision struct {
	Hook ManagedHook
	// Off is every reason the hook is off, in layer order; empty when on.
	Off []ManagedHookOff
	// ChosenOff are the sources that chose it off (ChosenOffStep, …).
	ChosenOff []string
	// ToolSkipped says the hook is off only because the tool cannot run
	// managed hooks.
	ToolSkipped bool
	// MissingResources name the resources it names that were not found,
	// or have no path that exists (off:missing-resource).
	MissingResources []string
}

// MissingResource reports whether the hook is off for a missing resource
// and for nothing else, so would have run with it: what the missing
// resource note names.
func (d ManagedHookDecision) MissingResource() bool {
	return len(d.Off) == 1 && d.Off[0] == OffMissingResource
}

// On reports whether the agent is given the hook.
func (d ManagedHookDecision) On() bool { return len(d.Off) == 0 }

// ManagedHooks decides every hook of the managed-hooks folder for one
// agent, scanned now, so a hook added or changed reaches the next spawn.
// The layers, in order (spec "Policy: the HookSource"):
//
//  1. global: managed_hook_states (off:global);
//  2. manifest: validity (off:invalid) and agent_tools (off:unsupported-tool);
//  3. repository: Phase 3 (off:repository);
//  4. step: the workflow step's hooks_off (off:workflow-step, chosen), then
//     its workflow's managed_hooks.off (off:workflow, chosen);
//  5. spawn: the request's HooksOff (off:spawn, chosen);
//  6. handoff: the main's choices (off:handoff, chosen);
//  7. auto-off: read-only, reviewer, Reeve, find-out, and a tool that
//     cannot run hooks (off:unsupported-tool);
//  8. launch checks: yields_to (Phase 3) and a missing resource
//     (off:missing-resource).
func (s *ManagedHookService) ManagedHooks(ctx context.Context, req CapabilityRequest) (ManagedHookSet, error) {
	list, err := s.List(ctx)
	if err != nil {
		return ManagedHookSet{}, err
	}
	var set ManagedHookSet
	set.Choices = hookOffChoices(req.HooksOff, req.ChosenHooksOff)
	set.UnknownOffs = unknownOffs(list, set.Choices)
	for _, listing := range list {
		set.Hooks = append(set.Hooks, decideManagedHook(ctx, req, set.Choices, listing, s.findResource))
	}
	return set, nil
}

// unknownOffs are the names a spawn or a handoff turned off that are no
// hook of list.
func unknownOffs(list []ManagedHookListing, choices []ManagedHookOffChoice) []string {
	var unknown []string
	known := []string{AllManagedHooks}
	for _, listing := range list {
		known = append(known, listing.Name)
	}
	for _, choice := range choices {
		if choice.Source != ChosenOffSpawn && choice.Source != ChosenOffHandoff {
			continue
		}
		for _, name := range choice.Names {
			if !slices.Contains(known, name) {
				known, unknown = append(known, name), append(unknown, name)
			}
		}
	}
	return unknown
}

// findResource is a resource's paths that exist, each where it really is
// (links resolved), as the sandbox mounts it: hook.env names a path the
// hook can open inside. False for a resource not found, or none of whose
// paths exists.
func (s *ManagedHookService) findResource(ctx context.Context, name string) ([]string, bool) {
	if s.resources == nil {
		return nil, false
	}
	found, err := s.resources.Resolve(ctx, []string{name})
	if err != nil {
		return nil, false
	}
	var paths []string
	for _, resource := range usableResources(found) {
		for _, p := range resource.Paths {
			paths = append(paths, HostFS{}.Real(p.Path))
		}
	}
	return paths, len(paths) > 0
}

// resourceFinder finds a resource's paths that exist.
type resourceFinder func(ctx context.Context, name string) ([]string, bool)

// decideManagedHook runs every layer on one hook.
func decideManagedHook(ctx context.Context, req CapabilityRequest, choices []ManagedHookOffChoice, listing ManagedHookListing, find resourceFinder) ManagedHookDecision {
	d := ManagedHookDecision{Hook: ManagedHook{Name: listing.Name, Path: listing.Path, Events: listing.Events, Manifest: listing.Hook}}
	var offs offList
	// 1. Global.
	offs.addIf(!listing.Enabled, OffGlobal)
	// 2. Manifest.
	offs.addIf(listing.Err != "", OffInvalid)
	offs.addIf(len(listing.AgentTools) > 0 && !slices.Contains(listing.AgentTools, req.AgentKind), OffUnsupportedTool)
	// 3. Repository: Phase 3.
	// 4. Step and workflow, 5. spawn, 6. handoff: what someone chose.
	d.ChosenOff = chosenOffSources(choices, listing.Name)
	for _, source := range d.ChosenOff {
		offs.add(ManagedHookOff("off:" + source))
	}
	// 7. Auto-off, from read-only facts about the agent. read_only opts a
	// hook into read-only and reviewer agents, never the Reeve or a
	// find-out.
	offs.addIf(req.ReadOnly && !listing.ReadOnly, OffReadOnly)
	offs.addIf((req.Slot == SlotReviewer || req.Slot == SlotBriefer) && !listing.ReadOnly, OffReviewer)
	offs.addIf(req.Reeve, OffReeve)
	offs.addIf(req.HandoffPurpose == HandoffFindOut, OffFindOut)
	// 8. Launch checks: yields_to is Phase 3; a resource the hook names
	// must be found, with a path that exists.
	for _, named := range listing.Hook.Resources {
		paths, ok := find(ctx, named.Name)
		if !ok {
			d.MissingResources = append(d.MissingResources, named.Name)
			continue
		}
		d.Hook.Resources = append(d.Hook.Resources, HookResource{Name: named.Name, As: named.As, Paths: paths})
	}
	offs.addIf(len(d.MissingResources) > 0, OffMissingResource)
	if !req.ToolTakesHooks {
		d.ToolSkipped = len(offs) == 0
		offs.add(OffUnsupportedTool)
	}
	d.Off = offs
	return d
}

// chosenOffSources are the sources that chose a hook off, each once.
func chosenOffSources(choices []ManagedHookOffChoice, hook string) []string {
	var sources []string
	for _, choice := range choices {
		if choice.covers(hook) && !slices.Contains(sources, choice.Source) {
			sources = append(sources, choice.Source)
		}
	}
	return sources
}

// offList is a hook's off reasons, each once, in the order found.
type offList []ManagedHookOff

func (o *offList) add(reason ManagedHookOff) {
	if !slices.Contains(*o, reason) {
		*o = append(*o, reason)
	}
}

func (o *offList) addIf(cond bool, reason ManagedHookOff) {
	if cond {
		o.add(reason)
	}
}

// decideManagedHooks asks the HookSource for an agent's managed hooks,
// records them on the execution, and notes on the task what the operator
// should know: names in hooks_off that are no hook, and hooks skipped for a
// tool that cannot run them. It returns the hooks the agent is given;
// decided is false without a source, or when it failed (logged): the agent
// then gets none and nothing is recorded.
func (a *agentService) decideManagedHooks(ctx context.Context, req CapabilityRequest) (on []ManagedHook, decided bool) {
	if a.managedHooks == nil {
		return nil, false
	}
	set, err := a.managedHooks.ManagedHooks(ctx, req)
	if err != nil {
		log.Printf("managed hooks: deciding for %s (%s): %v", req.TaskID, req.ExecutionID, err)
		return nil, false
	}
	hooks, chosen := executionHookRecords(set)
	if err := a.store.RecordExecutionManagedHooks(ctx, store.ManagedHooksOwner{ExecutionID: req.ExecutionID, TaskID: req.TaskID, Slot: req.Slot}, hooks, chosen); err != nil {
		log.Printf("managed hooks: recording for %s (%s): %v", req.TaskID, req.ExecutionID, err)
	}
	if len(set.UnknownOffs) > 0 {
		a.noteManagedHooks(ctx, req.TaskID, fmt.Sprintf("hooks_off named no managed hook, so it was ignored: %s.", strings.Join(set.UnknownOffs, ", ")))
	}
	if missing := missingResourceNames(set); len(missing) > 0 {
		a.noteManagedHooks(ctx, req.TaskID, fmt.Sprintf("Managed hooks off (%s), as a resource they name is missing or has no path that exists: %s. The agent started without them; add the resource, or take it out of the hook's HOOK.yaml.",
			OffMissingResource, strings.Join(missing, "; ")))
	}
	if skipped := set.Skipped(); len(skipped) > 0 {
		a.noteManagedHooks(ctx, req.TaskID, fmt.Sprintf("Managed hooks skipped for %s, which cannot run them yet: %s. The agent started without them.",
			req.AgentKind, strings.Join(skipped, ", ")))
	}
	return set.On(), true
}

// executionHookRecords is what an execution records of a decision: each
// hook, and the offs someone chose, less the unknown names.
func executionHookRecords(set ManagedHookSet) ([]store.ExecutionManagedHook, []store.ExecutionManagedHookOff) {
	hooks := make([]store.ExecutionManagedHook, 0, len(set.Hooks))
	for _, d := range set.Hooks {
		off := make([]string, 0, len(d.Off))
		for _, reason := range d.Off {
			off = append(off, string(reason))
		}
		hooks = append(hooks, store.ExecutionManagedHook{Name: d.Hook.Name, Events: d.Hook.Events, Off: off,
			StopTimeout: d.Hook.Manifest.Events[managedhooks.Stop].Timeout})
	}
	var chosen []store.ExecutionManagedHookOff
	for _, choice := range set.Choices {
		for _, name := range choice.Names {
			if !slices.Contains(set.UnknownOffs, name) {
				chosen = append(chosen, store.ExecutionManagedHookOff{Name: name, Source: choice.Source})
			}
		}
	}
	return hooks, chosen
}

// missingResourceNames names each hook off for a missing resource alone,
// with the resources missing: "gate (codeeval)".
func missingResourceNames(set ManagedHookSet) []string {
	var named []string
	for _, d := range set.Hooks {
		if d.MissingResource() {
			named = append(named, fmt.Sprintf("%s (%s)", d.Hook.Name, strings.Join(d.MissingResources, ", ")))
		}
	}
	return named
}

func (a *agentService) noteManagedHooks(ctx context.Context, taskID, body string) {
	if _, err := AddTaskNote(ctx, a.store, taskID, body, "legato"); err != nil {
		log.Printf("managed hooks: noting on %s: %v", taskID, err)
	}
}

// ManagedHooksReader reads what an agent's spawn recorded of its managed
// hooks: GET /api/agents/{task_id}/managed-hooks.
type ManagedHooksReader interface {
	// AgentManagedHooks is the latest execution of a task's agent (its
	// slot from WithAgentSlot, or a <task>_<slot> address).
	AgentManagedHooks(ctx context.Context, taskID string) (AgentManagedHooks, error)
}

// AgentManagedHooks is an execution's managed hooks as its spawn decided
// them.
type AgentManagedHooks struct {
	ExecutionID string `json:"execution_id"`
	// Recorded is false for an execution with no records: one from before
	// managed hooks, or one started while the folder held none.
	Recorded bool               `json:"recorded"`
	Hooks    []AgentManagedHook `json:"hooks"`
	// Runs are the execution's newest runs, newest first, at most
	// AgentManagedHookRunsShown.
	Runs []AgentManagedHookRun `json:"runs"`
}

// AgentManagedHookRunsShown is how many recent runs an agent's managed
// hooks list.
const AgentManagedHookRunsShown = 50

// AgentManagedHookRun is one run of a managed hook, as reported by the
// runner (or recorded by the host). Hook is empty for the canary.
type AgentManagedHookRun struct {
	Hook       string    `json:"hook"`
	Event      string    `json:"event"`
	Outcome    string    `json:"outcome"`
	DurationMS int64     `json:"duration_ms"`
	Turn       int       `json:"turn"`
	StopID     string    `json:"stop_id,omitempty"`
	Feedback   string    `json:"feedback,omitempty"`
	At         time.Time `json:"at"`
}

// AgentManagedHook is one hook of an execution's records.
type AgentManagedHook struct {
	Name   string   `json:"name"`
	Events []string `json:"events"`
	On     bool     `json:"on"`
	// Off is every reason it is off (off:global, ...); empty when on.
	Off []string `json:"off"`
	// ChosenOff are the sources that chose it off: workflow-step, workflow,
	// spawn, handoff.
	ChosenOff []string `json:"chosen_off"`
}

func (a *agentService) AgentManagedHooks(ctx context.Context, taskID string) (AgentManagedHooks, error) {
	executionID, err := a.managedHooksExecution(ctx, taskID)
	if err != nil {
		return AgentManagedHooks{}, err
	}
	out := AgentManagedHooks{ExecutionID: executionID, Hooks: []AgentManagedHook{}, Runs: []AgentManagedHookRun{}}
	if executionID == "" {
		return out, nil
	}
	runs, err := a.store.ManagedHookRuns(ctx, executionID, AgentManagedHookRunsShown)
	if err != nil {
		return AgentManagedHooks{}, err
	}
	for _, run := range runs {
		out.Runs = append(out.Runs, AgentManagedHookRun{Hook: run.Hook, Event: run.Event, Outcome: run.Outcome, DurationMS: run.DurationMS,
			Turn: run.Turn, StopID: run.StopID, Feedback: run.Feedback, At: run.RecordedAt})
	}
	hooks, offs, err := a.store.ExecutionManagedHooks(ctx, executionID)
	if err != nil {
		return AgentManagedHooks{}, err
	}
	out.Recorded = len(hooks) > 0
	for _, hook := range hooks {
		out.Hooks = append(out.Hooks, agentManagedHook(hook, offs))
	}
	return out, nil
}

// agentManagedHook is one hook of an execution's records, as its agent
// shows it.
func agentManagedHook(hook store.ExecutionManagedHook, offs []store.ExecutionManagedHookOff) AgentManagedHook {
	row := AgentManagedHook{Name: hook.Name, Events: nonNil(hook.Events), On: len(hook.Off) == 0, Off: nonNil(hook.Off), ChosenOff: []string{}}
	for _, off := range offs {
		if off.Name == hook.Name || off.Name == AllManagedHooks {
			row.ChosenOff = append(row.ChosenOff, off.Source)
		}
	}
	return row
}

// managedHooksExecution is the execution whose managed hooks a slot's
// agent shows: its newest session's, running or not, else, once a stop has
// removed the session, the newest execution recorded for the slot.
func (a *agentService) managedHooksExecution(ctx context.Context, address string) (string, error) {
	ctx, taskID := agentAddress(ctx, address)
	slot := AgentSlotFrom(ctx)
	session, err := a.store.LatestAgentSessionInSlot(ctx, taskID, slot)
	if err == nil {
		return session.ExecutionID, nil
	}
	if !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	if executionID, recErr := a.store.LatestManagedHooksExecution(ctx, taskID, slot); recErr == nil {
		return executionID, nil
	} else if !errors.Is(recErr, store.ErrNotFound) {
		return "", recErr
	}
	return "", err
}

func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

// keepHookOffs carries the managed hooks someone chose to turn off for an
// execution (the operator at its spawn, a workflow step or its workflow, a
// handoff) to a relaunch of its agent (restart, sandbox switch, interrupted
// resume, Restore, Start fresh, a handed-off agent's resume), which turns
// them off again for the same reason: only the choices are carried; every
// other layer is worked out again at the new spawn. Nothing for no
// execution, or when the records cannot be read (logged).
func keepHookOffs(ctx context.Context, db *store.Store, executionID string, opt *AgentSpawnOptions) {
	if executionID == "" {
		return
	}
	_, offs, err := db.ExecutionManagedHooks(ctx, executionID)
	if err != nil {
		log.Printf("managed hooks: reading the offs chosen for %s: %v", executionID, err)
		return
	}
	opt.HooksOff, opt.ChosenHooksOff = nil, nil
	for _, source := range []string{ChosenOffStep, ChosenOffWorkflow, ChosenOffSpawn, ChosenOffHandoff} {
		var names []string
		for _, off := range offs {
			if off.Source == source {
				names = append(names, off.Name)
			}
		}
		switch {
		case len(names) == 0:
		case source == ChosenOffSpawn:
			opt.HooksOff = names
		default:
			opt.ChosenHooksOff = append(opt.ChosenHooksOff, ManagedHookOffChoice{Source: source, Names: names})
		}
	}
}

// keepSlotHookOffs is keepHookOffs from the newest agent of a task's main
// slot, running or not.
func keepSlotHookOffs(ctx context.Context, db *store.Store, taskID string, opt *AgentSpawnOptions) {
	if executionID, err := db.LatestManagedHooksExecution(ctx, taskID, store.SlotMain); err == nil {
		keepHookOffs(ctx, db, executionID, opt)
	}
}

// AdapterLookup is what names the agent tools and finds each one's
// adapter: the agent service.
type AdapterLookup interface {
	RegisteredAdapters() []string
	AdapterFor(kind string) AIToolAdapter
}

// ManagedHookTools names the agent tools that can run managed hooks, those
// whose adapter is a HooksAdapter, sorted; never nil. The web spawn dialog
// offers a hook's checkbox only for these (the "tool supported" rule), so
// it learns it from the server rather than naming a tool itself.
func ManagedHookTools(agents AdapterLookup) []string {
	tools := []string{}
	if agents == nil {
		return tools
	}
	for _, name := range agents.RegisteredAdapters() {
		if _, ok := agents.AdapterFor(name).(HooksAdapter); ok {
			tools = append(tools, name)
		}
	}
	return tools
}
