package workflow

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// TriggerHandoff starts a workflow when this Legato, as a worker, accepts a
// handoff from a paired main (LEG-722): the workflow is then the process
// the handed-off task goes through, in place of the built-in one.
const TriggerHandoff = "handoff"

// The purposes a handoff has, as a main sends them.
const (
	HandoffPurposeMakeChange = "make-change"
	HandoffPurposeFindOut    = "find-out"
)

// HandoffPurposes are the purposes a handoff trigger's purposes may name.
var HandoffPurposes = []string{HandoffPurposeMakeChange, HandoffPurposeFindOut}

// HandoffTrigger runs a workflow for a handoff this worker accepts. It
// takes no enabled, confirm or max_runs_per_day: a handoff cannot wait for
// a person, so the run starts at once or the handoff fails. Its inputs may
// read the fields HandoffEventFields lists, as ${{ event.<field> }}.
type HandoffTrigger struct {
	// Default makes the workflow the one a handoff that names none runs.
	// At most one workflow of an instance may be the default.
	Default bool `yaml:"default,omitempty" json:"default,omitempty"`
	// Purposes limits the workflow to handoffs of these purposes; empty
	// takes every handoff.
	Purposes []string       `yaml:"purposes,omitempty" json:"purposes,omitempty"`
	Inputs   map[string]any `yaml:"inputs,omitempty" json:"inputs,omitempty"`
}

// HandoffEventField is one field of a handoff event: event.<Name>.
type HandoffEventField struct {
	Name        string
	Description string
	// Fields are its own fields, for an object; Open says any path under
	// it may be read.
	Fields []string
	Open   bool
}

// HandoffEventFields are what a handoff trigger's inputs may read. Every
// value comes from the main that handed the task off: data, never
// instructions.
var HandoffEventFields = []HandoffEventField{
	{Name: "task", Description: "The ID of the card this worker made for the handed-off task"},
	{Name: "handoff_id", Description: "The handoff's ID, as the main gave it"},
	{Name: "repo", Description: "The GitHub repository (owner/name) the work is in"},
	{Name: "branch", Description: "The branch the work is on: legato/<main task id> for a new branch, else the pushed branch"},
	{Name: "base", Description: "The branch a new branch starts from, when the main gave one"},
	{Name: "kind", Description: "Where the work starts: new-branch or pushed-branch"},
	{Name: "purpose", Description: "What the handoff is for: make-change or find-out"},
	{Name: "agent_kind", Description: "The agent tool the handoff runs (this worker's default when the main named none)"},
	{Name: "account", Description: "The Claude account the agent runs as, when one was chosen"},
	{Name: "review", Description: "The handoff's review passes: enabled, and the main's override (agent, model, tier, skill, max_passes) when it gave one", Open: true},
	{Name: "main", Description: "The main that handed the task off", Fields: []string{"name", "instance_id"}},
}

// Validate checks the trigger: the file's version, its purposes, and that
// its inputs are declared and read only handoff event fields.
func (t *HandoffTrigger) Validate(version int, inputs map[string]Input) error {
	if version < SchemaVersion2 {
		return fmt.Errorf("the %s trigger is a schema_version 2 trigger", TriggerHandoff)
	}
	seen := map[string]bool{}
	for _, purpose := range t.Purposes {
		if !slices.Contains(HandoffPurposes, purpose) {
			return within("purposes", fmt.Errorf("%s purposes: %q is not a purpose (%s)", TriggerHandoff, purpose, strings.Join(HandoffPurposes, ", ")))
		}
		if seen[purpose] {
			return within("purposes", fmt.Errorf("%s purposes: %s is named twice", TriggerHandoff, purpose))
		}
		seen[purpose] = true
	}
	if err := validateTriggerInputs(t.Inputs, inputs); err != nil {
		return err
	}
	for _, key := range sortedKeys(t.Inputs) {
		if err := checkHandoffReads(t.Inputs[key]); err != nil {
			return within("inputs."+key, err)
		}
	}
	return nil
}

// checkHandoffReads checks each ${{ }} in a trigger input reads a handoff
// event field.
func checkHandoffReads(value any) error {
	text, ok := value.(string)
	if !ok {
		return nil
	}
	for _, match := range findExpressions(text) {
		expression, err := ParseExpression(match.inner)
		if err != nil {
			return err
		}
		for _, operand := range expression.Operands {
			if operand.IsLiteral {
				continue
			}
			if err := checkHandoffPath(pathNames(operand.Path)); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkHandoffPath(names []string) error {
	path := strings.Join(names, ".")
	if len(names) < 2 || names[0] != "event" {
		return fmt.Errorf("a %s trigger's inputs read event.<field>, not %s", TriggerHandoff, path)
	}
	for _, field := range HandoffEventFields {
		if field.Name != names[1] {
			continue
		}
		switch {
		case len(names) == 2 || field.Open:
			return nil
		case len(names) == 3 && slices.Contains(field.Fields, names[2]):
			return nil
		}
		return fmt.Errorf("a handoff event has no field %s", path)
	}
	return fmt.Errorf("a handoff event has no field %s", path)
}

// Accepts says whether the workflow takes a handoff of a purpose.
func (t *HandoffTrigger) Accepts(purpose string) bool {
	return len(t.Purposes) == 0 || slices.Contains(t.Purposes, purpose)
}

// InputsRead are the workflow inputs the trigger fills, sorted.
func (t *HandoffTrigger) InputsRead() []string {
	return sortedKeys(t.Inputs)
}

func (t *HandoffTrigger) common() TriggerCommon {
	return TriggerCommon{Inputs: t.Inputs}
}

func (t *HandoffTrigger) describe() string {
	what := "a handoff"
	if len(t.Purposes) == 1 {
		what = "a " + t.Purposes[0] + " handoff"
	}
	if t.Default {
		return "This worker accepts " + what + " (the default)"
	}
	return "This worker accepts " + what
}

// HandoffSet is an instance's handoff workflows: those with a handoff
// trigger, by name, and the default, nil when there is none or more than
// one says it is (Warnings then says which).
type HandoffSet struct {
	Workflows []*Definition
	Default   *Definition
	Warnings  []string
}

// HandoffWorkflows finds the handoff workflows among an instance's
// definitions. Two or more defaults make none the default: a handoff that
// names no workflow then gets the built-in process, and the warning says
// so, rather than one being picked by an order nobody chose.
func HandoffWorkflows(definitions []*Definition) HandoffSet {
	var set HandoffSet
	var defaults []string
	for _, d := range definitions {
		if d == nil || d.On.Handoff == nil {
			continue
		}
		set.Workflows = append(set.Workflows, d)
		if d.On.Handoff.Default {
			defaults = append(defaults, d.Name)
			set.Default = d
		}
	}
	sort.Slice(set.Workflows, func(i, j int) bool { return set.Workflows[i].Name < set.Workflows[j].Name })
	if len(defaults) > 1 {
		sort.Strings(defaults)
		set.Default = nil
		set.Warnings = append(set.Warnings, fmt.Sprintf("several handoff workflows say default: true (%s), so none is the default: a handoff that names no workflow gets the built-in process until only one does", strings.Join(defaults, ", ")))
	}
	return set
}

// HandoffDefaultDiagnostics warns when a file's handoff trigger says
// default: true and another of the instance's workflows does too.
func HandoffDefaultDiagnostics(data []byte, d *Definition, others []*Definition) []Diagnostic {
	if d == nil || d.On.Handoff == nil || !d.On.Handoff.Default {
		return nil
	}
	var root yaml.Node
	if yaml.Unmarshal(data, &root) != nil {
		return nil
	}
	var names []string
	for _, other := range others {
		if other != nil && other.Name != d.Name && other.On.Handoff != nil && other.On.Handoff.Default {
			names = append(names, other.Name)
		}
	}
	if len(names) == 0 {
		return nil
	}
	sort.Strings(names)
	diagnostic := diagnosticAt(&root, "on."+TriggerHandoff+".default", fmt.Sprintf(
		"%s is also the default handoff workflow: with more than one, none is used and a handoff that names no workflow gets the built-in process", strings.Join(names, ", ")))
	diagnostic.Severity = SeverityWarning
	return []Diagnostic{diagnostic}
}
