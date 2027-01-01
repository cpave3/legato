package workflow

import (
	"encoding/json"
	"fmt"

	"github.com/cpave3/legato/internal/leaf/evalsession"

	"gopkg.in/yaml.v3"
)

// EvalSuffix ends the name of an eval's file: <name>.eval.yaml, in an
// evals/ folder beside a workflows folder (EvalFolders).
const EvalSuffix = ".eval.yaml"

// The kinds of eval (Eval.Kind). A live eval scores the real runs of its
// subject workflow; a pure eval runs its subject on its own cases.
const (
	EvalLive = "live"
	EvalPure = "pure"
)

// A live eval's modes (Eval.Mode): none (""), rotate (each real run takes
// one variant) or shadow (an extra run of a variant, its effects
// captured).
const (
	EvalModeNone   = ""
	EvalModeRotate = "rotate"
	EvalModeShadow = "shadow"
)

// The kinds of scorer (Scorer.Kind).
const (
	ScorerKindCheck      = "check"
	ScorerKindTrace      = "trace"
	ScorerKindThreshold  = "threshold"
	ScorerKindSkillCheck = "skill_check"
	ScorerKindModel      = "model"
	ScorerKindHuman      = "human"
)

// ScorerKindVersions is each scorer kind's version, which its scorers'
// digests (ScorerDigest) include: raising one re-keys every score of that
// kind, so a change in how a kind scores never mixes with older scores.
var ScorerKindVersions = map[string]int{
	ScorerKindCheck:      1,
	ScorerKindTrace:      1,
	ScorerKindThreshold:  1,
	ScorerKindSkillCheck: 1,
	ScorerKindModel:      1,
	ScorerKindHuman:      1,
}

// The types of score (Scorer.Type).
const (
	ScorePass   = "pass"
	ScoreRatio  = "ratio"
	ScoreLabel  = "label"
	ScoreAmount = "amount"
)

// ScoreUnits are the units an amount score may be in.
var ScoreUnits = []string{"s", "tokens", "count", "usd"}

// Limits of an eval file.
const (
	MaxEvalRepeats      = 20
	MaxJudgeSamples     = 5
	DefaultMeterCeiling = 80
)

// Eval is an eval file: a named measure of one subject, its scorers,
// variants and budget, and for a pure eval its cases, repeats and
// schedule. Its JSON is what a trial snapshots and its digest hashes
// (EvalDigest), without Source.
type Eval struct {
	Name    string      `yaml:"name" json:"name"`
	Kind    string      `yaml:"kind" json:"kind"`
	Subject EvalSubject `yaml:"subject" json:"subject"`
	Tags    []string    `yaml:"tags,omitempty" json:"tags,omitempty"`
	// Variants are what the subject may run under; a variant that names
	// nothing is the baseline.
	Variants []Variant `yaml:"variants,omitempty" json:"variants,omitempty"`
	// Steps are the steps a variant applies to, besides Subject.Step.
	Steps []string `yaml:"steps,omitempty" json:"steps,omitempty"`
	// Mode is a live eval's: EvalModeNone, EvalModeRotate or
	// EvalModeShadow.
	Mode string `yaml:"mode,omitempty" json:"mode,omitempty"`
	// Cases and Repeats are a pure eval's: each case × variant × repeat
	// is one trial.
	Cases   []EvalCase `yaml:"cases,omitempty" json:"cases,omitempty"`
	Repeats int        `yaml:"repeats,omitempty" json:"repeats,omitempty"`
	// Stages are a pure eval's, optional: a run screens wide and cheap in
	// the first, and each later stage runs only the variants its gate lets
	// on (EvalStage). None runs every cell at once, as before.
	Stages  []EvalStage `yaml:"stages,omitempty" json:"stages,omitempty"`
	Scorers []Scorer    `yaml:"scorers" json:"scorers"`
	// References are data snapshotted when a trial starts, by name, which
	// scorers read as reference.<name>.
	References map[string]Reference `yaml:"references,omitempty" json:"references,omitempty"`
	Budget     *EvalBudget          `yaml:"budget,omitempty" json:"budget,omitempty"`
	// Schedule is a pure eval's, in the workflow grammar; its catch_up is
	// skip unless it says otherwise (ScheduleCatchUp).
	Schedule *ScheduleTrigger `yaml:"schedule,omitempty" json:"schedule,omitempty"`
	Source   string           `yaml:"-" json:"source,omitempty"`

	// root is the file's YAML, which diagnostics are anchored in.
	root *yaml.Node
}

// EvalSubject is what an eval measures: a workflow and the step in it
// variants change, or for a pure eval the steps of a hidden workflow
// (with its inputs and outputs), which SubjectDefinition builds.
type EvalSubject struct {
	Workflow string                    `yaml:"workflow,omitempty" json:"workflow,omitempty"`
	Step     string                    `yaml:"step,omitempty" json:"step,omitempty"`
	Inputs   map[string]Input          `yaml:"inputs,omitempty" json:"inputs,omitempty"`
	Outputs  map[string]WorkflowOutput `yaml:"outputs,omitempty" json:"outputs,omitempty"`
	Steps    []Step                    `yaml:"steps,omitempty" json:"steps,omitempty"`
}

// Inline says the subject's steps are the eval's own.
func (s EvalSubject) Inline() bool { return len(s.Steps) > 0 }

// Variant is one choice a subject runs under: an agent tool, on its
// default model or with a tier or a model (and an account), or a usage
// profile (LEG-1031). For an eval of review-loop it is a review preset
// with the reviewer's agent tool, tier or model and account, each over
// this Legato's review_passes.reviewer (LEG-1086); a tier, model or
// account alone is the default reviewer tool's. One that names nothing is
// the baseline. Whether the tool, tier, account, profile and preset exist
// is checked by the service, which knows the configuration (EvalCheck); a
// model is the tool's to accept at spawn, as a handoff's is.
type Variant struct {
	Session *evalsession.Plan `yaml:"session,omitempty" json:"session,omitempty"`
	Name    string            `yaml:"name" json:"name"`
	Agent   string            `yaml:"agent,omitempty" json:"agent,omitempty"`
	Tier    string            `yaml:"tier,omitempty" json:"tier,omitempty"`
	Model   string            `yaml:"model,omitempty" json:"model,omitempty"`
	Account string            `yaml:"account,omitempty" json:"account,omitempty"`
	Profile string            `yaml:"profile,omitempty" json:"profile,omitempty"`
	// ReviewPreset is the review preset the loop opens with: review-loop's
	// preset input (LEG-1074). Only an eval of review-loop may name one.
	ReviewPreset string `yaml:"review_preset,omitempty" json:"review_preset,omitempty"`
	// Baseline marks the variant a staged eval's every stage runs, gate or
	// not, and compares against (BaselineVariant); it changes nothing the
	// variant runs with.
	Baseline bool `yaml:"baseline,omitempty" json:"baseline,omitempty"`
}

// IsBaseline says the variant changes nothing.
func (v Variant) IsBaseline() bool {
	return v.Session == nil && v.Agent == "" && v.Tier == "" && v.Model == "" && v.Account == "" && v.Profile == "" && v.ReviewPreset == ""
}

// ReviewsLoop says the eval's subject is the built-in review-loop, whose
// variants set the loop's review preset and its reviewer.
func (e *Eval) ReviewsLoop() bool {
	return !e.Subject.Inline() && e.Subject.Workflow == ReviewLoopWorkflowName
}

// EvalCase is one fixture plus the inputs a pure eval gives its subject.
type EvalCase struct {
	Name    string         `yaml:"name" json:"name"`
	Inputs  map[string]any `yaml:"inputs,omitempty" json:"inputs,omitempty"`
	Fixture Fixture        `yaml:"fixture" json:"fixture"`
}

// Fixture is the world a case starts in: a repository at a ref, or a
// folder of files (relative to the eval file) committed once in scratch,
// plus seeded Legato state. A review eval's repository fixture also names
// its pull requests, in stack order, and the author's scripted pushes
// (LEG-1087).
type Fixture struct {
	Repo      string        `yaml:"repo,omitempty" json:"repo,omitempty"`
	Ref       string        `yaml:"ref,omitempty" json:"ref,omitempty"`
	Files     string        `yaml:"files,omitempty" json:"files,omitempty"`
	Task      *FixtureTask  `yaml:"task,omitempty" json:"task,omitempty"`
	Knowledge []FixturePage `yaml:"knowledge,omitempty" json:"knowledge,omitempty"`
	Reeve     []ReeveAnswer `yaml:"reeve,omitempty" json:"reeve,omitempty"`
	Pulls     []FixturePull `yaml:"pulls,omitempty" json:"pulls,omitempty"`
	Pushes    []FixturePush `yaml:"pushes,omitempty" json:"pushes,omitempty"`
}

// Refs are the refs of the repository the fixture's pulls and pushes name,
// each once, in the order they are first named: each pull's base and head,
// then each push's base (a rebase's) and head. The trial's clone must have every one.
func (f Fixture) Refs() []string {
	var refs []string
	seen := map[string]bool{}
	add := func(ref string) {
		if ref != "" && !seen[ref] {
			seen[ref] = true
			refs = append(refs, ref)
		}
	}
	for _, pull := range f.Pulls {
		add(pull.BaseRef)
		add(pull.HeadRef)
	}
	for _, push := range f.Pushes {
		add(push.BaseRef)
		add(push.HeadRef)
	}
	return refs
}

// FixturePull is a pull request of a review fixture: its number, title
// and body, the refs of the fixture's repository it merges (head into
// base), and the comments and checks it has when the trial starts.
type FixturePull struct {
	Number   int              `yaml:"number" json:"number"`
	Title    string           `yaml:"title" json:"title"`
	Body     string           `yaml:"body,omitempty" json:"body,omitempty"`
	BaseRef  string           `yaml:"base_ref" json:"base_ref"`
	HeadRef  string           `yaml:"head_ref" json:"head_ref"`
	Comments []FixtureComment `yaml:"comments,omitempty" json:"comments,omitempty"`
	Checks   []FixtureCheck   `yaml:"checks,omitempty" json:"checks,omitempty"`
}

// FixtureComment is a comment on a fixture pull request: its author and
// their association with the repository (as GitHub gives it, such as
// MEMBER), its text, and for a comment on the diff its path and line.
type FixtureComment struct {
	Author      string `yaml:"author,omitempty" json:"author,omitempty"`
	Association string `yaml:"association,omitempty" json:"association,omitempty"`
	Body        string `yaml:"body" json:"body"`
	Path        string `yaml:"path,omitempty" json:"path,omitempty"`
	Line        int    `yaml:"line,omitempty" json:"line,omitempty"`
}

// FixtureCheck is a check run on a fixture pull request and its
// conclusion (as GitHub gives it, such as success or failure).
type FixtureCheck struct {
	Name       string `yaml:"name" json:"name"`
	Conclusion string `yaml:"conclusion,omitempty" json:"conclusion,omitempty"`
}

// FixturePush is the scripted author's push: once the review's pass
// AfterPass has its verdict, pull Pull's head moves to HeadRef. With
// BaseRef it is a rebase: the pull's base moves there too (LEG-1102).
type FixturePush struct {
	AfterPass int    `yaml:"after_pass" json:"after_pass"`
	Pull      int    `yaml:"pull" json:"pull"`
	BaseRef   string `yaml:"base_ref,omitempty" json:"base_ref,omitempty"`
	HeadRef   string `yaml:"head_ref" json:"head_ref"`
}

// FixtureTask seeds the trial's task.
type FixtureTask struct {
	Title       string   `yaml:"title" json:"title"`
	Description string   `yaml:"description,omitempty" json:"description,omitempty"`
	Notes       []string `yaml:"notes,omitempty" json:"notes,omitempty"`
}

// FixturePage seeds a page of the trial's knowledge root: its path there,
// and its text or a file (relative to the eval file) holding it.
type FixturePage struct {
	Path string `yaml:"path" json:"path"`
	Text string `yaml:"text,omitempty" json:"text,omitempty"`
	File string `yaml:"file,omitempty" json:"file,omitempty"`
}

// ReeveAnswer is the Reeve stand-in's scripted answer: to a question
// matching Match, or with Default to any other.
type ReeveAnswer struct {
	Match   string `yaml:"match,omitempty" json:"match,omitempty"`
	Text    string `yaml:"text" json:"text"`
	Default bool   `yaml:"default,omitempty" json:"default,omitempty"`
}

// Reference is data snapshotted by digest when a trial starts: a file
// (relative to the eval file), an engram identity's memories with tags,
// or a command's output (an eval in the XDG folder only).
type Reference struct {
	File    string   `yaml:"file,omitempty" json:"file,omitempty"`
	Engram  string   `yaml:"engram,omitempty" json:"engram,omitempty"`
	Tags    []string `yaml:"tags,omitempty" json:"tags,omitempty"`
	Command string   `yaml:"command,omitempty" json:"command,omitempty"`
}

// EvalBudget limits an eval in trials and tokens, never dollars, by the
// operator's local days. A zero is no limit, except MeterCeiling, whose
// zero is DefaultMeterCeiling (Ceiling).
type EvalBudget struct {
	TrialsPerDay       int `yaml:"trials_per_day,omitempty" json:"trials_per_day,omitempty"`
	TokensPerDay       int `yaml:"tokens_per_day,omitempty" json:"tokens_per_day,omitempty"`
	TokensPerWeek      int `yaml:"tokens_per_week,omitempty" json:"tokens_per_week,omitempty"`
	MeterCeiling       int `yaml:"meter_ceiling,omitempty" json:"meter_ceiling,omitempty"`
	ScorerTokensPerDay int `yaml:"scorer_tokens_per_day,omitempty" json:"scorer_tokens_per_day,omitempty"`
}

// Ceiling is the percentage of a meter at or above which no trial starts.
func (b *EvalBudget) Ceiling() int {
	if b == nil || b.MeterCeiling == 0 {
		return DefaultMeterCeiling
	}
	return b.MeterCeiling
}

// Scorer is a named rule that reads a trial's outputs and trace and gives
// a score, for the run or one step. Which fields it takes depends on its
// kind: Check for check and trace, Metric for threshold, Skill and Script
// for skill_check, Rubric, Sees, Judge, Samples and Calibrates for model.
// Pass is always derived: through Threshold, or PassLabels for a label.
type Scorer struct {
	Name       string       `yaml:"name" json:"name"`
	Kind       string       `yaml:"kind" json:"kind"`
	At         ScorerAt     `yaml:"at" json:"at"`
	Type       string       `yaml:"type" json:"type"`
	Unit       string       `yaml:"unit,omitempty" json:"unit,omitempty"`
	Labels     []string     `yaml:"labels,omitempty" json:"labels,omitempty"`
	PassLabels []string     `yaml:"pass_labels,omitempty" json:"pass_labels,omitempty"`
	Threshold  *Threshold   `yaml:"threshold,omitempty" json:"threshold,omitempty"`
	Check      *ScorerCheck `yaml:"check,omitempty" json:"check,omitempty"`
	Metric     string       `yaml:"metric,omitempty" json:"metric,omitempty"`
	Skill      string       `yaml:"skill,omitempty" json:"skill,omitempty"`
	Script     string       `yaml:"script,omitempty" json:"script,omitempty"`
	Rubric     string       `yaml:"rubric,omitempty" json:"rubric,omitempty"`
	Sees       []string     `yaml:"sees,omitempty" json:"sees,omitempty"`
	Judge      *JudgeSpec   `yaml:"judge,omitempty" json:"judge,omitempty"`
	Samples    int          `yaml:"samples,omitempty" json:"samples,omitempty"`
	Calibrates string       `yaml:"calibrates,omitempty" json:"calibrates,omitempty"`
	// Findings makes a human ratio scorer a precision scorer (LEG-1090):
	// the operator marks each finding real or false, and the score is the
	// share marked real. The only value is ScorerFindingsReview.
	Findings string `yaml:"findings,omitempty" json:"findings,omitempty"`
}

// ScorerFindingsReview is a precision scorer's findings: the review
// findings the run captured (each captured github.pr.review effect's).
const ScorerFindingsReview = "review"

// MarksFindings says the operator scores this scorer by marking findings
// real or false: a human ratio scorer over findings.
func (s Scorer) MarksFindings() bool {
	return s.Kind == ScorerKindHuman && s.Type == ScoreRatio && s.Findings != ""
}

// ScorerAt is where a scorer scores: the run (at: run) or one step (at:
// {step: <id>}), once per pass of a step in a loop.
type ScorerAt struct {
	Run  bool
	Step string
}

func (a ScorerAt) String() string {
	if a.Run {
		return "run"
	}
	if a.Step != "" {
		return "step " + a.Step
	}
	return ""
}

func (a *ScorerAt) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		if node.Value != "run" {
			return fmt.Errorf("line %d: at is run or {step: <id>}, not %q", node.Line, node.Value)
		}
		*a = ScorerAt{Run: true}
		return nil
	}
	if node.Kind != yaml.MappingNode || len(node.Content) != 2 || node.Content[0].Value != "step" || node.Content[1].Kind != yaml.ScalarNode {
		return fmt.Errorf("line %d: at is run or {step: <id>}", node.Line)
	}
	*a = ScorerAt{Step: node.Content[1].Value}
	return nil
}

func (a ScorerAt) MarshalYAML() (any, error) {
	if a.Run {
		return "run", nil
	}
	return map[string]string{"step": a.Step}, nil
}

func (a ScorerAt) MarshalJSON() ([]byte, error) {
	if a.Run {
		return json.Marshal("run")
	}
	return json.Marshal(map[string]string{"step": a.Step})
}

func (a *ScorerAt) UnmarshalJSON(data []byte) error {
	var run string
	if json.Unmarshal(data, &run) == nil {
		*a = ScorerAt{Run: run == "run"}
		return nil
	}
	var step struct {
		Step string `json:"step"`
	}
	if err := json.Unmarshal(data, &step); err != nil {
		return err
	}
	*a = ScorerAt{Step: step.Step}
	return nil
}

// Threshold derives a pass from a number: every bound it gives must hold.
type Threshold struct {
	GT  *float64 `yaml:"gt,omitempty" json:"gt,omitempty"`
	GTE *float64 `yaml:"gte,omitempty" json:"gte,omitempty"`
	LT  *float64 `yaml:"lt,omitempty" json:"lt,omitempty"`
	LTE *float64 `yaml:"lte,omitempty" json:"lte,omitempty"`
}

func (t Threshold) empty() bool { return t.GT == nil && t.GTE == nil && t.LT == nil && t.LTE == nil }

// Passes says whether value meets every bound.
func (t Threshold) Passes(value float64) bool {
	return (t.GT == nil || value > *t.GT) && (t.GTE == nil || value >= *t.GTE) &&
		(t.LT == nil || value < *t.LT) && (t.LTE == nil || value <= *t.LTE)
}

// ScorerCheck is a check or trace scorer's one check: a JSON Schema over a
// path, a count, an order, an overlap with a reference, or a plain
// Condition over paths. The exact shape of each catalog check is fixed by
// the auto-scoring ticket (LEG-912); this model parses and checks where
// their paths point.
type ScorerCheck struct {
	// Schema is a JSON Schema file, relative to the eval file, that the
	// value at Of must match.
	Schema  string        `yaml:"schema,omitempty" json:"schema,omitempty"`
	Of      string        `yaml:"of,omitempty" json:"of,omitempty"`
	Count   *CountCheck   `yaml:"count,omitempty" json:"count,omitempty"`
	Order   *OrderCheck   `yaml:"order,omitempty" json:"order,omitempty"`
	Overlap *OverlapCheck `yaml:"overlap,omitempty" json:"overlap,omitempty"`
	// FindingOverlap is a review's recall of seeded findings (LEG-1089).
	FindingOverlap *FindingOverlapCheck `yaml:"finding_overlap,omitempty" json:"finding_overlap,omitempty"`
	// Condition is a plain condition over paths, as a workflow's if:.
	Condition `yaml:",inline"`
}

// Form names which check it is: schema, count, order, overlap,
// finding_overlap or condition, or "" when it gives none or several.
func (c ScorerCheck) Form() string {
	var forms []string
	if c.Schema != "" {
		forms = append(forms, "schema")
	}
	if c.Count != nil {
		forms = append(forms, "count")
	}
	if c.Order != nil {
		forms = append(forms, "order")
	}
	if c.Overlap != nil {
		forms = append(forms, "overlap")
	}
	if c.FindingOverlap != nil {
		forms = append(forms, "finding_overlap")
	}
	if c.conditionSet() {
		forms = append(forms, "condition")
	}
	if len(forms) != 1 {
		return ""
	}
	return forms[0]
}

func (c ScorerCheck) conditionSet() bool {
	return len(c.All) > 0 || len(c.Any) > 0 || c.Not != nil || c.Field != ""
}

// CountCheck counts the items at Of, or (trace) the calls of Tool, a
// normalized tool name such as legato/report_stage.
type CountCheck struct {
	Of      string `yaml:"of,omitempty" json:"of,omitempty"`
	Tool    string `yaml:"tool,omitempty" json:"tool,omitempty"`
	AtLeast *int   `yaml:"at_least,omitempty" json:"at_least,omitempty"`
	AtMost  *int   `yaml:"at_most,omitempty" json:"at_most,omitempty"`
	Equals  *int   `yaml:"equals,omitempty" json:"equals,omitempty"`
}

// OrderCheck checks an order: the items at Of sorted by By, or (trace)
// the first calls of Tools in the order listed.
type OrderCheck struct {
	Of         string   `yaml:"of,omitempty" json:"of,omitempty"`
	By         string   `yaml:"by,omitempty" json:"by,omitempty"`
	Descending bool     `yaml:"descending,omitempty" json:"descending,omitempty"`
	Tools      []string `yaml:"tools,omitempty" json:"tools,omitempty"`
}

// OverlapCheck scores a ratio: the share of a reference's keys (those
// Where keeps) found among the keys at Of.
type OverlapCheck struct {
	Reference    string     `yaml:"reference" json:"reference"`
	ReferenceKey string     `yaml:"reference_key,omitempty" json:"reference_key,omitempty"`
	Of           string     `yaml:"of" json:"of"`
	Key          string     `yaml:"key,omitempty" json:"key,omitempty"`
	Where        *Condition `yaml:"where,omitempty" json:"where,omitempty"`
}

// FindingOverlapCheck scores a ratio, recall: the share of the items of a
// seeded-findings reference ([{path, start, end, blocking}]) that a finding
// at Of matches. A finding matches an item when it is in the same path and
// its lines overlap the item's, with at least MinIoU of their union when
// MinIoU is given; an item marked blocking is matched only by a finding
// marked blocking. A finding may match several items.
type FindingOverlapCheck struct {
	Reference string `yaml:"reference" json:"reference"`
	// Of is where the findings are: review.findings when empty. Each has
	// path, and start and end, or line and perhaps start_line (a captured
	// review's).
	Of     string  `yaml:"of,omitempty" json:"of,omitempty"`
	MinIoU float64 `yaml:"min_iou,omitempty" json:"min_iou,omitempty"`
}

// DefaultFindingsPath is where a finding_overlap reads the findings when
// it names no of: every finding the review loop's passes submitted.
const DefaultFindingsPath = "review.findings"

// Findings is the path of the findings it matches.
func (c FindingOverlapCheck) Findings() string {
	if c.Of == "" {
		return DefaultFindingsPath
	}
	return c.Of
}

// JudgeSpec pins a model scorer's judge: an agent tool and tier (never a
// profile), and with Blind "full" refuses a judge that can only be partly
// blind. Whether the tool can judge is checked by the service, from the
// adapter's capabilities (LEG-931).
type JudgeSpec struct {
	Agent string `yaml:"agent" json:"agent"`
	Tier  string `yaml:"tier" json:"tier"`
	Blind string `yaml:"blind,omitempty" json:"blind,omitempty"`
}

// JudgeBlindFull is the only blindness a scorer may require.
const JudgeBlindFull = "full"

// ScheduleCatchUp is the catch-up policy of a pure eval's schedule: skip
// unless it says once.
func (e *Eval) ScheduleCatchUp() string {
	if e.Schedule == nil || e.Schedule.CatchUp == "" {
		return CatchUpSkip
	}
	return e.Schedule.CatchUp
}

// Scorer is the scorer of that name, or nil.
func (e *Eval) Scorer(name string) *Scorer {
	for i := range e.Scorers {
		if e.Scorers[i].Name == name {
			return &e.Scorers[i]
		}
	}
	return nil
}

// Diagnostic anchors a problem at path in the eval's file (a path as a
// Diagnostic gives it, such as scorers[2].judge.agent), for checks the
// service adds (EvalCheck).
func (e *Eval) Diagnostic(severity Severity, path, message string) Diagnostic {
	var d Diagnostic
	if e.root != nil {
		d = diagnosticAt(e.root, path, message)
	} else {
		d = Diagnostic{Message: message, Path: path, Line: 1, Column: 1, EndLine: 1, EndColumn: 2}
	}
	d.Severity = severity
	return d
}
