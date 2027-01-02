package workflow

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

// evalNamePattern is the pattern of an eval's, a scorer's, a variant's, a
// case's and a reference's name.
var evalNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// CheckEval parses an eval file and checks what it says on its own, as
// Check does for a workflow: the eval is returned whenever it decodes (so
// a list can show an invalid one), with every problem anchored in the
// file. What needs other files (its subject workflow, the evals beside
// it) is checked by LoadEvals.
func CheckEval(source string, data []byte) (*Eval, []Diagnostic) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, decodeDiagnostics(err, nil)
	}
	if len(root.Content) == 0 {
		return nil, []Diagnostic{{Severity: SeverityError, Message: "the file is empty", Line: 1, Column: 1, EndLine: 1, EndColumn: 2}}
	}
	var e Eval
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&e); err != nil {
		return nil, decodeDiagnostics(err, &root)
	}
	e.Source, e.root = source, &root
	var diagnostics []Diagnostic
	for _, problem := range e.problems() {
		diagnostics = append(diagnostics, diagnosticAt(&root, problem.Path, problem.Error()))
	}
	return &e, diagnostics
}

// problems are what the eval says wrong on its own.
func (e *Eval) problems() []*PathError {
	var problems []*PathError
	add := func(path string, format string, args ...any) {
		problems = append(problems, within(path, fmt.Errorf(format, args...)))
	}
	if !evalNamePattern.MatchString(e.Name) {
		add("name", "%q is not an eval name: use lower-case letters, digits, '.', '-' and '_'", e.Name)
	}
	pure := e.Kind == EvalPure
	switch e.Kind {
	case EvalLive, EvalPure:
	default:
		add("kind", "kind must be live or pure, not %q", e.Kind)
	}
	if err := ValidateTags(e.Tags); err != nil {
		problems = append(problems, within("tags", err))
	}
	switch {
	case e.Subject.Inline() && e.Subject.Workflow != "":
		add("subject", "subject gives a workflow or steps, not both")
	case e.Subject.Inline() && !pure:
		add("subject.steps", "only a pure eval defines its subject's steps")
	case !e.Subject.Inline() && e.Subject.Workflow == "":
		add("subject", "subject must name a workflow (or, for a pure eval, give steps)")
	}
	if !e.Subject.Inline() {
		if len(e.Subject.Inputs) > 0 {
			add("subject.inputs", "inputs belong to a subject's own steps: a workflow subject has its workflow's")
		}
		if len(e.Subject.Outputs) > 0 {
			add("subject.outputs", "outputs belong to a subject's own steps: a workflow subject has its workflow's")
		}
	}
	switch e.Mode {
	case EvalModeNone:
	case EvalModeRotate, EvalModeShadow:
		if pure {
			add("mode", "mode is a live eval's: a pure eval runs its own cases")
		}
	default:
		add("mode", "mode must be rotate or shadow, not %q", e.Mode)
	}
	problems = append(problems, e.variantProblems()...)
	if !pure {
		if len(e.Cases) > 0 {
			add("cases", "cases are a pure eval's: a live eval scores real runs")
		}
		if e.Repeats != 0 {
			add("repeats", "repeats are a pure eval's: a live eval scores real runs")
		}
		if e.Schedule != nil {
			add("schedule", "a live eval has no schedule: it rides its workflow's")
		}
	} else {
		if len(e.Cases) == 0 {
			add("cases", "a pure eval needs at least one case")
		}
		if e.Repeats < 0 || e.Repeats > MaxEvalRepeats {
			add("repeats", "repeats must be 1 to %d", MaxEvalRepeats)
		}
		if e.Schedule != nil {
			if err := e.Schedule.Validate(nil); err != nil {
				problems = append(problems, within("schedule", err))
			}
		}
	}
	problems = append(problems, e.caseProblems()...)
	problems = append(problems, e.stageProblems()...)
	for _, name := range sortedKeys(e.References) {
		problems = append(problems, e.referenceProblems(name)...)
	}
	problems = append(problems, e.budgetProblems()...)
	if len(e.Scorers) == 0 {
		add("scorers", "an eval needs at least one scorer")
	}
	names := map[string]bool{}
	for i := range e.Scorers {
		at := fmt.Sprintf("scorers[%d]", i)
		if name := e.Scorers[i].Name; names[name] {
			add(at+".name", "scorer %q is named twice", name)
		} else {
			names[name] = true
		}
		problems = append(problems, e.scorerProblems(at, e.Scorers[i])...)
	}
	return problems
}

func (e *Eval) variantProblems() []*PathError {
	var problems []*PathError
	add := func(path string, format string, args ...any) {
		problems = append(problems, within(path, fmt.Errorf(format, args...)))
	}
	names := map[string]bool{}
	baseline, other := false, false
	reviews := e.ReviewsLoop()
	for i, v := range e.Variants {
		at := fmt.Sprintf("variants[%d]", i)
		switch {
		case !evalNamePattern.MatchString(v.Name):
			add(at+".name", "%q is not a variant name: use lower-case letters, digits, '.', '-' and '_'", v.Name)
		case names[v.Name]:
			add(at+".name", "variant %q is named twice", v.Name)
		}
		names[v.Name] = true
		if plan := v.Session; plan != nil {
			if e.Kind != EvalPure || v.Agent == "" || reviews || e.Subject.Step == "" || len(e.Steps) != 0 {
				add(at+".session", "session controls require a pure eval, an explicit agent and one subject.step")
			} else if err := plan.Validate(); err != nil {
				add(at+".session", "%v", err)
			}
		}
		// A review-loop variant's tier, model or account without its agent
		// is the default reviewer tool's. Its reviewer reads no profile,
		// whatever else the variant names.
		switch {
		case v.Profile != "" && reviews:
			add(at+".profile", "variant %q gives a usage profile: the reviewer of %s takes its agent, tier, model and account, not a profile", v.Name, ReviewLoopWorkflowName)
		case v.Profile != "" && (v.Agent != "" || v.Tier != "" || v.Model != "" || v.Account != "" || v.ReviewPreset != ""):
			add(at, "variant %q gives a profile or an agent, not both", v.Name)
		case v.ReviewPreset != "" && !reviews:
			add(at+".review_preset", "variant %q names a review preset: only an eval of %s runs one", v.Name, ReviewLoopWorkflowName)
		case v.Model != "" && v.Tier != "":
			add(at+".model", "variant %q gives a model and a tier: give one, as a tier chooses the model", v.Name)
		case strings.ContainsFunc(v.Model, unicode.IsSpace):
			add(at+".model", "variant %q: %q is not a model: a model is one word, such as manticore/sol", v.Name, v.Model)
		case reviews:
		case v.Tier != "" && v.Agent == "":
			add(at+".tier", "variant %q gives a tier without its agent: a tier belongs to an agent tool", v.Name)
		case v.Model != "" && v.Agent == "":
			add(at+".model", "variant %q gives a model without its agent: a model belongs to an agent tool", v.Name)
		case v.Account != "" && v.Agent == "":
			add(at+".account", "variant %q gives an account without its agent", v.Name)
		}
		if v.Baseline && len(e.Stages) == 0 {
			add(at+".baseline", "baseline marks what a staged eval's every stage runs: this eval has no stages")
		}
		if v.IsBaseline() {
			baseline = true
		} else {
			other = true
		}
	}
	if e.Mode == EvalModeRotate && !baseline {
		add("variants", "rotate needs a baseline: a variant that names nothing")
	}
	if (e.Mode == EvalModeRotate || e.Mode == EvalModeShadow) && !other {
		add("variants", "%s needs a variant besides the baseline to try", e.Mode)
	}
	// A review-loop variant applies to the loop's open step, named or not.
	if other && e.Subject.Step == "" && len(e.Steps) == 0 && !e.ReviewsLoop() {
		add("variants", "variants need subject.step, or steps, to apply to")
	}
	return problems
}

func (e *Eval) caseProblems() []*PathError {
	var problems []*PathError
	add := func(path string, format string, args ...any) {
		problems = append(problems, within(path, fmt.Errorf(format, args...)))
	}
	names := map[string]bool{}
	for i, c := range e.Cases {
		at := fmt.Sprintf("cases[%d]", i)
		switch {
		case !evalNamePattern.MatchString(c.Name):
			add(at+".name", "%q is not a case name: use lower-case letters, digits, '.', '-' and '_'", c.Name)
		case names[c.Name]:
			add(at+".name", "case %q is named twice", c.Name)
		}
		names[c.Name] = true
		f := c.Fixture
		switch {
		case f.Repo != "" && f.Files != "":
			add(at+".fixture", "a fixture is a repository or files, not both")
		case f.Repo == "" && f.Files == "":
			add(at+".fixture", "a fixture needs a repo and ref, or files")
		case f.Repo != "" && f.Ref == "":
			add(at+".fixture.ref", "a repository fixture needs the ref (a commit, branch or tag) it starts at")
		case f.Files != "" && f.Ref != "":
			add(at+".fixture.ref", "ref is a repository fixture's: files are committed once in scratch")
		case f.Files != "" && !safeRelativePath(f.Files):
			add(at+".fixture.files", "files must be a path inside the eval's folder, not %q", f.Files)
		}
		if f.Task != nil && strings.TrimSpace(f.Task.Title) == "" {
			add(at+".fixture.task.title", "a seeded task needs a title")
		}
		for j, page := range f.Knowledge {
			where := fmt.Sprintf("%s.fixture.knowledge[%d]", at, j)
			switch {
			case !safeRelativePath(page.Path) || !strings.HasSuffix(page.Path, ".md"):
				add(where+".path", "a knowledge page's path must be a relative .md path, not %q", page.Path)
			case (page.Text == "") == (page.File == ""):
				add(where, "a knowledge page gives text or a file, one of them")
			case page.File != "" && !safeRelativePath(page.File):
				add(where+".file", "file must be a path inside the eval's folder, not %q", page.File)
			}
		}
		defaults := 0
		for j, answer := range f.Reeve {
			where := fmt.Sprintf("%s.fixture.reeve[%d]", at, j)
			switch {
			case answer.Text == "":
				add(where+".text", "a Reeve answer needs its text")
			case answer.Default && answer.Match != "":
				add(where, "a Reeve answer matches or is the default, not both")
			case !answer.Default && answer.Match == "":
				add(where, "a Reeve answer needs match, or default: true")
			}
			if answer.Default {
				defaults++
			}
		}
		if defaults > 1 {
			add(at+".fixture.reeve", "at most one Reeve answer is the default")
		}
		problems = append(problems, reviewFixtureProblems(at+".fixture", f)...)
	}
	return problems
}

// reviewFixtureProblems checks a review fixture's pulls and pushes: only a
// repo fixture has them, a number names one pull, and a push moves a pull
// the fixture has.
func reviewFixtureProblems(at string, f Fixture) []*PathError {
	var problems fixtureProblems
	if f.Repo == "" {
		if len(f.Pulls) > 0 {
			problems.add(at+".pulls", "pull requests need a repo fixture: a files fixture has none")
		}
		if len(f.Pushes) > 0 {
			problems.add(at+".pushes", "pushes need a repo fixture: a files fixture has none")
		}
		return problems
	}
	numbers := map[int]bool{}
	for i, pull := range f.Pulls {
		problems.pull(fmt.Sprintf("%s.pulls[%d]", at, i), pull, numbers)
	}
	for i, push := range f.Pushes {
		problems.push(fmt.Sprintf("%s.pushes[%d]", at, i), push, numbers)
	}
	return problems
}

// fixtureProblems gathers what is wrong with a review fixture, in order.
type fixtureProblems []*PathError

func (p *fixtureProblems) add(path string, format string, args ...any) {
	*p = append(*p, within(path, fmt.Errorf(format, args...)))
}

// pull checks one pull request and records its number, when it has
// one, in numbers.
func (p *fixtureProblems) pull(where string, pull FixturePull, numbers map[int]bool) {
	switch {
	case pull.Number < 1:
		p.add(where+".number", "a pull request needs its number, 1 or more")
	case numbers[pull.Number]:
		p.add(where+".number", "pull request %d is named twice", pull.Number)
	default:
		numbers[pull.Number] = true
	}
	if pull.Title == "" {
		p.add(where, "a pull request needs its title")
	}
	if pull.BaseRef == "" || pull.HeadRef == "" {
		p.add(where, "a pull request needs its base_ref and head_ref")
	}
}

// push checks one scripted push against the pull requests' numbers.
func (p *fixtureProblems) push(where string, push FixturePush, numbers map[int]bool) {
	if push.AfterPass < 1 {
		p.add(where+".after_pass", "a push comes after a pass: after_pass is at least 1")
	}
	if !numbers[push.Pull] {
		p.add(where+".pull", "pull request %d is not in pulls", push.Pull)
	}
	if push.HeadRef == "" {
		p.add(where+".head_ref", "a push needs the head_ref the pull request moves to")
	}
}

func (e *Eval) referenceProblems(name string) []*PathError {
	ref := e.References[name]
	at := "references." + name
	fail := func(path string, format string, args ...any) []*PathError {
		return []*PathError{within(path, fmt.Errorf(format, args...))}
	}
	if !evalNamePattern.MatchString(name) {
		return fail(at, "%q is not a reference name: use lower-case letters, digits, '.', '-' and '_'", name)
	}
	given := 0
	for _, set := range []bool{ref.File != "", ref.Engram != "", ref.Command != ""} {
		if set {
			given++
		}
	}
	switch {
	case given != 1:
		return fail(at, "reference %q gives one of file, engram or command", name)
	case len(ref.Tags) > 0 && ref.Engram == "":
		return fail(at+".tags", "tags filter an engram reference's memories")
	case ref.File != "" && !safeRelativePath(ref.File):
		return fail(at+".file", "file must be a path inside the eval's folder, not %q", ref.File)
	}
	return nil
}

func (e *Eval) budgetProblems() []*PathError {
	b := e.Budget
	if b == nil {
		return nil
	}
	var problems []*PathError
	for name, value := range map[string]int{"trials_per_day": b.TrialsPerDay, "tokens_per_day": b.TokensPerDay, "tokens_per_week": b.TokensPerWeek, "scorer_tokens_per_day": b.ScorerTokensPerDay} {
		if value < 0 {
			problems = append(problems, within("budget."+name, fmt.Errorf("%s may not be negative", name)))
		}
	}
	if b.MeterCeiling < 0 || b.MeterCeiling > 100 {
		problems = append(problems, within("budget.meter_ceiling", fmt.Errorf("meter_ceiling is a percentage, 1 to 100")))
	}
	slices.SortFunc(problems, func(a, b *PathError) int { return strings.Compare(a.Path, b.Path) })
	return problems
}

// scorerKinds are the kinds a scorer may be, in the order the docs list
// them.
var scorerKinds = []string{ScorerKindCheck, ScorerKindTrace, ScorerKindThreshold, ScorerKindSkillCheck, ScorerKindModel, ScorerKindHuman}

// ScorerKinds are the kinds of scorer an eval may name.
func ScorerKinds() []string { return slices.Clone(scorerKinds) }

// scorerKindFields are the fields each kind of scorer takes, besides those
// every scorer has.
var scorerKindFields = map[string][]string{
	ScorerKindCheck:      {"check"},
	ScorerKindTrace:      {"check"},
	ScorerKindThreshold:  {"metric"},
	ScorerKindSkillCheck: {"skill", "script"},
	ScorerKindModel:      {"rubric", "sees", "judge", "samples", "calibrates"},
	ScorerKindHuman:      {"findings"},
}

// scorerKindChecks check what each kind of scorer says beyond the fields
// every scorer has.
var scorerKindChecks = map[string]func(e *Eval, at string, s Scorer) []*PathError{
	ScorerKindCheck:      (*Eval).checkScorerProblems,
	ScorerKindTrace:      (*Eval).checkScorerProblems,
	ScorerKindThreshold:  (*Eval).thresholdScorerProblems,
	ScorerKindSkillCheck: (*Eval).skillCheckScorerProblems,
	ScorerKindModel:      (*Eval).modelScorerProblems,
	ScorerKindHuman:      humanScorerProblems,
}

// humanScorerProblems: the operator chooses a human score from a set, a
// label scorer's labels or pass and fail; or, for a ratio over findings
// (LEG-1090), marks each finding real or false.
func humanScorerProblems(_ *Eval, at string, s Scorer) []*PathError {
	switch {
	case s.Findings != "" && s.Type != ScoreRatio:
		return scorerFail(at+".findings", "scorer %q: findings are a ratio scorer's, the share of findings marked real", s.Name)
	case s.Findings != "" && s.Findings != ScorerFindingsReview:
		return scorerFail(at+".findings", "scorer %q: findings is %s, not %q", s.Name, ScorerFindingsReview, s.Findings)
	case s.Findings == "" && s.Type != ScoreLabel && s.Type != ScorePass:
		return scorerFail(at+".type", "scorer %q: a human scorer's type is label or pass, or ratio with findings, not %q", s.Name, s.Type)
	}
	return nil
}

func scorerFail(path string, format string, args ...any) []*PathError {
	return []*PathError{within(path, fmt.Errorf(format, args...))}
}

func (e *Eval) scorerProblems(at string, s Scorer) []*PathError {
	if !evalNamePattern.MatchString(s.Name) {
		return scorerFail(at+".name", "%q is not a scorer name: use lower-case letters, digits, '.', '-' and '_'", s.Name)
	}
	if !slices.Contains(scorerKinds, s.Kind) {
		return scorerFail(at+".kind", "scorer %q: kind must be one of %s, not %q", s.Name, strings.Join(scorerKinds, ", "), s.Kind)
	}
	if !s.At.Run && s.At.Step == "" {
		return scorerFail(at+".at", "scorer %q needs at: run or at: {step: <id>}", s.Name)
	}
	if problems := foreignFieldProblems(at, s); len(problems) > 0 {
		return problems
	}
	if problems := scoreTypeProblems(at, s); len(problems) > 0 {
		return problems
	}
	if check := scorerKindChecks[s.Kind]; check != nil {
		return check(e, at, s)
	}
	return nil
}

// foreignFieldProblems refuses a field another kind of scorer takes.
func foreignFieldProblems(at string, s Scorer) []*PathError {
	own := map[string]bool{
		"check":      s.Check != nil,
		"metric":     s.Metric != "",
		"skill":      s.Skill != "",
		"script":     s.Script != "",
		"rubric":     s.Rubric != "",
		"sees":       len(s.Sees) > 0,
		"judge":      s.Judge != nil,
		"samples":    s.Samples != 0,
		"calibrates": s.Calibrates != "",
		"findings":   s.Findings != "",
	}
	allowed := scorerKindFields[s.Kind]
	for _, field := range sortedKeys(own) {
		if own[field] && !slices.Contains(allowed, field) {
			return scorerFail(at+"."+field, "scorer %q: %s is not a %s scorer's", s.Name, field, s.Kind)
		}
	}
	return nil
}

// checkFormTypes are the types a check or trace scorer of each form scores.
var checkFormTypes = map[string][]string{
	"schema":          {ScorePass},
	"count":           {ScorePass, ScoreAmount},
	"order":           {ScorePass},
	"overlap":         {ScoreRatio},
	"finding_overlap": {ScoreRatio},
	"condition":       {ScorePass},
}

// checkFormProblems checks each form of check.
var checkFormProblems = map[string]func(e *Eval, at string, s Scorer) []*PathError{
	"schema":          schemaCheckProblems,
	"count":           countCheckProblems,
	"order":           orderCheckProblems,
	"overlap":         (*Eval).overlapCheckProblems,
	"finding_overlap": (*Eval).findingOverlapCheckProblems,
	"condition":       conditionCheckProblems,
}

func (e *Eval) checkScorerProblems(at string, s Scorer) []*PathError {
	if s.Check == nil {
		return scorerFail(at+".check", "scorer %q needs its check", s.Name)
	}
	form := s.Check.Form()
	if form == "" {
		return scorerFail(at+".check", "scorer %q: a check is one of schema, count, order, overlap, finding_overlap or a condition", s.Name)
	}
	if s.Check.Of != "" && form != "schema" {
		return scorerFail(at+".check.of", "scorer %q: of goes inside its check", s.Name)
	}
	if problems := checkFormProblems[form](e, at, s); len(problems) > 0 {
		return problems
	}
	if types := checkFormTypes[form]; !slices.Contains(types, s.Type) {
		return scorerFail(at+".type", "scorer %q: a %s check scores a %s", s.Name, form, strings.Join(types, " or an "))
	}
	if s.Type == ScoreAmount && s.Unit != "count" {
		return scorerFail(at+".unit", "scorer %q: a count's amount is in count, not %s", s.Name, s.Unit)
	}
	return nil
}

func schemaCheckProblems(_ *Eval, at string, s Scorer) []*PathError {
	switch {
	case !safeRelativePath(s.Check.Schema):
		return scorerFail(at+".check.schema", "schema must be a path inside the eval's folder, not %q", s.Check.Schema)
	case s.Check.Of == "":
		return scorerFail(at+".check.of", "scorer %q: a schema check needs of, the path it checks", s.Name)
	}
	return nil
}

func countCheckProblems(_ *Eval, at string, s Scorer) []*PathError {
	c := s.Check.Count
	bounds := 0
	for _, b := range []*int{c.AtLeast, c.AtMost, c.Equals} {
		if b != nil {
			bounds++
		}
	}
	switch {
	case (c.Of == "") == (c.Tool == ""):
		return scorerFail(at+".check.count", "scorer %q: a count counts of (a path) or tool, one of them", s.Name)
	case c.Tool != "" && s.Kind != ScorerKindTrace:
		return scorerFail(at+".check.count.tool", "scorer %q: counting tool calls is a trace scorer's", s.Name)
	case bounds == 0:
		return scorerFail(at+".check.count", "scorer %q: a count needs at_least, at_most or equals", s.Name)
	}
	return nil
}

func orderCheckProblems(_ *Eval, at string, s Scorer) []*PathError {
	o := s.Check.Order
	switch {
	case (o.Of == "") == (len(o.Tools) == 0):
		return scorerFail(at+".check.order", "scorer %q: an order checks of (a path) or tools, one of them", s.Name)
	case len(o.Tools) > 0 && s.Kind != ScorerKindTrace:
		return scorerFail(at+".check.order.tools", "scorer %q: the order of tool calls is a trace scorer's", s.Name)
	case len(o.Tools) == 1:
		return scorerFail(at+".check.order.tools", "scorer %q: an order needs two tools or more", s.Name)
	case len(o.Tools) > 0 && (o.By != "" || o.Descending):
		return scorerFail(at+".check.order", "scorer %q: by and descending order the items at of, not tools", s.Name)
	case o.By != "":
		if _, err := ParsePath(o.By); err != nil {
			return scorerFail(at+".check.order.by", "scorer %q: by is a path in each item: %v", s.Name, err)
		}
	}
	return nil
}

func (e *Eval) overlapCheckProblems(at string, s Scorer) []*PathError {
	o := s.Check.Overlap
	if o.Reference == "" || o.Of == "" {
		return scorerFail(at+".check.overlap", "scorer %q: an overlap needs reference and of", s.Name)
	}
	if _, ok := e.References[o.Reference]; !ok {
		return scorerFail(at+".check.overlap.reference", "scorer %q: reference %q is not declared under references", s.Name, o.Reference)
	}
	for field, path := range map[string]string{"reference_key": o.ReferenceKey, "key": o.Key} {
		if path == "" {
			continue
		}
		if _, err := ParsePath(path); err != nil {
			return scorerFail(at+".check.overlap."+field, "scorer %q: %s is a path in each item: %v", s.Name, field, err)
		}
	}
	if o.Where != nil {
		err := o.Where.validate(func(field string) error {
			_, err := ParsePath(field)
			return err
		})
		if err != nil {
			return scorerFail(at+".check.overlap.where", "scorer %q: where is a condition over each reference item: %v", s.Name, err)
		}
	}
	return nil
}

func conditionCheckProblems(_ *Eval, at string, s Scorer) []*PathError {
	if err := s.Check.Condition.validate(func(string) error { return nil }); err != nil {
		return []*PathError{within(at+".check", fmt.Errorf("scorer %q: %w", s.Name, err))}
	}
	return nil
}

func (e *Eval) thresholdScorerProblems(at string, s Scorer) []*PathError {
	if !strings.HasPrefix(s.Metric, "trace.") {
		return scorerFail(at+".metric", "scorer %q: a threshold reads a cost metric under trace., not %q", s.Name, s.Metric)
	}
	field, ok := TraceFieldOf(s.Metric)
	if !ok || !field.Metric {
		return scorerFail(at+".metric", "scorer %q: %q is not a cost metric: %s", s.Name, s.Metric, strings.Join(costMetrics(), ", "))
	}
	switch {
	case s.Threshold == nil:
		return scorerFail(at+".threshold", "scorer %q: a threshold scorer needs its threshold", s.Name)
	case s.Type != ScorePass && s.Type != ScoreAmount:
		return scorerFail(at+".type", "scorer %q: a threshold scorer scores a pass or an amount", s.Name)
	case s.Type == ScoreAmount && s.Unit != field.Unit:
		return scorerFail(at+".unit", "scorer %q: %s is in %s, not %s", s.Name, s.Metric, field.Unit, s.Unit)
	}
	return nil
}

// costMetrics are the paths of the cost metrics.
func costMetrics() []string {
	var out []string
	for _, field := range traceFields {
		if field.Metric {
			out = append(out, field.Path)
		}
	}
	return out
}

func (e *Eval) skillCheckScorerProblems(at string, s Scorer) []*PathError {
	switch {
	case s.Skill == "" || s.Script == "":
		return scorerFail(at, "scorer %q needs the skill and the script in it", s.Name)
	case !safeRelativePath(s.Script):
		return scorerFail(at+".script", "script must be a path inside the skill, not %q", s.Script)
	case s.Type != ScorePass:
		return scorerFail(at+".type", "scorer %q: a skill_check scores a pass", s.Name)
	}
	return nil
}

func (e *Eval) modelScorerProblems(at string, s Scorer) []*PathError {
	switch {
	case s.Rubric == "":
		return scorerFail(at+".rubric", "scorer %q needs its rubric, a file beside the eval", s.Name)
	case !safeRelativePath(s.Rubric):
		return scorerFail(at+".rubric", "rubric must be a path inside the eval's folder, not %q", s.Rubric)
	case s.Judge == nil || s.Judge.Agent == "" || s.Judge.Tier == "":
		return scorerFail(at+".judge", "scorer %q needs judge: {agent, tier}", s.Name)
	case s.Judge.Blind != "" && s.Judge.Blind != JudgeBlindFull:
		return scorerFail(at+".judge.blind", "scorer %q: blind may only require full", s.Name)
	case s.Samples < 0 || s.Samples > MaxJudgeSamples:
		return scorerFail(at+".samples", "scorer %q: samples must be 1 to %d", s.Name, MaxJudgeSamples)
	case len(s.Sees) == 0:
		return scorerFail(at+".sees", "scorer %q: sees lists what the judge is shown", s.Name)
	}
	for i, seen := range s.Sees {
		if err := e.seenProblem(seen); err != nil {
			return []*PathError{within(fmt.Sprintf("%s.sees[%d]", at, i), fmt.Errorf("scorer %q: %w", s.Name, err))}
		}
	}
	if s.Calibrates != "" {
		if other := e.Scorer(s.Calibrates); other == nil || other.Kind != ScorerKindHuman {
			return scorerFail(at+".calibrates", "scorer %q: calibrates names a human scorer of this eval, not %q", s.Name, s.Calibrates)
		}
	}
	return nil
}

// seenProblem checks one of what a judge sees: outputs, inputs, artifacts,
// trace.summary, reference.<name> or steps.<id>.outputs/effects.
func (e *Eval) seenProblem(seen string) error {
	switch {
	case seen == "outputs" || seen == "inputs" || seen == "artifacts" || seen == "trace.summary":
		return nil
	case strings.HasPrefix(seen, "reference."):
		if _, ok := e.References[strings.TrimPrefix(seen, "reference.")]; ok {
			return nil
		}
		return fmt.Errorf("reference %q is not declared under references", strings.TrimPrefix(seen, "reference."))
	case strings.HasPrefix(seen, "steps."):
		parts := strings.Split(seen, ".")
		if len(parts) == 3 && (parts[2] == "outputs" || parts[2] == "effects") {
			return nil
		}
	}
	return fmt.Errorf("a judge sees outputs, inputs, artifacts, trace.summary, reference.<name> or steps.<id>.outputs, not %q", seen)
}

func scoreTypeProblems(at string, s Scorer) []*PathError {
	fail := func(path string, format string, args ...any) []*PathError {
		return []*PathError{within(path, fmt.Errorf(format, args...))}
	}
	switch s.Type {
	case ScorePass, ScoreRatio, ScoreLabel, ScoreAmount:
	default:
		return fail(at+".type", "scorer %q: type must be pass, ratio, label or amount, not %q", s.Name, s.Type)
	}
	if s.Type == ScoreLabel {
		if len(s.Labels) == 0 {
			return fail(at+".labels", "scorer %q: a label score needs its labels", s.Name)
		}
		seen := map[string]bool{}
		for _, label := range s.Labels {
			if label == "" || seen[label] {
				return fail(at+".labels", "scorer %q: labels must be non-empty and different", s.Name)
			}
			seen[label] = true
		}
		for _, label := range s.PassLabels {
			if !seen[label] {
				return fail(at+".pass_labels", "scorer %q: pass label %q is not one of its labels", s.Name, label)
			}
		}
	} else if len(s.Labels) > 0 || len(s.PassLabels) > 0 {
		return fail(at+".labels", "scorer %q: labels are a label score's", s.Name)
	}
	if s.Type == ScoreAmount {
		if !slices.Contains(ScoreUnits, s.Unit) {
			return fail(at+".unit", "scorer %q: an amount needs its unit: %s", s.Name, strings.Join(ScoreUnits, ", "))
		}
	} else if s.Unit != "" {
		return fail(at+".unit", "scorer %q: unit is an amount's", s.Name)
	}
	if s.Threshold != nil {
		if s.Threshold.empty() {
			return fail(at+".threshold", "scorer %q: a threshold needs gt, gte, lt or lte", s.Name)
		}
		if s.Kind != ScorerKindThreshold && s.Type != ScoreRatio && s.Type != ScoreAmount {
			return fail(at+".threshold", "scorer %q: a threshold derives the pass of a ratio or an amount", s.Name)
		}
	}
	return nil
}

// EvalEnv is what an eval is checked against beyond its own file: the
// workflows it may name, whether its file is in the XDG folder (the only
// place command references may come from), and its folder on disk, where
// its rubrics, schemas and fixture files are.
type EvalEnv struct {
	Workflows []*Definition
	XDG       bool
	Dir       string
}

// SubjectDefinition is the workflow the eval measures: the named one, or
// a pure eval's hidden workflow (source eval:<path>) built from its own
// steps. Nil when it names a workflow that is not there.
func (e *Eval) SubjectDefinition(workflows []*Definition) *Definition {
	if e.Subject.Inline() {
		return &Definition{
			SchemaVersion: SchemaVersion2, Name: "eval." + e.Name, Title: "Eval · " + e.Name,
			Inputs: e.Subject.Inputs, Outputs: e.Subject.Outputs, Steps: e.Subject.Steps,
			Source: "eval:" + e.Source,
		}
	}
	for _, definition := range workflows {
		if definition != nil && definition.Name == e.Subject.Workflow {
			return definition
		}
	}
	return nil
}

// envProblems are the problems the eval has against env: its subject and
// steps, the paths its scorers read, the files it names, and where its
// command references come from. Its warnings come apart.
func (e *Eval) envProblems(env EvalEnv) (problems []*PathError, warnings []*PathError) {
	add := func(path string, format string, args ...any) {
		problems = append(problems, within(path, fmt.Errorf(format, args...)))
	}
	for _, name := range sortedKeys(e.References) {
		ref := e.References[name]
		if ref.Command != "" && !env.XDG {
			add("references."+name+".command", "a command reference may only come from an eval in the XDG evals folder")
		}
		if ref.File != "" {
			if err := fileThere(env.Dir, ref.File); err != nil {
				add("references."+name+".file", "%v", err)
			}
		}
	}
	for i, c := range e.Cases {
		if c.Fixture.Files != "" && safeRelativePath(c.Fixture.Files) {
			if stat, err := os.Stat(filepath.Join(env.Dir, c.Fixture.Files)); err != nil || !stat.IsDir() {
				add(fmt.Sprintf("cases[%d].fixture.files", i), "fixture folder %q is not beside the eval", c.Fixture.Files)
			}
		}
		for j, page := range c.Fixture.Knowledge {
			if page.File != "" && safeRelativePath(page.File) {
				if err := fileThere(env.Dir, page.File); err != nil {
					add(fmt.Sprintf("cases[%d].fixture.knowledge[%d].file", i, j), "%v", err)
				}
			}
		}
	}
	for i, s := range e.Scorers {
		at := fmt.Sprintf("scorers[%d]", i)
		if s.Check != nil && s.Check.Form() == "schema" && safeRelativePath(s.Check.Schema) {
			if err := fileThere(env.Dir, s.Check.Schema); err != nil {
				add(at+".check.schema", "%v", err)
			}
		}
		if s.Kind == ScorerKindModel && safeRelativePath(s.Rubric) {
			if err := fileThere(env.Dir, s.Rubric); err != nil {
				add(at+".rubric", "%v", err)
			}
		}
	}

	subject := e.SubjectDefinition(env.Workflows)
	if subject == nil {
		add("subject.workflow", "workflow %q is not found", e.Subject.Workflow)
		return problems, warnings
	}
	if e.Subject.Inline() {
		subject.fromFile = true
		inner := subject.problems()
		subject.fromFile = false
		for _, problem := range inner {
			problems = append(problems, &PathError{Path: "subject." + problem.Path, Err: problem.Err})
		}
		if len(inner) > 0 {
			return problems, warnings
		}
	}
	find := func(path, id string) *Step {
		step, err := findEvalStep(subject.Steps, id)
		if err != nil {
			add(path, "%v", err)
		}
		return step
	}
	if e.Subject.Step != "" {
		step := find("subject.step", e.Subject.Step)
		if step != nil && slices.ContainsFunc(e.Variants, func(v Variant) bool { return v.Session != nil }) {
			if err := CheckSessionStep(*step); err != nil {
				add("subject.step", "%v", err)
			}
		}
		if step != nil && pinsAccount(*step) && e.overridesAgent() {
			warnings = append(warnings, within("subject.step", fmt.Errorf("step %q pins its account: a variant with an agent overrides it", e.Subject.Step)))
		}
	}
	for i, id := range e.Steps {
		if step := find(fmt.Sprintf("steps[%d]", i), id); step != nil && pinsAccount(*step) && e.overridesAgent() {
			warnings = append(warnings, within(fmt.Sprintf("steps[%d]", i), fmt.Errorf("step %q pins its account: a variant with an agent overrides it", id)))
		}
	}
	for i, c := range e.Cases {
		if err := validateTriggerInputs(c.Inputs, subject.Inputs); err != nil {
			problems = append(problems, within(fmt.Sprintf("cases[%d]", i), err))
			continue
		}
		for _, key := range sortedKeys(subject.Inputs) {
			if _, given := c.Inputs[key]; subject.Inputs[key].Required && !given && subject.Inputs[key].Default == nil {
				add(fmt.Sprintf("cases[%d].inputs", i), "case %q does not give the required input %q", c.Name, key)
			}
		}
	}
	for i, s := range e.Scorers {
		at := fmt.Sprintf("scorers[%d]", i)
		var step *Step
		if s.At.Step != "" {
			if step = find(at+".at.step", s.At.Step); step == nil {
				continue
			}
		}
		for _, read := range scorerPaths(s) {
			if err := e.pathProblem(read.path, s.Kind, subject, step); err != nil {
				problems = append(problems, within(at+"."+read.at, fmt.Errorf("scorer %q: %w", s.Name, err)))
			}
		}
	}
	return problems, warnings
}

func (e *Eval) overridesAgent() bool {
	for _, v := range e.Variants {
		if v.Agent != "" || v.Profile != "" {
			return true
		}
	}
	return false
}

// CheckSessionStep ensures a controlled trial owns the agent and its entire
// completion contract. Check the resolved step again at execution time.
func CheckSessionStep(step Step) error {
	if step.Type != "agent.run" || len(step.Outputs) > 0 || !slices.Equal(EffectiveWaitFor(step), []string{SignalComplete}) {
		return fmt.Errorf("controlled sessions require a fresh agent.run with default wait and no declared outputs")
	}
	for _, key := range []string{"on", "task", "repo", "working_dir", "scratch", "clone", "reuse"} {
		if _, ok := step.With[key]; ok {
			return fmt.Errorf("controlled session cannot set %s", key)
		}
	}
	return nil
}

// pinsAccount says the step names the account its agent uses.
func pinsAccount(step Step) bool {
	value, ok := step.With["account"]
	return ok && value != nil && value != ""
}

func fileThere(dir, rel string) error {
	stat, err := os.Stat(filepath.Join(dir, rel))
	if err != nil || !stat.Mode().IsRegular() {
		return fmt.Errorf("file %q is not beside the eval", rel)
	}
	return nil
}

// findEvalStep finds the step an eval names by ID anywhere in the
// subject, a loop's body included; an ID found twice must be given as
// its loop's ID, a slash and its own.
func findEvalStep(steps []Step, ref string) (*Step, error) {
	var found []*Step
	var walk func(steps []Step, parent string)
	walk = func(steps []Step, parent string) {
		for i := range steps {
			path := StepPath(parent, steps[i].ID)
			if steps[i].ID == ref || path == ref {
				found = append(found, &steps[i])
			}
			walk(steps[i].Steps, path)
		}
	}
	walk(steps, "")
	switch len(found) {
	case 0:
		return nil, fmt.Errorf("step %q is not in the subject workflow", ref)
	case 1:
		return found[0], nil
	}
	return nil, fmt.Errorf("step %q is in the subject more than once: name it by its loop, as loop/%s", ref, ref)
}

type scorerPath struct{ at, path string }

// scorerPaths are the paths a scorer reads, each with where it is said.
func scorerPaths(s Scorer) []scorerPath {
	var out []scorerPath
	if s.Metric != "" {
		out = append(out, scorerPath{"metric", s.Metric})
	}
	c := s.Check
	if c == nil {
		return out
	}
	if c.Of != "" {
		out = append(out, scorerPath{"check.of", c.Of})
	}
	if c.Count != nil && c.Count.Of != "" {
		out = append(out, scorerPath{"check.count.of", c.Count.Of})
	}
	if c.Order != nil && c.Order.Of != "" {
		out = append(out, scorerPath{"check.order.of", c.Order.Of})
	}
	if c.Overlap != nil && c.Overlap.Of != "" {
		out = append(out, scorerPath{"check.overlap.of", c.Overlap.Of})
	}
	if c.FindingOverlap != nil {
		out = append(out, scorerPath{"check.finding_overlap.of", c.FindingOverlap.Findings()})
	}
	if c.conditionSet() {
		c.Condition.eachField(func(field string) { out = append(out, scorerPath{"check", field}) })
	}
	return out
}

// pathProblem checks that a scorer's path reads something the subject
// declares: inputs.<name>, outputs.<name> (the run's, or at a step that
// step's), steps.<id>.outputs.<name>, steps.<id>.effects (a list of the
// step's effects, whatever is read in them), trace.<field> (one of
// TraceFields, or a tool's count) or reference.<name>. A trace scorer reads
// only trace., and a check scorer never does.
func (e *Eval) pathProblem(text, kind string, subject *Definition, at *Step) error {
	path, err := ParsePath(text)
	if err != nil {
		return err
	}
	parts := pathNames(path)
	if len(parts) == 0 {
		return fmt.Errorf("%q is not a path", text)
	}
	if kind == ScorerKindTrace && parts[0] != "trace" {
		return fmt.Errorf("a trace scorer reads trace., not %q", text)
	}
	if kind == ScorerKindCheck && parts[0] == "trace" {
		return fmt.Errorf("%q is a trace's: use kind: trace", text)
	}
	need := func(n int) error {
		if len(parts) < n {
			return fmt.Errorf("%q is not a whole path", text)
		}
		return nil
	}
	switch parts[0] {
	case "trace":
		if _, ok := traceFieldOfNames(parts); !ok {
			return fmt.Errorf("the trace offers no %q: it offers %s, and %s<tool>", text, strings.Join(tracePaths(), ", "), TraceToolCallsByName)
		}
	case "inputs":
		if err := need(2); err != nil {
			return err
		}
		if _, ok := subject.Inputs[parts[1]]; !ok {
			return fmt.Errorf("input %q is not declared by the subject", parts[1])
		}
	case "outputs":
		if err := need(2); err != nil {
			return err
		}
		if at == nil {
			if _, ok := subject.Outputs[parts[1]]; !ok {
				return fmt.Errorf("the subject declares no run output %q", parts[1])
			}
		} else if _, ok := readableOutputs(*at)[parts[1]]; !ok {
			if _, wild := readableOutputs(*at)[anyOutput]; !wild {
				return fmt.Errorf("step %q declares no output %q", at.ID, parts[1])
			}
		}
	case "steps":
		if err := need(3); err != nil {
			return err
		}
		step, err := findEvalStep(subject.Steps, parts[1])
		if err != nil {
			return err
		}
		switch parts[2] {
		case "effects":
			return nil
		case "outputs":
			if err := need(4); err != nil {
				return err
			}
			readable := readableOutputs(*step)
			if _, ok := readable[parts[3]]; !ok {
				if _, wild := readable[anyOutput]; !wild {
					return fmt.Errorf("step %q declares no output %q", parts[1], parts[3])
				}
			}
		default:
			return fmt.Errorf("a step's path reads its outputs or effects, not %q", parts[2])
		}
	case "reference":
		if err := need(2); err != nil {
			return err
		}
		if _, ok := e.References[parts[1]]; !ok {
			return fmt.Errorf("reference %q is not declared under references", parts[1])
		}
	case "review":
		if err := need(2); err != nil {
			return err
		}
		return reviewPathProblem(parts[1], subject, at)
	default:
		return fmt.Errorf("a scorer reads inputs, outputs, steps.<id>, trace, reference or review, not %q", text)
	}
	return nil
}
