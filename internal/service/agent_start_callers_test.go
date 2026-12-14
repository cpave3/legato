package service

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// startMethods are the methods that start an agent.
var startMethods = []string{"SpawnAgent", "SpawnWorkflowAgent", "SpawnEphemeralAgent"}

// unkindedStarts are the callers that name no start kind of their own, by
// "<file>:<function>", with why. Each passes its caller's options on.
var unkindedStarts = map[string]string{
	"internal/service/agent.go:SpawnWorkflowAgent":                        "passes on the options of its caller, the workflow executors",
	"internal/service/agent.go:SpawnEphemeralAgent":                       "passes on the options of its caller, for a task it makes",
	"internal/service/workflow_agent.go:SpawnWorkflowAgent":               "the runner passes on the options of its caller, the workflow executors",
	"internal/service/agent_interrupted_workflow.go:continueWorkflowStep": "passes on the options of a reload or of an interrupted agent's resume",
	"internal/service/agent_restart.go:startReloaded":                     "passes on the options of the reload, which name its start kind",
	"internal/service/review_v1_runner.go:StartReviewer":                  "passes on reviewerSpawnOptions, which name StartReview",
}

// Every start of an agent says what starts it, so none is counted as
// unknown: a production caller names a kind (Start) in the options it
// passes, or is exempt by name with a reason.
func TestEveryAgentStartNamesItsKind(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	found := 0
	used := map[string]bool{}
	for _, dir := range []string{"cmd", "config", "internal"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			name, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			for _, start := range agentStarts(fset, file) {
				found++
				caller := filepath.ToSlash(name) + ":" + start.function
				if start.problem == "" {
					continue
				}
				if unkindedStarts[caller] != "" {
					used[caller] = true
					continue
				}
				t.Errorf("%s:%d: %s %s: name what starts the agent (AgentSpawnOptions.Start, a StartKind), or exempt %q in unkindedStarts with a reason",
					name, start.line, start.function, start.problem, caller)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if found == 0 {
		t.Error("no caller was found: the methods that start agents were renamed, and this test guards nothing")
	}
	for caller := range unkindedStarts {
		if !used[caller] {
			t.Errorf("%s is exempt and need not be: remove it from unkindedStarts", caller)
		}
	}
}

// The guard itself: what it lets through and what it does not.
func TestTheStartKindGuardSeesEveryWayToSkipIt(t *testing.T) {
	t.Parallel()
	for body, ok := range map[string]bool{
		`s.SpawnAgent(ctx, id, 0, 0, AgentSpawnOptions{Start: StartBoard})`:                               true,
		`s.SpawnAgent(ctx, id, 0, 0, service.AgentSpawnOptions{Start: service.StartTUI})`:                 true,
		`opts := AgentSpawnOptions{Start: StartBoard}; s.SpawnAgent(ctx, id, 0, 0, opts)`:                 true,
		`opts := build(); opts.Start = StartMacro; s.SpawnEphemeralAgent(ctx, id, 0, 0, opts)`:            true,
		`opts := AgentSpawnOptions{Start: StartBoard}; go func() { s.SpawnAgent(ctx, id, 0, 0, opts) }()`: true,
		`s.SpawnAgent(ctx, id, 0, 0)`:                                                                                           false,
		`s.SpawnAgent(ctx, id, 0, 0, build())`:                                                                                  false,
		`s.SpawnAgent(ctx, id, 0, 0, AgentSpawnOptions{})`:                                                                      false,
		`s.SpawnAgent(ctx, id, 0, 0, AgentSpawnOptions{Start: ""})`:                                                             false,
		`s.SpawnAgent(ctx, id, 0, 0, AgentSpawnOptions{Start: StartUnknown})`:                                                   false,
		`opts := AgentSpawnOptions{}; s.SpawnWorkflowAgent(ctx, id, opts)`:                                                      false,
		`opts := AgentSpawnOptions{Start: StartBoard}; if x { opts := AgentSpawnOptions{}; s.SpawnAgent(ctx, id, 0, 0, opts) }`: false,
		`other := AgentSpawnOptions{}; other.Start = StartBoard; s.SpawnAgent(ctx, id, 0, 0, opts)`:                             false,
		`s.SpawnAgent(ctx, id, 0, 0, opts); opts.Start = StartBoard`:                                                            false,
		`spawn := s.SpawnAgent; spawn(ctx, id, 0, 0)`:                                                                           false,
	} {
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, "x.go", "package x\nfunc f() { "+body+" }", parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		starts := agentStarts(fset, file)
		if len(starts) != 1 {
			t.Errorf("%s: %d starts found, want 1", body, len(starts))
			continue
		}
		if got := starts[0].problem == ""; got != ok {
			t.Errorf("%s: let through = %v (%s), want %v", body, got, starts[0].problem, ok)
		}
	}
}

// agentStart is one place in a file that starts an agent; problem says why
// it names no kind, "" when it does.
type agentStart struct {
	function, problem string
	line              int
}

func agentStarts(fset *token.FileSet, file *ast.File) []agentStart {
	var out []agentStart
	for _, decl := range file.Decls {
		function := "a package variable"
		if fn, ok := decl.(*ast.FuncDecl); ok {
			function = fn.Name.Name
		}
		called := map[ast.Expr]bool{}
		ast.Inspect(decl, func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok && startsAgent(call.Fun) {
				called[call.Fun] = true
				out = append(out, agentStart{function, kindProblem(decl, call), fset.Position(call.Pos()).Line})
			} else if sel, ok := node.(*ast.SelectorExpr); ok && startsAgent(sel) && !called[sel] {
				out = append(out, agentStart{function, "passes " + sel.Sel.Name + " as a value", fset.Position(sel.Pos()).Line})
			}
			return true
		})
	}
	return out
}

func startsAgent(expr ast.Expr) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	return ok && slices.Contains(startMethods, sel.Sel.Name)
}

// kindProblem is why a start names no kind: its options, the last argument,
// are neither a literal with Start nor a variable given one before the call.
// Of a variable set more than once, the last setting before the call counts.
func kindProblem(decl ast.Decl, call *ast.CallExpr) string {
	if len(call.Args) == 0 {
		return "passes no options"
	}
	last := call.Args[len(call.Args)-1]
	if literal, ok := last.(*ast.CompositeLit); ok {
		return literalProblem(literal)
	}
	ident, ok := last.(*ast.Ident)
	if !ok {
		return fmt.Sprintf("passes options that are no literal or variable (%T)", last)
	}
	problem := "never sets " + ident.Name + ".Start"
	ast.Inspect(decl, func(node ast.Node) bool {
		assign, ok := node.(*ast.AssignStmt)
		if !ok || assign.Pos() >= call.Pos() {
			return true
		}
		for i, left := range assign.Lhs {
			if len(assign.Rhs) != len(assign.Lhs) {
				break
			}
			switch target := left.(type) {
			case *ast.Ident:
				if literal, ok := assign.Rhs[i].(*ast.CompositeLit); ok && target.Name == ident.Name {
					problem = literalProblem(literal)
				}
			case *ast.SelectorExpr:
				if x, ok := target.X.(*ast.Ident); ok && x.Name == ident.Name && target.Sel.Name == "Start" {
					problem = valueProblem(assign.Rhs[i])
				}
			}
		}
		return true
	})
	return problem
}

func literalProblem(literal *ast.CompositeLit) string {
	for _, element := range literal.Elts {
		if pair, ok := element.(*ast.KeyValueExpr); ok {
			if key, ok := pair.Key.(*ast.Ident); ok && key.Name == "Start" {
				return valueProblem(pair.Value)
			}
		}
	}
	return "passes options without Start"
}

func valueProblem(value ast.Expr) string {
	if sel, ok := value.(*ast.SelectorExpr); ok {
		value = sel.Sel
	}
	switch v := value.(type) {
	case *ast.BasicLit:
		return "names its kind as text: use a StartKind constant"
	case *ast.Ident:
		if v.Name == "StartUnknown" {
			return "names StartUnknown"
		}
	}
	return ""
}
