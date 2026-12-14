package workflow

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Staged pure evals: a run screens wide and cheap, then goes deep only on
// the variants that pass. Each stage runs its cases (all, or a subset) ×
// variants × repeats, with its own variant fields over every variant's
// (StageVariant: a cheaper reviewer tier for the screen); a later stage
// runs, after the one before it ended, only the variants its gate lets on,
// and always the baseline variant (the one marked baseline, else the
// first), so there is something to compare against. An eval without
// stages runs as one stage of every case, variant and repeat.

// EvalStage is one stage of a staged pure eval.
type EvalStage struct {
	Name string `yaml:"name" json:"name"`
	// After is the stage before it: the one before it in the list, the
	// only order stages run in. The first stage names none.
	After string `yaml:"after,omitempty" json:"after,omitempty"`
	// Cases are the cases it runs, by name; every case when empty.
	Cases []string `yaml:"cases,omitempty" json:"cases,omitempty"`
	// Repeats is how many times each case × variant runs; the eval's
	// repeats when 0.
	Repeats int `yaml:"repeats,omitempty" json:"repeats,omitempty"`
	// Variant is laid over every variant in this stage.
	Variant *StageVariant `yaml:"variant,omitempty" json:"variant,omitempty"`
	// Gate decides which variants run in this stage, from the stage
	// before's scores; a stage after the first needs one.
	Gate StageGate `yaml:"gate,omitempty" json:"gate,omitempty"`
}

// StageVariant are the variant fields a stage lays over each variant's:
// the agent tool, a tier or a model, and an account. A field it names
// replaces the variant's; a tier or a model replaces both of the
// variant's (one chooses the other).
type StageVariant struct {
	Agent   string `yaml:"agent,omitempty" json:"agent,omitempty"`
	Tier    string `yaml:"tier,omitempty" json:"tier,omitempty"`
	Model   string `yaml:"model,omitempty" json:"model,omitempty"`
	Account string `yaml:"account,omitempty" json:"account,omitempty"`
}

// Apply is v in this stage: its fields laid over v's, its name kept.
func (s *StageVariant) Apply(v Variant) Variant {
	if s == nil {
		return v
	}
	if s.Agent != "" {
		v.Agent = s.Agent
	}
	if s.Tier != "" || s.Model != "" {
		v.Tier, v.Model = s.Tier, s.Model
	}
	if s.Account != "" {
		v.Account = s.Account
	}
	return v
}

// StageGate is a later stage's gate: rules, every one of which a variant
// must pass to run in the stage. In YAML it is one rule or a list.
type StageGate []GateRule

// GateRule is one rule of a gate, on one scorer's mean over the variant's
// scores in the stage before (its runs' scores at run, pass as 1 or 0).
// It is one of:
//   - {scorer, min_mean}: the mean is at least min_mean;
//   - {scorer, max_mean}: the mean is at most max_mean (a cost);
//   - {scorer, within: d}: the mean is at least the baseline's less d,
//     so a variant not clearly worse than the baseline goes on;
//   - {keep_top: n, by: scorer}: the variant's mean is among the n best
//     of the variants other than the baseline (ties kept).
type GateRule struct {
	Scorer  string   `yaml:"scorer,omitempty" json:"scorer,omitempty"`
	MinMean *float64 `yaml:"min_mean,omitempty" json:"min_mean,omitempty"`
	MaxMean *float64 `yaml:"max_mean,omitempty" json:"max_mean,omitempty"`
	Within  *float64 `yaml:"within,omitempty" json:"within,omitempty"`
	KeepTop int      `yaml:"keep_top,omitempty" json:"keep_top,omitempty"`
	By      string   `yaml:"by,omitempty" json:"by,omitempty"`
}

// UnmarshalYAML reads a gate as one rule or a list of rules.
func (g *StageGate) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.MappingNode {
		var rule GateRule
		if err := decodeKnown(node, &rule); err != nil {
			return err
		}
		*g = StageGate{rule}
		return nil
	}
	var rules []GateRule
	if err := decodeKnown(node, &rules); err != nil {
		return err
	}
	*g = rules
	return nil
}

// decodeKnown decodes a node refusing fields its type does not have, as
// the eval's own decoder does.
func decodeKnown(node *yaml.Node, out any) error {
	data, err := yaml.Marshal(node)
	if err != nil {
		return err
	}
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	return decoder.Decode(out)
}

// ScorerName is the scorer the rule reads.
func (r GateRule) ScorerName() string {
	if r.KeepTop > 0 {
		return r.By
	}
	return r.Scorer
}

// String says the rule in a few words.
func (r GateRule) String() string {
	switch {
	case r.KeepTop > 0:
		return fmt.Sprintf("the top %d by %s", r.KeepTop, r.By)
	case r.MinMean != nil:
		return fmt.Sprintf("%s mean at least %g", r.Scorer, *r.MinMean)
	case r.MaxMean != nil:
		return fmt.Sprintf("%s mean at most %g", r.Scorer, *r.MaxMean)
	case r.Within != nil:
		return fmt.Sprintf("%s mean within %g of the baseline's", r.Scorer, *r.Within)
	}
	return r.Scorer
}

// Staged says the eval runs in stages.
func (e *Eval) Staged() bool { return len(e.Stages) > 0 }

// BaselineVariant is the variant every stage runs, gate or not: the one
// marked baseline, else the one that changes nothing, else the first. ""
// for an eval with no variants.
func (e *Eval) BaselineVariant() string {
	for _, v := range e.Variants {
		if v.Baseline {
			return v.Name
		}
	}
	for _, v := range e.Variants {
		if v.IsBaseline() {
			return v.Name
		}
	}
	if len(e.Variants) > 0 {
		return e.Variants[0].Name
	}
	return ""
}

// StageNamed is the stage of a name, with its index; -1 for none.
func (e *Eval) StageNamed(name string) (EvalStage, int) {
	for i, s := range e.Stages {
		if s.Name == name {
			return s, i
		}
	}
	return EvalStage{}, -1
}

// StageCases are the cases a stage runs, in the eval's order.
func (e *Eval) StageCases(s EvalStage) []EvalCase {
	if len(s.Cases) == 0 {
		return e.Cases
	}
	var out []EvalCase
	for _, c := range e.Cases {
		if slices.Contains(s.Cases, c.Name) {
			out = append(out, c)
		}
	}
	return out
}

// StageRepeats is how many times a stage runs each case × variant.
func (e *Eval) StageRepeats(s EvalStage) int {
	if s.Repeats > 0 {
		return s.Repeats
	}
	return max(e.Repeats, 1)
}

// stageProblems are what a pure eval's stages say wrong on their own.
func (e *Eval) stageProblems() []*PathError {
	if len(e.Stages) == 0 {
		return nil
	}
	p := &stageChecks{e: e}
	if e.Kind != EvalPure {
		p.add("stages", "stages are a pure eval's: a live eval scores real runs")
		return p.problems
	}
	if e.Schedule != nil {
		p.add("stages", "a staged eval has no schedule yet: run it with legato eval run")
	}
	p.baselines()
	p.cases, p.scorers = map[string]bool{}, map[string]Scorer{}
	for _, c := range e.Cases {
		p.cases[c.Name] = true
	}
	for _, s := range e.Scorers {
		p.scorers[s.Name] = s
	}
	names := map[string]bool{}
	for i, stage := range e.Stages {
		at := fmt.Sprintf("stages[%d]", i)
		p.name(at, stage.Name, names)
		p.order(at, i, stage)
		p.shape(at, stage)
		p.gate(at, i, stage)
	}
	return p.problems
}

// stageChecks gathers a staged eval's problems.
type stageChecks struct {
	e        *Eval
	cases    map[string]bool
	scorers  map[string]Scorer
	problems []*PathError
}

func (p *stageChecks) add(path string, format string, args ...any) {
	p.problems = append(p.problems, within(path, fmt.Errorf(format, args...)))
}

// baselines refuses more than one variant marked baseline.
func (p *stageChecks) baselines() {
	seen := false
	for i, v := range p.e.Variants {
		if v.Baseline && seen {
			p.add(fmt.Sprintf("variants[%d].baseline", i), "only one variant is the baseline")
		}
		seen = seen || v.Baseline
	}
}

func (p *stageChecks) name(at, name string, names map[string]bool) {
	if !evalNamePattern.MatchString(name) {
		p.add(at+".name", "%q is not a stage name: use lower-case letters, digits, '.', '-' and '_'", name)
	} else if names[name] {
		p.add(at+".name", "stage %q is named twice", name)
	}
	names[name] = true
}

// order holds the stages to the order they are listed in.
func (p *stageChecks) order(at string, i int, stage EvalStage) {
	if i == 0 {
		if stage.After != "" {
			p.add(at+".after", "the first stage runs first: it comes after none")
		}
		return
	}
	if before := p.e.Stages[i-1].Name; stage.After != before {
		p.add(at+".after", "stage %q must name the stage before it, %q, in after: stages run in the order they are listed", stage.Name, before)
	}
}

// shape checks a stage's cases, repeats and variant.
func (p *stageChecks) shape(at string, stage EvalStage) {
	for j, name := range stage.Cases {
		if !p.cases[name] {
			p.add(fmt.Sprintf("%s.cases[%d]", at, j), "the eval has no case %q", name)
		}
	}
	if stage.Repeats < 0 || stage.Repeats > MaxEvalRepeats {
		p.add(at+".repeats", "repeats must be 1 to %d", MaxEvalRepeats)
	}
	v := stage.Variant
	if v == nil {
		return
	}
	if slices.ContainsFunc(p.e.Variants, func(v Variant) bool { return v.Profile != "" }) {
		p.add(at+".variant", "a stage's variant lays an agent, tier, model or account over each variant: an eval whose variants name a usage profile cannot take one")
	}
	if v.Model != "" && v.Tier != "" {
		p.add(at+".variant.model", "a stage gives a model or a tier, not both")
	} else if strings.ContainsAny(v.Model, " \t") {
		p.add(at+".variant.model", "%q is not a model", v.Model)
	}
}

// gate checks that only a later stage has a gate, and its rules.
func (p *stageChecks) gate(at string, i int, stage EvalStage) {
	if i == 0 && len(stage.Gate) > 0 {
		p.add(at+".gate", "the first stage has nothing before it to gate on")
	}
	if i > 0 && len(stage.Gate) == 0 {
		p.add(at+".gate", "stage %q needs a gate: which variants of %q go on", stage.Name, p.e.Stages[i-1].Name)
	}
	for j, rule := range stage.Gate {
		p.problems = append(p.problems, gateRuleProblems(fmt.Sprintf("%s.gate[%d]", at, j), rule, p.scorers)...)
	}
}

// gateRuleProblems are a gate rule's problems: its form, then its scorer.
func gateRuleProblems(at string, r GateRule, scorers map[string]Scorer) []*PathError {
	if err := gateRuleForm(r); err != nil {
		return []*PathError{within(at, err)}
	}
	if r.Within != nil && *r.Within < 0 {
		return []*PathError{within(at+".within", fmt.Errorf("within is how far under the baseline's mean a variant may be: 0 or more"))}
	}
	if err := gateScorerProblem(r.ScorerName(), scorers); err != nil {
		return []*PathError{within(at, err)}
	}
	return nil
}

// gateRuleForm says what is wrong with a rule's form: exactly one kind, and
// the scorer named as that kind names it.
func gateRuleForm(r GateRule) error {
	kinds := 0
	for _, set := range []bool{r.MinMean != nil, r.MaxMean != nil, r.Within != nil, r.KeepTop != 0} {
		if set {
			kinds++
		}
	}
	switch {
	case kinds != 1:
		return fmt.Errorf("a gate rule gives one of min_mean, max_mean, within or keep_top")
	case r.KeepTop != 0 && (r.KeepTop < 0 || r.By == "" || r.Scorer != ""):
		return fmt.Errorf("keep_top is a number of variants above 0, with by naming the scorer")
	case r.KeepTop == 0 && (r.Scorer == "" || r.By != ""):
		return fmt.Errorf("a gate rule names its scorer")
	}
	return nil
}

// gateScorerProblem says why a gate cannot read a scorer, nil when it can.
func gateScorerProblem(name string, scorers map[string]Scorer) error {
	s, ok := scorers[name]
	switch {
	case !ok:
		return fmt.Errorf("the eval has no scorer %q", name)
	case !s.At.Run:
		return fmt.Errorf("scorer %q scores at %s: a gate reads a scorer at run", name, s.At)
	case s.Type != ScorePass && s.Type != ScoreRatio && s.Type != ScoreAmount:
		return fmt.Errorf("scorer %q is a %s: a gate reads a mean, of a pass, ratio or amount", name, s.Type)
	case s.Kind == ScorerKindHuman:
		return fmt.Errorf("scorer %q is the operator's: a gate needs a score Legato makes when a trial ends", name)
	}
	return nil
}

// GateScore is one variant's mean over the stage before, for a gate: N
// scores (Mean nil with none).
type GateScore struct {
	Mean *float64
	N    int
}

// GateVerdict is what a gate decided for one variant.
type GateVerdict struct {
	Variant string `json:"variant"`
	Passed  bool   `json:"passed"`
	// Baseline: it goes on whatever the gate says.
	Baseline bool `json:"baseline,omitempty"`
	// Reason says why it was dropped, or kept as the baseline.
	Reason string `json:"reason,omitempty"`
	// Means are its means by scorer, as the gate read them.
	Means map[string]*float64 `json:"means,omitempty"`
	N     map[string]int      `json:"n,omitempty"`
}

// DecideGate applies a gate to the variants of the stage before, in their
// order: scores[variant][scorer] is each one's mean. The baseline always
// goes on; a variant with no score of a rule's scorer is dropped by that
// rule. It is pure.
func DecideGate(gate StageGate, variants []string, baseline string, scores map[string]map[string]GateScore) []GateVerdict {
	out := make([]GateVerdict, 0, len(variants))
	for _, v := range variants {
		verdict := GateVerdict{Variant: v, Passed: true, Means: map[string]*float64{}, N: map[string]int{}}
		var failed []string
		for _, rule := range gate {
			name := rule.ScorerName()
			score := scores[v][name]
			verdict.Means[name], verdict.N[name] = score.Mean, score.N
			if ok, why := passesRule(rule, v, baseline, variants, scores); !ok {
				failed = append(failed, why)
			}
		}
		switch {
		case v == baseline:
			verdict.Baseline = true
			if len(failed) > 0 {
				verdict.Reason = "the baseline goes on whatever the gate says"
			}
		case len(failed) > 0:
			verdict.Passed, verdict.Reason = false, strings.Join(failed, "; ")
		}
		out = append(out, verdict)
	}
	return out
}

func passesRule(rule GateRule, variant, baseline string, variants []string, scores map[string]map[string]GateScore) (bool, string) {
	name := rule.ScorerName()
	mean := scores[variant][name].Mean
	switch {
	case mean == nil:
		return false, fmt.Sprintf("no %s score", name)
	case rule.MinMean != nil && *mean < *rule.MinMean:
		return false, fmt.Sprintf("%s mean %s is under %g", name, formatMean(*mean), *rule.MinMean)
	case rule.MaxMean != nil && *mean > *rule.MaxMean:
		return false, fmt.Sprintf("%s mean %s is over %g", name, formatMean(*mean), *rule.MaxMean)
	case rule.Within != nil:
		return withinBaseline(*mean, *rule.Within, name, scores[baseline][name].Mean)
	case rule.KeepTop > 0:
		return inTop(*mean, rule.KeepTop, name, baseline, variants, scores)
	}
	return true, ""
}

// withinBaseline says whether a mean is no more than within under the
// baseline's; with no baseline mean there is nothing to compare against,
// so it is not clearly worse.
func withinBaseline(mean, within float64, name string, base *float64) (bool, string) {
	if base == nil || mean >= *base-within-1e-9 {
		return true, ""
	}
	return false, fmt.Sprintf("%s mean %s is more than %g under the baseline's %s", name, formatMean(mean), within, formatMean(*base))
}

// inTop says whether a mean is among the n best of the variants other
// than the baseline (ties kept).
func inTop(mean float64, n int, name, baseline string, variants []string, scores map[string]map[string]GateScore) (bool, string) {
	var others []float64
	for _, v := range variants {
		if m := scores[v][name].Mean; v != baseline && m != nil {
			others = append(others, *m)
		}
	}
	sort.Sort(sort.Reverse(sort.Float64Slice(others)))
	if len(others) <= n || mean >= others[n-1]-1e-9 {
		return true, ""
	}
	return false, fmt.Sprintf("%s mean %s is not in the top %d", name, formatMean(mean), n)
}

func formatMean(v float64) string {
	return fmt.Sprintf("%.3g", math.Round(v*1000)/1000)
}
