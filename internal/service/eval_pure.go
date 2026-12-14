package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Pure evals (LEG-927, spec LEG-905 § Pure evals). A start of a pure eval
// (`legato eval run`, Run eval on its page, or a schedule's due time,
// LEG-930) makes each case × variant × repeat a cell: a pending trial of
// mode pure, interleaved by repeat (every case and variant of repeat 1,
// then of repeat 2, …) so a budget cut leaves a balanced scorecard. The
// starter (StartPending, in the process that serves the broker) starts at
// most one cell per eval and evals.max_concurrent trials in all, the oldest
// first. Before each: the sandbox, the budget and the availability
// preflight. A failed check skips the cell with its reason, except a spent
// budget, which leaves it pending with the budget's reason (expired after 7
// days, EvalTrialWaits). Then the trial's world (EvalWorlds), its engram
// copy, and its run: the subject's definition as it was when the cell was
// made, the case's inputs, the variant bound, its own task marked
// legato.eval, its fixture task as its card, every agent marked eval and
// working in the world (placeInTrialWorld). When the run ends: an infra
// failure ends the trial unscored, the Ended hooks run (its artifacts kept,
// then its skill_check scorers, LEG-929), and then its engram copy and its
// world are removed (its task archived and its plans withdrawn).

// EvalPendingQueued is the reason of a cell waiting its turn: it holds no
// place in evals.max_concurrent and counts as no trial today until it
// starts.
const EvalPendingQueued = "queued"

// ErrEvalRunRequest is a run of an eval that cannot run: not pure, or one
// that does not load.
var ErrEvalRunRequest = errors.New("this eval cannot be run")

// EvalPureWorlds make and tear down trials' worlds: EvalWorlds.
type EvalPureWorlds interface {
	Make(ctx context.Context, req EvalWorldRequest) (EvalWorld, error)
	TearDown(ctx context.Context, trial string) error
}

// EvalTrialEnded is told of an eval-started trial whose run ended, before
// its world is torn down (a pure trial) or its engram copy removed (a
// shadow): in order, where its artifacts are kept (EvalArtifacts.Keep)
// and its skill_check scorers run on them (LEG-929).
type EvalTrialEnded func(ctx context.Context, trial store.EvalTrial)

// EvalPureOptions are what pure evals read, each on every call.
type EvalPureOptions struct {
	// Evals are the loaded evals (EvalService.List).
	Evals func(ctx context.Context) []workflowengine.LoadedEval
	// Workflows are the definitions a pure eval's subject may name.
	Workflows func(ctx context.Context) []*workflowengine.Definition
	// SandboxOn says Legato's sandbox is on; nil is off.
	SandboxOn func(ctx context.Context) bool
	// MaxConcurrent is evals.max_concurrent; nil or under 1 is
	// config.DefaultEvalsMaxConcurrent.
	MaxConcurrent func(ctx context.Context) int
	// Budget checks a cell against its eval's budget and the shared quota
	// (EvalBudgets.Check); nil holds nothing.
	Budget func(ctx context.Context, ask EvalBudgetAsk) (string, error)
	// Available is the availability preflight of a cell's variant
	// (EvalAvailability.Variant); nil passes every variant.
	Available func(ctx context.Context, v workflowengine.Variant) (string, error)
	// Worlds make each trial's world; nil starts no cell.
	Worlds EvalPureWorlds
	// Engrams copy the engrams a trial's agents boot (EvalEngramCopies);
	// nil takes none, and such an agent is refused.
	Engrams EvalTrialEngrams
	// References snapshots the eval's references for the trial's run,
	// before its first step (EvalReferences.Snapshot); nil takes none.
	References func(ctx context.Context, loaded workflowengine.LoadedEval, run store.WorkflowRun)
	// Ended are told of each trial whose run ended, before its world is
	// torn down.
	Ended []EvalTrialEnded
	// Queued is told cells were made or a place came free, to wake what
	// starts them; nil for nothing.
	Queued func()
	// Zone is the zone a schedule without a timezone follows; time.Local
	// when nil.
	Zone *time.Location
	Now  func() time.Time
}

// EvalPure makes pure evals' cells and starts them.
type EvalPure struct {
	db        *store.Store
	workflows *WorkflowService
	opts      EvalPureOptions
	// mu makes starts one at a time in this process; only the process that
	// serves the broker starts cells.
	mu sync.Mutex
}

// NewEvalPure makes the pure evals' runner of a workflow service.
func NewEvalPure(db *store.Store, workflows *WorkflowService, opts EvalPureOptions) *EvalPure {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Zone == nil {
		opts.Zone = time.Local
	}
	return &EvalPure{db: db, workflows: workflows, opts: opts}
}

// EvalPureRunRequest is one start of a pure eval. DueAt keys its cells
// (a schedule's due time, LEG-930); "" is now, so each start by hand makes
// cells of its own.
type EvalPureRunRequest struct {
	DueAt string
	// OverBudget: the cells start whatever the eval's own trial and token
	// caps say (`legato eval run --over-budget`); recorded on each cell.
	OverBudget bool
}

// EvalPureRun is what a start made: the cells written (a cell its eval
// already had for the due time is left out), in the order they start.
type EvalPureRun struct {
	Eval  string            `json:"eval"`
	DueAt string            `json:"due_at"`
	Cells []store.EvalTrial `json:"cells"`
}

// Run makes every cell of a pure eval: ErrEvalNotFound for an eval no
// folder has, ErrEvalRunRequest for one that is not pure or does not load.
func (p *EvalPure) Run(ctx context.Context, name string, req EvalPureRunRequest) (EvalPureRun, error) {
	for _, loaded := range p.evals(ctx) {
		if loaded.Name == name {
			return p.run(ctx, loaded, req)
		}
	}
	return EvalPureRun{}, fmt.Errorf("%w: %s", ErrEvalNotFound, name)
}

// RunTagged makes the cells of every valid pure eval with the tag, by name.
// An eval with the tag that cannot run is left out; none at all is
// ErrEvalNotFound.
func (p *EvalPure) RunTagged(ctx context.Context, tag string, req EvalPureRunRequest) ([]EvalPureRun, error) {
	var out []EvalPureRun
	loaded := p.evals(ctx)
	slices.SortFunc(loaded, func(a, b workflowengine.LoadedEval) int { return strings.Compare(a.Name, b.Name) })
	for _, l := range loaded {
		if !l.Valid || l.Eval == nil || l.Eval.Kind != workflowengine.EvalPure || !slices.Contains(l.Eval.Tags, tag) {
			continue
		}
		run, err := p.run(ctx, l, req)
		if err != nil {
			return out, err
		}
		out = append(out, run)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%w: no pure eval has tag %q", ErrEvalNotFound, tag)
	}
	return out, nil
}

func (p *EvalPure) evals(ctx context.Context) []workflowengine.LoadedEval {
	if p.opts.Evals == nil {
		return nil
	}
	return p.opts.Evals(ctx)
}

// run makes one eval's cells.
func (p *EvalPure) run(ctx context.Context, loaded workflowengine.LoadedEval, req EvalPureRunRequest) (EvalPureRun, error) {
	e := loaded.Eval
	switch {
	case e == nil || !loaded.Valid:
		return EvalPureRun{}, fmt.Errorf("%w: %s does not load; legato eval validate %s says why", ErrEvalRunRequest, loaded.Name, loaded.Name)
	case e.Kind != workflowengine.EvalPure:
		return EvalPureRun{}, fmt.Errorf("%w: %s is a %s eval; only a pure eval runs on its cases", ErrEvalRunRequest, loaded.Name, e.Kind)
	}
	var workflows []*workflowengine.Definition
	if p.opts.Workflows != nil {
		workflows = p.opts.Workflows(ctx)
	}
	subject := e.SubjectDefinition(workflows)
	if subject == nil {
		return EvalPureRun{}, fmt.Errorf("%w: the subject workflow %s of %s is not found", ErrEvalRunRequest, e.Subject.Workflow, loaded.Name)
	}
	definitionJSON, err := json.Marshal(subject)
	if err != nil {
		return EvalPureRun{}, err
	}
	snapshot, err := json.Marshal(e)
	if err != nil {
		return EvalPureRun{}, err
	}
	dueAt := req.DueAt
	if dueAt == "" {
		dueAt = p.opts.Now().UTC().Format(time.RFC3339Nano)
	}
	// Cells are made at the clock's time, in order: what waits on a budget
	// expires EvalBudgetExpiry after it.
	cellsOf := pureCellsOf{eval: e, name: loaded.Name, digest: loaded.Digest, snapshot: string(snapshot), definition: string(definitionJSON),
		dueAt: dueAt, overBudget: req.OverBudget, made: p.opts.Now().UnixMilli()}
	var stage workflowengine.EvalStage
	if e.Staged() {
		// A staged eval starts its first stage; the rest wait on their
		// gates (AdvanceStages).
		stage = e.Stages[0]
	}
	cells, err := cellsOf.stage(stage, nil)
	if err != nil {
		return EvalPureRun{}, err
	}
	written, err := p.db.InsertPureEvalTrials(ctx, cells)
	if err != nil {
		return EvalPureRun{}, err
	}
	if written == nil {
		written = []store.EvalTrial{}
	}
	if len(written) > 0 && p.opts.Queued != nil {
		p.opts.Queued()
	}
	return EvalPureRun{Eval: loaded.Name, DueAt: dueAt, Cells: written}, nil
}

// pureCellsOf makes a start's cells: of every case × variant × repeat,
// or of one stage's cases, variants and repeats.
type pureCellsOf struct {
	eval                 *workflowengine.Eval
	name, digest         string
	snapshot, definition string
	dueAt                string
	overBudget           bool
	made                 int64
}

// stage makes the cells of a stage (the zero stage for an eval without
// stages: every case, variant and repeat), of the variants named in only
// (every variant when nil), interleaved by repeat: every case and variant
// of repeat 1, then of repeat 2, and so on, so a budget cut leaves a
// balanced scorecard.
func (c pureCellsOf) stage(stage workflowengine.EvalStage, only []string) ([]store.EvalTrial, error) {
	e := c.eval
	variants := e.Variants
	if len(variants) == 0 {
		// No variant: each cell runs the subject as it is, bound to none.
		variants = []workflowengine.Variant{{}}
	}
	cases, repeats := e.Cases, max(e.Repeats, 1)
	if stage.Name != "" {
		cases, repeats = e.StageCases(stage), e.StageRepeats(stage)
	}
	if only != nil {
		variants = slices.DeleteFunc(slices.Clone(variants), func(v workflowengine.Variant) bool { return !slices.Contains(only, v.Name) })
	}
	var cells []store.EvalTrial
	for repeat := 1; repeat <= repeats; repeat++ {
		for _, ec := range cases {
			inputs, err := json.Marshal(caseInputs(ec))
			if err != nil {
				return nil, err
			}
			for _, v := range variants {
				cell, err := c.cell(stage, ec.Name, string(inputs), v, repeat, len(cells))
				if err != nil {
					return nil, err
				}
				cells = append(cells, cell)
			}
		}
	}
	return cells, nil
}

// cell is one cell: a case's inputs under a variant (with the stage's
// fields laid over it), in a repeat; n is how many cells came before it.
func (c pureCellsOf) cell(stage workflowengine.EvalStage, caseName, inputs string, v workflowengine.Variant, repeat, n int) (store.EvalTrial, error) {
	cell := store.EvalTrial{ID: workflowID("et-"), EvalName: c.name, EvalJSON: c.snapshot, EvalDigest: c.digest,
		Mode: store.TrialPure, VariantName: v.Name, InputsJSON: inputs, DueAt: c.dueAt,
		Status: store.EvalTrialPending, Reason: EvalPendingQueued, CaseName: caseName, Repeat: repeat, DefinitionJSON: c.definition,
		CreatedMs: c.made + int64(n), OverBudget: c.overBudget, Stage: stage.Name}
	if len(c.eval.Variants) > 0 {
		bound, err := json.Marshal(RunVariantFor(c.eval, stage.Variant.Apply(v)))
		if err != nil {
			return store.EvalTrial{}, err
		}
		cell.VariantJSON = string(bound)
	}
	return cell, nil
}

// caseInputs are a case's inputs as trigger values: a string as it is,
// anything else as JSON.
func caseInputs(c workflowengine.EvalCase) map[string]string {
	out := map[string]string{}
	for key, value := range c.Inputs {
		switch v := value.(type) {
		case string:
			out[key] = v
		case nil:
		default:
			data, err := json.Marshal(v)
			if err != nil {
				out[key] = fmt.Sprint(v)
				continue
			}
			out[key] = string(data)
		}
	}
	return out
}

func (p *EvalPure) maxConcurrent(ctx context.Context) int {
	if p.opts.MaxConcurrent != nil {
		if n := p.opts.MaxConcurrent(ctx); n > 0 {
			return n
		}
	}
	return config.DefaultEvalsMaxConcurrent
}

// StartPending starts the cells whose turn it is, the oldest first: at most
// one running per eval, and evals.max_concurrent trials (shadows included)
// in all. A cell its budget holds stays pending and is asked again on the
// next call.
func (p *EvalPure) StartPending(ctx context.Context) {
	p.mu.Lock()
	defer p.mu.Unlock()
	pending, err := p.db.PendingEvalTrials(ctx)
	if err != nil {
		log.Printf("evals: the pending cells: %v", err)
		return
	}
	busy := map[string]bool{}
	for _, cell := range pending {
		if cell.Mode != store.TrialPure || busy[cell.EvalName] {
			continue
		}
		active, err := p.db.ActiveEvalTrials(ctx)
		if err != nil {
			log.Printf("evals: the trials running: %v", err)
			return
		}
		if active >= p.maxConcurrent(ctx) {
			return
		}
		running, err := p.db.RunningPureEvalTrials(ctx, cell.EvalName)
		if err != nil {
			log.Printf("evals: the trials of %s running: %v", cell.EvalName, err)
			continue
		}
		if running > 0 {
			busy[cell.EvalName] = true
			continue
		}
		if p.start(ctx, cell) {
			busy[cell.EvalName] = true
		}
	}
}

// start starts one cell: true when its run started (and so holds its
// eval's place), false when it was skipped, ended or held.
func (p *EvalPure) start(ctx context.Context, cell store.EvalTrial) bool {
	// A run made for it before its row heard of it (a restart) is adopted.
	if existing, err := p.db.RunMarkedForTrial(ctx, cell.ID); err != nil {
		log.Printf("evals: cell %s: %v", cell.ID, err)
		return false
	} else if existing != "" {
		claimed, err := p.db.SetEvalTrialRun(ctx, cell.ID, existing)
		return err == nil && claimed
	}
	if cell.WorldDir != "" || cell.WorldTaskID != "" {
		// A world made before a restart, its run never started: made again.
		p.tearDown(ctx, cell.ID)
	}
	var e workflowengine.Eval
	if err := json.Unmarshal([]byte(cell.EvalJSON), &e); err != nil {
		return p.skip(ctx, cell, EvalSkipCheckFailed+": the eval's snapshot: "+err.Error())
	}
	bound, err := parseRunVariant(cell.VariantJSON)
	if err != nil {
		return p.skip(ctx, cell, EvalSkipCheckFailed+": "+err.Error())
	}
	if p.opts.SandboxOn == nil || !p.opts.SandboxOn(ctx) {
		return p.skip(ctx, cell, EvalSkipSandboxOff)
	}
	if p.opts.Budget != nil {
		var draws []EvalDraw
		if bound != nil && !bound.Variant.IsBaseline() {
			draws = append(draws, VariantDraw(bound.Variant))
		}
		reason, err := p.opts.Budget(ctx, EvalBudgetAsk{Eval: &e, Spend: EvalSpendTrial, Draws: draws, OverBudget: cell.OverBudget})
		switch {
		case err != nil:
			return p.skip(ctx, cell, EvalSkipCheckFailed+": "+err.Error())
		case reason != "" && IsEvalBudgetWait(reason):
			// A spent budget holds the cell: it waits, pending, and is
			// asked again (expired after EvalBudgetExpiry).
			if err := p.db.HoldEvalTrial(ctx, cell.ID, reason, p.opts.Now()); err != nil {
				log.Printf("evals: holding cell %s: %v", cell.ID, err)
			}
			return false
		case reason != "":
			return p.skip(ctx, cell, reason)
		}
	}
	if p.opts.Available != nil && bound != nil {
		reason, err := p.opts.Available(ctx, bound.Variant)
		if err != nil {
			return p.skip(ctx, cell, EvalSkipCheckFailed+": "+err.Error())
		}
		if reason != "" {
			return p.skip(ctx, cell, reason)
		}
	}
	loaded := p.loadedFor(ctx, cell, &e)
	c, ok := caseNamed(&e, cell.CaseName)
	if !ok {
		return p.skip(ctx, cell, EvalSkipCheckFailed+": the eval has no case "+cell.CaseName)
	}
	if p.opts.Worlds == nil {
		return p.skip(ctx, cell, EvalSkipCheckFailed+": this Legato cannot make a trial's world")
	}
	world, err := p.opts.Worlds.Make(ctx, EvalWorldRequest{Trial: cell.ID, Eval: cell.EvalName, EvalDir: filepath.Dir(e.Source), Case: c})
	if err != nil {
		var stepErr *WorkflowStepError
		if errors.As(err, &stepErr) && slices.Contains(EvalInfraCodes, stepErr.Code) {
			return p.end(ctx, cell, EvalInfra+": "+stepErr.Code)
		}
		return p.end(ctx, cell, EvalUnscoredStartFailed+": "+err.Error())
	}
	if err := p.db.SetEvalTrialWorld(ctx, cell.ID, world.Dir, world.TaskID); err != nil {
		return p.end(ctx, cell, EvalUnscoredStartFailed+": "+err.Error())
	}
	// The commit the world starts at: its kept diff and changed files are
	// read against it when the run ends (LEG-929).
	if world.Base != "" {
		if err := p.db.RecordEvalTrialBase(ctx, cell.ID, world.Base); err != nil {
			return p.end(ctx, cell, EvalUnscoredStartFailed+": "+err.Error())
		}
	}
	var definition workflowengine.Definition
	if err := json.Unmarshal([]byte(cell.DefinitionJSON), &definition); err != nil {
		return p.end(ctx, cell, EvalUnscoredStartFailed+": the subject's definition: "+err.Error())
	}
	var inputs map[string]string
	if err := json.Unmarshal([]byte(cell.InputsJSON), &inputs); err != nil {
		return p.end(ctx, cell, EvalUnscoredStartFailed+": the case's inputs: "+err.Error())
	}
	if inputs == nil {
		inputs = map[string]string{}
	}
	for key, spec := range definition.Inputs {
		// A task input the case leaves out is the trial's fixture task.
		if spec.Type == "task" && inputs[key] == "" {
			inputs[key] = world.TaskID
		}
	}
	if p.opts.Engrams != nil {
		primary := store.WorkflowRun{DefinitionJSON: cell.DefinitionJSON, InputsJSON: cell.InputsJSON}
		if reason := p.opts.Engrams.Take(ctx, EvalTrialCandidate{Eval: loaded, Primary: primary, Trial: cell}); reason != "" {
			p.tearDown(ctx, cell.ID)
			return p.skip(ctx, cell, reason)
		}
	}
	marked := WithEvalRun(ctx, EvalMarkKey, EvalMark{Eval: cell.EvalName, Trial: cell.ID})
	_, err = p.workflows.StartEvalRun(marked, &definition, inputs, EvalRunOptions{TrialMode: store.TrialPure, Variant: bound, RelatedTaskID: world.TaskID,
		Recorded: func(runID string) error {
			claimed, err := p.db.SetEvalTrialRun(ctx, cell.ID, runID)
			if err == nil && !claimed {
				err = fmt.Errorf("trial %s already has a run", cell.ID)
			}
			if err == nil && p.opts.References != nil {
				if view, getErr := p.db.GetWorkflowRun(ctx, runID); getErr == nil {
					p.opts.References(ctx, loaded, view.Run)
				}
			}
			return err
		}})
	if err != nil {
		if current, getErr := p.db.GetEvalTrial(ctx, cell.ID); getErr == nil && current.RunID != nil {
			// The run is recorded and fails as runs do; its end says what
			// the trial is.
			return true
		}
		return p.end(ctx, cell, EvalUnscoredStartFailed+": "+err.Error())
	}
	return true
}

// loadedFor is the cell's eval as scorers and references read it: its
// snapshot, with the folder of the eval file it came from.
func (p *EvalPure) loadedFor(ctx context.Context, cell store.EvalTrial, e *workflowengine.Eval) workflowengine.LoadedEval {
	loaded := workflowengine.LoadedEval{Name: cell.EvalName, Path: e.Source, Eval: e, Valid: true, Digest: cell.EvalDigest}
	for _, l := range p.evals(ctx) {
		if l.Name == cell.EvalName && l.Path == e.Source {
			loaded.Folder, loaded.ScorerDigests = l.Folder, l.ScorerDigests
		}
	}
	return loaded
}

func caseNamed(e *workflowengine.Eval, name string) (workflowengine.EvalCase, bool) {
	for _, c := range e.Cases {
		if c.Name == name {
			return c, true
		}
	}
	return workflowengine.EvalCase{}, false
}

// skip skips a cell that never started, for reason.
func (p *EvalPure) skip(ctx context.Context, cell store.EvalTrial, reason string) bool {
	if err := p.db.SetEvalTrialStatus(ctx, cell.ID, store.EvalTrialSkipped, reason); err != nil {
		log.Printf("evals: skipping cell %s: %v", cell.ID, err)
	}
	return false
}

// end ends a cell whose world or run could not be made unscored, and
// removes what it made. A cell cancelled while it started stays skipped as
// cancelled: its run's claim failed because of the cancel.
func (p *EvalPure) end(ctx context.Context, cell store.EvalTrial, reason string) bool {
	p.tearDown(ctx, cell.ID)
	if p.cancelledMeanwhile(ctx, cell.ID) {
		return false
	}
	if err := p.db.SetEvalTrialStatus(ctx, cell.ID, store.EvalTrialUnscored, reason); err != nil {
		log.Printf("evals: ending cell %s: %v", cell.ID, err)
	}
	return false
}

// tearDown removes a trial's engram copy and its world.
func (p *EvalPure) tearDown(ctx context.Context, trialID string) {
	if p.opts.Engrams != nil {
		p.opts.Engrams.Remove(trialID)
	}
	if p.opts.Worlds != nil {
		if err := p.opts.Worlds.TearDown(ctx, trialID); err != nil {
			log.Printf("evals: tearing down the world of trial %s: %v", trialID, err)
			return
		}
	}
	// A trial with no world recorded is one whose ending is done.
	if err := p.db.SetEvalTrialWorld(ctx, trialID, "", ""); err != nil {
		log.Printf("evals: trial %s: %v", trialID, err)
	}
}

// RunEnded ends a pure trial whose run ended (WorkflowRunEndedListener):
// an infra failure ends it unscored: infra; the Ended hooks are told
// (LEG-929 keeps its artifacts there); then its engram copy and its world
// are removed, and its place goes to the next cell. Idempotent.
func (p *EvalPure) RunEnded(ctx context.Context, end WorkflowRunEnd) {
	trial, err := p.db.EvalTrialOfRun(ctx, end.RunID)
	if err != nil || trial.Mode != store.TrialPure || trial.WorldDir == "" && trial.WorldTaskID == "" {
		// No pure trial's, or one whose ending is done.
		return
	}
	if !end.Gone && end.Status == "failed" && trial.Status != store.EvalTrialUnscored {
		if view, err := p.db.GetWorkflowRun(ctx, end.RunID); err == nil {
			if code := infraCode(view); code != "" {
				if err := p.db.SetEvalTrialStatus(ctx, trial.ID, store.EvalTrialUnscored, EvalInfra+": "+code); err != nil {
					log.Printf("evals: ending trial %s unscored: %v", trial.ID, err)
				}
			}
		}
	}
	for _, ended := range p.opts.Ended {
		ended(ctx, trial)
	}
	p.tearDown(ctx, trial.ID)
	if p.opts.Queued != nil {
		p.opts.Queued()
	}
}

// Sweep ends the pure trials whose run ended without this process hearing
// of it (another process ended it, or a restart came between): their
// world is torn down as RunEnded would. Run on the starter's tick.
func (p *EvalPure) Sweep(ctx context.Context) {
	runs, err := p.db.EndedPureTrialRuns(ctx)
	if err != nil {
		log.Printf("evals: the pure trials that ended: %v", err)
		return
	}
	for _, runID := range runs {
		view, err := p.db.GetWorkflowRun(ctx, runID)
		if err != nil {
			continue
		}
		p.RunEnded(ctx, WorkflowRunEnd{RunID: runID, Status: view.Run.Status})
	}
}

// RunsHeld holds no run: a trial's run is found by its row.
func (p *EvalPure) RunsHeld(context.Context) ([]string, error) { return nil, nil }
