package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/cpave3/legato/config"
	"gopkg.in/yaml.v3"
)

// Settings › Review presets (LEG-1079): the catalog's presets with their
// text as YAML, and a saved preset written, checked and removed as YAML.
// A preset's YAML is its config.yaml entry without the name: description,
// extends and stages, the stages in the order a pass runs them.

// ReviewPresetListed is a catalog entry as Settings shows it: with its
// YAML. A built-in preset's YAML is its stages in full, or, for one that
// extends another, extends and the stages it replaces, so a copy of it
// still follows the one it extends.
type ReviewPresetListed struct {
	ReviewPresetEntry
	YAML string `json:"yaml"`
}

// ReviewPresetListing is every review preset, and the default one
// (review_passes.preset), which a loop that names none opens with.
type ReviewPresetListing struct {
	Default string               `json:"default"`
	Presets []ReviewPresetListed `json:"presets"`
}

// Listing is every review preset with its YAML, and the default.
func (c *ReviewPresetCatalog) Listing(ctx context.Context) (ReviewPresetListing, error) {
	cfg, err := c.settings.Effective(ctx)
	if err != nil {
		return ReviewPresetListing{}, err
	}
	out := ReviewPresetListing{Default: cfg.ReviewPasses.Preset, Presets: []ReviewPresetListed{}}
	if strings.TrimSpace(out.Default) == "" {
		out.Default = config.DefaultReviewPreset
	}
	texts := map[string]string{}
	builtins := builtinReviewPresets()
	for _, p := range builtins {
		if texts[strings.ToLower(p.Name)], err = builtinPresetYAML(p, builtins); err != nil {
			return ReviewPresetListing{}, err
		}
	}
	for _, p := range cfg.ReviewPasses.Presets {
		if texts[strings.ToLower(p.Name)], err = reviewPresetYAML(p.Description, p.Extends, configStageNodes(p.Stages)); err != nil {
			return ReviewPresetListing{}, err
		}
	}
	for _, e := range ReviewPresetsOf(cfg, c.modules()) {
		out.Presets = append(out.Presets, ReviewPresetListed{ReviewPresetEntry: e, YAML: texts[strings.ToLower(e.Name)]})
	}
	return out, nil
}

// reviewPresetFields are the fields a preset's YAML may give.
var reviewPresetFields = []string{"name", "description", "extends", "stages"}

// SaveYAML keeps the named preset, written as YAML, in the database,
// replacing a saved one of that name. Its YAML may give the name, which
// must then be the same. It is refused, with why, as Save refuses one, and
// when the text is not a preset's YAML: a preset that cannot be used is
// ErrReviewPresetInvalid, one config.yaml gives config.ErrEntryPinned.
func (c *ReviewPresetCatalog) SaveYAML(ctx context.Context, name, text, by string) error {
	return c.saveYAML(ctx, name, text, by, false)
}

// CreateYAML is SaveYAML for a new preset: a saved preset of that name,
// whatever its case, is ErrReviewPresetExists and is left as it is.
func (c *ReviewPresetCatalog) CreateYAML(ctx context.Context, name, text, by string) error {
	return c.saveYAML(ctx, name, text, by, true)
}

func (c *ReviewPresetCatalog) saveYAML(ctx context.Context, name, text, by string, create bool) error {
	name = strings.TrimSpace(name)
	fields, err := readReviewPresetYAML(name, text)
	if err != nil {
		return &reviewPresetInvalidError{reason: err.Error()}
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return &reviewPresetInvalidError{reason: fmt.Sprintf("review preset %q: %v", name, err)}
	}
	if create {
		entries, err := c.settings.db.SettingEntries(ctx)
		if err != nil {
			return err
		}
		for saved := range entries[reviewPresetList] {
			if strings.EqualFold(saved, name) {
				return fmt.Errorf("review preset %q: %w; edit it, or choose another name", saved, ErrReviewPresetExists)
			}
		}
	}
	err = c.settings.SetEntry(ctx, reviewPresetList, name, raw, by)
	if errors.Is(err, ErrEntryInvalid) && !errors.Is(err, ErrReviewPresetInvalid) {
		return &reviewPresetInvalidError{reason: err.Error()}
	}
	return err
}

// readReviewPresetYAML reads a preset's YAML into its fields, the name
// left out, refusing what is not a preset's shape.
func readReviewPresetYAML(name, text string) (map[string]any, error) {
	var fields map[string]any
	if err := yaml.Unmarshal([]byte(text), &fields); err != nil {
		var typeErr *yaml.TypeError
		if errors.As(err, &typeErr) {
			return nil, fmt.Errorf("review preset %q: want description, extends and stages", name)
		}
		return nil, fmt.Errorf("review preset %q: not YAML: %w", name, err)
	}
	if fields == nil {
		fields = map[string]any{}
	}
	for key := range fields {
		if !slices.Contains(reviewPresetFields, key) {
			return nil, fmt.Errorf("review preset %q: unknown field %q; want description, extends and stages", name, key)
		}
	}
	if given, ok := fields["name"]; ok {
		if s, isString := given.(string); !isString || !strings.EqualFold(strings.TrimSpace(s), name) {
			return nil, fmt.Errorf("review preset %q: its YAML names %q; rename it by saving a new preset", name, fmt.Sprint(given))
		}
		delete(fields, "name")
	}
	return fields, nil
}

// Delete removes a saved preset. It is refused for one config.yaml gives
// (config.ErrEntryPinned), and while the default preset names or extends
// it.
func (c *ReviewPresetCatalog) Delete(ctx context.Context, name string) error {
	return c.settings.DeleteEntry(ctx, reviewPresetList, strings.TrimSpace(name))
}

// stageNode is one stage of a preset's YAML: its config key and modules.
type stageNode struct {
	key  string
	refs config.ReviewStage
}

func configStageNodes(stages map[string]config.ReviewStage) []stageNode {
	var out []stageNode
	for _, key := range config.ReviewStageNames() {
		if refs, ok := stages[key]; ok {
			out = append(out, stageNode{key, refs})
		}
	}
	return out
}

func builtinStageNodes(p ReviewPreset) []stageNode {
	var out []stageNode
	for _, key := range config.ReviewStageNames() {
		choices, ok := p.Stages[reviewStageOfConfigKey[key]]
		if !ok {
			continue
		}
		refs := make(config.ReviewStage, 0, len(choices))
		for _, m := range choices {
			refs = append(refs, config.ReviewModuleRef{Module: m.Module, Options: m.Options})
		}
		out = append(out, stageNode{key, refs})
	}
	return out
}

// builtinPresetYAML is a built-in preset's YAML: its stages in full, or,
// when it extends another built-in, extends and only the stages that
// differ from that one's.
func builtinPresetYAML(p ReviewPreset, builtins []ReviewPreset) (string, error) {
	parent := builtinPresetAbout[p.Name].extends
	i := slices.IndexFunc(builtins, func(b ReviewPreset) bool { return b.Name == parent })
	if parent == "" || i < 0 {
		return reviewPresetYAML("", "", builtinStageNodes(p))
	}
	own := ReviewPreset{Name: p.Name, Stages: map[ReviewStage][]ReviewModuleChoice{}}
	for stage, choices := range p.Stages {
		if !reflect.DeepEqual(choices, builtins[i].Stages[stage]) {
			own.Stages[stage] = choices
		}
	}
	return reviewPresetYAML("", parent, builtinStageNodes(own))
}

// reviewPresetYAML writes a preset's YAML: a stage of one module as that
// module, a stage of several as a list.
func reviewPresetYAML(description, extends string, stages []stageNode) (string, error) {
	doc := &yaml.Node{Kind: yaml.MappingNode}
	add := func(key string, value *yaml.Node) {
		doc.Content = append(doc.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, value)
	}
	if description != "" {
		add("description", &yaml.Node{Kind: yaml.ScalarNode, Value: description})
	}
	if extends != "" {
		add("extends", &yaml.Node{Kind: yaml.ScalarNode, Value: extends})
	}
	if len(stages) > 0 {
		node := &yaml.Node{Kind: yaml.MappingNode}
		for _, s := range stages {
			value := &yaml.Node{}
			var stage any = []config.ReviewModuleRef(s.refs)
			if len(s.refs) == 1 {
				stage = s.refs[0]
			}
			if err := value.Encode(stage); err != nil {
				return "", fmt.Errorf("stage %s: %w", s.key, err)
			}
			node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: s.key}, value)
		}
		add("stages", node)
	}
	if len(doc.Content) == 0 {
		return "", nil
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return "", err
	}
	return buf.String(), nil
}
