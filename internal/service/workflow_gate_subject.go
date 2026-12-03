package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// Bound gates (LEG-780): a gate that names its design (design:) or plan
// (plan:) is that subject's decision, not a second one. The subject is the
// one owner of the verdict:
//
//   - a verdict on the subject (the canvas, the plan's page) resolves the
//     gate as the option its verdicts map names (CheckBoundGates);
//   - a choice on the gate records the same verdict on the subject first
//     (gateExecutor.Act);
//   - while the gate waits, Request changes on the subject is the gate's
//     revise and the subject does not tell its author (the workflow's revise
//     steps do), and with no revise option it is refused;
//   - the work engine offers the gate alone, not the subject as well
//     (WorkPlanFact.Gated).
//
// Events wake the check; the check reads the store, at a host's start and
// every interval, so a verdict given while nothing listened still resolves
// the gate.

// GateSubjectView is a bound gate's subject as it stands now: the run
// page's details show it rather than text resolved when the gate opened.
type GateSubjectView struct {
	Kind     string `json:"kind"`
	ID       string `json:"id"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Revision int    `json:"revision"`
	URL      string `json:"url"`
}

// gateSubjectDecider records a verdict on a subject, and puts one up for a
// verdict.
type gateSubjectDecider interface {
	decide(ctx context.Context, id, verdict string) error
	awaitVerdict(ctx context.Context, id string) error
}

type planGateSubject struct{ plans *PlanService }

func (p planGateSubject) decide(ctx context.Context, id, verdict string) error {
	switch verdict {
	case workflowengine.GateVerdictApprove:
		return p.plans.Approve(ctx, id)
	case workflowengine.GateVerdictRevise:
		return p.plans.RequestChanges(ctx, id)
	case workflowengine.GateVerdictReject:
		return p.plans.Reject(ctx, id)
	}
	return fmt.Errorf("no verdict %q", verdict)
}

func (p planGateSubject) awaitVerdict(ctx context.Context, id string) error {
	return p.plans.AwaitVerdict(ctx, id)
}

type designGateSubject struct{ designs *DesignService }

func (d designGateSubject) decide(ctx context.Context, id, verdict string) error {
	var err error
	switch verdict {
	case workflowengine.GateVerdictApprove:
		err = d.designs.Approve(ctx, id)
	case workflowengine.GateVerdictRevise:
		err = d.designs.RequestChanges(ctx, id)
	case workflowengine.GateVerdictReject:
		err = d.designs.Reject(ctx, id)
	default:
		return fmt.Errorf("no verdict %q", verdict)
	}
	// The verdict stands when its author could not be told.
	if errors.Is(err, ErrDesignAuthorOffline) {
		return nil
	}
	return err
}

func (d designGateSubject) awaitVerdict(ctx context.Context, id string) error {
	return d.designs.AwaitVerdict(ctx, id)
}

// SetGateSubjects gives the gate the services whose verdicts a bound gate
// records. Without them a gate that names its design or plan is refused
// when it starts.
func (s *WorkflowService) SetGateSubjects(plans *PlanService, designs *DesignService) {
	s.gateSubjects = map[string]gateSubjectDecider{}
	if plans != nil {
		s.gateSubjects[workflowengine.GateSubjectPlan] = planGateSubject{plans}
	}
	if designs != nil {
		s.gateSubjects[workflowengine.GateSubjectDesign] = designGateSubject{designs}
	}
}

// gateBinding is what a gate's resolved with says of its subject: none
// (Kind empty), or its kind, ID and verdicts.
type gateBinding struct {
	Kind, ID string
	Verdicts workflowengine.GateVerdicts
}

// gateBindingOf reads a gate's subject and verdicts from its resolved
// with; an error for a gate that names a subject its options cannot carry.
func gateBindingOf(with map[string]any) (gateBinding, error) {
	kind, id := workflowengine.GateSubject(with)
	if kind == "" {
		return gateBinding{}, nil
	}
	options, err := gateOptionsOf(with)
	if err != nil {
		return gateBinding{}, err
	}
	verdicts, err := workflowengine.GateVerdictsFor(with["verdicts"], options)
	if err != nil {
		return gateBinding{}, err
	}
	return gateBinding{Kind: kind, ID: id, Verdicts: verdicts}, nil
}

// gateOptionsOf are a gate's options: those it names, else Approve and
// Stop for a gate that names its subject, else Continue and Stop.
func gateOptionsOf(with map[string]any) ([]string, error) {
	if kind, _ := workflowengine.GateSubject(with); kind != "" {
		if list, _ := with["options"].([]any); len(list) == 0 {
			return append([]string(nil), workflowengine.DefaultBoundGateOptions...), nil
		}
	}
	return gateOptions(with["options"])
}

// subjectURL is a subject's page in the web UI, as a path.
func subjectURL(kind, id string) string {
	if kind == workflowengine.GateSubjectDesign {
		return "/designs/" + id
	}
	return planURL(id)
}

// readGateSubject reads a subject as it stands; store.ErrNotFound when it
// was withdrawn.
func readGateSubject(ctx context.Context, st *store.Store, kind, id string) (*GateSubjectView, error) {
	view := &GateSubjectView{Kind: kind, ID: id, URL: subjectURL(kind, id)}
	switch kind {
	case workflowengine.GateSubjectDesign:
		design, err := st.GetDesign(ctx, id)
		if err != nil {
			return nil, err
		}
		view.Title, view.Status, view.Revision = design.Title, design.Status, design.LatestRevision
	case workflowengine.GateSubjectPlan:
		plan, err := st.GetPlan(ctx, id)
		if err != nil {
			return nil, err
		}
		view.Title, view.Status, view.Revision = plan.Title, plan.Status, plan.LatestRevision
	default:
		return nil, fmt.Errorf("a gate's subject is a design or a plan, not %q", kind)
	}
	return view, nil
}

// subjectVerdict is the verdict a subject's status stands for, or empty
// while it waits for one.
func subjectVerdict(status string) string {
	switch status {
	case DesignApproved, DesignCompleted:
		return workflowengine.GateVerdictApprove
	case DesignChangesRequested:
		return workflowengine.GateVerdictRevise
	case DesignRejected:
		return workflowengine.GateVerdictReject
	}
	return ""
}

// waitingBoundGate is a gate that waits and names its subject.
type waitingBoundGate struct {
	Attempt store.WorkflowStepAttempt
	Title   string
	gateBinding
}

// waitingBoundGates are the gates that wait and name their subject, oldest
// first. A gate whose binding cannot be read (one that started before its
// options had to be verdicts) is left out: it is a gate of its own.
func waitingBoundGates(ctx context.Context, st *store.Store) ([]waitingBoundGate, error) {
	attempts, err := st.ListWaitingWorkflowAttemptsByExecutor(ctx, workflowengine.GateStepType)
	if err != nil || len(attempts) == 0 {
		return nil, err
	}
	runs := map[string]*store.WorkflowRunView{}
	var out []waitingBoundGate
	for _, attempt := range attempts {
		view, read := runs[attempt.RunID]
		if !read {
			if view, err = st.GetWorkflowRun(ctx, attempt.RunID); err != nil {
				return nil, err
			}
			runs[attempt.RunID] = view
		}
		if gate, ok := boundGateAt(view, attempt); ok {
			out = append(out, gate)
		}
	}
	return out, nil
}

// boundGateAt is the gate an attempt waits at, when it names its subject.
func boundGateAt(view *store.WorkflowRunView, attempt store.WorkflowStepAttempt) (waitingBoundGate, bool) {
	for _, step := range view.Steps {
		if step.Path != attempt.Path {
			continue
		}
		var with map[string]any
		if json.Unmarshal([]byte(step.ResolvedInputsJSON), &with) != nil {
			return waitingBoundGate{}, false
		}
		binding, err := gateBindingOf(with)
		if err != nil || binding.Kind == "" {
			return waitingBoundGate{}, false
		}
		title, _ := with["title"].(string)
		return waitingBoundGate{Attempt: attempt, Title: title, gateBinding: binding}, true
	}
	return waitingBoundGate{}, false
}

// gatedSubjects are the designs and plans a waiting gate names, as
// "<kind>:<id>": the gate is their decision (LEG-780).
func gatedSubjects(ctx context.Context, st *store.Store) (map[string]bool, error) {
	gates, err := waitingBoundGates(ctx, st)
	gated := map[string]bool{}
	for _, gate := range gates {
		gated[gate.Kind+":"+gate.ID] = true
	}
	return gated, err
}

// boundGateOf is the oldest waiting gate that names a subject, or nil.
func boundGateOf(ctx context.Context, st *store.Store, kind, id string) (*waitingBoundGate, error) {
	gates, err := waitingBoundGates(ctx, st)
	if err != nil {
		return nil, err
	}
	for i := range gates {
		if gates[i].Kind == kind && gates[i].ID == id {
			return &gates[i], nil
		}
	}
	return nil, nil
}

// requestChangesWhileBound says what Request changes on a subject does
// while a gate waits on it: bound is true when one does (the subject must
// not tell its author: the gate's revise steps revise), and an error when
// that gate offers no revise.
func requestChangesWhileBound(ctx context.Context, st *store.Store, kind, id string) (bound bool, err error) {
	gate, err := boundGateOf(ctx, st, kind, id)
	if err != nil || gate == nil {
		return false, err
	}
	if gate.Verdicts.Revise == "" {
		return true, fmt.Errorf("the workflow gate %q waits on this %s and has no option to revise it: approve or reject it, here or on the gate", gate.Title, kind)
	}
	return true, nil
}

// startBound checks a gate that names its subject when it starts, and puts
// the subject up for a verdict.
func (g *gateExecutor) startBound(ctx context.Context, binding gateBinding) error {
	decider := g.workflows.gateSubjects[binding.Kind]
	if decider == nil {
		return fmt.Errorf("the gate names a %s, which this Legato cannot decide", binding.Kind)
	}
	if _, err := readGateSubject(ctx, g.workflows.store, binding.Kind, binding.ID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("the gate's %s %s does not exist", binding.Kind, binding.ID)
		}
		return err
	}
	return decider.awaitVerdict(ctx, binding.ID)
}

// actBound records a choice on a bound gate as its verdict on the subject,
// unless the subject has that verdict already.
func (g *gateExecutor) actBound(ctx context.Context, binding gateBinding, option string) error {
	verdict := binding.Verdicts.Of(option)
	decider := g.workflows.gateSubjects[binding.Kind]
	if verdict == "" || decider == nil {
		return fmt.Errorf("the gate cannot record %q on its %s: %w", option, binding.Kind, store.ErrWorkflowStateConflict)
	}
	subject, err := readGateSubject(ctx, g.workflows.store, binding.Kind, binding.ID)
	if err != nil {
		return err
	}
	if subjectVerdict(subject.Status) == verdict {
		return nil
	}
	// A gate that opened before it was bound never put its subject up for
	// a verdict: the subject must wait for one to take it.
	if err := decider.awaitVerdict(ctx, binding.ID); err != nil {
		return err
	}
	return decider.decide(ctx, binding.ID, verdict)
}

// settledElsewhere says whether a gate's attempt no longer waits: another
// path (the check, another Legato) settled it first.
func (s *WorkflowService) settledElsewhere(ctx context.Context, attempt store.WorkflowStepAttempt) bool {
	view, err := s.store.GetWorkflowRun(ctx, attempt.RunID)
	if err != nil {
		return false
	}
	return !hasWaitingAttempt(view, attempt.Path, attempt.ID)
}

// CheckBoundGates resolves every waiting gate whose subject has a verdict:
// the option its verdicts map names, Stop ending the run; a withdrawn
// subject fails the gate's step. A gate another path settled first is no
// error.
func (s *WorkflowService) CheckBoundGates(ctx context.Context) error {
	gates, err := waitingBoundGates(ctx, s.store)
	if err != nil {
		return err
	}
	var errs []error
	for _, gate := range gates {
		attempt := gate.Attempt
		subject, err := readGateSubject(ctx, s.store, gate.Kind, gate.ID)
		if errors.Is(err, store.ErrNotFound) {
			_, err = s.FailWaiting(ctx, attempt.RunID, attempt.Path, attempt.ID, fmt.Sprintf("the %s %s was withdrawn", gate.Kind, gate.ID))
		} else if err == nil {
			err = s.settleBound(ctx, gate, subject)
		}
		var recorded *StepRecordedError
		if err != nil && !errors.Is(err, store.ErrWorkflowStateConflict) && !errors.As(err, &recorded) {
			errs = append(errs, fmt.Errorf("%s %s: %w", attempt.RunID, attempt.Path, err))
		}
	}
	return errors.Join(errs...)
}

// settleBound resolves one gate as its subject's verdict says, if it has
// one the gate offers.
func (s *WorkflowService) settleBound(ctx context.Context, gate waitingBoundGate, subject *GateSubjectView) error {
	option := gate.Verdicts.Option(subjectVerdict(subject.Status))
	if option == "" {
		// A published plan under a gate that opened before it was bound
		// waits for its verdict from now on.
		if decider := s.gateSubjects[gate.Kind]; subject.Status == store.PlanStatusPublished && decider != nil {
			return decider.awaitVerdict(ctx, gate.ID)
		}
		return nil
	}
	attempt := gate.Attempt
	if strings.EqualFold(option, workflowengine.GateStop) {
		if s.settledElsewhere(ctx, attempt) {
			return nil
		}
		_, err := s.Stop(ctx, attempt.RunID, fmt.Sprintf("stopped at the gate: the %s was rejected", gate.Kind))
		return err
	}
	_, err := s.CompleteWaiting(ctx, attempt.RunID, attempt.Path, attempt.ID, map[string]any{"choice": option})
	return err
}

// StartBoundGateLoop resolves the waiting bound gates at once, after each
// change to a plan, a design or a run, and every interval, for a verdict
// given in another process or while this one was not running. It returns a
// function that stops it.
func (s *WorkflowService) StartBoundGateLoop(ctx context.Context, bus *events.Bus, every time.Duration) func() {
	ctx, cancel := context.WithCancel(ctx)
	var changed <-chan struct{}
	unsubscribe := func() {}
	if bus != nil {
		changed, unsubscribe = bus.SubscribeInvalidations(events.EventPlanChanged, events.EventDesignChanged, events.EventWorkflowChanged)
	}
	done := make(chan struct{})
	check := func() {
		if err := s.CheckBoundGates(ctx); err != nil && ctx.Err() == nil {
			log.Printf("workflows: bound gates: %v", err)
		}
	}
	go func() {
		defer close(done)
		check()
		ticker := time.NewTicker(every)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				check()
			case _, ok := <-changed:
				if !ok {
					changed = nil
					continue
				}
				check()
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			<-done
			unsubscribe()
		})
	}
}
