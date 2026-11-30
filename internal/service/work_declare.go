package service

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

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
// linked to. One that only looks at the item is none: a reviewer, a briefer,
// one sent to find something out.
func (e *WorkEngine) AgentCaller(ctx context.Context, executionID string) (WorkCaller, error) {
	if err := e.refuseLooker(ctx, executionID); err != nil {
		return WorkCaller{}, err
	}
	link, err := e.db.GetWorkLink(ctx, store.WorkLinkAgent, executionID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && link.TaskID == "") {
		return WorkCaller{}, fmt.Errorf("%w: this agent works on no card", ErrConditionNotAllowed)
	}
	if err != nil {
		return WorkCaller{}, err
	}
	return WorkCaller{Kind: WorkFromAgent, Name: executionID, TaskID: link.TaskID}, nil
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

// DeclareCondition says that a work item (a card's ID, or its ticket's key)
// waits for something: merged:owner/name#12, closed:KEY, or
// running:KEY@instance (a paired worker's name or ID; here for this Legato,
// which no instance means too). One that stands already is given as it is.
// An agent may declare on its own card alone.
func (e *WorkEngine) DeclareCondition(ctx context.Context, by WorkCaller, taskID, on, reason string) (*DeclaredCondition, error) {
	reason, err := conditionReason(reason)
	if err != nil {
		return nil, err
	}
	card, err := e.declarableCard(ctx, by, taskID)
	if err != nil {
		return nil, err
	}
	row := store.WorkConditionRow{TaskID: card, Source: by.Kind, DeclaredBy: by.Name, Reason: reason, CreatedAt: e.opts.Now().UTC().Format(time.RFC3339)}
	if row.Predicate, row.Target, err = e.conditionOn(ctx, on); err != nil {
		return nil, err
	}
	if err := e.checkDeclared(ctx, row); err != nil {
		return nil, err
	}
	if row, _, err = e.db.DeclareWorkCondition(ctx, row, maxDeclaredConditions, nil); err != nil {
		return nil, err
	}
	e.conditionsChanged(card)
	declared, err := e.declared(ctx, []store.WorkConditionRow{row})
	if err != nil {
		return nil, err
	}
	return &declared[0], nil
}

// conditionReason is a reason as it is kept.
func conditionReason(reason string) (string, error) {
	reason = strings.Join(strings.Fields(reason), " ")
	switch {
	case reason == "":
		return "", fmt.Errorf("%w without a reason", ErrConditionInvalid)
	case len(reason) > maxConditionReason:
		return "", fmt.Errorf("%w: the reason is longer than %d bytes", ErrConditionInvalid, maxConditionReason)
	}
	return reason, nil
}

// declarableCard is the card a caller may declare a condition of.
func (e *WorkEngine) declarableCard(ctx context.Context, by WorkCaller, name string) (string, error) {
	card, err := e.callersCard(ctx, by, name)
	if err != nil {
		return "", err
	}
	return card, RefuseAway(ctx, e.db, card)
}

// callersCard is the ID of the card a caller names and may act on.
func (e *WorkEngine) callersCard(ctx context.Context, by WorkCaller, name string) (string, error) {
	card, err := e.conditionCard(ctx, name)
	if err != nil {
		return "", err
	}
	return card.ID, by.mayDeclare(card.ID)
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
	if err != nil || row.TaskID != card || row.ClearedAt != "" {
		return fmt.Errorf("no declared condition %d stands on it: %w", id, store.ErrNotFound)
	}
	if err := by.mayClear(row); err != nil {
		return err
	}
	if err := e.db.ClearWorkCondition(ctx, id, nameOr(by.Name, by.Kind), e.opts.Now()); err != nil {
		return err
	}
	e.conditionsChanged(card)
	return nil
}

// ClearConditionOn clears the condition of a work item that was declared as
// on says.
func (e *WorkEngine) ClearConditionOn(ctx context.Context, by WorkCaller, taskID, on string) error {
	card, err := e.callersCard(ctx, by, taskID)
	if err != nil {
		return err
	}
	predicate, target, err := e.conditionOn(ctx, on)
	if err != nil {
		return err
	}
	rows, err := e.db.ListWorkConditions(ctx, []string{card})
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row.Predicate == predicate && row.Target == target {
			return e.ClearCondition(ctx, by, card, row.ID)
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
	rows, err := e.db.ListWorkConditions(ctx, []string{card})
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
	none := fmt.Errorf("no work item %q: %w", name, store.ErrNotFound)
	card, err := e.namedCard(ctx, name)
	if err != nil || card == nil || card.Archived {
		return nil, cmpErr(err, none)
	}
	task, err := e.db.GetWorkTask(ctx, card.ID)
	if err != nil || !isWorkItem(task) {
		return nil, cmpErr(err, none)
	}
	return card, nil
}

func cmpErr(err, other error) error {
	if err != nil {
		return err
	}
	return other
}

// namedCard is the card an ID or a ticket's key names, nil for none.
func (e *WorkEngine) namedCard(ctx context.Context, name string) (*store.WorkTargetCard, error) {
	key := strings.ToUpper(strings.TrimSpace(name))
	cards, err := workTargetCards(ctx, e.db, []string{key})
	return cards[key], err
}

// conditionOn is the condition that was typed.
func (e *WorkEngine) conditionOn(ctx context.Context, on string) (predicate, target string, err error) {
	predicate, target, _ = strings.Cut(strings.TrimSpace(on), ":")
	target = strings.TrimSpace(target)
	switch predicate {
	case WorkPredicateMerged:
		target, err = mergedTarget(target)
	case WorkPredicateClosed:
		target, err = e.closedTarget(ctx, target)
	case WorkPredicateRunning:
		target, err = e.runningTarget(ctx, target)
	default:
		err = fmt.Errorf("%w: %q is none of merged:owner/name#12, closed:KEY and running:KEY@instance", ErrConditionInvalid, on)
	}
	return predicate, target, err
}

func mergedTarget(named string) (string, error) {
	repo, number, ok := parseWorkPRID(named)
	if !ok || validRepo(repo) != nil {
		return "", fmt.Errorf("%w: %q names no pull request, as owner/name#12 does", ErrConditionInvalid, named)
	}
	return WorkPRID(repo, number), nil
}

func (e *WorkEngine) closedTarget(ctx context.Context, named string) (string, error) {
	card, err := e.targetCard(ctx, named)
	if err != nil {
		return "", err
	}
	if card.RemoteID != "" {
		return strings.ToUpper(strings.TrimSpace(card.RemoteID)), nil
	}
	return card.ID, nil
}

// runningTarget is a card and the instance that runs it.
func (e *WorkEngine) runningTarget(ctx context.Context, named string) (string, error) {
	name, instance := splitRunning(named)
	card, err := e.targetCard(ctx, name)
	if err != nil {
		return "", err
	}
	id, err := e.namedInstance(ctx, instance)
	return card.ID + "@" + id, err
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
	return "", cmpErr(err, fmt.Errorf("%w: %q is neither this Legato (here) nor a paired worker", ErrConditionInvalid, named))
}

// targetCard is the card a condition names, which must be one: nothing is
// ever known of a ticket Legato does not have.
func (e *WorkEngine) targetCard(ctx context.Context, named string) (*store.WorkTargetCard, error) {
	card, err := e.namedCard(ctx, named)
	if err == nil && card == nil {
		err = fmt.Errorf("%w: no card has the ticket or ID %q: import it first", ErrConditionInvalid, named)
	}
	return card, err
}

// checkDeclared refuses a condition that is met, that nothing can meet, that
// closes a loop, or that is one too many.
func (e *WorkEngine) checkDeclared(ctx context.Context, row store.WorkConditionRow) error {
	standing, err := e.db.ListWorkConditions(ctx, nil)
	if err != nil {
		return err
	}
	same := func(other store.WorkConditionRow) bool { return other.TaskID == row.TaskID }
	if n := len(slices.DeleteFunc(slices.Clone(standing), func(other store.WorkConditionRow) bool { return !same(other) })); n >= maxDeclaredConditions {
		return fmt.Errorf("%w: %d stand on it already", ErrConditionInvalid, n)
	}
	facts, err := e.describe(ctx, append(standing, row))
	if err != nil {
		return err
	}
	conditions := facts[row.TaskID].Conditions
	asked := &conditions[len(conditions)-1]
	switch {
	case asked.answer() == WorkMet:
		return fmt.Errorf("%w: it would wait for %s", ErrConditionMet, asked.Label)
	case asked.Predicate == WorkPredicateMerged && asked.Known.State == PRClosed:
		return fmt.Errorf("%w: %s was closed without merging", ErrConditionInvalid, asked.Target)
	}
	return e.refuseLoop(ctx, row.TaskID, facts)
}

// refuseLoop refuses what was declared of every item when, with what each
// waits for besides, it holds an item in a loop.
func (e *WorkEngine) refuseLoop(ctx context.Context, taskID string, declared map[string]*WorkFacts) error {
	rows, err := e.db.ListWaitingWorkItems(ctx)
	if err != nil {
		return err
	}
	graph := workGraph{}
	for _, id := range slices.Sorted(maps.Keys(declared)) {
		graph.add(id, declared[id].Card.Key, declared[id].conditions())
	}
	for _, row := range rows {
		item := workOfRow(row)
		graph.add(item.TaskID, item.Key, slices.DeleteFunc(item.Conditions, func(c WorkCondition) bool { return c.ID != 0 }))
	}
	if loop := graph.cycle(taskID); loop != "" {
		return fmt.Errorf("%w: %s", ErrConditionCycle, loop)
	}
	return nil
}

// describe reads what is known of declared conditions, as facts of their
// items that hold nothing else.
func (e *WorkEngine) describe(ctx context.Context, rows []store.WorkConditionRow) (map[string]*WorkFacts, error) {
	r := &workConditionReader{db: e.db, opts: e.opts, now: e.opts.Now(), facts: map[string]*WorkFacts{}, states: map[string]WorkTargetFact{}, tickets: map[string]time.Time{}}
	for _, row := range rows {
		if r.facts[row.TaskID] == nil {
			r.facts[row.TaskID] = &WorkFacts{TaskID: row.TaskID}
			r.ids = append(r.ids, row.TaskID)
		}
		r.addDeclared(row)
	}
	for _, step := range []func(context.Context) error{r.readPRTargets, r.readCardTargets, r.readMerges, r.readTicketTimes, r.know} {
		if err := step(ctx); err != nil {
			return nil, err
		}
	}
	items, err := e.db.ListWorkCards(ctx, r.ids)
	for _, item := range items {
		r.facts[item.ID].Card.Key = firstNonEmpty(strings.TrimSpace(item.RemoteID), item.ID)
	}
	return r.facts, err
}

func (e *WorkEngine) declared(ctx context.Context, rows []store.WorkConditionRow) ([]DeclaredCondition, error) {
	facts, err := e.describe(ctx, rows)
	if err != nil {
		return nil, err
	}
	out := []DeclaredCondition{}
	for _, row := range rows {
		for _, c := range facts[row.TaskID].Conditions {
			if c.ID == row.ID {
				out = append(out, DeclaredCondition{ID: row.ID, TaskID: row.TaskID, Predicate: row.Predicate, Target: row.Target, Label: c.Label,
					Source: row.Source, DeclaredBy: row.DeclaredBy, Reason: row.Reason, CreatedAt: row.CreatedAt})
			}
		}
	}
	return out, nil
}
