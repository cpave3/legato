package service

import (
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// JobWorkflowName is the built-in workflow a client starts to run one agent
// job with a durable run record.
const JobWorkflowName = "legato-job"

// BuiltInJobWorkflow returns legato-job: make the repository's cache ready
// (or take the directory given), then run an agent on the prompt in a fresh
// clone made for it (or in the directory). The agent stays after it completes the step,
// so the person can read its answer and go on talking to it.
func BuiltInJobWorkflow() *workflowengine.Definition {
	definition := &workflowengine.Definition{
		SchemaVersion: workflowengine.SchemaVersion,
		Name:          JobWorkflowName,
		Title:         "Agent job",
		Description:   "Run one agent on a prompt, in a fresh clone of a GitHub repository (from a ref, on a branch you name) or in a directory. Use it for a one-off job with no ticket or review: give the prompt, and repo or working_dir. The agent reports a summary as the run's result and stays running for your questions.",
		Source:        "builtin:" + JobWorkflowName,
		Inputs: map[string]workflowengine.Input{
			"prompt":      {Type: "string", Required: true, Description: "What the agent is asked to do"},
			"repo":        {Type: "string", Default: "", Description: "GitHub repository (owner/name) to check out; empty for none"},
			"ref":         {Type: "string", Default: "", Description: "Branch, tag or commit the job starts from; the default branch when empty"},
			"branch":      {Type: "string", Default: "", Description: "Branch the job works on: GitHub's when it exists, else made from ref; legato/<task> when empty"},
			"agent":       {Type: "string", Default: "", Description: "Agent tool (claude-code, codex, chimera); the default when empty"},
			"working_dir": {Type: "string", Default: "", Description: "Directory the agent works in when no repository is given"},
			"hooks_off":   {Type: "json", Default: []any{}, Description: "Managed hooks the agent is not given: a list of their names; none when empty"},
		},
		Steps: []workflowengine.Step{
			{ID: "checkout", Title: "Prepare checkout", Type: "repo.ensure", With: map[string]any{
				"repo": "${{ workflow.inputs.repo }}", "ref": "${{ workflow.inputs.ref }}", "branch": "${{ workflow.inputs.branch }}", "working_dir": "${{ workflow.inputs.working_dir }}",
			}, Outputs: map[string]workflowengine.Output{"working_dir": {Type: "string"}, "repo": {Type: "string"}, "ref": {Type: "string"}, "branch": {Type: "string"}}},
			{ID: "agent", Title: "Run agent", Type: "agent.run", With: map[string]any{
				"name": "Job", "agent": "${{ workflow.inputs.agent }}", "working_dir": "${{ steps.checkout.outputs.working_dir }}",
				"repo": "${{ steps.checkout.outputs.repo }}", "ref": "${{ steps.checkout.outputs.ref }}", "branch": "${{ steps.checkout.outputs.branch }}",
				"keep_agent": true, "hooks_off": "${{ workflow.inputs.hooks_off }}",
				"prompt": "${{ workflow.inputs.prompt }}\n\nWhen you are done, complete the step with a short summary of what you did and found as the summary output.",
			}, Outputs: map[string]workflowengine.Output{"summary": {Type: "string", Description: "What the agent did and found"}}},
		},
	}
	if err := definition.Validate(); err != nil {
		panic("built-in legato-job workflow is invalid: " + err.Error())
	}
	return definition
}

// BuiltInWorkflows are the workflows every Legato has, workers included,
// with no file: legato-job, confluence-page (LEG-1104) and the reserved
// review-loop (LEG-587) and refine (LEG-762).
func BuiltInWorkflows() []*workflowengine.Definition {
	return []*workflowengine.Definition{BuiltInJobWorkflow(), BuiltInConfluenceWorkflow(), workflowengine.BuiltInReviewLoop(), workflowengine.BuiltInRefine()}
}
