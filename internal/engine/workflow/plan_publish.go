package workflow

// PlanPublishStepType publishes a Markdown file as a revision of a named
// plan on a task (LEG-766): the task's Plans tab shows its revisions, with a
// diff between any two, and the comments of each.
const PlanPublishStepType = "plan.publish"

// The approvals of a published plan.
const (
	PlanApprovalNone     = "none"
	PlanApprovalRequired = "required"
)

var planPublishSpec = ExecutorSpec{
	Type: PlanPublishStepType, Group: "Board", Title: "Publish a plan",
	Description: "Publish a Markdown file as the next revision of a named plan on a task, which its Plans tab shows with a diff between revisions. With approval none it is published and the step succeeds at once; with required it waits for the operator: Approve completes the step, Reject fails it, and Request changes sends the comments to the author's agent and waits for its next revision.",
	With: []Field{
		{Name: "task", Kind: KindTaskOrID, Label: "On the task", Description: "The task the plan is on", Required: true, Essential: true, Order: 1},
		{Name: "name", Kind: KindString, Label: "Plan name", Description: "Names the plan on its task: the same name publishes the next revision of the same plan", Required: true, Essential: true, Order: 2},
		{Name: "body_path", Kind: KindPath, Label: "Markdown file", Description: "An earlier step's file output to publish, ${{ steps.<id>.outputs.<file>.path }}: Legato's own copy, never a path an agent could make a link; its images are files of its folder", Required: true, Essential: true, Order: 3},
		{Name: "kind", Kind: KindString, Label: "Kind", Description: "What the document is", Default: "plan", Enum: []string{"plan", "spec", "triage", "design"}, Essential: true, Order: 4},
		{Name: "approval", Kind: KindString, Label: "Approval", Description: "none: published, the step succeeds at once; required: the step waits for the operator's verdict", Default: PlanApprovalRequired, Enum: []string{PlanApprovalNone, PlanApprovalRequired}, Checked: true, Invalid: "must be none or required", Essential: true, Order: 5},
		{Name: "title", Kind: KindString, Label: "Title", Description: "The plan's title; the file's first # heading when empty, else the name", Order: 6},
		{Name: "author", Kind: KindJSON, Label: "Author", Description: "With approval required, the agent that revises the file when changes are requested: {task: <task>, slot: <slot>} (slot main when left out). Without one, Request changes completes the step with decision changes_requested", Order: 7},
	},
	Summary: []string{"name", "body_path"},
	Outputs: []OutputSpec{
		{Name: "plan_id", Type: "string", Description: "The plan's ID"},
		{Name: "revision", Type: "integer", Description: "The revision published, or approved"},
		{Name: "url", Type: "string", Description: "The plan's page in the web UI, as a path: /plans/<id>"},
		{Name: "decision", Type: "string", Description: "With approval required: approved, or changes_requested when there is no author"},
	},
}
