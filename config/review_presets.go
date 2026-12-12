package config

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Review presets (LEG-1072): named sets of review modules, one or more per
// review stage, that a review loop is opened with. config reads and checks
// only their shape; which modules exist, their options and how presets
// resolve are the service's (the preset catalog, LEG-1073), since config
// imports nothing of Legato.

// DefaultReviewPreset is review_passes.preset when nothing sets it: the
// review pass Legato has always run.
const DefaultReviewPreset = "legato-v1"

// builtinReviewPresets are the names reserved for the presets built into
// Legato: legato-v1, the one there is, and the scoped presets to come (not
// presets yet; the service's builtinReviewPresets lists those there are).
// No preset in config.yaml or saved in Settings may take one.
var builtinReviewPresets = []string{DefaultReviewPreset, "scoped", "scoped+fingerprints", "scoped+groups", "scoped+nits"}

// BuiltinReviewPresetNames lists the reserved names of the built-in presets.
func BuiltinReviewPresetNames() []string { return slices.Clone(builtinReviewPresets) }

// ReviewStages are the keys of a preset's stages, in the order a pass runs
// them.
var reviewStages = []string{"skip", "baseline", "widening", "annotators", "partition", "prompt", "runner", "rules", "post_processors", "publisher"}

// ReviewStageNames lists the stage keys a preset may give, in run order.
func ReviewStageNames() []string { return slices.Clone(reviewStages) }

// ReviewPreset is one entry of review_passes.presets.
type ReviewPreset struct {
	Name        string `yaml:"name" json:"name"`
	Description string `yaml:"description,omitempty" json:"description,omitempty"`
	// Extends names another preset, built in or configured. A stage given
	// here replaces that whole stage of the preset it extends.
	Extends string `yaml:"extends,omitempty" json:"extends,omitempty"`
	// Stages maps a stage key (ReviewStageNames) to its modules.
	Stages map[string]ReviewStage `yaml:"stages,omitempty" json:"stages,omitempty"`
}

// ReviewStage is the modules of one stage, in order. It is written as one
// module or a list of them; a stage that takes one module (which the
// service checks) is read as a list of one.
type ReviewStage []ReviewModuleRef

// UnmarshalYAML reads a stage: a module, or a list of modules.
func (s *ReviewStage) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.SequenceNode {
		var ref ReviewModuleRef
		if err := node.Decode(&ref); err != nil {
			return err
		}
		*s = ReviewStage{ref}
		return nil
	}
	out := make(ReviewStage, 0, len(node.Content))
	for _, item := range node.Content {
		var ref ReviewModuleRef
		if err := item.Decode(&ref); err != nil {
			return err
		}
		out = append(out, ref)
	}
	*s = out
	return nil
}

// ReviewModuleRef names a review module, with its options. It is written
// as the module's name, or as {module, options}.
type ReviewModuleRef struct {
	Module  string         `yaml:"module" json:"module"`
	Options map[string]any `yaml:"options,omitempty" json:"options,omitempty"`
	// shapeErr is why the reference could not be read; validation reports
	// it with the reference's full key.
	shapeErr string
}

// UnmarshalYAML reads a module's name, or {module, options}. A reference
// of another shape is kept with why, for validation to report by its key.
func (r *ReviewModuleRef) UnmarshalYAML(node *yaml.Node) error {
	*r = ReviewModuleRef{}
	switch node.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content) && r.shapeErr == ""; i += 2 {
			if err := r.field(node.Content[i].Value, node.Content[i+1]); err != nil {
				return err
			}
		}
		return nil
	default:
		if !isYAMLString(node) {
			r.shapeErr = "want a module name or {module, options}"
			return nil
		}
		r.Module = node.Value
		return nil
	}
}

// isYAMLString says whether node is a string, not null, a number or another
// scalar.
func isYAMLString(node *yaml.Node) bool {
	return node.Kind == yaml.ScalarNode && node.ShortTag() == "!!str"
}

// field reads one field of {module, options}, noting a wrong shape in
// shapeErr.
func (r *ReviewModuleRef) field(key string, value *yaml.Node) error {
	switch key {
	case "module":
		if !isYAMLString(value) {
			r.shapeErr = "module must be a name"
			return nil
		}
		r.Module = value.Value
		return nil
	case "options":
		return r.options(value)
	default:
		r.shapeErr = fmt.Sprintf("unknown field %q; want module and options", key)
		return nil
	}
}

// options reads a reference's options: a map, or null for none.
func (r *ReviewModuleRef) options(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode && value.Tag == "!!null" {
		return nil
	}
	if value.Kind != yaml.MappingNode {
		r.shapeErr = "options must be a map"
		return nil
	}
	return value.Decode(&r.Options)
}

// MarshalYAML writes a module without options as its name.
func (r ReviewModuleRef) MarshalYAML() (any, error) {
	if len(r.Options) == 0 {
		return r.Module, nil
	}
	return struct {
		Module  string         `yaml:"module"`
		Options map[string]any `yaml:"options"`
	}{r.Module, r.Options}, nil
}

// validateReviewPresets checks review_passes.preset and the shape of
// review_passes.presets, and trims them. It does not check that a module
// exists, nor that extends names a preset: a file's preset may extend one
// saved in Settings, which is not there when the file alone is loaded.
func validateReviewPresets(rp *ReviewPassesConfig) error {
	rp.Preset = strings.TrimSpace(rp.Preset)
	if rp.Preset == "" {
		rp.Preset = DefaultReviewPreset
	}
	index := map[string]int{}
	for i := range rp.Presets {
		p := &rp.Presets[i]
		path := fmt.Sprintf("review_passes.presets[%d]", i)
		if err := checkReviewPresetName(path, p, index); err != nil {
			return err
		}
		index[strings.ToLower(p.Name)] = i
		if err := checkReviewPresetStages(path, p); err != nil {
			return err
		}
	}
	for i := range rp.Presets {
		if err := checkReviewPresetExtends(rp.Presets, index, i); err != nil {
			return err
		}
	}
	return nil
}

// checkReviewPresetName trims a preset's text fields and refuses a missing,
// built-in or repeated name.
func checkReviewPresetName(path string, p *ReviewPreset, index map[string]int) error {
	p.Name = strings.TrimSpace(p.Name)
	p.Description = strings.TrimSpace(p.Description)
	p.Extends = strings.TrimSpace(p.Extends)
	if p.Name == "" {
		return fmt.Errorf("%s.name is required", path)
	}
	if slices.ContainsFunc(builtinReviewPresets, func(b string) bool { return strings.EqualFold(b, p.Name) }) {
		return fmt.Errorf("%s.name %q is reserved for a built-in preset; choose another name", path, p.Name)
	}
	if _, seen := index[strings.ToLower(p.Name)]; seen {
		return fmt.Errorf("%s.name %q is given twice", path, p.Name)
	}
	return nil
}

// checkReviewPresetStages refuses an unknown stage key and a module reference
// of the wrong shape, in the stages' sorted order.
func checkReviewPresetStages(path string, p *ReviewPreset) error {
	stages := make([]string, 0, len(p.Stages))
	for stage := range p.Stages {
		stages = append(stages, stage)
	}
	sort.Strings(stages)
	for _, stage := range stages {
		if !slices.Contains(reviewStages, stage) {
			return fmt.Errorf("%s.stages.%s: unknown stage; want one of %s", path, stage, strings.Join(reviewStages, ", "))
		}
		for j := range p.Stages[stage] {
			if err := checkReviewModuleRef(fmt.Sprintf("%s.stages.%s[%d]", path, stage, j), &p.Stages[stage][j]); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkReviewModuleRef(path string, ref *ReviewModuleRef) error {
	if ref.shapeErr != "" {
		return fmt.Errorf("%s: %s", path, ref.shapeErr)
	}
	ref.Module = strings.TrimSpace(ref.Module)
	if ref.Module == "" {
		return fmt.Errorf("%s.module is required", path)
	}
	return nil
}

// checkReviewPresetExtends follows presets[i]'s extends chain and refuses it
// when it comes back to presets[i]. A loop that it only leads into is
// reported from one of the loop's own presets; a name it does not know ends
// the chain, since a saved preset may be the one extended.
func checkReviewPresetExtends(presets []ReviewPreset, index map[string]int, i int) error {
	p := presets[i]
	chain := []string{p.Name}
	seen := map[string]bool{strings.ToLower(p.Name): true}
	for next := p.Extends; next != ""; next = presets[index[strings.ToLower(next)]].Extends {
		j, ok := index[strings.ToLower(next)]
		if !ok {
			return nil
		}
		chain = append(chain, presets[j].Name)
		if j == i {
			return fmt.Errorf("review_passes.presets[%d].extends: %s extends itself: %s", i, p.Name, strings.Join(chain, " → "))
		}
		if seen[strings.ToLower(next)] {
			return nil
		}
		seen[strings.ToLower(next)] = true
	}
	return nil
}
