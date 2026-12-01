package workflow

import (
	"strings"

	"gopkg.in/yaml.v3"
)

// SkillOf is the managed skill a step runs, by name, as the file says it:
// "" for a step that runs none. It may be an expression.
func SkillOf(step Step) string {
	if step.Type != "agent.message" {
		return ""
	}
	name, _ := step.With["skill"].(string)
	return strings.TrimSpace(name)
}

// SkillDiagnostics are the errors of the skills a definition's steps name:
// problem says what is wrong with one on this Legato, "" when agents are
// given it. A skill named by an expression is checked when its step runs.
func SkillDiagnostics(data []byte, d *Definition, problem func(name string) string) []Diagnostic {
	var root yaml.Node
	if d == nil || yaml.Unmarshal(data, &root) != nil {
		return nil
	}
	var out []Diagnostic
	eachStep(d.Steps, "steps", func(step Step, where string, _ []Step, _ map[string]any) {
		name := SkillOf(step)
		if name == "" || HasExpression(name) {
			return
		}
		if message := problem(name); message != "" {
			out = append(out, diagnosticAt(&root, where+".with.skill", message))
		}
	})
	return out
}
