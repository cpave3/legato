package workflow

// PlanReadStepType reads a revision of a named plan on a task into a run
// (LEG-769): its Markdown as text and as a file the run keeps, so a later
// step can hand a spec to an agent.
const PlanReadStepType = "plan.read"

var planReadSpec = ExecutorSpec{
	Type: PlanReadStepType, Group: "Board", Title: "Read a plan",
	Description: "Read a revision of a named plan on a task, by default its latest, into the run: its Markdown as text and as a file the run keeps (path), so a later step can put the spec in an agent's prompt (markdown) or publish the file (path). A missing plan fails the step with plan_not_found, unless optional; a missing revision fails it with revision_not_found.",
	With: []Field{
		{Name: "task", Kind: KindTaskOrID, Label: "On the task", Description: "The task the plan is on", Required: true, Essential: true, Order: 1},
		{Name: "name", Kind: KindString, Label: "Plan name", Description: "The plan's name on its task, as plan.publish or legato plan submit named it", Required: true, Essential: true, Order: 2},
		{Name: "revision", Kind: KindInteger, Label: "Revision", Description: "The revision to read; the latest when empty", Checked: true, Invalid: "must be a revision number", Essential: true, Order: 3},
		literalFalse("optional", "Carry on when there is no plan", "A task with no plan of that name gives empty outputs (revision 0) and the step succeeds, instead of failing with plan_not_found; a missing revision still fails").at(4, false),
	},
	Summary: []string{"name", "revision"},
	Outputs: []OutputSpec{
		{Name: "markdown", Type: "string", Description: "The revision's Markdown, as stored; its images are not copied"},
		{Name: "revision", Type: "integer", Description: "The revision read; 0 when optional and there is no plan"},
		{Name: "plan_id", Type: "string", Description: "The plan's ID"},
		{Name: "status", Type: "string", Description: "The plan's status, such as published, proposed, approved or changes_requested"},
		{Name: "kind", Type: "string", Description: "What the document is: plan, spec, triage or design"},
		{Name: "path", Type: "string", Description: "The revision's Markdown as a file the run keeps (text/markdown), for a later step's body_path; a sandboxed agent cannot open it, so give an agent markdown"},
	},
}
