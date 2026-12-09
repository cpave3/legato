package workflow_test

import (
	"strings"
	"testing"
	"time"

	"github.com/cpave3/legato/internal/engine/workflow"
)

func commandFile(with, outputs string) []byte {
	text := `schema_version: 2
name: check
title: Check
inputs:
  repo: {type: string}
  pr_number: {type: integer}
  cmd: {type: string}
steps:
  - id: check
    title: Check the pull request
    type: command.run
    with: {` + with + `}
`
	if outputs != "" {
		text += "    outputs: {" + outputs + "}\n"
	}
	return []byte(text)
}

// command.run is a Code step whose command is the file's own words: an
// expression in run is refused, so a workflow that calls one cannot hand
// it a command (LEG-1033).
func TestCommandRunTakesItsCommandOnlyAsWritten(t *testing.T) {
	t.Parallel()
	spec, ok := workflow.LookupExecutor(workflow.CommandRunStepType)
	if !ok || spec.Group != "Code" {
		t.Fatalf("command.run = %+v, %v; want a Code step", spec, ok)
	}
	for _, good := range []string{
		`repo: "${{ workflow.inputs.repo }}", pr_number: "${{ workflow.inputs.pr_number }}", run: "make check"`,
		`working_dir: /tmp/x, run: "ls"`,
		`repo: acme/app, ref: main, run: "ls", timeout: 90s, ok_exit_codes: [0, 3]`,
		`repo: acme/app, branch: topic, run: "ls"`,
	} {
		if _, err := workflow.Parse("check.yaml", commandFile(good, "")); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	for bad, want := range map[string]string{
		`repo: acme/app, run: "${{ workflow.inputs.cmd }}"`: "run",
		`repo: acme/app`: "requires run",
		`run: ls`:        "repo or working_dir",
		`repo: acme/app, working_dir: /tmp, run: ls`:                "not both",
		`repo: acme/app, pr_number: 3, ref: main, run: ls`:          "not both",
		`repo: acme/app, run: ls, timeout: soon`:                    "timeout",
		`repo: acme/app, run: ls, timeout: 3h`:                      "timeout",
		`repo: acme/app, run: ls, ok_exit_codes: [0, 300]`:          "ok_exit_codes",
		`repo: acme/app, run: ls, ok_exit_codes: []`:                "ok_exit_codes",
		`working_dir: /tmp, pr_number: 3, run: ls`:                  "requires repo",
		`repo: acme/app, run: ls, ok_exit_codes: "${{ inputs.x }}"`: "ok_exit_codes",
	} {
		_, err := workflow.Parse("check.yaml", commandFile(bad, ""))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want one naming %q", bad, err, want)
		}
	}
}

// Its declared outputs are files the command writes in its out folder;
// exit_code, stdout and stderr are Legato's.
func TestCommandRunDeclaresOnlyFileOutputs(t *testing.T) {
	t.Parallel()
	with := `repo: acme/app, run: ls`
	if _, err := workflow.Parse("check.yaml", commandFile(with, `report: {type: file, path: report.md}, data: {type: file, path: out/report.json}`)); err != nil {
		t.Fatal(err)
	}
	for outputs, want := range map[string]string{
		`summary: {type: string}`:                                     "file",
		`stdout: {type: file, path: stdout.md}`:                       "stdout",
		`report: {type: file, path: "${{ workflow.inputs.cmd }}.md"}`: "written out",
	} {
		_, err := workflow.Parse("check.yaml", commandFile(with, outputs))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want one naming %q", outputs, err, want)
		}
	}
}

func TestCommandTimeoutDefaultsToTenMinutes(t *testing.T) {
	t.Parallel()
	for value, want := range map[any]time.Duration{nil: 10 * time.Minute, "": 10 * time.Minute, "90s": 90 * time.Second, "2h": 2 * time.Hour} {
		got, err := workflow.CommandTimeout(value)
		if err != nil || got != want {
			t.Errorf("CommandTimeout(%v) = %v, %v; want %v", value, got, err, want)
		}
	}
	for _, bad := range []any{"0s", "-1m", "121m", 30, "later"} {
		if _, err := workflow.CommandTimeout(bad); err == nil {
			t.Errorf("CommandTimeout(%v) took it", bad)
		}
	}
}

func TestCommandOKExitCodesDefaultToZero(t *testing.T) {
	t.Parallel()
	codes, err := workflow.CommandOKExitCodes(nil)
	if err != nil || len(codes) != 1 || codes[0] != 0 {
		t.Fatalf("default = %v, %v", codes, err)
	}
	codes, err = workflow.CommandOKExitCodes([]any{0, int64(3)})
	if err != nil || len(codes) != 2 || codes[1] != 3 {
		t.Fatalf("[0, 3] = %v, %v", codes, err)
	}
	// A list that went through JSON (a resolved with) holds float64s.
	codes, err = workflow.CommandOKExitCodes([]any{float64(0), float64(3)})
	if err != nil || len(codes) != 2 || codes[1] != 3 {
		t.Fatalf("[0.0, 3.0] = %v, %v", codes, err)
	}
	for _, bad := range []any{[]any{}, []any{-1}, []any{256}, []any{1.5}, "0", []any{"0"}} {
		if _, err := workflow.CommandOKExitCodes(bad); err == nil {
			t.Errorf("CommandOKExitCodes(%v) took it", bad)
		}
	}
}
