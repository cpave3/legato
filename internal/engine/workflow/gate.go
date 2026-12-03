package workflow

import (
	"fmt"
	"strings"
)

// A gate that names its subject, a design (design:) or a plan (plan:), is
// that subject's decision and not a second one (LEG-780): the subject's
// verdict resolves the gate, and a choice on the gate records the same
// verdict on the subject. Its verdicts map says which option each verdict
// is; every option it offers must be one.

// The verdicts a bound gate's options stand for.
const (
	GateVerdictApprove = "approve"
	GateVerdictRevise  = "revise"
	GateVerdictReject  = "reject"
)

// GateApprove and GateRevise are the options a bound gate's approve and
// revise verdicts are when its verdicts map does not say; reject is
// GateStop.
const (
	GateApprove = "Approve"
	GateRevise  = "Revise"
)

// DefaultBoundGateOptions are a bound gate's options when it names none:
// with no revise option, Request changes on its subject is refused, since
// no step would revise it.
var DefaultBoundGateOptions = []string{GateApprove, GateStop}

// The subjects a gate can name, by its field.
const (
	GateSubjectDesign = "design"
	GateSubjectPlan   = "plan"
)

// GateVerdicts are the options a bound gate's verdicts are; Revise is
// empty when it offers none.
type GateVerdicts struct {
	Approve string `json:"approve"`
	Revise  string `json:"revise,omitempty"`
	Reject  string `json:"reject"`
}

// Option is the option a verdict is, or empty.
func (v GateVerdicts) Option(verdict string) string {
	switch verdict {
	case GateVerdictApprove:
		return v.Approve
	case GateVerdictRevise:
		return v.Revise
	case GateVerdictReject:
		return v.Reject
	}
	return ""
}

// Of is the verdict an option is, in any case, or empty.
func (v GateVerdicts) Of(option string) string {
	for _, verdict := range []string{GateVerdictApprove, GateVerdictRevise, GateVerdictReject} {
		if named := v.Option(verdict); named != "" && strings.EqualFold(named, option) {
			return verdict
		}
	}
	return ""
}

// GateSubject is the subject a gate's with names: its kind and ID, or
// empty for a gate that names none.
func GateSubject(with map[string]any) (kind, id string) {
	for _, field := range []string{GateSubjectDesign, GateSubjectPlan} {
		if named, _ := with[field].(string); strings.TrimSpace(named) != "" {
			return field, strings.TrimSpace(named)
		}
	}
	return "", ""
}

// GateVerdictsFor maps a bound gate's verdicts onto its options: declared,
// its with's verdicts (nil when it has none), over the defaults (Approve,
// Revise, Stop). Each verdict is named as the option is offered. A default
// revise the gate does not offer is none; anything else must be offered,
// approve and reject must be there, no option may be two verdicts, and
// every option must be a verdict.
func GateVerdictsFor(declared any, options []string) (GateVerdicts, error) {
	named, given, err := declaredVerdicts(declared)
	if err != nil {
		return GateVerdicts{}, err
	}
	placed := map[string]string{}
	taken := map[string]string{}
	for _, verdict := range []string{GateVerdictApprove, GateVerdictRevise, GateVerdictReject} {
		option := offeredOption(options, named[verdict])
		if option == "" && verdict == GateVerdictRevise && !given[verdict] {
			continue
		}
		if option == "" {
			return GateVerdicts{}, fmt.Errorf("a gate that names its design or plan must offer an option for %s: %q is not one of its options", verdict, named[verdict])
		}
		if other, twice := taken[strings.ToLower(option)]; twice {
			return GateVerdicts{}, fmt.Errorf("the option %q cannot be both %s and %s", option, other, verdict)
		}
		taken[strings.ToLower(option)], placed[verdict] = verdict, option
	}
	verdicts := GateVerdicts{Approve: placed[GateVerdictApprove], Revise: placed[GateVerdictRevise], Reject: placed[GateVerdictReject]}
	for _, option := range options {
		if verdicts.Of(option) == "" {
			return GateVerdicts{}, fmt.Errorf("the gate names its design or plan, so each option must be a verdict on it (see verdicts): %q is not a verdict", option)
		}
	}
	return verdicts, nil
}

// declaredVerdicts are the options each verdict names, the defaults with a
// with's verdicts over them, and which verdicts it gave.
func declaredVerdicts(declared any) (named map[string]string, given map[string]bool, err error) {
	named = map[string]string{GateVerdictApprove: GateApprove, GateVerdictRevise: GateRevise, GateVerdictReject: GateStop}
	given = map[string]bool{}
	if declared == nil {
		return named, given, nil
	}
	fields, ok := declared.(map[string]any)
	if !ok {
		return nil, nil, fmt.Errorf("verdicts must map approve, revise or reject to an option")
	}
	for verdict, value := range fields {
		option, ok := value.(string)
		if _, known := named[verdict]; !known || !ok || strings.TrimSpace(option) == "" {
			return nil, nil, fmt.Errorf("verdicts must map approve, revise or reject to an option, not %s", verdict)
		}
		named[verdict], given[verdict] = strings.TrimSpace(option), true
	}
	return named, given, nil
}

// offeredOption is the option of that name, in any case, as offered; empty
// when none is.
func offeredOption(options []string, name string) string {
	for _, option := range options {
		if strings.EqualFold(option, name) {
			return option
		}
	}
	return ""
}

// verdictsValid says whether a gate's verdicts value has the shape of a
// map of verdicts to options, or is a ${{ }}.
func verdictsValid(value any) bool {
	if text, ok := value.(string); ok {
		return HasExpression(text)
	}
	_, err := GateVerdictsFor(value, nil)
	// With no options, only the shape can be wrong; any other error is
	// about the options, which checkGateStep checks.
	return err == nil || !strings.HasPrefix(err.Error(), "verdicts must")
}

// checkGateStep checks a bound gate's verdicts against its options when
// both are written in the file.
func checkGateStep(step Step) error {
	if step.Type != GateStepType {
		return nil
	}
	if kind, _ := GateSubject(step.With); kind == "" {
		if _, given := step.With["verdicts"]; given {
			return within("with.verdicts", fmt.Errorf("with verdicts needs design or plan: a gate that names neither decides nothing else"))
		}
		return nil
	}
	options := DefaultBoundGateOptions
	if value, given := step.With["options"]; given {
		list, literal := value.([]any)
		if !literal {
			return nil
		}
		options = make([]string, 0, len(list))
		for _, item := range list {
			name, _ := item.(string)
			options = append(options, strings.TrimSpace(name))
		}
	}
	declared := step.With["verdicts"]
	if text, ok := declared.(string); ok && HasExpression(text) {
		return nil
	}
	if _, err := GateVerdictsFor(declared, options); err != nil {
		return within("with.options", err)
	}
	return nil
}
