package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// The managed_hook_warning signal (LEG-701; docs/ai/managed-hooks.md
// § Warnings): Attention tells the operator when a managed hook's gate gave
// up, a hook keeps failing, something a hook needs was missing at launch, or a
// held stop never got the runner's answer. It never says the work passed.

// AttentionSignalManagedHookWarning is a managed hook that could not do its
// job for an agent.
const AttentionSignalManagedHookWarning = "managed_hook_warning"

// ManagedHookAttentionProducer names the producer.
const ManagedHookAttentionProducer = "managed_hooks"

// ManagedHookAttentionEvents reconcile the producer: a run recorded, and an
// agent started (its launch records) or gone.
var ManagedHookAttentionEvents = []events.EventType{events.EventManagedHookRunsRecorded, events.EventAgentStarted, events.EventAgentDied, events.EventAgentCompleted}

// managedHookWarningWindow is how long a warning stays unless dismissed.
const managedHookWarningWindow = 7 * 24 * time.Hour

// managedHookFailuresToWarn is how many failed or timed-out runs of one
// hook in one execution raise a warning.
const managedHookFailuresToWarn = 3

// ManagedHookWarningKind is one kind of warning: it reads its source and
// gives its items. Later phases add kinds (never-ran, disableAllHooks) to
// managedHookWarningKinds.
type ManagedHookWarningKind struct {
	Name    string
	Collect func(ctx context.Context, db *store.Store, since time.Time) ([]AttentionInput, error)
}

var managedHookWarningKinds = []ManagedHookWarningKind{
	{Name: "gave-up", Collect: gaveUpWarnings},
	{Name: "failing", Collect: failingWarnings},
	{Name: "unreported", Collect: unreportedWarnings},
	{Name: "missing-resource", Collect: missingResourceWarnings},
	{Name: "missing-dependency", Collect: missingDependencyWarnings},
}

// ManagedHookAttentionAdapter is the managed_hooks producer.
type ManagedHookAttentionAdapter struct {
	db    *store.Store
	hooks HookSource
	now   func() time.Time
}

func NewManagedHookAttentionAdapter(db *store.Store) *ManagedHookAttentionAdapter {
	return &ManagedHookAttentionAdapter{db: db, now: time.Now}
}

// SetHooks gives the adapter the managed hooks as agents started now would
// get them, so a launch warning goes once what was missing is there.
func (a *ManagedHookAttentionAdapter) SetHooks(hooks HookSource) { a.hooks = hooks }

func (a *ManagedHookAttentionAdapter) Producer() string { return ManagedHookAttentionProducer }

func (a *ManagedHookAttentionAdapter) Snapshot(ctx context.Context) ([]AttentionInput, error) {
	since := a.now().Add(-managedHookWarningWindow)
	stillOff := a.launchWarningsStand(ctx)
	var items []AttentionInput
	for _, kind := range managedHookWarningKinds {
		got, err := kind.Collect(ctx, a.db, since)
		if err != nil {
			return nil, fmt.Errorf("managed hook warnings (%s): %w", kind.Name, err)
		}
		for _, item := range got {
			stands, err := stillOff(item)
			if err != nil {
				return nil, err
			}
			if stands {
				items = append(items, item)
			}
		}
	}
	// An eval task's items are never listed (IsEval).
	return dropEvalInputs(ctx, a.db, items, keyExecution("managed-hook:"))
}

// launchRevision is the revision of a warning about an agent's launch.
const launchRevision = "launch"

// launchKey is the source key of a warning about a hook at an agent's
// launch; splitLaunchKey reads it.
func launchKey(executionID, kind, hook string) string {
	return "managed-hook:" + executionID + ":" + kind + ":" + hook
}

func splitLaunchKey(key string) (executionID, kind, hook string) {
	parts := strings.SplitN(key, ":", 4)
	if len(parts) != 4 {
		return "", "", ""
	}
	return parts[1], parts[2], parts[3]
}

// launchWarningsStand says which warnings still stand: every one but a
// launch warning (LEG-733) whose agent has ended, or whose hook would not
// be off for the same reason, and only for something missing, for an agent
// of the same tool started now. The hooks are asked once per tool.
func (a *ManagedHookAttentionAdapter) launchWarningsStand(ctx context.Context) func(AttentionInput) (bool, error) {
	byTool := map[string]map[string][]ManagedHookOff{}
	missingFor := func(tool string) (map[string][]ManagedHookOff, error) {
		if missing, ok := byTool[tool]; ok {
			return missing, nil
		}
		set, err := a.hooks.ManagedHooks(ctx, CapabilityRequest{AgentKind: tool, ToolTakesHooks: true})
		if err != nil {
			return nil, fmt.Errorf("managed hook warnings: %w", err)
		}
		missing := map[string][]ManagedHookOff{}
		for _, d := range set.Hooks {
			if !slices.ContainsFunc(d.Off, func(off ManagedHookOff) bool { return !strings.HasPrefix(string(off), "off:missing-") }) {
				missing[d.Hook.Name] = d.Off
			}
		}
		byTool[tool] = missing
		return missing, nil
	}
	return func(item AttentionInput) (bool, error) {
		if item.SourceRevision != launchRevision {
			return true, nil
		}
		executionID, kind, hook := splitLaunchKey(item.SourceKey)
		execution, err := a.db.GetExecution(ctx, executionID)
		if errors.Is(err, store.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if execution.Status != store.ExecutionRunning || a.hooks == nil {
			return execution.Status == store.ExecutionRunning, nil
		}
		missing, err := missingFor(execution.AgentKind)
		return slices.Contains(missing[hook], ManagedHookOff("off:"+kind)), err
	}
}

// managedHookItem is an item on the agent's task, with the parts every kind
// shares; revision is the turn it is about, so dismissing one turn's item
// does not hide the next.
func managedHookItem(key, revision, taskID, title, reason, detail string) AttentionInput {
	return AttentionInput{
		SignalKind: AttentionSignalManagedHookWarning, SourceKey: key, SourceRevision: revision,
		TaskID: taskID, Category: "agent", Urgency: "normal",
		Title: title, Reason: reason, Detail: detail,
		Navigation: AttentionNavigation{Kind: "task", Target: taskID},
		Actions:    []AttentionAction{{ID: "open", Label: "Open agent", Kind: "navigate"}},
	}
}

func taskLabel(taskID, title string) string {
	if title != "" {
		return title
	}
	return taskID
}

// latestByExecution keeps, of runs oldest first, the newest of each key.
func latestByKey(runs []store.ManagedHookRunOf, key func(store.ManagedHookRunOf) string) ([]string, map[string]store.ManagedHookRunOf) {
	latest := map[string]store.ManagedHookRunOf{}
	var order []string
	for _, run := range runs {
		k := key(run)
		if _, seen := latest[k]; !seen {
			order = append(order, k)
		}
		latest[k] = run
	}
	return order, latest
}

// hooksOfTurn are the hooks of an execution's runs in a turn, sorted.
func hooksOfTurn(runs []store.ManagedHookRunOf, executionID string, turn int) []string {
	var names []string
	for _, run := range runs {
		if run.ExecutionID == executionID && run.Turn == turn && run.Hook != "" && !slices.Contains(names, run.Hook) {
			names = append(names, run.Hook)
		}
	}
	slices.Sort(names)
	return names
}

// gaveUpWarnings: a capped run, the gate's last block in that turn named.
func gaveUpWarnings(ctx context.Context, db *store.Store, since time.Time) ([]AttentionInput, error) {
	runs, err := db.RecentManagedHookRuns(ctx, since, []string{"capped", "block"})
	if err != nil {
		return nil, err
	}
	var capped []store.ManagedHookRunOf
	for _, run := range runs {
		if run.Outcome == "capped" {
			capped = append(capped, run)
		}
	}
	order, latest := latestByKey(capped, func(r store.ManagedHookRunOf) string { return r.ExecutionID })
	items := make([]AttentionInput, 0, len(order))
	for _, executionID := range order {
		run := latest[executionID]
		hooks := strings.Join(hooksOfTurn(capped, executionID, run.Turn), ", ")
		detail := ""
		for _, earlier := range runs {
			if earlier.ExecutionID == executionID && earlier.Turn == run.Turn && earlier.Outcome == "block" && earlier.Feedback != "" {
				detail = earlier.Feedback
			}
		}
		items = append(items, managedHookItem("managed-hook:"+executionID+":gave-up", fmt.Sprintf("turn:%d", run.Turn), run.TaskID,
			hooks+" gave up on "+taskLabel(run.TaskID, run.TaskTitle),
			"It blocked the agent's stop as many times as Legato allows (3 in a turn, 20 in a session), then let it stop without its check. Look at the work it could not get past the gate.",
			detail))
	}
	return items, nil
}

// failingWarnings: three failed or timed-out runs of one hook in one
// execution.
func failingWarnings(ctx context.Context, db *store.Store, since time.Time) ([]AttentionInput, error) {
	runs, err := db.RecentManagedHookRuns(ctx, since, []string{"failed", "timeout"})
	if err != nil {
		return nil, err
	}
	count := map[string]int{}
	for _, run := range runs {
		count[run.ExecutionID+"\x00"+run.Hook]++
	}
	order, latest := latestByKey(runs, func(r store.ManagedHookRunOf) string { return r.ExecutionID + "\x00" + r.Hook })
	var items []AttentionInput
	for _, key := range order {
		if count[key] < managedHookFailuresToWarn {
			continue
		}
		run := latest[key]
		items = append(items, managedHookItem("managed-hook:"+run.ExecutionID+":failing:"+run.Hook, fmt.Sprintf("turn:%d", run.Turn), run.TaskID,
			run.Hook+" keeps failing on "+taskLabel(run.TaskID, run.TaskTitle),
			fmt.Sprintf("%d of its runs failed or ran out of time in this agent's session, and each let the agent go on unchecked. Fix the hook, or turn it off in Settings › Managed hooks.", count[key]),
			run.Feedback))
	}
	return items, nil
}

// unreportedWarnings: a held stop the runner never answered (the
// backstop's run).
func unreportedWarnings(ctx context.Context, db *store.Store, since time.Time) ([]AttentionInput, error) {
	runs, err := db.RecentManagedHookRuns(ctx, since, []string{"unreported"})
	if err != nil {
		return nil, err
	}
	order, latest := latestByKey(runs, func(r store.ManagedHookRunOf) string { return r.ExecutionID })
	items := make([]AttentionInput, 0, len(order))
	for _, executionID := range order {
		run := latest[executionID]
		hooks := strings.Join(hooksOfTurn(runs, executionID, run.Turn), ", ")
		// Each unanswered stop is new: the turn alone may not have moved,
		// since a turn reset sends no report.
		revision := fmt.Sprintf("turn:%d", run.Turn)
		if run.StopID != "" {
			revision = "stop:" + run.StopID
		}
		items = append(items, managedHookItem("managed-hook:"+executionID+":unreported", revision, run.TaskID,
			hooks+" never answered on "+taskLabel(run.TaskID, run.TaskTitle),
			"The agent's stop waited for its managed hooks past their time limit, so Legato let it stop without their check. The hooks may have crashed, or been unable to reach Legato.",
			""))
	}
	return items, nil
}

// missingResourceWarnings: a hook off at launch only for a missing
// resource.
func missingResourceWarnings(ctx context.Context, db *store.Store, since time.Time) ([]AttentionInput, error) {
	offs, err := db.RecentManagedHookOffs(ctx, since, string(OffMissingResource))
	if err != nil {
		return nil, err
	}
	items := make([]AttentionInput, 0, len(offs))
	for _, off := range offs {
		items = append(items, managedHookItem(launchKey(off.ExecutionID, "missing-resource", off.Name), launchRevision, off.TaskID,
			off.Name+" is off for "+taskLabel(off.TaskID, off.TaskTitle),
			"The agent started without it: a resource its HOOK.yaml names is not defined, or its path does not exist. The task's notes name it. Define it in Settings › Resources for the agents started next.",
			""))
	}
	return items, nil
}

// missingDependencyWarnings: a hook off at launch only for something its
// HOOK.yaml requires being missing, with or without a missing resource.
func missingDependencyWarnings(ctx context.Context, db *store.Store, since time.Time) ([]AttentionInput, error) {
	offs, err := db.RecentManagedHookOffs(ctx, since, string(OffMissingDependency))
	if err != nil {
		return nil, err
	}
	both, err := db.RecentManagedHookOffs(ctx, since, string(OffMissingResource), string(OffMissingDependency))
	if err != nil {
		return nil, err
	}
	items := make([]AttentionInput, 0, len(offs)+len(both))
	for _, off := range append(offs, both...) {
		items = append(items, managedHookItem(launchKey(off.ExecutionID, "missing-dependency", off.Name), launchRevision, off.TaskID,
			off.Name+" is off for "+taskLabel(off.TaskID, off.TaskTitle),
			"The agent started without it: a path or command its HOOK.yaml requires is missing. The task's notes name it, and Settings › Managed hooks shows what each hook needs. Put it in place for the agents started next.",
			""))
	}
	return items, nil
}
