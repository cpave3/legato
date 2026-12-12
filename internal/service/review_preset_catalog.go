package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/cpave3/legato/config"
)

// The review preset catalog (LEG-1073): every review preset a loop may open
// with, built in, from config.yaml or saved in Settings, each resolved
// against the review modules and checked. Config presets and saved ones are
// both entries of review_passes.presets (config.yaml's pinned, the
// database's in setting_entries); the catalog reads the effective
// configuration at each call, since both review_passes keys are live.

// ReviewPresetSource is where a review preset comes from.
type ReviewPresetSource string

const (
	ReviewPresetBuiltin    ReviewPresetSource = "builtin"
	ReviewPresetFromConfig ReviewPresetSource = "config"
	ReviewPresetSaved      ReviewPresetSource = "saved"
)

var (
	// ErrReviewPresetNotFound: no review preset has the name.
	ErrReviewPresetNotFound = errors.New("no such review preset")
	// ErrReviewPresetInvalid: the review preset is there but cannot be used.
	ErrReviewPresetInvalid = errors.New("invalid review preset")
)

// reviewPresetList is the review_passes.presets entry list.
const reviewPresetList = "review_passes.presets"

// reviewStageOfConfigKey maps a preset's stage key in config.yaml
// (config.ReviewStageNames) to its review stage. The review stages' names
// are in every preset's canonical form, so the keys are mapped rather than
// the names changed.
var reviewStageOfConfigKey = map[string]ReviewStage{
	"skip":            ReviewSkipStage,
	"baseline":        ReviewBaselineStage,
	"widening":        ReviewWideningStage,
	"annotators":      ReviewFileAnnotatorsStage,
	"partition":       ReviewPartitionStage,
	"prompt":          ReviewPromptSectionsStage,
	"runner":          ReviewerRunnerStage,
	"rules":           ReviewSubmissionRulesStage,
	"post_processors": ReviewFindingPostProcessorsStage,
	"publisher":       ReviewPublisherStage,
}

// reviewStageForKey is a config stage key's review stage; a key that maps
// to none is kept as it is, for Resolve to refuse as unknown.
func reviewStageForKey(key string) ReviewStage {
	if stage, ok := reviewStageOfConfigKey[key]; ok {
		return stage
	}
	return ReviewStage(key)
}

// builtinReviewPresets are the review presets built into Legato.
func builtinReviewPresets() []ReviewPreset { return []ReviewPreset{LegatoV1ReviewPreset()} }

// ReviewPresetEntry is one preset of the catalog: where it comes from, and
// whether it can be used. Digest and Preset are set only when it is Valid;
// Reason says why it is not.
type ReviewPresetEntry struct {
	Name        string               `json:"name"`
	Description string               `json:"description,omitempty"`
	Extends     string               `json:"extends,omitempty"`
	Source      ReviewPresetSource   `json:"source"`
	Valid       bool                 `json:"valid"`
	Reason      string               `json:"reason,omitempty"`
	Digest      string               `json:"digest,omitempty"`
	Preset      ResolvedReviewPreset `json:"-"`
}

// reviewPresetInvalidError is a preset that cannot be used, with why.
type reviewPresetInvalidError struct{ reason string }

func (e *reviewPresetInvalidError) Error() string        { return e.reason }
func (e *reviewPresetInvalidError) Is(target error) bool { return target == ErrReviewPresetInvalid }

// ReviewPresetsOf is every review preset cfg holds, resolved against reg:
// the built-ins, then review_passes.presets in cfg's order (config.yaml's,
// then the saved ones).
func ReviewPresetsOf(cfg *config.Config, reg *ReviewModuleRegistry) []ReviewPresetEntry {
	b := newReviewPresetBuilder(cfg)
	var out []ReviewPresetEntry
	for _, p := range b.builtins {
		out = append(out, checkedReviewPreset(ReviewPresetEntry{Name: p.Name, Source: ReviewPresetBuiltin}, p, nil, reg))
	}
	for _, c := range cfg.ReviewPasses.Presets {
		e := ReviewPresetEntry{Name: c.Name, Description: c.Description, Extends: c.Extends, Source: ReviewPresetSaved}
		if cfg.PinnedEntry(reviewPresetList, c.Name) {
			e.Source = ReviewPresetFromConfig
		}
		p, err := b.preset(c.Name)
		out = append(out, checkedReviewPreset(e, p, err, reg))
	}
	return out
}

// checkedReviewPreset resolves p into e, or says why it cannot be.
func checkedReviewPreset(e ReviewPresetEntry, p ReviewPreset, err error, reg *ReviewModuleRegistry) ReviewPresetEntry {
	if err == nil {
		e.Preset, err = reg.Resolve(p)
	}
	if err != nil {
		e.Reason = err.Error()
		e.Preset = ResolvedReviewPreset{}
		return e
	}
	e.Valid, e.Digest = true, e.Preset.Digest()
	return e
}

// reviewPresetBuilder makes a configured preset's full form, following its
// extends.
type reviewPresetBuilder struct {
	builtins []ReviewPreset
	configs  map[string]config.ReviewPreset
}

func newReviewPresetBuilder(cfg *config.Config) *reviewPresetBuilder {
	b := &reviewPresetBuilder{builtins: builtinReviewPresets(), configs: map[string]config.ReviewPreset{}}
	for _, c := range cfg.ReviewPasses.Presets {
		b.configs[strings.ToLower(c.Name)] = c
	}
	return b
}

// preset is the named configured preset in full: the stages of the preset
// it extends, with each stage it gives replacing that whole stage.
func (b *reviewPresetBuilder) preset(name string) (ReviewPreset, error) {
	stages, err := b.stagesOf(name, map[string]bool{})
	if err != nil {
		return ReviewPreset{}, err
	}
	return ReviewPreset{Name: b.configs[strings.ToLower(name)].Name, Version: 1, Stages: stages}, nil
}

// stagesOf is a preset's stages in full, built in or configured; seen are
// the presets already on the extends chain.
func (b *reviewPresetBuilder) stagesOf(name string, seen map[string]bool) (map[ReviewStage][]ReviewModuleChoice, error) {
	for _, p := range b.builtins {
		if strings.EqualFold(p.Name, name) {
			return maps.Clone(p.Stages), nil
		}
	}
	key := strings.ToLower(name)
	c, ok := b.configs[key]
	if !ok {
		return nil, ErrReviewPresetNotFound
	}
	if seen[key] {
		return nil, fmt.Errorf("review preset %q extends itself", c.Name)
	}
	seen[key] = true
	stages, err := b.parentStages(c, seen)
	if err != nil {
		return nil, err
	}
	for k, refs := range c.Stages {
		stages[reviewStageForKey(k)] = reviewModuleChoices(refs)
	}
	return stages, nil
}

// parentStages are the stages of the preset c extends; none when it
// extends nothing.
func (b *reviewPresetBuilder) parentStages(c config.ReviewPreset, seen map[string]bool) (map[ReviewStage][]ReviewModuleChoice, error) {
	if c.Extends == "" {
		return map[ReviewStage][]ReviewModuleChoice{}, nil
	}
	stages, err := b.stagesOf(c.Extends, seen)
	if errors.Is(err, ErrReviewPresetNotFound) {
		return nil, fmt.Errorf("review preset %q: extends %q, which is no review preset", c.Name, c.Extends)
	}
	return stages, err
}

func reviewModuleChoices(refs config.ReviewStage) []ReviewModuleChoice {
	out := make([]ReviewModuleChoice, 0, len(refs))
	for _, r := range refs {
		out = append(out, ReviewModuleChoice{Module: r.Module, Options: r.Options})
	}
	return out
}

// findReviewPreset is the catalog's preset of a name, ignoring case.
func findReviewPreset(list []ReviewPresetEntry, name string) (ReviewPresetEntry, bool) {
	for _, e := range list {
		if strings.EqualFold(e.Name, strings.TrimSpace(name)) {
			return e, true
		}
	}
	return ReviewPresetEntry{}, false
}

// ResolveReviewPresetIn is the named preset of cfg resolved against reg;
// with no name, review_passes.preset's. An unknown name is
// ErrReviewPresetNotFound, a preset that cannot be used
// ErrReviewPresetInvalid with why.
func ResolveReviewPresetIn(cfg *config.Config, reg *ReviewModuleRegistry, name string) (ResolvedReviewPreset, error) {
	if strings.TrimSpace(name) == "" {
		name = cfg.ReviewPasses.Preset
	}
	if strings.TrimSpace(name) == "" {
		name = config.DefaultReviewPreset
	}
	e, ok := findReviewPreset(ReviewPresetsOf(cfg, reg), name)
	if !ok {
		return ResolvedReviewPreset{}, fmt.Errorf("review preset %q: %w", name, ErrReviewPresetNotFound)
	}
	if !e.Valid {
		return ResolvedReviewPreset{}, &reviewPresetInvalidError{reason: e.Reason}
	}
	return e.Preset, nil
}

// CheckDefaultReviewPreset refuses a configuration whose
// review_passes.preset names a preset that is not there or cannot be used:
// Legato does not start with one.
func CheckDefaultReviewPreset(cfg *config.Config, reg *ReviewModuleRegistry) error {
	if _, err := ResolveReviewPresetIn(cfg, reg, ""); err != nil {
		return fmt.Errorf("review_passes.preset: %w", err)
	}
	return nil
}

// ReviewPresetCatalog gives the review presets, read from the effective
// configuration at each call.
type ReviewPresetCatalog struct {
	settings *SettingsService
	// modules is the registry presets resolve against.
	modules func() *ReviewModuleRegistry
}

// NewReviewPresetCatalog reads and saves presets through settings, against
// the built-in review modules.
func NewReviewPresetCatalog(settings *SettingsService) *ReviewPresetCatalog {
	return &ReviewPresetCatalog{settings: settings, modules: BuiltinReviewModules}
}

// List is every review preset, with its source, digest and whether it can
// be used.
func (c *ReviewPresetCatalog) List(ctx context.Context) ([]ReviewPresetEntry, error) {
	cfg, err := c.settings.Effective(ctx)
	if err != nil {
		return nil, err
	}
	return ReviewPresetsOf(cfg, c.modules()), nil
}

// Resolve is the named preset resolved; with no name, the default
// (review_passes.preset). See ResolveReviewPresetIn.
func (c *ReviewPresetCatalog) Resolve(ctx context.Context, name string) (ResolvedReviewPreset, error) {
	cfg, err := c.settings.Effective(ctx)
	if err != nil {
		return ResolvedReviewPreset{}, err
	}
	return ResolveReviewPresetIn(cfg, c.modules(), name)
}

// Save keeps a preset in the database, as an entry of
// review_passes.presets. It is refused, with why, when config.yaml gives a
// preset of its name (config.ErrEntryPinned), when its shape is wrong, and
// when it could not be used.
func (c *ReviewPresetCatalog) Save(ctx context.Context, p config.ReviewPreset, by string) error {
	name := strings.TrimSpace(p.Name)
	raw, err := json.Marshal(storedReviewPreset{Description: p.Description, Extends: p.Extends, Stages: p.Stages})
	if err != nil {
		return err
	}
	if _, err := c.settings.CheckEntry(ctx, reviewPresetList, name, raw); err != nil {
		return err
	}
	if err := c.check(ctx, name, p); err != nil {
		return err
	}
	return c.settings.SetEntry(ctx, reviewPresetList, name, raw, by)
}

// check refuses p when the catalog, with p in place of any saved preset of
// its name, could not use it.
func (c *ReviewPresetCatalog) check(ctx context.Context, name string, p config.ReviewPreset) error {
	cfg, err := c.settings.Effective(ctx)
	if err != nil {
		return err
	}
	p.Name = name
	presets := []config.ReviewPreset{}
	for _, have := range cfg.ReviewPasses.Presets {
		if !strings.EqualFold(have.Name, name) {
			presets = append(presets, have)
		}
	}
	cfg.ReviewPasses.Presets = append(presets, p)
	if e, ok := findReviewPreset(ReviewPresetsOf(cfg, c.modules()), name); ok && !e.Valid {
		return &reviewPresetInvalidError{reason: e.Reason}
	}
	return nil
}

// storedReviewPreset is a preset as the database keeps it: config.yaml's
// shape, its name in the entry's key.
type storedReviewPreset struct {
	Description string                        `json:"description,omitempty"`
	Extends     string                        `json:"extends,omitempty"`
	Stages      map[string]config.ReviewStage `json:"stages,omitempty"`
}
