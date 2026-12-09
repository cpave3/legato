package workflow

import (
	"fmt"
	"math"
	"slices"
	"time"
)

// CommandRunStepType runs a command with no agent (LEG-1033): in a fresh
// clone or a directory, inside Legato's sandbox, with nobody watching. Its
// command is the file's own words, never an expression, and only a
// workflow in the operator's own workflows folder may run one (the
// service checks where the run's definition came from).
const CommandRunStepType = "command.run"

// The outputs Legato fills for a command.run step, beside the files the
// step declares.
const (
	CommandOutputExitCode = "exit_code"
	CommandOutputStdout   = "stdout"
	CommandOutputStderr   = "stderr"
)

// A command's time limits.
const (
	CommandDefaultTimeout = 10 * time.Minute
	CommandMaxTimeout     = 2 * time.Hour
)

var commandRunSpec = ExecutorSpec{
	Type: CommandRunStepType, Group: "Code", Title: "Run a command",
	Description: "Run a command with sh and no agent, in a fresh clone of a repository (at a pull request's head, a ref or a branch) or in a directory, inside Legato's sandbox: no network, no credentials, the checkout's changes thrown away with the clone when the step ends. LEGATO_STEP_OUT is a folder for the files the step declares as outputs. Only a workflow in your own workflows folder may run a command. An exit code outside ok_exit_codes fails the step with command_failed.",
	With: []Field{
		{Name: "run", Kind: KindText, Label: "Command", Description: "The command, run with sh -c in the checkout; as written, never an expression: what it needs comes in its environment (LEGATO_REPO, LEGATO_PR_NUMBER, LEGATO_PR_BASE, LEGATO_PR_HEAD_SHA, LEGATO_STEP_OUT)", Required: true, Literal: true, Essential: true, Order: 1},
		{Name: "repo", Kind: KindRepository, Label: "In a clone of", Description: "GitHub repository (owner/name) the command runs in a fresh clone of, removed when the step ends", Essential: true, Order: 2},
		{Name: "pr_number", Kind: KindInteger, Label: "At the pull request", Description: "With repo: the clone is at this pull request's head, and its base branch is origin/<LEGATO_PR_BASE>", Checked: true, Invalid: "must be a whole number", Essential: true, Order: 3},
		{Name: "ref", Kind: KindString, Label: "Or at the ref", Description: "With repo: the branch, tag or commit the clone is at; the default branch when none is given", Order: 4},
		{Name: "branch", Kind: KindString, Label: "Or on the branch", Description: "With repo: the branch the clone is on", Order: 5},
		{Name: "working_dir", Kind: KindPath, Label: "Or in the directory", Description: "A directory to run in instead of a clone, such as an earlier step's working_dir; read-only to the command", Essential: true, Order: 6},
		{Name: "timeout", Kind: KindString, Label: "Time limit", Description: "How long the command may run, such as 90s or 30m; 10m when empty, at most 2h. Past it the command is killed and the step fails with timeout", Literal: true, Order: 7},
		{Name: "ok_exit_codes", Kind: KindJSON, Label: "Exit codes that pass", Description: "The exit codes that count as success, a list of numbers from 0 to 255; [0] when empty", Literal: true, Order: 8},
	},
	Constraints: []Constraint{
		{Kind: ExactlyOne, Fields: []string{"repo", "working_dir"}, Checked: true},
		{Kind: Excludes, Fields: []string{"pr_number", "ref", "branch"}, Checked: true},
		{Kind: Requires, Fields: []string{"pr_number", "repo"}, Checked: true},
		{Kind: Requires, Fields: []string{"ref", "repo"}, Checked: true},
		{Kind: Requires, Fields: []string{"branch", "repo"}, Checked: true},
	},
	Summary: []string{"run"},
	Outputs: []OutputSpec{
		{Name: CommandOutputExitCode, Type: "integer", Description: "The command's exit code"},
		{Name: CommandOutputStdout, Type: "string", Description: "What the command wrote to stdout, cut at 64 KiB"},
		{Name: CommandOutputStderr, Type: "string", Description: "What the command wrote to stderr, cut at 64 KiB"},
	},
}

// CommandTimeout is a command.run step's time limit from its with.timeout:
// CommandDefaultTimeout when empty, else a Go duration above zero and at
// most CommandMaxTimeout.
func CommandTimeout(value any) (time.Duration, error) {
	if value == nil {
		return CommandDefaultTimeout, nil
	}
	text, ok := value.(string)
	if !ok {
		return 0, fmt.Errorf("with timeout must be a duration such as 90s or 30m")
	}
	if text == "" {
		return CommandDefaultTimeout, nil
	}
	limit, err := time.ParseDuration(text)
	if err != nil || limit <= 0 {
		return 0, fmt.Errorf("with timeout must be a duration such as 90s or 30m, not %q", text)
	}
	if limit > CommandMaxTimeout {
		return 0, fmt.Errorf("with timeout may be at most %s, not %s", CommandMaxTimeout, text)
	}
	return limit, nil
}

// CommandOKExitCodes are the exit codes a command.run step counts as
// success, from its with.ok_exit_codes: [0] when empty, else a list of
// whole numbers from 0 to 255.
func CommandOKExitCodes(value any) ([]int, error) {
	if value == nil {
		return []int{0}, nil
	}
	invalid := fmt.Errorf("with ok_exit_codes must be a list of exit codes from 0 to 255, such as [0, 3]")
	list, ok := value.([]any)
	if !ok || len(list) == 0 {
		return nil, invalid
	}
	codes := make([]int, 0, len(list))
	for _, item := range list {
		code, ok := exitCode(item)
		if !ok {
			return nil, invalid
		}
		if !slices.Contains(codes, code) {
			codes = append(codes, code)
		}
	}
	return codes, nil
}

// exitCode is a list item as an exit code: a whole number from 0 to 255,
// as YAML (int) or JSON (float64) gives it.
func exitCode(item any) (int, bool) {
	var number float64
	switch n := item.(type) {
	case int:
		number = float64(n)
	case int64:
		number = float64(n)
	case uint64:
		number = float64(n)
	case float64:
		number = n
	default:
		return 0, false
	}
	if number != math.Trunc(number) || number < 0 || number > 255 {
		return 0, false
	}
	return int(number), true
}

// checkCommandStep is what the file alone can tell of a command.run step:
// its command is written out, its limits are good, and it declares only
// files, none named as Legato's own outputs.
func checkCommandStep(step Step) error {
	if step.Type != CommandRunStepType {
		return nil
	}
	if err := checkCommandRun(step.With["run"]); err != nil {
		return within("with.run", err)
	}
	if _, err := CommandTimeout(step.With["timeout"]); err != nil {
		return within("with.timeout", err)
	}
	if _, err := CommandOKExitCodes(step.With["ok_exit_codes"]); err != nil {
		return within("with.ok_exit_codes", err)
	}
	for _, key := range sortedKeys(step.Outputs) {
		if err := checkCommandOutput(key, step.Outputs[key]); err != nil {
			return err
		}
	}
	return nil
}

// checkCommandRun refuses a run that is not text, or that an expression
// gives.
func checkCommandRun(value any) error {
	run, ok := value.(string)
	switch {
	case !ok && value != nil:
		return fmt.Errorf("with run must be the command, as text")
	case HasExpression(run):
		return fmt.Errorf("with run is the command as written: an expression may not give it, so a workflow that calls this one cannot choose what runs; pass values in the environment instead")
	}
	return nil
}

// checkCommandOutput refuses an output that is not a file with its path
// written out, or that takes the name of one of Legato's.
func checkCommandOutput(key string, output Output) *PathError {
	switch {
	case key == CommandOutputExitCode || key == CommandOutputStdout || key == CommandOutputStderr:
		return within("outputs."+key, fmt.Errorf("output %q is Legato's own: name the file something else", key))
	case output.Type != "file":
		return within("outputs."+key+".type", fmt.Errorf("output %q: a command.run step declares only file outputs, which the command writes in LEGATO_STEP_OUT", key))
	case HasExpression(output.Path):
		return within("outputs."+key+".path", fmt.Errorf("output %q: the path in LEGATO_STEP_OUT is written out, not an expression", key))
	}
	return nil
}
