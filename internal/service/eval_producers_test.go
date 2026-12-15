package service

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// evalProducerPatterns are the ways a function produces something the
// operator is shown, each named. A function a pattern finds must check
// IsEval (eval_mark.go) itself, or be exempt in evalExempt with a reason.
// The patterns are named here, not inferred: a new kind of producer is
// added here (LEG-916).
var evalProducerPatterns = []evalProducerPattern{
	{"Attention producer", func(fn *ast.FuncDecl, _ string) bool {
		return fn.Recv != nil && fn.Name.Name == "Snapshot" && returnsAttentionInputs(fn)
	}},
	{"Attention registry", calls("UpsertAttentionItem", "ListAttentionItems")},
	{"work links", calls("ApplyWorkLinks")},
	{"work items", calls("ApplyWorkItems")},
	{"approvals", calls("InsertApproval")},
	{"ntfy", callsNotify},
	{"untied threads", calls("ListUntiedAsks", "ListUntiedWork", "ListUntiedWorkPRs")},
	{"column, chat and Learn triggers", calls("UpsertWorkflowTriggerRequest", "InsertWorkflowTriggerEvent")},
	{"Learn evidence", calls("UpsertLearningEvidence", "InsertExplicitLearning", "CreateLearningReflectionRequest")},
	{"Plans page and its counts", calls("ListPlans")},
	{"MQTT", func(fn *ast.FuncDecl, file string) bool {
		return receiverName(fn) == "MQTTPublisher" && calls("ListAgents", "List", "WorkCounts")(fn, file)
	}},
}

// evalExempt are the producers that need not check IsEval, by
// "<file>:<function>" (a method as Type.Method), with why.
var evalExempt = map[string]string{
	// Attention producers whose items concern no task.
	"internal/service/settings_attention.go:SettingsAttentionAdapter.Snapshot":              "its items are settings, of no task",
	"internal/service/settings_attention.go:SettingsMoveAttentionAdapter.Snapshot":          "its items are settings moved to the database, of no task",
	"internal/service/settings_attention.go:ReevePeerAttentionAdapter.Snapshot":             "its items are the Reeve's peer settings, of no task",
	"internal/service/usage_attention.go:UsageAttentionAdapter.Snapshot":                    "its items are subscription usage profiles, of no task",
	"internal/service/restart_attention.go:RestartAttentionAdapter.Snapshot":                "its item is Legato's own restart, of no task",
	"internal/service/codeeval_attention.go:CodeEvalAttentionAdapter.Snapshot":              "its items are CodeEval's install on this machine, of no task",
	"internal/service/update_attention.go:UpdateAttentionAdapter.Snapshot":                  "its items are Legato's updates, of no task",
	"internal/service/knowledge_sync_attention.go:KnowledgeSyncAttentionAdapter.Snapshot":   "its one item is Obsidian Sync of the operator's vault, which Legato runs on this machine, of no task; a trial's knowledge root is never synced",
	"internal/service/attention_devices.go:DeviceAttentionAdapter.Snapshot":                 "its items are enrolled devices, of no task",
	"internal/service/attention_burnlite_access.go:BurnliteAccessAttentionAdapter.Snapshot": "its item is the Burnlite connection, of no task",
	"internal/service/handoff_attention.go:HandoffAttentionAdapter.Snapshot":                "its items are handoffs of the operator's cards to workers; an eval task is on no board and is never handed off",
	// Attention producers whose sources hold no store: every item names its
	// task, which the registry checks (AttentionService.Reconcile).
	"internal/service/attention_review.go:ReviewAttentionAdapter.Snapshot": "each item names the review tour's task (TaskID), which AttentionService.Reconcile checks with IsEval",
	"internal/service/case_attention.go:caseAttentionAdapter.Snapshot":     "Argus cases are on pull requests of the operator's cards; each item names its task (TaskID), which AttentionService.Reconcile checks with IsEval",
	// The registry's own write, behind its checks.
	"internal/service/attention.go:AttentionService.upsert": "only Upsert and Reconcile call it, each after IsEval",
	// ntfy senders reached only through a checked producer, or of no task.
	"internal/service/approval_notify.go:ApprovalNotifications":    "ApprovalService.Submit, its one caller, never calls it for an eval task's approval (IsEval)",
	"internal/service/usage_attention.go:NotifyUsageProfileSwitch": "tells of subscription usage profiles, of no task",
	"internal/service/handoff_attention.go:notifyLink":             "sends what its callers give it: AttentionTeller.send, whose items AttentionService.List gives without eval tasks' (IsEval), and the handoff notices, of the operator's cards",
	"cmd/legato/device_contract.go:runDeviceContract":              "tells that devices were reset at the host, of no task",
	// Messages to the Reeve's own session, not to the operator.
	"internal/service/reeve_changes.go:changeSetResolver.Resolve":       "tells the Reeve's session of a change set it proposed (opts.Notify), not the operator",
	"internal/service/reeve_changes.go:ChangeSetService.run":            "tells the Reeve's session of a change set it proposed (opts.Notify), not the operator",
	"internal/service/reeve_changes.go:ChangeSetService.ReportRestarts": "tells the Reeve's session of a change set it proposed (opts.Notify), not the operator",
	// Work items written for one card the operator chose.
	"internal/service/work_park.go:WorkEngine.park": "logs a park of a card the operator chose from the work items, which leave out eval tasks (workCompute.run)",
	// A schedule's missed time names no task.
	"internal/service/workflow_schedule.go:WorkflowTriggerCoordinator.recordMissed": "records a due time Legato missed, of no task: it starts nothing",
	// MQTT's counts of what is filtered upstream.
	"internal/service/mqtt.go:MQTTPublisher.countWork": "counts the work items' lanes, which leave out eval tasks (workCompute.run)",
	// Plans read by task, not listed for the operator.
	"internal/service/artifact.go:ArtifactService.TaskArtifacts": "the artifacts of the one task asked for by ID; it lists nothing across tasks",
}

func TestEveryProducerChecksIsEvalOrIsExempt(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	found := map[string]int{}
	used := map[string]bool{}
	checkers := map[string]bool{}
	var helpers []string
	for _, dir := range []string{"cmd", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			name, _ := filepath.Rel(root, path)
			name = filepath.ToSlash(name)
			if entry.IsDir() {
				if name == "internal/engine/store" {
					return filepath.SkipDir // the store defines the calls; it decides nothing shown
				}
				return nil
			}
			if filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				key := name + ":" + funcName(fn)
				if strings.HasPrefix(fn.Name.Name, "dropEval") {
					helpers = append(helpers, key)
					checkers[key] = checksIsEval(fn, false)
				}
				for _, pattern := range evalProducerPatterns {
					if !pattern.finds(fn, name) {
						continue
					}
					found[pattern.name]++
					checked := checksIsEval(fn, true)
					reason, exempt := evalExempt[key]
					switch {
					case exempt && checked:
						t.Errorf("%s (%s) checks IsEval and is exempt too: remove it from evalExempt", key, pattern.name)
					case exempt:
						used[key] = true
						if strings.TrimSpace(reason) == "" {
							t.Errorf("%s is exempt with no reason", key)
						}
					case !checked:
						t.Errorf("%s is a producer (%s) that never checks IsEval: leave out eval tasks (IsEval, IsEvalRun, EvalMarks.IsEval) or exempt %q in evalExempt with a reason", key, pattern.name, key)
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, pattern := range evalProducerPatterns {
		if found[pattern.name] == 0 {
			t.Errorf("no %s was found: what the pattern looks for was renamed, and this test guards nothing of it", pattern.name)
		}
	}
	for key := range evalExempt {
		if !used[key] {
			t.Errorf("%s is exempt and is no producer any more: remove it from evalExempt", key)
		}
	}
	for _, key := range helpers {
		if !checkers[key] {
			t.Errorf("%s is named as a check of IsEval and never calls it", key)
		}
	}
}

// The guard itself: what counts as a check, and what each pattern finds.
func TestTheEvalGuardSeesItsPatterns(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]struct{ finds, checked bool }{
		`func (a *A) Snapshot(ctx context.Context) ([]AttentionInput, error) { return nil, nil }`:                            {true, false},
		`func (a *A) Snapshot(ctx context.Context) ([]AttentionInput, error) { if IsEval(ctx, db, id) {}; return nil, nil }`: {true, true},
		`func (a *A) Snapshot(ctx context.Context) ([]AttentionInput, error) { marks.IsEvalRun(id); return nil, nil }`:       {true, true},
		`func (a *A) Snapshot(ctx context.Context) ([]AttentionInput, error) { return dropEvalInputs(ctx, db, nil, nil) }`:   {true, true},
		`func (a *A) Snapshot(ctx context.Context) ([]AttentionInput, error) { f := IsEval; _ = f; return nil, nil }`:        {true, false},
		`func (a *A) Snapshot(ctx context.Context) ([]Other, error) { return nil, nil }`:                                     {false, false},
		`func f() { s.db.ListPlans(ctx) }`:                     {true, false},
		`func f() { notifier.Notify("t", "m") }`:               {true, false},
		`func f() { signal.Notify(ch, os.Interrupt) }`:         {false, false},
		`func f() { go func() { s.ApplyWorkLinks(ctx) }() }`:   {true, false},
		`func f() { s.ApplyWorkItems(ctx); marks.IsEval(id) }`: {true, true},
	} {
		file, err := parser.ParseFile(token.NewFileSet(), "x.go", "package x\n"+source, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		fn := file.Decls[0].(*ast.FuncDecl)
		finds := slices.ContainsFunc(evalProducerPatterns, func(p evalProducerPattern) bool { return p.finds(fn, "x.go") })
		if finds != want.finds || (finds && checksIsEval(fn, true) != want.checked) {
			t.Errorf("%s: finds %v checked %v, want %v %v", source, finds, checksIsEval(fn, true), want.finds, want.checked)
		}
	}
}

type evalProducerPattern struct {
	name  string
	finds func(fn *ast.FuncDecl, file string) bool
}

// calls finds a function that calls a method or function of one of names.
func calls(names ...string) func(*ast.FuncDecl, string) bool {
	return func(fn *ast.FuncDecl, _ string) bool {
		found := false
		ast.Inspect(fn.Body, func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok && slices.Contains(names, calledName(call)) {
				found = true
			}
			return !found
		})
		return found
	}
}

// callsNotify finds a function that sends a notification: Notify or
// NotifyLink of anything but the signal package.
func callsNotify(fn *ast.FuncDecl, _ string) bool {
	found := false
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || (sel.Sel.Name != "Notify" && sel.Sel.Name != "NotifyLink") {
			return true
		}
		if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "signal" {
			return true
		}
		found = true
		return false
	})
	return found
}

// checksIsEval says a function calls IsEval in one of its forms (IsEval,
// IsEvalRun, EvalMarks.IsEval…), or, when helpers, a dropEval helper (which
// the test holds to calling it).
func checksIsEval(fn *ast.FuncDecl, helpers bool) bool {
	found := false
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		if call, ok := node.(*ast.CallExpr); ok {
			name := calledName(call)
			if strings.HasPrefix(name, "IsEval") || (helpers && strings.HasPrefix(name, "dropEval")) {
				found = true
			}
		}
		return !found
	})
	return found
}

func calledName(call *ast.CallExpr) string {
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		return fun.Name
	case *ast.SelectorExpr:
		return fun.Sel.Name
	}
	return ""
}

func returnsAttentionInputs(fn *ast.FuncDecl) bool {
	if fn.Type.Results == nil {
		return false
	}
	for _, result := range fn.Type.Results.List {
		if array, ok := result.Type.(*ast.ArrayType); ok {
			if ident, ok := array.Elt.(*ast.Ident); ok && ident.Name == "AttentionInput" {
				return true
			}
			if sel, ok := array.Elt.(*ast.SelectorExpr); ok && sel.Sel.Name == "AttentionInput" {
				return true
			}
		}
	}
	return false
}

func receiverName(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return ""
	}
	expr := fn.Recv.List[0].Type
	if star, ok := expr.(*ast.StarExpr); ok {
		expr = star.X
	}
	if ident, ok := expr.(*ast.Ident); ok {
		return ident.Name
	}
	return ""
}

func funcName(fn *ast.FuncDecl) string {
	if recv := receiverName(fn); recv != "" {
		return recv + "." + fn.Name.Name
	}
	return fn.Name.Name
}
