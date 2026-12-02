package workflow

import "strings"

// The refine steps (LEG-762): trusted steps that refine an artifact, such as
// a spec, in rounds with a critic until the critic raises no blocking
// finding. refine.open opens a refinement and hands the run's later refine
// steps its ID (steps.<open>.outputs.refine_id). The critic runs in a named
// agent slot of the card, a fresh agent each round; a goldfish critic is a
// blind session, which sees the artifact and nothing else. The built-in
// refine workflow strings them together; callers run it with workflow.run.

// The refine step types.
const (
	RefineOpenStepType     = "refine.open"
	RefineDraftStepType    = "refine.draft"
	RefineCritiqueStepType = "refine.critique"
	RefineAnswerStepType   = "refine.answer"
	RefineCloseStepType    = "refine.close"
)

// The critic modes: informed judges the artifact against its brief and
// context; goldfish sees only the artifact and asks what is unclear.
const (
	RefineCriticInformed = "informed"
	RefineCriticGoldfish = "goldfish"
)

// The spec templates: egm, the Elephant-Goldfish Model's design doc as
// refine adapts it, is the default; none drafts without one. Any other
// value is a template file's absolute path.
const (
	RefineTemplateEGM  = "egm"
	RefineTemplateNone = "none"
)

// The critic lenses: each is a critic of its own in a round. questions is
// the default; zoom_out and style may ask for text to be cut or moved;
// readiness judges the Implementation section.
const (
	RefineLensQuestions     = "questions"
	RefineLensComprehension = "comprehension"
	RefineLensZoomOut       = "zoom_out"
	RefineLensStyle         = "style"
	RefineLensReadiness     = "readiness"
)

// RefineLenses are the lenses, in the order a round lists them.
var RefineLenses = []string{RefineLensQuestions, RefineLensComprehension, RefineLensZoomOut, RefineLensStyle, RefineLensReadiness}

// RefineAuthorNew is the author of an artifact the refinement drafts
// itself.
const RefineAuthorNew = "new"

// The states of a round: clean (no blocking finding), changes (the author
// answers), answered (it did, in the artifact), max_rounds (blocking
// findings at the last round), stuck (the author could not answer, or the
// artifact did not change).
const (
	RefineStateClean     = "clean"
	RefineStateChanges   = "changes"
	RefineStateAnswered  = "answered"
	RefineStateMaxRounds = "max_rounds"
	RefineStateStuck     = "stuck"
)

// MaxRefineRounds is the most rounds one refinement takes.
const MaxRefineRounds = 20

// refineField is the refinement a step acts on: the open step's refine_id.
var refineField = Field{Name: "refine", Kind: KindString, Label: "Refinement", Description: "The refinement's ID: ${{ steps.<open step>.outputs.refine_id }}", Required: true, Essential: true, Order: 1}

// refineRoundField is the round a step of the rounds loop is in.
var refineRoundField = Field{Name: "round", Kind: KindInteger, Label: "Round", Description: "The round: ${{ loop.index }}", Required: true, Order: 2}

var refineOpenSpec = ExecutorSpec{
	Type: RefineOpenStepType, Group: "Agents", Title: "Open a refinement",
	Description: "Open the refinement of an artifact, such as a spec, by a critic in rounds: the run's later refine steps act on it by its ID. Most workflows run the built-in refine workflow with workflow.run instead.",
	With: []Field{
		{Name: "task", Kind: KindTaskOrID, Label: "On the card", Description: "The card the critic, and a new author, run on, in named slots", Required: true, Essential: true, Order: 1},
		{Name: "artifact", Kind: KindPath, Label: "Artifact", Description: "The artifact's path, which its author edits; with author new, empty (it writes artifact.md)", Essential: true, Order: 2},
		{Name: "brief", Kind: KindText, Label: "Brief", Description: "What the artifact is for: text, or a file's path. Needed with author new or an informed critic; a goldfish never sees it", Essential: true, Order: 3},
		{Name: "critic", Kind: KindString, Label: "Critic", Description: "goldfish: sees only the artifact and asks what is unclear; informed: judges it against the brief and its context", Default: RefineCriticGoldfish, Enum: []string{RefineCriticGoldfish, RefineCriticInformed}, Essential: true, Order: 4},
		{Name: "author", Kind: KindString, Label: "Author", Description: "new: the refinement starts an agent that drafts the artifact from the brief; or the task whose agent wrote it, which answers the critic", Required: true, Essential: true, Order: 5},
		{Name: "author_slot", Kind: KindString, Label: "Author's slot", Description: "The slot of the author's agent on its task: main (the default), or a named slot", Default: "main", Order: 6},
		{Name: "critic_slot", Kind: KindString, Label: "Critic's slot", Description: "The card's named slot the critic runs in; empty for goldfish or critic, by mode", Order: 7},
		{Name: "critic_agent", Kind: KindAgent, Label: "Critic's tool", Description: "The agent tool of the critic; the usage profile chooses when empty", Order: 8},
		{Name: "critic_tier", Kind: KindTier, Label: "Critic's tier", Description: "The critic's tier", Order: 9},
		{Name: "author_agent", Kind: KindAgent, Label: "New author's tool", Description: "With author new, the agent tool that drafts; the usage profile chooses when empty", Order: 10},
		{Name: "author_tier", Kind: KindTier, Label: "New author's tier", Description: "With author new, its tier", Order: 11},
		{Name: "repo", Kind: KindRepository, Label: "Repository", Description: "GitHub repository (owner/name) the artifact is about: an informed critic and a new author read it; a goldfish only with repo_access", Order: 12},
		{Name: "repo_access", Kind: KindBoolean, Label: "The goldfish reads the repository", Description: "Let a goldfish read repo, read-only, as GitHub has it", Default: false, Order: 13},
		{Name: "max_rounds", Kind: KindInteger, Label: "Most rounds", Description: "Critiques before the refinement stops with its open findings, at most 20", Default: 3, Order: 14},
		{Name: "keep_author", Kind: KindBoolean, Label: "Keep a new author", Description: "With author new, leave its agent running once the refinement is clean", Default: false, Order: 15},
		{Name: "template", Kind: KindString, Label: "Template", Description: "The spec template a new author drafts to, and an existing author's artifact follows: egm (the default), none, or a template file's absolute path", Default: RefineTemplateEGM, Order: 16},
		{Name: "lenses", Kind: KindJSON, Label: "Lenses", Description: "The critics of each round, run together, each blind: " + strings.Join(RefineLenses, ", ") + "; questions alone by default", Order: 17},
		{Name: "plan_name", Kind: KindString, Label: "Plan name", Description: "The plan on the card each round's text is published to; the artifact's base name when empty", Order: 18},
		{Name: "publish_plan", Kind: KindBoolean, Label: "Publish to the card's plans", Description: "Publish each round's text as a revision of a plan on the card, with the critic's findings as comments", Default: true, Order: 19},
	},
	Summary: []string{"artifact", "critic"},
	Outputs: []OutputSpec{
		{Name: "refine_id", Type: "string", Description: "The refinement's ID, which the run's later refine steps take as refine"},
		{Name: "new_author", Type: "boolean", Description: "true when the refinement drafts the artifact itself"},
		{Name: "artifact", Type: "string", Description: "The artifact's path"},
		{Name: "open_path", Type: "string", Description: "A Markdown file of the blocking findings still open"},
		{Name: "plan_id", Type: "string", Description: "The plan on the card each round is published to; empty when none is"},
	},
}

var refineDraftSpec = ExecutorSpec{
	Type: RefineDraftStepType, Group: "Agents", Title: "Draft the artifact",
	Description: "Start the refinement's author on the card, in its author slot, to draft the artifact from the brief, and wait for it to complete the step.",
	With:        []Field{refineField},
	Summary:     []string{"refine"},
	Outputs: []OutputSpec{
		{Name: "artifact", Type: "string", Description: "The artifact's path"},
		{Name: "task", Type: "string", Description: "The task whose agent drafted it"},
	},
}

var refineCritiqueSpec = ExecutorSpec{
	Type: RefineCritiqueStepType, Group: "Agents", Title: "Critique the artifact",
	Description: "Start a fresh critic in the card's critic slot (the round before's is stopped first, and nothing is resumed) on a copy of the artifact, and wait for it to complete the step with its findings, each blocking or minor. A goldfish is blind: it sees the artifact and nothing else.",
	With:        []Field{refineField, refineRoundField},
	Summary:     []string{"refine"},
	Outputs: []OutputSpec{
		{Name: "state", Type: "string", Description: "clean (no blocking finding), changes (the author answers), max_rounds (blocking findings at the last round) or stuck (the artifact did not change since the round before)"},
		{Name: "blocking", Type: "integer", Description: "The blocking findings"},
		{Name: "minor", Type: "integer", Description: "The minor findings"},
		{Name: "findings", Type: "json", Description: "The round's findings: id, lens, severity, title, detail, quote"},
		{Name: "open", Type: "string", Description: "Markdown of the blocking findings left open, for the operator; empty when none are"},
		{Name: "paraphrase", Type: "string", Description: "The comprehension lens's paraphrase of the artifact; empty without that lens"},
	},
}

var refineAnswerSpec = ExecutorSpec{
	Type: RefineAnswerStepType, Group: "Agents", Title: "Answer in the artifact",
	Description: "Send the round's findings to the author's agent (resumed when it is not running), and wait for it to resolve each blocking one: an edit, a statement in the artifact that it is out of scope and why, or a contest with evidence the critic could check. It may decline a minor one. An answer only in a reply is refused.",
	With:        []Field{refineField, refineRoundField},
	Summary:     []string{"refine"},
	Outputs: []OutputSpec{
		{Name: "state", Type: "string", Description: "answered, or stuck when the author could not be reached or kept answering outside the artifact"},
		{Name: "open", Type: "string", Description: "Markdown of the blocking findings left open, for the operator; empty when none are"},
	},
}

var refineCloseSpec = ExecutorSpec{
	Type: RefineCloseStepType, Group: "Agents", Title: "Close the refinement",
	Description: "Stop the critic, and a new author unless kept, and give how the refinement ended.",
	With:        []Field{refineField},
	Summary:     []string{"refine"},
	Outputs: []OutputSpec{
		{Name: "outcome", Type: "string", Description: "clean, max_rounds or stuck"},
		{Name: "rounds", Type: "integer", Description: "The critiques"},
		{Name: "artifact", Type: "string", Description: "The artifact's path"},
		{Name: "findings", Type: "json", Description: "Every finding of every round, with how it was resolved"},
		{Name: "open_findings", Type: "json", Description: "The blocking findings still open"},
		{Name: "log_path", Type: "string", Description: "A Markdown log of each finding and how it was resolved"},
		{Name: "paraphrase", Type: "string", Description: "The comprehension lens's latest paraphrase of the artifact; empty without that lens"},
	},
}

// refineSteps are the refine step types, which a step's agent completes:
// they wait for complete.
var refineAgentSteps = map[string]bool{RefineDraftStepType: true, RefineCritiqueStepType: true, RefineAnswerStepType: true}
