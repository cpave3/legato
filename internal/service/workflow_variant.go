package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Variants at spawn (LEG-918, spec LEG-905 § Variants). An eval binds a
// variant to a run it starts (shadow, pure) or picks for (rotate); the
// steps the variant lists spawn their agents with it, ahead of the step's
// own agent, tier and account, its macro's and the usage profile:
// variant > step > macro > profile > default. The definition and its
// digest are never changed.

// RunVariant is a variant bound to a run: the eval that bound it, the
// variant, and the steps it applies to (IDs, or loop/ID for a step in a
// loop; the eval's subject.step and steps).
type RunVariant struct {
	Eval    string                 `json:"eval"`
	Variant workflowengine.Variant `json:"variant"`
	Steps   []string               `json:"steps"`
}

// RunVariantFor is the variant of an eval as a run binds it: applied to
// its subject step and the steps it lists. An eval of review-loop's
// variant applies to the loop's open step too, which reads its review
// preset and reviewer (LEG-1086).
func RunVariantFor(e *workflowengine.Eval, v workflowengine.Variant) RunVariant {
	bound := RunVariant{Eval: e.Name, Variant: v}
	add := func(step string) {
		if step != "" && !slices.Contains(bound.Steps, step) {
			bound.Steps = append(bound.Steps, step)
		}
	}
	add(e.Subject.Step)
	for _, step := range e.Steps {
		add(step)
	}
	if e.ReviewsLoop() {
		add(ReviewLoopOpenStepID)
	}
	return bound
}

// AppliesTo says whether the variant changes the step at path (a run's
// step path, whose loop passes are numbers) with that ID.
func (v *RunVariant) AppliesTo(path, id string) bool {
	return v.Governs(path, id) && !v.Variant.IsBaseline()
}

// Governs says whether the variant governs the step at path with that ID:
// a step it lists, the baseline's included, whose spawn changes nothing
// but is the baseline's.
func (v *RunVariant) Governs(path, id string) bool {
	if v == nil {
		return false
	}
	_, last := workflowengine.SplitStepPath(path)
	return last == id && v.lists([]string{path})
}

// Reuse steps and mixed trials (LEG-924). A step that reuses a card's kept
// agent (agent.run with on: <task> and reuse: true, or agent.dispatch)
// inherits the variant when that agent is the variant's: one an attempt
// of the run started under it. Alive, the agent is messaged as it is;
// dead, its respawn takes the variant. Listing a reuse step matters only
// on a respawn. A step the variant does not govern that starts a fresh
// agent makes a non-baseline trial mixed; the baseline changes nothing,
// so its trial never is.

// reusedTask is the task whose kept agent a step reuses, "" for a step
// that reuses none.
func reusedTask(stepType string, with map[string]any) string {
	var value any
	switch {
	case stepType == "agent.dispatch":
		value = with["task"]
	case stepType == "agent.run" && workflowengine.AgentOnTask(with):
		if reuse, _ := with["reuse"].(bool); !reuse {
			return ""
		}
		value = with["on"]
	default:
		return ""
	}
	taskID, err := interviewTaskID(value)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(taskID)
}

// bindStepVariant gives a step the run's variant when the variant governs
// it, or when the step reuses a kept agent the variant started.
func (s *WorkflowService) bindStepVariant(ctx context.Context, variant *RunVariant, step *ResolvedWorkflowStep, id string) error {
	if variant == nil {
		return nil
	}
	if variant.Governs(step.StepID, id) {
		step.Variant = variant
		return nil
	}
	task := reusedTask(step.Type, step.With)
	if task == "" {
		return nil
	}
	inherited, err := s.store.RunVariantSpawnedOn(ctx, step.RunID, task)
	if err != nil {
		return fmt.Errorf("find the variant's kept agent: %w", err)
	}
	if inherited {
		step.Variant = variant
	}
	return nil
}

// noteStepSpawn records a fresh agent a step started in a run with a
// variant: under the variant or outside it, and an outside spawn makes a
// non-baseline trial mixed.
func (s *WorkflowService) noteStepSpawn(ctx context.Context, variant *RunVariant, step ResolvedWorkflowStep, result WorkflowExecutionResult) error {
	if variant == nil || !result.SpawnedAgent {
		return nil
	}
	task := result.TaskID
	if task == "" && result.AgentSession != nil {
		task = result.AgentSession.TaskID
	}
	spawn := store.AttemptSpawnVariant
	if step.Variant == nil {
		spawn = store.AttemptSpawnOutside
	}
	if err := s.store.RecordAttemptSpawn(ctx, step.AttemptID, spawn, task); err != nil {
		return err
	}
	if spawn == store.AttemptSpawnOutside && !variant.Variant.IsBaseline() {
		return s.store.MarkEvalTrialMixed(ctx, step.RunID, definitionPath(step.StepID))
	}
	return nil
}

// definitionPath is a run's step path without its loop passes: the path
// of the step in the definition, as an eval names it.
func definitionPath(path string) string {
	parts := strings.Split(path, "/")
	kept := parts[:0]
	for _, part := range parts {
		if _, err := strconv.Atoi(part); err == nil {
			continue
		}
		kept = append(kept, part)
	}
	return strings.Join(kept, "/")
}

// apply puts the variant on a spawn's agent, tier, model and account, over
// what the step and its macro chose. A profile variant names the usage
// profile the spawn takes its tool, tier and account from (AgentSpawnOptions.
// UsageProfile), so the step's choice is cleared. A tool variant with
// neither tier nor model runs the tool on its default model (LEG-1031).
func (v *RunVariant) apply(kind, tier, model, account, profile *string) {
	if v == nil || v.Variant.IsBaseline() {
		return
	}
	if v.Variant.Profile != "" {
		*kind, *tier, *model, *account, *profile = "", "", "", "", v.Variant.Profile
		return
	}
	*kind, *tier, *model, *account = v.Variant.Agent, v.Variant.Tier, v.Variant.Model, v.Variant.Account
}

// EvalRunOptions are what an eval starts a run with: its trial mode
// (store.TrialShadow or store.TrialPure; "" for a real run, as rotate
// starts) and the variant bound to it (nil for none).
type EvalRunOptions struct {
	TrialMode string
	Variant   *RunVariant
	// Recorded, when set, is called with the run's ID once it is recorded
	// and before any step starts: a trial records its run there, so a
	// restart never starts a second (LEG-919). Its error leaves the run
	// unstarted.
	Recorded func(runID string) error
	// RelatedTaskID is the card the run is for when no task input names
	// one: a pure trial's fixture task (LEG-927), which its agents are
	// attributed to.
	RelatedTaskID string
}

// StartEvalRun starts a run for an eval: a trial when TrialMode says so,
// with the variant bound to it.
func (s *WorkflowService) StartEvalRun(ctx context.Context, definition *workflowengine.Definition, rawInputs map[string]string, opts EvalRunOptions) (*store.WorkflowRunView, error) {
	if opts.TrialMode != "" && opts.TrialMode != store.TrialShadow && opts.TrialMode != store.TrialPure {
		return nil, fmt.Errorf("trial mode must be %s, %s or none, not %q", store.TrialShadow, store.TrialPure, opts.TrialMode)
	}
	link := store.WorkflowRun{TrialMode: opts.TrialMode, RelatedTaskID: opts.RelatedTaskID}
	if opts.Variant != nil {
		data, err := json.Marshal(opts.Variant)
		if err != nil {
			return nil, err
		}
		link.VariantJSON = string(data)
	}
	return s.startRunWith(ctx, definition, rawInputs, link, opts.Recorded)
}

// RunVariantOf is the variant bound to a run, nil for none.
func RunVariantOf(ctx context.Context, db *store.Store, runID string) (*RunVariant, error) {
	view, err := db.GetWorkflowRun(ctx, runID)
	if err != nil {
		return nil, err
	}
	return parseRunVariant(view.Run.VariantJSON)
}

func parseRunVariant(text string) (*RunVariant, error) {
	if strings.TrimSpace(text) == "" {
		return nil, nil
	}
	var bound RunVariant
	if err := json.Unmarshal([]byte(text), &bound); err != nil {
		return nil, fmt.Errorf("the run's variant: %w", err)
	}
	return &bound, nil
}

// UnknownTier is an observed tier Legato did not record: an agent started
// before launch tiers were kept (LEG-908).
const UnknownTier = "?"

// ObservedVariant is what a run's agents were observed running, each list
// sorted and without repeats: the agent tools, tiers ("" for the base
// launch arguments, UnknownTier when not recorded), models, accounts and
// usage profiles. More than one value in a list means its agents differed.
// A score snapshots it when it is taken (LEG-912); a scorecard groups by it
// (LEG-924).
type ObservedVariant struct {
	Agents   []string `json:"agents,omitempty"`
	Tiers    []string `json:"tiers,omitempty"`
	Models   []string `json:"models,omitempty"`
	Accounts []string `json:"accounts,omitempty"`
	Profiles []string `json:"profiles,omitempty"`
	// Executions is how many agents it was read from: none means nothing
	// was observed, which is unknown, never the baseline.
	Executions int `json:"executions"`
}

// ObserveRunVariant reads a run's observed variant from its agents: those
// of the steps its bound variant lists and those started under it (a reuse
// step's respawn of its kept agent), or every agent of a run with none.
func ObserveRunVariant(ctx context.Context, db *store.Store, runID string) (ObservedVariant, error) {
	view, err := db.GetWorkflowRun(ctx, runID)
	if err != nil {
		return ObservedVariant{}, err
	}
	bound, err := parseRunVariant(view.Run.VariantJSON)
	if err != nil {
		return ObservedVariant{}, err
	}
	facts, err := db.RunAgentFacts(ctx, runID)
	if err != nil {
		return ObservedVariant{}, err
	}
	seen := map[*[]string]map[string]bool{}
	var out ObservedVariant
	note := func(list *[]string, value string) {
		if seen[list] == nil {
			seen[list] = map[string]bool{}
		}
		if !seen[list][value] {
			seen[list][value] = true
			*list = append(*list, value)
		}
	}
	passes := reviewPassPaths(view, bound)
	for _, fact := range facts {
		if bound != nil && !fact.UnderVariant && !bound.lists(fact.Paths) && !slices.ContainsFunc(fact.Paths, passes.has) {
			continue
		}
		out.Executions++
		note(&out.Agents, fact.AgentKind)
		tier := UnknownTier
		if fact.LaunchTier != nil {
			tier = *fact.LaunchTier
		}
		note(&out.Tiers, tier)
		for _, model := range fact.Models {
			note(&out.Models, model)
		}
		if fact.Account != "" {
			note(&out.Accounts, fact.Account)
		}
		if fact.Profile != "" {
			note(&out.Profiles, fact.Profile)
		}
	}
	for _, list := range []*[]string{&out.Agents, &out.Tiers, &out.Models, &out.Accounts, &out.Profiles} {
		slices.Sort(*list)
	}
	return out, nil
}

// pathSet is a set of step paths.
type pathSet map[string]bool

func (p pathSet) has(path string) bool { return p[path] }

// reviewPassPaths are the run's review pass steps when its variant names a
// review preset: the review engine starts each pass's reviewer, which the
// variant sets (LEG-1086), and counts it to the pass step through its usage
// span, so the variant is observed through them (LEG-1095). None for any
// other run.
func reviewPassPaths(view *store.WorkflowRunView, bound *RunVariant) pathSet {
	if bound == nil || bound.Variant.ReviewPreset == "" {
		return nil
	}
	out := pathSet{}
	for _, step := range view.Steps {
		if step.ExecutorType == ReviewPassStepType {
			out[step.Path] = true
		}
	}
	return out
}

// lists says whether any of a run's step paths is one the variant lists,
// whatever the variant (the baseline's steps are observed too).
func (v *RunVariant) lists(paths []string) bool {
	for _, path := range paths {
		_, id := workflowengine.SplitStepPath(path)
		scoped := definitionPath(path)
		for _, ref := range v.Steps {
			if ref == id || ref == scoped {
				return true
			}
		}
	}
	return false
}
