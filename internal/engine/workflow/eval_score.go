package workflow

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
)

// Scoring a check, trace or threshold scorer (LEG-912, spec LEG-905 §
// Scorers): a pure function of what a run gave, which the eval service
// gathers (ScoreInput). A score that cannot be computed is unknown or an
// error with its reason, never a fail.

// The statuses of a score. Only a scored score counts; the others are shown
// beside the counts, never as fails.
const (
	ScorePending = "pending"
	ScoreScored  = "scored"
	ScoreUnknown = "unknown"
	ScoreError   = "error"
	ScoreSkipped = "skipped"
)

// The codes of a score in error.
const (
	// ScoreErrorBadPath: a path read nothing a check could score, or a file
	// the scorer names could not be read.
	ScoreErrorBadPath = "bad_path"
	// ScoreErrorBadScore: what a scorer gave is not a score of its type.
	ScoreErrorBadScore = "bad_score"
	// ScoreErrorReferenceUnreadable: a reference snapshot could not be read.
	ScoreErrorReferenceUnreadable = "reference_unreadable"
	// ScoreErrorJudgeFailed: a model scorer's judge gave no score.
	ScoreErrorJudgeFailed = "judge_failed"
	// ScoreErrorTimeout: scoring took too long. The sweep retries it once.
	ScoreErrorTimeout = "timeout"
)

// ScoreInput is what a scorer reads of one run, or of one step's final
// attempt.
type ScoreInput struct {
	// Roots are the scopes a path starts at: inputs, outputs (the run's, or
	// the step's), steps (each step's outputs and effects by ID),
	// trace (TraceFields) and reference (snapshots by name).
	Roots map[string]any
	// Unknown says why what a path reads is not known, by the path of a
	// trace field (trace.cost_usd, trace.tool_calls) or a root (reference):
	// its coverage and reason. A path under one is unknown, never missing.
	Unknown map[string]string
	// Partial says why only a part of what a path reads is known, by the
	// path of a trace field (trace.tool_calls, trace.tokens, trace.cost_usd):
	// its coverage and reason. Its value is what is known, a lower bound of
	// the whole (calls lost to a full ring, attempts with no usage, calls
	// with no price). A check over it is unknown unless that lower bound
	// alone settles it: a count's at_least met, an at_most or equals already
	// exceeded, a threshold's gt/gte met with no lt/lte, an lt/lte already
	// broken. A tool missing from a partial by_name is unknown, never 0.
	Partial map[string]string
	// Unreadable says why what a path reads could not be read, by the path
	// of a reference (reference.<name>) whose snapshot is gone or damaged:
	// a path under one is an error (reference_unreadable), never missing.
	Unreadable map[string]string
	// ToolCalls are the normalized names of the calls, in the order they
	// started, for an order of tools; nil when trace.tool_calls is unknown.
	ToolCalls []string
	// Dir is the eval file's folder, where a schema is.
	Dir string
	// LineIoU is the overlap of two findings' line ranges (each a start
	// and an end, lines counted from 1; a start of 0 is the end's line),
	// intersection over union: 0 when they share no line. The service
	// gives reviewscope's; a finding_overlap without it is an error.
	LineIoU func(aStart, aEnd, bStart, bEnd int) float64
	// Case is the case of the pure trial the run is, "" for any other
	// run. A finding_overlap counts a seeded finding that names a case
	// only on a trial of that case (LEG-1095).
	Case string
}

// ScoreOutcome is a scorer's result: its status, and when scored its value
// and derived pass. Reason says why, in words.
type ScoreOutcome struct {
	Status string
	Code   string
	Value  *float64
	Pass   *bool
	Reason string
	// Read are the paths it read, whose coverage the score keeps.
	Read []string
	// Evidence is what the check found, kept with the score's evidence:
	// a finding_overlap's matches and misses.
	Evidence map[string]any
}

// unknownError is a path whose value is not known.
type unknownError struct{ path, reason string }

func (e *unknownError) Error() string { return e.path + ": " + e.reason }

// unreadableError is a path whose snapshot could not be read.
type unreadableError struct{ path, reason string }

func (e *unreadableError) Error() string { return e.path + ": " + e.reason }

// badPathError is a path that read nothing a check could score.
type badPathError struct{ message string }

func (e *badPathError) Error() string { return e.message }

// ScoreScorer scores a check, trace or threshold scorer. Any other kind is
// the eval service's to score: it is unknown here.
func ScoreScorer(s Scorer, in ScoreInput) ScoreOutcome {
	reader := &scoreReader{in: in}
	var pass bool
	var value float64
	var reason string
	var err error
	switch s.Kind {
	case ScorerKindCheck, ScorerKindTrace:
		if s.Check == nil {
			return ScoreOutcome{Status: ScoreError, Code: ScoreErrorBadScore, Reason: "the scorer has no check"}
		}
		pass, value, reason, err = reader.check(s)
	case ScorerKindThreshold:
		pass, value, reason, err = reader.threshold(s)
	default:
		return ScoreOutcome{Status: ScoreUnknown, Reason: s.Kind + " is not scored from a run's facts"}
	}
	out := ScoreOutcome{Read: reader.read, Evidence: reader.evidence}
	var unknown *unknownError
	var unreadable *unreadableError
	var bad *badPathError
	switch {
	case errors.As(err, &unknown):
		out.Status, out.Reason = ScoreUnknown, unknown.Error()
	case errors.As(err, &unreadable):
		out.Status, out.Code, out.Reason = ScoreError, ScoreErrorReferenceUnreadable, unreadable.Error()
	case errors.As(err, &bad):
		out.Status, out.Code, out.Reason = ScoreError, ScoreErrorBadPath, bad.Error()
	case err != nil:
		out.Status, out.Code, out.Reason = ScoreError, ScoreErrorBadScore, err.Error()
	case reader.lowerBound != "" && s.Threshold != nil && s.Kind != ScorerKindThreshold && s.Type != ScorePass:
		// The value is a lower bound: its own threshold is scored only if
		// that bound settles it.
		held, settled := s.Threshold.settledByLowerBound(value)
		if !settled {
			out.Status, out.Reason = ScoreUnknown, fmt.Sprintf("%s: %s", reason, reader.lowerBound)
			break
		}
		out.Status, out.Reason = ScoreScored, reason
		pass = pass && held
		out.Value, out.Pass = &value, &pass
		if s.Type == ScoreRatio {
			out.Pass = &held
		}
	default:
		out.Status, out.Reason = ScoreScored, reason
		if s.Type == ScoreAmount && s.Threshold != nil && s.Kind != ScorerKindThreshold {
			pass = pass && s.Threshold.Passes(value)
		}
		if s.Type == ScorePass {
			value = 0
			if pass {
				value = 1
			}
		}
		out.Value, out.Pass = &value, &pass
		if s.Type == ScoreRatio {
			// A ratio's pass is derived from its threshold only; with none
			// it has no pass.
			out.Pass = nil
			if s.Threshold != nil {
				held := s.Threshold.Passes(value)
				out.Pass = &held
			}
		}
	}
	return out
}

// scoreReader reads paths of a ScoreInput, noting each.
type scoreReader struct {
	in   ScoreInput
	read []string
	// lowerBound is why the value scored is only a lower bound, when it is.
	lowerBound string
	// evidence is what a check found, for the score's evidence.
	evidence map[string]any
}

// value is what a path reads: an unknownError when it is not known, or
// known only in part, and exists false when it reads nothing.
func (r *scoreReader) value(text string) (any, bool, error) {
	value, ok, partial, err := r.bound(text)
	if err == nil && partial != "" {
		return nil, false, &unknownError{path: text, reason: partial}
	}
	return value, ok, err
}

// bound is what a path reads, with why it is known only in part when it
// is (its value then a lower bound of the whole).
func (r *scoreReader) bound(text string) (any, bool, string, error) {
	path, err := ParsePath(text)
	if err != nil {
		return nil, false, "", &badPathError{err.Error()}
	}
	r.read = append(r.read, text)
	names := pathNames(path)
	partial := ""
	for n := len(names); n >= 1; n-- {
		key := strings.Join(names[:n], ".")
		if reason, ok := r.in.Unknown[key]; ok {
			return nil, false, "", &unknownError{path: text, reason: reason}
		}
		if reason, ok := r.in.Unreadable[key]; ok {
			return nil, false, "", &unreadableError{path: text, reason: reason}
		}
		if reason, ok := r.in.Partial[key]; ok && partial == "" {
			partial = reason
		}
	}
	// A tool's name may hold a dot: everything after by_name. is its name.
	if tool, ok := strings.CutPrefix(strings.Join(names, "."), TraceToolCallsByName); ok && len(names) == len(path) && strings.Contains(tool, ".") {
		byName, found := reach(map[string]any(r.in.Roots), path[:3])
		if !found {
			return nil, false, partial, nil
		}
		object, _ := byName.(map[string]any)
		value, found := object[tool]
		return value, found, partial, nil
	}
	value, ok := reach(map[string]any(r.in.Roots), path)
	return value, ok, partial, nil
}

// must is a path's value, a badPathError when it reads nothing.
func (r *scoreReader) must(text string) (any, error) {
	value, ok, err := r.value(text)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, &badPathError{fmt.Sprintf("%s reads nothing", text)}
	}
	return value, nil
}

func (r *scoreReader) check(s Scorer) (bool, float64, string, error) {
	c := s.Check
	switch c.Form() {
	case "schema":
		return r.schema(c.Schema, c.Of)
	case "count":
		return r.count(*c.Count)
	case "order":
		return r.order(*c.Order)
	case "overlap":
		return r.overlap(*c.Overlap)
	case "finding_overlap":
		return r.findingOverlap(*c.FindingOverlap)
	}
	held, err := c.Condition.evaluate(func(field string) (any, bool, error) { return r.value(field) })
	if err != nil {
		return false, 0, "", err
	}
	return held, boolValue(held), "the condition " + holds(held), nil
}

func (r *scoreReader) schema(file, of string) (bool, float64, string, error) {
	value, err := r.must(of)
	if err != nil {
		return false, 0, "", err
	}
	data, err := os.ReadFile(filepath.Join(r.in.Dir, file))
	if err != nil {
		return false, 0, "", &badPathError{fmt.Sprintf("schema %s cannot be read: %v", file, err)}
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(data, &schema); err != nil {
		return false, 0, "", &badPathError{fmt.Sprintf("schema %s is not a JSON Schema: %v", file, err)}
	}
	resolved, err := schema.Resolve(&jsonschema.ResolveOptions{})
	if err != nil {
		return false, 0, "", &badPathError{fmt.Sprintf("schema %s does not resolve: %v", file, err)}
	}
	// The schema checks JSON: what a run gave, as JSON decodes it.
	encoded, err := json.Marshal(value)
	if err != nil {
		return false, 0, "", err
	}
	var instance any
	if err := json.Unmarshal(encoded, &instance); err != nil {
		return false, 0, "", err
	}
	if err := resolved.Validate(instance); err != nil {
		return false, 0, fmt.Sprintf("%s does not match %s: %v", of, file, err), nil
	}
	return true, 1, fmt.Sprintf("%s matches %s", of, file), nil
}

func (r *scoreReader) count(c CountCheck) (bool, float64, string, error) {
	var n int
	what := c.Of
	if c.Tool != "" {
		what = "calls of " + c.Tool
		count, ok, partial, err := r.bound(TraceToolCallsByName + c.Tool)
		if err != nil {
			return false, 0, "", err
		}
		if partial != "" {
			// The known calls are a lower bound: a tool missing from them is
			// not known to be uncalled.
			number, isNumber := numberOf(count)
			if !ok || !isNumber {
				return false, 0, "", &unknownError{path: TraceToolCallsByName + c.Tool, reason: partial}
			}
			n = int(number)
			exceeded := c.AtMost != nil && n > *c.AtMost || c.Equals != nil && n > *c.Equals
			met := c.AtMost == nil && c.Equals == nil && c.AtLeast != nil && n >= *c.AtLeast
			if !exceeded && !met {
				return false, 0, "", &unknownError{path: TraceToolCallsByName + c.Tool, reason: partial}
			}
			held := met
			r.lowerBound = partial
			return held, float64(n), fmt.Sprintf("at least %d %s (%s): %s %s", n, what, partial, countBounds(c), holds(held)), nil
		}
		if ok {
			number, isNumber := numberOf(count)
			if !isNumber {
				return false, 0, "", &badPathError{fmt.Sprintf("the count of %s is not a number", c.Tool)}
			}
			n = int(number)
		} else if _, known, err := r.value("trace.tool_calls"); err != nil {
			return false, 0, "", err
		} else if !known {
			return false, 0, "", &unknownError{path: "trace.tool_calls", reason: "not in the trace"}
		}
	} else {
		value, err := r.must(c.Of)
		if err != nil {
			return false, 0, "", err
		}
		list, ok := value.([]any)
		if !ok {
			return false, 0, "", &badPathError{fmt.Sprintf("%s is not a list", c.Of)}
		}
		n = len(list)
	}
	held := (c.AtLeast == nil || n >= *c.AtLeast) && (c.AtMost == nil || n <= *c.AtMost) && (c.Equals == nil || n == *c.Equals)
	return held, float64(n), fmt.Sprintf("%d %s: %s %s", n, what, countBounds(c), holds(held)), nil
}

func countBounds(c CountCheck) string {
	var bounds []string
	if c.AtLeast != nil {
		bounds = append(bounds, fmt.Sprintf("at least %d", *c.AtLeast))
	}
	if c.AtMost != nil {
		bounds = append(bounds, fmt.Sprintf("at most %d", *c.AtMost))
	}
	if c.Equals != nil {
		bounds = append(bounds, fmt.Sprintf("exactly %d", *c.Equals))
	}
	return strings.Join(bounds, " and ")
}

func (r *scoreReader) order(o OrderCheck) (bool, float64, string, error) {
	if len(o.Tools) > 0 {
		return r.toolOrder(o.Tools)
	}
	value, err := r.must(o.Of)
	if err != nil {
		return false, 0, "", err
	}
	list, ok := value.([]any)
	if !ok {
		return false, 0, "", &badPathError{fmt.Sprintf("%s is not a list", o.Of)}
	}
	keys := make([]any, len(list))
	for i, item := range list {
		key := item
		if o.By != "" {
			by, _ := ParsePath(o.By)
			if key, ok = reach(item, by); !ok {
				return false, 0, "", &badPathError{fmt.Sprintf("%s[%d] has no %s", o.Of, i, o.By)}
			}
		}
		keys[i] = key
	}
	direction := "ascending"
	if o.Descending {
		direction = "descending"
	}
	for i := 1; i < len(keys); i++ {
		order, ok := compareValues(keys[i-1], keys[i])
		if !ok {
			return false, 0, "", &badPathError{fmt.Sprintf("%s[%d] and [%d] cannot be compared", o.Of, i-1, i)}
		}
		if (order > 0 && !o.Descending) || (order < 0 && o.Descending) {
			return false, 0, fmt.Sprintf("%s is not in %s order: item %d is out of place", o.Of, direction, i), nil
		}
	}
	return true, 1, fmt.Sprintf("%s is in %s order", o.Of, direction), nil
}

// toolOrder checks that the first call of each tool came in the order
// listed; a tool never called breaks it.
func (r *scoreReader) toolOrder(tools []string) (bool, float64, string, error) {
	if _, _, err := r.value("trace.tool_calls"); err != nil {
		return false, 0, "", err
	}
	if r.in.ToolCalls == nil {
		return false, 0, "", &unknownError{path: "trace.tool_calls", reason: "the calls are not in the trace"}
	}
	last := -1
	for _, tool := range tools {
		first := slices.Index(r.in.ToolCalls, tool)
		switch {
		case first < 0:
			return false, 0, fmt.Sprintf("%s was never called", tool), nil
		case first < last:
			return false, 0, fmt.Sprintf("%s was first called before %s", tool, tools[slices.Index(tools, tool)-1]), nil
		}
		last = first
	}
	return true, 1, "first called in the order " + strings.Join(tools, ", "), nil
}

func (r *scoreReader) threshold(s Scorer) (bool, float64, string, error) {
	if s.Threshold == nil {
		return false, 0, "", errors.New("the scorer has no threshold")
	}
	value, found, partial, err := r.bound(s.Metric)
	if err != nil {
		return false, 0, "", err
	}
	if !found {
		return false, 0, "", &badPathError{fmt.Sprintf("%s reads nothing", s.Metric)}
	}
	number, ok := numberOf(value)
	if !ok {
		return false, 0, "", &badPathError{fmt.Sprintf("%s is not a number", s.Metric)}
	}
	if partial != "" {
		held, settled := s.Threshold.settledByLowerBound(number)
		if !settled {
			return false, 0, "", &unknownError{path: s.Metric, reason: partial}
		}
		r.lowerBound = partial
		return held, number, fmt.Sprintf("%s is at least %v (%s): %s %s", s.Metric, number, partial, s.Threshold.describe(), holds(held)), nil
	}
	held := s.Threshold.Passes(number)
	return held, number, fmt.Sprintf("%s is %v: %s %s", s.Metric, number, s.Threshold.describe(), holds(held)), nil
}

// settledByLowerBound is whether a threshold holds of every value at least
// bound, and whether bound alone settles it: an lt/lte it already breaks
// fails, and gt/gte it meets with no lt/lte passes.
func (t Threshold) settledByLowerBound(bound float64) (bool, bool) {
	if t.LT != nil && bound >= *t.LT || t.LTE != nil && bound > *t.LTE {
		return false, true
	}
	if t.LT == nil && t.LTE == nil && t.Passes(bound) {
		return true, true
	}
	return false, false
}

func (t Threshold) describe() string {
	var bounds []string
	for _, b := range []struct {
		op    string
		bound *float64
	}{{">", t.GT}, {">=", t.GTE}, {"<", t.LT}, {"<=", t.LTE}} {
		if b.bound != nil {
			bounds = append(bounds, fmt.Sprintf("%s %v", b.op, *b.bound))
		}
	}
	return strings.Join(bounds, " and ")
}

func holds(held bool) string {
	if held {
		return "holds"
	}
	return "does not hold"
}

func boolValue(b bool) float64 {
	if b {
		return 1
	}
	return 0
}
