package workflow

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Managed hooks a workflow turns off for the agents it starts (LEG-727):
// with.hooks_off on an agent step, and managed_hooks.off on the workflow.
// Every other hook an agent would get if started by hand, it gets. The
// engine knows no hooks: names are checked against this Legato's by
// ManagedHookDiagnostics.

// AllManagedHooks turns every managed hook off.
const AllManagedHooks = "all"

// ManagedHooks is a workflow's own switches of managed hooks.
type ManagedHooks struct {
	// Off are the hooks its agents are not given: all, or a list of names.
	Off any `yaml:"off" json:"off"`
}

// HooksOff are the managed hooks the workflow turns off for its agents.
func (d *Definition) HooksOff() []string {
	if d.ManagedHooks == nil {
		return nil
	}
	names, _ := HooksOffNames(d.ManagedHooks.Off)
	return names
}

var hooksOffField = Field{Name: "hooks_off", Kind: KindManagedHooks, Label: "Managed hooks off", Checked: true, Invalid: hooksOffInvalid,
	Description: "Managed hooks the step's agent is not given: a list of their names, or all. It has every other one"}

const hooksOffInvalid = "must be all, or a list of managed hooks' names, none empty or twice"

// hooksOffValid reports whether a value written in a file is all, or a
// list of different, non-empty names.
func hooksOffValid(value any) bool {
	if text, ok := value.(string); ok {
		return text == AllManagedHooks
	}
	list, ok := value.([]any)
	if !ok {
		return false
	}
	seen := map[string]bool{}
	for _, item := range list {
		name, ok := item.(string)
		name = strings.TrimSpace(name)
		if !ok || name == "" || seen[name] {
			return false
		}
		seen[name] = true
	}
	return true
}

// HooksOffNames reads a resolved hooks_off: all, a list of names, or a JSON
// list as text (a ${{ }} inside other text); nothing for an absent or empty
// one.
func HooksOffNames(value any) ([]string, error) {
	switch value := value.(type) {
	case nil:
		return nil, nil
	case []string:
		return slices.Clone(value), nil
	case []any:
		return hooksOffList(value)
	case string:
		text := strings.TrimSpace(value)
		if text == "" {
			return nil, nil
		}
		if text == AllManagedHooks {
			return []string{text}, nil
		}
		var list []any
		if json.Unmarshal([]byte(text), &list) == nil {
			return hooksOffList(list)
		}
	}
	return nil, fmt.Errorf("hooks_off %s", hooksOffInvalid)
}

// hooksOffList is a list's names, each once.
func hooksOffList(list []any) ([]string, error) {
	var names []string
	for _, item := range list {
		name, _ := item.(string)
		if name = strings.TrimSpace(name); name == "" {
			return nil, fmt.Errorf("hooks_off %s", hooksOffInvalid)
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names, nil
}

// ManagedHookDiagnostics warns of each name a workflow turns off that is
// none of this Legato's managed hooks: a warning, since a workflow file may
// be shared by Legatos that differ, and the name then does nothing.
func ManagedHookDiagnostics(data []byte, d *Definition, known []string) []Diagnostic {
	var root yaml.Node
	if d == nil || yaml.Unmarshal(data, &root) != nil {
		return nil
	}
	var out []Diagnostic
	check := func(path string, value any) {
		list, _ := value.([]any)
		for i, item := range list {
			name, _ := item.(string)
			if name = strings.TrimSpace(name); name == AllManagedHooks || slices.Contains(known, name) {
				continue
			}
			diagnostic := diagnosticAt(&root, fmt.Sprintf("%s[%d]", path, i), fmt.Sprintf("no managed hook named %q on this Legato (Settings › Agents › Managed hooks): turning it off does nothing here", name))
			diagnostic.Severity = SeverityWarning
			out = append(out, diagnostic)
		}
	}
	if d.ManagedHooks != nil {
		check("managed_hooks.off", d.ManagedHooks.Off)
	}
	eachStep(d.Steps, "steps", func(step Step, where string, _ []Step, _ map[string]any) {
		if spec, ok := catalogByType[step.Type]; ok {
			if _, takes := spec.Field(hooksOffField.Name); takes {
				check(where+".with."+hooksOffField.Name, step.With[hooksOffField.Name])
			}
		}
	})
	return out
}

// hooksOffProblem is what is wrong with the workflow's managed_hooks.
func (d *Definition) hooksOffProblem() error {
	if d.ManagedHooks == nil || hooksOffValid(d.ManagedHooks.Off) {
		return nil
	}
	return fmt.Errorf("managed_hooks off %s", hooksOffInvalid)
}
