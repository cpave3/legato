package service

import (
	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// ConfluenceWorkflowName is the built-in workflow the browser extension's
// sidebar offers on a Confluence page (LEG-1104).
const ConfluenceWorkflowName = "confluence-page"

// confluencePrompt tells the agent which page to work from and what to do.
// Legato does not fetch the page or keep a copy: the agent reads it, so it
// works from the page as it is now.
const confluencePrompt = `Work from this Confluence page:

- Address: ${{ workflow.inputs.page_url }}
- Page ID: ${{ workflow.inputs.page_id }}
- Space: ${{ workflow.inputs.space }}

(An empty page ID or space was not in the address.)

Read the page yourself, with the Atlassian access you have: an Atlassian or Confluence MCP server, or Confluence's REST API on the page's site (GET /wiki/api/v2/pages/<page ID>?body-format=storage). If you cannot read the page, say what you tried and stop; do not guess its content.

The operator's instruction:

${{ workflow.inputs.instruction }}

When you are done, complete the step with a short summary of what you did, with links to anything you made (a Jira ticket, a pull request), as the summary output.`

// BuiltInConfluenceWorkflow returns confluence-page: an agent given a
// Confluence page's address and the operator's instruction, in a fresh
// clone of a repository, a directory, or neither. The agent stays after it
// completes the step, so the operator can go on talking to it.
func BuiltInConfluenceWorkflow() *workflowengine.Definition {
	definition := &workflowengine.Definition{
		SchemaVersion: workflowengine.SchemaVersion,
		Name:          ConfluenceWorkflowName,
		Title:         "Work from a Confluence page",
		Description:   "Start an agent on a Confluence page with your instruction, such as making a Jira ticket from it. The agent reads the page itself with the Atlassian access it has; give repo or working_dir when the work needs code.",
		RunTitle:      "Confluence page ${{ workflow.inputs.page_id }}",
		Source:        "builtin:" + ConfluenceWorkflowName,
		Page:          &workflowengine.Page{Kinds: []string{"confluence.page"}},
		Inputs: map[string]workflowengine.Input{
			"page_url":    {Type: "string", Required: true, Description: "The Confluence page's address"},
			"page_id":     {Type: "string", Default: "", Description: "The page's ID, when known"},
			"space":       {Type: "string", Default: "", Description: "The page's space key, when known"},
			"instruction": {Type: "string", Required: true, Description: "What the agent is to do with the page"},
			"repo":        {Type: "string", Default: "", Description: "GitHub repository (owner/name) to check out; empty for none"},
			"working_dir": {Type: "string", Default: "", Description: "Directory the agent works in when no repository is given"},
			"agent":       {Type: "string", Default: "", Description: "Agent tool (claude-code, codex, chimera); the default when empty"},
		},
		Steps: []workflowengine.Step{
			{ID: "checkout", Title: "Prepare checkout", Type: "repo.ensure", With: map[string]any{
				"repo": "${{ workflow.inputs.repo }}", "ref": "", "branch": "", "working_dir": "${{ workflow.inputs.working_dir }}",
			}, Outputs: map[string]workflowengine.Output{"working_dir": {Type: "string"}, "repo": {Type: "string"}, "ref": {Type: "string"}, "branch": {Type: "string"}}},
			{ID: "agent", Title: "Work from the page", Type: "agent.run", With: map[string]any{
				"name": "Confluence page", "agent": "${{ workflow.inputs.agent }}", "working_dir": "${{ steps.checkout.outputs.working_dir }}",
				"repo": "${{ steps.checkout.outputs.repo }}", "ref": "${{ steps.checkout.outputs.ref }}", "branch": "${{ steps.checkout.outputs.branch }}",
				"keep_agent": true, "prompt": confluencePrompt,
			}, Outputs: map[string]workflowengine.Output{"summary": {Type: "string", Description: "What the agent did, with links to what it made"}}},
		},
	}
	if err := definition.Validate(); err != nil {
		panic("built-in confluence-page workflow is invalid: " + err.Error())
	}
	return definition
}
