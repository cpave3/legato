package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/engine/store"
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
)

// evalServiceFor is the eval service of this Legato: the evals folders
// beside its workflows folders (repositories' included), checked against
// its workflows and the built-ins. db may be nil, when the repositories
// added in the web UI are not known.
func evalServiceFor(cfg *config.Config, db *store.Store) *service.EvalService {
	repositories := workflowRepositoriesFor(cfg, db)
	return service.NewEvalService(service.EvalServiceOptions{
		WorkflowFolders: func(context.Context) []workflowengine.Folder { return workflowFolders(repositories()) },
		Workflows: func(context.Context) []*workflowengine.Definition {
			return workflowengine.WithBuiltIns(workflowengine.DiscoverFolders(workflowFolders(repositories())), service.BuiltInWorkflows()...).Definitions
		},
		// A skill_check's digest holds its script's content hash (LEG-929).
		SkillScriptHash: service.SkillScriptHash(skillsDir(cfg)),
		Checks: []workflowengine.EvalCheck{
			service.VariantCheck(service.VariantCheckOptions{Config: evalVariantConfig(cfg, db), Tools: evalAgentTools}),
			service.JudgeCheck(service.JudgeCheckOptions{Adapters: bareAdapters}),
			service.MeterCeilingCheck(evalVariantConfig(cfg, db)),
		},
	})
}

// evalScorecardsFor reads eval scorecards against the evals as loaded on
// each call (LEG-914).
func evalScorecardsFor(cfg *config.Config, db *store.Store) *service.EvalScorecards {
	return service.NewEvalScorecards(db, service.EvalScorecardOptions{Evals: evalServiceFor(cfg, db).List})
}

// evalJudges are the agent tools that can judge a model scorer, with their
// blindness, for the web UI's judge picker: read from bare adapters, as the
// judge check reads them.
func evalJudges() []service.JudgeTool { return service.JudgeTools(bareAdapters()) }

// evalAgentTools are the agent tools an eval variant may name: those
// Legato can start, read from bare adapters so no mod is installed.
func evalAgentTools() []string { return slices.Sorted(maps.Keys(bareAdapters())) }

// evalVariantConfig is the configuration variants are checked against:
// the effective one (settings kept in the database over config.yaml) when
// the database is open, else config.yaml's.
func evalVariantConfig(cfg *config.Config, db *store.Store) func() (*config.Config, error) {
	if db == nil {
		return func() (*config.Config, error) { return cfg, nil }
	}
	return func() (*config.Config, error) { return settingsFor(db).Effective(context.Background()) }
}

// evalCommandService is the eval service a command reads: with the
// database when it opens, so repositories added in the web UI count, and
// without it otherwise (as in a sandbox).
func evalCommandService(command string, jsonMode bool) (*service.EvalService, func(), int) {
	svc, _, done, code := evalCommandServiceAndStore(command, jsonMode)
	return svc, done, code
}

// evalCommandServiceAndStore is evalCommandService with the database it
// opened, nil when it did not.
func evalCommandServiceAndStore(command string, jsonMode bool) (*service.EvalService, *store.Store, func(), int) {
	cfg, err := config.Load()
	if err != nil {
		return nil, nil, nil, renderCommandError(command, &commandError{Code: "config_invalid", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
	}
	var db *store.Store
	if !sandboxed() {
		db, _ = openStore(cfg)
	}
	closeDB := func() {
		if db != nil {
			db.Close()
		}
	}
	return evalServiceFor(cfg, db), db, closeDB, exitOK
}

func runEvalListContract(args []string) int {
	const command = "eval.list"
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("eval", "list"))
	jsonMode := parsed.Present["json"]
	if parseErr != nil {
		return renderCommandError(command, parseErr, jsonMode)
	}
	if len(parsed.Positionals) != 0 {
		return renderCommandError(command, usageError("unexpected_argument", "eval list accepts no arguments"), jsonMode)
	}
	svc, done, code := evalCommandService(command, jsonMode)
	if svc == nil {
		return code
	}
	defer done()
	loaded := cli.EvalsTagged(svc.List(context.Background()), parsed.Values["tag"])
	summaries := make([]service.EvalSummary, 0, len(loaded))
	for _, l := range loaded {
		summaries = append(summaries, service.SummarizeEval(l))
	}
	return writeCommandSuccess(command, map[string]any{"evals": summaries}, cli.EvalListText(loaded), jsonMode)
}

func runEvalShowContract(args []string) int {
	const command = "eval.show"
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("eval", "show"))
	jsonMode := parsed.Present["json"]
	if parseErr != nil {
		return renderCommandError(command, parseErr, jsonMode)
	}
	if len(parsed.Positionals) != 1 {
		return renderCommandError(command, usageError("usage", "usage: legato eval show <name>"), jsonMode)
	}
	svc, db, done, code := evalCommandServiceAndStore(command, jsonMode)
	if svc == nil {
		return code
	}
	defer done()
	ctx := context.Background()
	loaded, err := svc.Get(ctx, parsed.Positionals[0])
	if err != nil {
		return renderCommandError(command, &commandError{Code: "eval_not_found", Message: err.Error(), Exit: exitNotFound}, jsonMode)
	}
	// Its trials, the newest first (LEG-919); the database is not open
	// inside a sandbox.
	var trials []store.EvalTrial
	var use service.EvalBudgetUse
	readable := db != nil
	if readable {
		if trials, err = service.ListEvalTrials(ctx, db, loaded.Name, evalShowTrials); err != nil {
			return renderCommandError(command, &commandError{Code: "database_unavailable", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
		}
		// What it spent of its budget (LEG-920).
		if use, err = service.NewEvalBudgets(db, service.EvalBudgetOptions{}).Use(ctx, loaded.Name); err != nil {
			return renderCommandError(command, &commandError{Code: "database_unavailable", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
		}
	}
	note := service.EvalShadowStartNote(loaded.Eval)
	data := evalJSON(loaded)
	if trials == nil {
		trials = []store.EvalTrial{}
	}
	budgetText := ""
	if readable {
		data["trials"] = trials
		data["budget_use"] = use
		if loaded.Eval != nil {
			budgetText = cli.EvalBudgetText(loaded.Eval.Budget, use)
		}
	}
	if note != "" {
		data["shadow_start"] = note
	}
	return writeCommandSuccess(command, data, cli.EvalShowText(loaded)+budgetText+cli.EvalTrialsText(trials, readable, note), jsonMode)
}

// evalShowTrials is how many trials legato eval show lists.
const evalShowTrials = 20

// evalJSON is an eval as --json gives it: its summary, definition,
// diagnostics and digests, as GET /api/evals/{name}.
func evalJSON(loaded workflowengine.LoadedEval) map[string]any {
	return map[string]any{"eval": service.SummarizeEval(loaded), "definition": loaded.Eval, "diagnostics": loaded.Diagnostics, "scorer_digests": loaded.ScorerDigests}
}

func runEvalValidateContract(args []string) int {
	const command = "eval.validate"
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("eval", "validate"))
	jsonMode := parsed.Present["json"]
	if parseErr != nil {
		return renderCommandError(command, parseErr, jsonMode)
	}
	if len(parsed.Positionals) > 1 {
		return renderCommandError(command, usageError("usage", "usage: legato eval validate [name-or-file]"), jsonMode)
	}
	svc, done, code := evalCommandService(command, jsonMode)
	if svc == nil {
		return code
	}
	defer done()
	ctx := context.Background()
	var loaded []workflowengine.LoadedEval
	switch {
	case len(parsed.Positionals) == 0:
		loaded = svc.List(ctx)
	default:
		target := parsed.Positionals[0]
		if stat, err := os.Stat(target); err == nil && stat.Mode().IsRegular() {
			loaded = []workflowengine.LoadedEval{svc.CheckFile(ctx, target)}
		} else {
			one, err := svc.Get(ctx, target)
			if err != nil {
				return renderCommandError(command, &commandError{Code: "eval_not_found", Message: err.Error(), Exit: exitNotFound}, jsonMode)
			}
			loaded = []workflowengine.LoadedEval{one}
		}
	}
	summaries := make([]service.EvalSummary, 0, len(loaded))
	invalid := 0
	for _, l := range loaded {
		summaries = append(summaries, service.SummarizeEval(l))
		if !l.Valid {
			invalid++
		}
	}
	if invalid > 0 {
		if !jsonMode {
			os.Stderr.WriteString(cli.EvalValidateText(loaded))
		}
		return renderCommandError(command, &commandError{Code: "eval_invalid", Message: fmt.Sprintf("%d of %d evals do not load", invalid, len(loaded)), Exit: exitUsage, Details: map[string]any{"evals": summaries}}, jsonMode)
	}
	return writeCommandSuccess(command, map[string]any{"evals": summaries}, cli.EvalValidateText(loaded), jsonMode)
}

// runEvalImportToolCallsContract is `legato eval import-tool-calls`: the
// one-off backfill of agents' tool calls from their transcripts (LEG-907),
// so past runs can be trace-scored. It reads the transcripts and writes
// only the executions they fill.
func runEvalImportToolCallsContract(args []string) int {
	const command = "eval.import-tool-calls"
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("eval", "import-tool-calls"))
	jsonMode := parsed.Present["json"]
	if parseErr != nil {
		return renderCommandError(command, parseErr, jsonMode)
	}
	if len(parsed.Positionals) != 0 {
		return renderCommandError(command, usageError("unexpected_argument", "eval import-tool-calls accepts no arguments"), jsonMode)
	}
	if sandboxed() {
		return renderCommandError(command, &commandError{Code: "host_only", Message: "eval import-tool-calls runs on the host: the sandbox cannot reach the database or the transcripts", Exit: exitEnvironment}, jsonMode)
	}
	cfg, err := config.Load()
	if err != nil {
		return renderCommandError(command, &commandError{Code: "config_invalid", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
	}
	db, err := openStore(cfg)
	if err != nil {
		return renderCommandError(command, &commandError{Code: "database_unavailable", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
	}
	defer db.Close()
	home, _ := os.UserHomeDir()
	report, err := service.ImportTranscriptToolCalls(context.Background(), service.ToolCallImportOptions{
		Store: db, Adapters: bareAdapters(), Roots: transcriptRoots(cfg, home),
	})
	if err != nil {
		return renderCommandError(command, &commandError{Code: "import_failed", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
	}
	return writeCommandSuccess(command, report, cli.ToolCallImportText(report), jsonMode)
}

func runEvalTraceContract(args []string) int {
	const command = "eval.trace"
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("eval", "trace"))
	jsonMode := parsed.Present["json"]
	if parseErr != nil {
		return renderCommandError(command, parseErr, jsonMode)
	}
	if len(parsed.Positionals) != 1 {
		return renderCommandError(command, usageError("usage", "usage: legato eval trace <run>"), jsonMode)
	}
	cfg, err := config.Load()
	if err != nil {
		return renderCommandError(command, &commandError{Code: "config_invalid", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
	}
	db, err := openStore(cfg)
	if err != nil {
		return renderCommandError(command, &commandError{Code: "database_failed", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
	}
	defer db.Close()
	trace, err := service.NewTraceReader(db).Trace(context.Background(), parsed.Positionals[0])
	if errors.Is(err, service.ErrTraceRunNotFound) {
		return renderCommandError(command, &commandError{Code: "run_not_found", Message: err.Error(), Exit: exitNotFound}, jsonMode)
	}
	if err != nil {
		return renderCommandError(command, &commandError{Code: "trace_failed", Message: err.Error(), Exit: exitInternal}, jsonMode)
	}
	return writeCommandSuccess(command, trace, cli.EvalTraceText(trace), jsonMode)
}

// runEvalScoreContract is `legato eval score <eval>`: a live eval's
// scorers over the runs of its subject that ended in a window of local
// time (LEG-913). It prints what it will write, then scores; a scored row
// of the same digest is never replaced, so a second call changes nothing.
func runEvalScoreContract(args []string) int {
	const command = "eval.score"
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("eval", "score"))
	jsonMode := parsed.Present["json"]
	if parseErr != nil {
		return renderCommandError(command, parseErr, jsonMode)
	}
	if len(parsed.Positionals) != 1 {
		return renderCommandError(command, usageError("usage", "usage: legato eval score <eval> [--since <time>] [--until <time>] [--scorer <name>] [--retry-errors] [--over-budget]"), jsonMode)
	}
	if sandboxed() {
		return renderCommandError(command, &commandError{Code: "host_only", Message: "eval score runs on the host: the sandbox cannot reach the database", Exit: exitEnvironment}, jsonMode)
	}
	cfg, err := config.Load()
	if err != nil {
		return renderCommandError(command, &commandError{Code: "config_invalid", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
	}
	db, err := openStore(cfg)
	if err != nil {
		return renderCommandError(command, &commandError{Code: "database_unavailable", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
	}
	defer db.Close()
	req := service.EvalRescoreRequest{Eval: parsed.Positionals[0], Since: parsed.Values["since"], Until: parsed.Values["until"],
		Scorer: parsed.Values["scorer"], RetryErrors: parsed.Present["retry-errors"], OverBudget: parsed.Present["over-budget"]}
	scoring := evalRescorerFor(cfg, db, nil)
	ctx := context.Background()
	plan, err := scoring.PreviewRescore(ctx, req)
	if err != nil {
		return renderEvalRescoreError(command, err, jsonMode)
	}
	if !jsonMode {
		fmt.Print(cli.EvalRescorePlanText(plan))
	}
	result, err := scoring.Rescore(ctx, req)
	if err != nil {
		return renderEvalRescoreError(command, err, jsonMode)
	}
	return writeCommandSuccess(command, result, cli.EvalRescoreText(result), jsonMode)
}

func renderEvalRescoreError(command string, err error, jsonMode bool) int {
	switch {
	case errors.Is(err, service.ErrEvalNotFound):
		return renderCommandError(command, &commandError{Code: "eval_not_found", Message: err.Error(), Exit: exitNotFound}, jsonMode)
	case errors.Is(err, service.ErrEvalRescoreRequest):
		return renderCommandError(command, usageError("invalid_request", err.Error()), jsonMode)
	}
	return renderCommandError(command, &commandError{Code: "score_failed", Message: err.Error(), Exit: exitInternal}, jsonMode)
}

// runEvalRunContract is `legato eval run <eval>` and `legato eval run --tag
// <tag>`: every case × variant × repeat of a pure eval (or of each pure
// eval with the tag) as a pending cell, interleaved by repeat (LEG-927).
// The Legato that serves the broker starts them, one per eval and
// evals.max_concurrent in all, within EvalShadowStartEvery.
func runEvalRunContract(args []string) int {
	const command = "eval.run"
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("eval", "run"))
	jsonMode := parsed.Present["json"]
	if parseErr != nil {
		return renderCommandError(command, parseErr, jsonMode)
	}
	tag := parsed.Values["tag"]
	if (len(parsed.Positionals) == 1) == (tag != "") || len(parsed.Positionals) > 1 {
		return renderCommandError(command, usageError("usage", "usage: legato eval run <eval> | legato eval run --tag <tag> [--over-budget]"), jsonMode)
	}
	if sandboxed() {
		return renderCommandError(command, &commandError{Code: "host_only", Message: "eval run runs on the host: the sandbox cannot reach the database", Exit: exitEnvironment}, jsonMode)
	}
	cfg, err := config.Load()
	if err != nil {
		return renderCommandError(command, &commandError{Code: "config_invalid", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
	}
	db, err := openStore(cfg)
	if err != nil {
		return renderCommandError(command, &commandError{Code: "database_unavailable", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
	}
	defer db.Close()
	// Only makes cells: no workflow service, no starter.
	pure := service.NewEvalPure(db, nil, service.EvalPureOptions{Evals: evalServiceFor(cfg, db).List, Workflows: evalWorkflowsFor(cfg, db)})
	ctx := context.Background()
	var runs []service.EvalPureRun
	req := service.EvalPureRunRequest{OverBudget: parsed.Present["over-budget"]}
	if tag != "" {
		runs, err = pure.RunTagged(ctx, tag, req)
	} else {
		var run service.EvalPureRun
		run, err = pure.Run(ctx, parsed.Positionals[0], req)
		runs = []service.EvalPureRun{run}
	}
	switch {
	case errors.Is(err, service.ErrEvalNotFound):
		return renderCommandError(command, &commandError{Code: "eval_not_found", Message: err.Error(), Exit: exitNotFound}, jsonMode)
	case errors.Is(err, service.ErrEvalRunRequest):
		return renderCommandError(command, usageError("not_runnable", err.Error()), jsonMode)
	case err != nil:
		return renderCommandError(command, &commandError{Code: "run_failed", Message: err.Error(), Exit: exitInternal}, jsonMode)
	}
	return writeCommandSuccess(command, map[string]any{"runs": runs}, cli.EvalRunText(runs), jsonMode)
}

// runEvalCancelContract is `legato eval cancel <eval> [--trial <id>]...`:
// the eval's pending trials (or those named) skipped as cancelled, and the
// running ones' runs cancelled, each trial then unscored as cancelled. The
// Legato that serves the broker tears down a cancelled trial's world when
// it sees its run ended.
func runEvalCancelContract(args []string) int {
	const command = "eval.cancel"
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("eval", "cancel"))
	jsonMode := parsed.Present["json"]
	if parseErr != nil {
		return renderCommandError(command, parseErr, jsonMode)
	}
	if len(parsed.Positionals) != 1 {
		return renderCommandError(command, usageError("usage", "usage: legato eval cancel <eval> [--trial <id>]..."), jsonMode)
	}
	trials := repeatedValues(parsed.Values["trial"])
	if sandboxed() {
		return renderCommandError(command, &commandError{Code: "host_only", Message: "eval cancel runs on the host: the sandbox cannot reach the database", Exit: exitEnvironment}, jsonMode)
	}
	cfg, err := config.Load()
	if err != nil {
		return renderCommandError(command, &commandError{Code: "config_invalid", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
	}
	db, err := openStore(cfg)
	if err != nil {
		return renderCommandError(command, &commandError{Code: "database_unavailable", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
	}
	defer db.Close()
	// A running trial's run is cancelled through the workflow service, as
	// `legato workflow cancel` cancels one.
	workflows, err := workflowServiceFactory(db, cfg)
	if err != nil {
		return renderCommandError(command, workflowCommandError(err), jsonMode)
	}
	pure := service.NewEvalPure(db, workflows, service.EvalPureOptions{Evals: evalServiceFor(cfg, db).List, Workflows: evalWorkflowsFor(cfg, db)})
	result, err := pure.Cancel(context.Background(), parsed.Positionals[0], service.EvalCancelRequest{Trials: trials})
	if err != nil {
		return renderCommandError(command, evalCancelError(err), jsonMode)
	}
	return writeCommandSuccess(command, result, cli.EvalCancelText(result), jsonMode)
}

// evalCancelError is a cancel's refusal as the command reports it.
func evalCancelError(err error) *commandError {
	switch {
	case errors.Is(err, service.ErrEvalNotFound):
		return &commandError{Code: "eval_not_found", Message: err.Error(), Exit: exitNotFound}
	case errors.Is(err, service.ErrEvalCancelRequest):
		return usageError("trial_not_found", err.Error())
	}
	return &commandError{Code: "cancel_failed", Message: err.Error(), Exit: exitInternal}
}

// runEvalReleaseContract is `legato eval release <eval> [--trial <id>]...`:
// the eval's trials a budget holds (or those named) marked over budget and
// queued again; the Legato that serves the broker asks again within
// EvalShadowStartEvery.
func runEvalReleaseContract(args []string) int {
	const command = "eval.release"
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("eval", "release"))
	jsonMode := parsed.Present["json"]
	if parseErr != nil {
		return renderCommandError(command, parseErr, jsonMode)
	}
	if len(parsed.Positionals) != 1 {
		return renderCommandError(command, usageError("usage", "usage: legato eval release <eval> [--trial <id>]..."), jsonMode)
	}
	if sandboxed() {
		return renderCommandError(command, &commandError{Code: "host_only", Message: "eval release runs on the host: the sandbox cannot reach the database", Exit: exitEnvironment}, jsonMode)
	}
	cfg, err := config.Load()
	if err != nil {
		return renderCommandError(command, &commandError{Code: "config_invalid", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
	}
	db, err := openStore(cfg)
	if err != nil {
		return renderCommandError(command, &commandError{Code: "database_unavailable", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
	}
	defer db.Close()
	pure := service.NewEvalPure(db, nil, service.EvalPureOptions{Evals: evalServiceFor(cfg, db).List, Workflows: evalWorkflowsFor(cfg, db)})
	result, err := pure.Release(context.Background(), parsed.Positionals[0], service.EvalReleaseRequest{Trials: repeatedValues(parsed.Values["trial"])})
	switch {
	case errors.Is(err, service.ErrEvalNotFound):
		return renderCommandError(command, &commandError{Code: "eval_not_found", Message: err.Error(), Exit: exitNotFound}, jsonMode)
	case errors.Is(err, service.ErrEvalReleaseRequest):
		return renderCommandError(command, usageError("trial_not_found", err.Error()), jsonMode)
	case err != nil:
		return renderCommandError(command, &commandError{Code: "release_failed", Message: err.Error(), Exit: exitInternal}, jsonMode)
	}
	return writeCommandSuccess(command, result, cli.EvalReleaseText(result), jsonMode)
}

// repeatedValues are a repeatable flag's values, none when it was not given.
func repeatedValues(value string) []string {
	if value == "" {
		return nil
	}
	return strings.Split(value, "\x00")
}
