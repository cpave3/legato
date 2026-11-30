package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// Declared conditions (LEG-740): what an agent, the steward, the Reeve or the
// operator says a work item waits for, and who may. A declaration is always
// said by someone: none is read from a pull request's text, or made of
// failures that look alike. Any process takes one; the process that computes
// works the item out again (EventWorkConditionsChanged).

var (
	// ErrConditionInvalid: what was given is no condition that can be declared.
	ErrConditionInvalid = errors.New("no such condition can be declared")
	// ErrConditionNotAllowed: the caller may not declare or clear it.
	ErrConditionNotAllowed = errors.New("not allowed")
	// ErrConditionMet: it is met already, so nothing would wait.
	ErrConditionMet = errors.New("met already")
	// ErrConditionCycle: each thing in the loop it would close needs the next.
	ErrConditionCycle = errors.New("it would close a loop")
)

const (
	// maxDeclaredConditions are how many may stand on one item, and
	// maxConditionReason how long a reason may be, in bytes.
	maxDeclaredConditions = keptWorkConditions
	maxConditionReason    = keptWorkText
)

// WorkCaller is who declares or clears a condition: its kind (WorkFromAgent,
// WorkFromSteward, WorkFromReeve, WorkFromOperator), its name as it is kept,
// and the work item an agent works on.
type WorkCaller struct {
	Kind   string
	Name   string
	TaskID string
}

// OperatorCaller is the operator.
func OperatorCaller() WorkCaller { return WorkCaller{Kind: WorkFromOperator, Name: WorkFromOperator} }

// DeclaredCondition is a condition that was declared and stands.
type DeclaredCondition struct {
	ID         int64  `json:"id"`
	TaskID     string `json:"task_id"`
	Predicate  string `json:"predicate"`
	Target     string `json:"target"`
	Label      string `json:"label"`
	Source     string `json:"source"`
	DeclaredBy string `json:"declared_by"`
	Reason     string `json:"reason"`
	CreatedAt  string `json:"created_at"`
}

// AgentCaller is the agent of a running execution, on the work item it is
// of, as the owner rules say now: its link may not be written yet. One that
// only looks at the item is none: a reviewer, a briefer, one sent to find
// something out.
func (e *WorkEngine) AgentCaller(ctx context.Context, executionID string) (WorkCaller, error) {
	if err := e.refuseLooker(ctx, executionID); err != nil {
		return WorkCaller{}, err
	}
	owners := newWorkOwners(e.db)
	owner := owners.agentByID(ctx, executionID)
	if owners.err != nil {
		return WorkCaller{}, owners.err
	}
	if owner.Task == "" {
		return WorkCaller{}, fmt.Errorf("%w: this agent works on no card", ErrConditionNotAllowed)
	}
	return WorkCaller{Kind: WorkFromAgent, Name: executionID, TaskID: owner.Task}, nil
}

// refuseLooker refuses an execution that is not a running agent's own, or
// whose agent may look and not change.
func (e *WorkEngine) refuseLooker(ctx context.Context, executionID string) error {
	slot, err := e.runningSlot(ctx, executionID)
	if err != nil {
		return err
	}
	if slot == SlotReviewer || slot == SlotBriefer {
		return fmt.Errorf("%w: the %s slot only looks at its card; its own agent says what it waits for", ErrConditionNotAllowed, slot)
	}
	readOnly, err := e.db.ExecutionReadOnly(ctx, executionID)
	if err == nil && readOnly {
		err = fmt.Errorf("%w: this agent may only look", ErrConditionNotAllowed)
	}
	return err
}

// runningSlot is the slot of a running execution's agent.
func (e *WorkEngine) runningSlot(ctx context.Context, executionID string) (string, error) {
	execution, err := e.db.GetExecution(ctx, executionID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && (execution.Status != store.ExecutionRunning || execution.AgentSessionID == nil)) {
		return "", fmt.Errorf("%w: no running agent has the execution %q", ErrConditionNotAllowed, executionID)
	}
	if err != nil {
		return "", err
	}
	session, err := e.db.GetAgentSessionByID(ctx, *execution.AgentSessionID)
	if err != nil {
		return "", err
	}
	return session.Slot, nil
}

// declarerRanks are who takes over whose declaration.
var declarerRanks = map[string]int{WorkFromAgent: 1, WorkFromSteward: 2, WorkFromReeve: 3, WorkFromOperator: 4}

func (by WorkCaller) outranks(source string) bool {
	return declarerRanks[by.Kind] > declarerRanks[source]
}

// DeclareCondition says that a work item (a card's ID, or its ticket's key)
// waits for something: merged:owner/name#12, closed:KEY, or
// running:KEY@instance (a paired worker's name or ID; here for this Legato,
// which no instance means too). One that stands already is given as it is,
// unless the caller outranks who declared it: then it is the caller's.
// An agent may declare on its own card alone.
func (e *WorkEngine) DeclareCondition(ctx context.Context, by WorkCaller, taskID, on, reason string) (*DeclaredCondition, error) {
	kept, _, err := e.declareCondition(ctx, by, taskID, on, reason)
	if err != nil {
		return nil, err
	}
	e.conditionsChanged(kept.TaskID)
	declared, err := e.declared(ctx, []store.WorkConditionRow{kept})
	if err != nil {
		return nil, err
	}
	return &declared[0], nil
}

// declareCondition keeps a condition, and tells nobody; before is what stood
// in its place.
func (e *WorkEngine) declareCondition(ctx context.Context, by WorkCaller, taskID, on, reason string) (kept store.WorkConditionRow, before *store.WorkConditionRow, err error) {
	if reason, err = conditionReason(reason); err != nil {
		return kept, nil, err
	}
	card, err := e.declarableCard(ctx, by, taskID)
	if err != nil {
		return kept, nil, err
	}
	row := store.WorkConditionRow{TaskID: card.ID, Source: by.Kind, DeclaredBy: by.Name, Reason: reason, CreatedAt: e.opts.Now().UTC().Format(time.RFC3339)}
	if row.Predicate, row.Target, err = e.conditionOn(ctx, card, on); err != nil {
		return kept, nil, err
	}
	if err := e.checkNew(ctx, by, row); err != nil {
		return kept, nil, err
	}
	kept, before, err = e.db.DeclareWorkCondition(ctx, row, maxDeclaredConditions, func(standing store.WorkConditionRow) bool { return by.outranks(standing.Source) })
	if errors.Is(err, store.ErrWorkConditionsFull) {
		err = errConditionsFull
	}
	return kept, before, err
}

// conditionReason is a reason as it is kept.
func conditionReason(reason string) (string, error) {
	reason = strings.Join(strings.Fields(plainText(reason)), " ")
	switch {
	case reason == "":
		return "", fmt.Errorf("%w without a reason", ErrConditionInvalid)
	case len(reason) > maxConditionReason:
		return "", fmt.Errorf("%w: the reason is longer than %d bytes", ErrConditionInvalid, maxConditionReason)
	}
	return reason, nil
}

// plainText is text without what a terminal or a page takes for anything but
// text: control characters, those that turn its direction, and bytes that are
// no text.
func plainText(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Bidi_Control, r):
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, ""))
}

// declarableCard is the card a caller may declare a condition of.
func (e *WorkEngine) declarableCard(ctx context.Context, by WorkCaller, name string) (*store.WorkTargetCard, error) {
	card, err := e.callersCard(ctx, by, name)
	if err != nil {
		return nil, err
	}
	return card, RefuseAway(ctx, e.db, card.ID)
}

// callersCard is the card a caller names and may act on.
func (e *WorkEngine) callersCard(ctx context.Context, by WorkCaller, name string) (*store.WorkTargetCard, error) {
	card, err := e.conditionCard(ctx, name)
	if err != nil {
		return nil, err
	}
	return card, by.mayDeclare(card.ID)
}

// ClearCondition clears a declared condition of a work item. The operator and
// the Reeve may clear any; an agent one of its own card that an agent or the
// steward declared; the steward one the steward declared. One that does not
// stand, or is another item's, is store.ErrNotFound.
func (e *WorkEngine) ClearCondition(ctx context.Context, by WorkCaller, taskID string, id int64) error {
	card, err := e.callersCard(ctx, by, taskID)
	if err != nil {
		return err
	}
	row, err := e.db.GetWorkCondition(ctx, id)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if err != nil || row.TaskID != card.ID || row.ClearedAt != "" {
		return fmt.Errorf("no declared condition %d stands on it: %w", id, store.ErrNotFound)
	}
	if err := by.mayClear(row); err != nil {
		return err
	}
	if err := e.db.ClearWorkCondition(ctx, id, nameOr(by.Name, by.Kind), e.opts.Now()); err != nil {
		return err
	}
	e.conditionsChanged(card.ID)
	return nil
}

// ClearConditionOn clears the condition of a work item that was declared as
// on says.
func (e *WorkEngine) ClearConditionOn(ctx context.Context, by WorkCaller, taskID, on string) error {
	card, err := e.callersCard(ctx, by, taskID)
	if err != nil {
		return err
	}
	predicate, target, err := e.conditionOn(ctx, card, on)
	if err != nil {
		return err
	}
	rows, err := e.db.ListWorkConditions(ctx, []string{card.ID})
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.Predicate == predicate && row.Target == target {
			return e.ClearCondition(ctx, by, card.ID, row.ID)
		}
	}
	return fmt.Errorf("nothing declared %s:%s of it: %w", predicate, target, store.ErrNotFound)
}

// DeclaredConditions are what was declared of a work item and stands, oldest
// first. An agent reads its own card's alone.
func (e *WorkEngine) DeclaredConditions(ctx context.Context, by WorkCaller, taskID string) ([]DeclaredCondition, error) {
	card, err := e.callersCard(ctx, by, taskID)
	if err != nil {
		return nil, err
	}
	rows, err := e.db.ListWorkConditions(ctx, []string{card.ID})
	if err != nil {
		return nil, err
	}
	return e.declared(ctx, rows)
}

// conditionsChanged tells the process that computes.
func (e *WorkEngine) conditionsChanged(taskID string) {
	if e.opts.Bus != nil {
		e.opts.Bus.Publish(events.Event{Type: events.EventWorkConditionsChanged, At: e.opts.Now(), Payload: events.CardsPayload{TaskIDs: []string{taskID}}})
	}
	if e.opts.Declared != nil {
		e.opts.Declared([]string{taskID})
	}
}

func (by WorkCaller) mayDeclare(taskID string) error {
	switch {
	case by.Kind == WorkFromSteward || by.Kind == WorkFromReeve || by.Kind == WorkFromOperator:
		return nil
	case by.Kind == WorkFromAgent && by.TaskID != "" && by.TaskID == taskID:
		return nil
	case by.Kind == WorkFromAgent:
		return fmt.Errorf("%w: an agent acts on its own card, and no other", ErrConditionNotAllowed)
	}
	return fmt.Errorf("%w: %q declares nothing", ErrConditionNotAllowed, by.Kind)
}

func (by WorkCaller) mayClear(row *store.WorkConditionRow) error {
	agents := row.Source == WorkFromAgent || row.Source == WorkFromSteward
	switch {
	case by.Kind == WorkFromOperator || by.Kind == WorkFromReeve:
		return nil
	case by.Kind == WorkFromSteward && row.Source == WorkFromSteward:
		return nil
	case by.Kind == WorkFromAgent && by.TaskID == row.TaskID && agents:
		return nil
	}
	return fmt.Errorf("%w: %s declared it", ErrConditionNotAllowed, nameOr(row.DeclaredBy, row.Source))
}

// conditionCard is the work item a card's ID, or its ticket's key, names.
func (e *WorkEngine) conditionCard(ctx context.Context, name string) (*store.WorkTargetCard, error) {
	card, err := e.namedCard(ctx, "", name)
	if err != nil {
		return nil, err
	}
	if card != nil && !card.Archived {
		task, err := e.db.GetWorkTask(ctx, card.ID)
		if err != nil || isWorkItem(task) {
			return card, err
		}
	}
	return nil, fmt.Errorf("no work item %q: %w", plainText(name), store.ErrNotFound)
}

// namedCard is the card an ID or a ticket's key names beside a card of a
// provider, nil for none.
func (e *WorkEngine) namedCard(ctx context.Context, provider, name string) (*store.WorkTargetCard, error) {
	cards, err := readWorkCards(ctx, e.db, []string{name})
	if err != nil {
		return nil, err
	}
	return cards.named(provider, name)
}

// conditionOn is the condition that was typed of a card.
func (e *WorkEngine) conditionOn(ctx context.Context, card *store.WorkTargetCard, on string) (predicate, target string, err error) {
	on = plainText(on)
	predicate, target, _ = strings.Cut(strings.TrimSpace(on), ":")
	target = strings.TrimSpace(target)
	switch predicate {
	case WorkPredicateMerged:
		target, err = mergedTarget(target)
	case WorkPredicateClosed:
		target, err = e.closedTarget(ctx, card, target)
	case WorkPredicateRunning:
		target, err = e.runningTarget(ctx, card, target)
	default:
		err = fmt.Errorf("%w: %q is none of merged:owner/name#12, closed:KEY and running:KEY@instance", ErrConditionInvalid, on)
	}
	return predicate, target, err
}

// maxRepoName is the longest owner/name GitHub has.
const maxRepoName = 39 + 1 + 100

func mergedTarget(named string) (string, error) {
	repo, number, ok := parseWorkPRID(named)
	if !ok || len(repo) > maxRepoName || validRepo(repo) != nil {
		return "", fmt.Errorf("%w: %q names no pull request, as owner/name#12 does", ErrConditionInvalid, named)
	}
	return WorkPRID(repo, number), nil
}

// closedTarget is the ID of the card that has to close: its ticket's key may
// be another's too.
func (e *WorkEngine) closedTarget(ctx context.Context, card *store.WorkTargetCard, named string) (string, error) {
	target, err := e.targetCard(ctx, card, named)
	if err != nil {
		return "", err
	}
	return target.ID, nil
}

// runningTarget is a card and the instance that runs it.
func (e *WorkEngine) runningTarget(ctx context.Context, card *store.WorkTargetCard, named string) (string, error) {
	name, instance := splitRunning(named)
	target, err := e.targetCard(ctx, card, name)
	if err != nil {
		return "", err
	}
	id, err := e.namedInstance(ctx, instance)
	return target.ID + "@" + id, err
}

// namedInstance is the ID of this Legato, or of a paired worker by its name.
func (e *WorkEngine) namedInstance(ctx context.Context, named string) (string, error) {
	here, err := InstanceID(ctx, e.db)
	if err != nil || named == "" || named == here || strings.EqualFold(named, "here") {
		return here, err
	}
	workers, err := e.db.ListWorkers(ctx)
	for _, w := range workers {
		if w.InstanceID == named || strings.EqualFold(w.Name, named) {
			return w.InstanceID, nil
		}
	}
	if err == nil {
		err = fmt.Errorf("%w: %q is neither this Legato (here) nor a paired worker", ErrConditionInvalid, named)
	}
	return "", err
}

// targetCard is the card a condition of another names, which must be one:
// nothing is ever known of a ticket Legato does not have.
func (e *WorkEngine) targetCard(ctx context.Context, card *store.WorkTargetCard, named string) (*store.WorkTargetCard, error) {
	target, err := e.namedCard(ctx, card.Provider, named)
	if err == nil && target == nil {
		err = fmt.Errorf("%w: no card has the ticket or ID %q: import it first", ErrConditionInvalid, named)
	}
	return target, err
}
