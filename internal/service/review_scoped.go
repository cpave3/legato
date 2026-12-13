package service

// ReviewPresetScoped is the built-in scoped review preset (LEG-1085):
// legato-v1 with the change's files classified (the File annotators), a
// pass widened to the whole change when what its reviewer runs with or a
// layer's base changed (the Widening modules), the reviewer told the
// change's files and size (the scope-manifest and size-tier Prompt
// sections, after pull-requests) and a coverage line in each review body
// (coverage-line). It hides nothing from the reviewer. legato-v1 stays the
// default.
const ReviewPresetScoped = "scoped"

// scopedStages are the stages scoped gives in place of legato-v1's: each
// replaces that whole stage, so its Prompt sections are all ten of
// legato-v1's with the two scope sections put in.
var scopedStages = map[ReviewStage][]string{
	ReviewWideningStage:       {"config-fingerprint", "base-moved"},
	ReviewFileAnnotatorsStage: {"skim-builtin", "gitattributes", "path-risk", "size"},
	ReviewPromptSectionsStage: {"header", "role", "checkout", "pull-requests", "scope-manifest", "size-tier", "task",
		"since-last-pass", "rebase", "blocking-bar", "what-to-do", "unable"},
	ReviewFindingPostProcessorsStage: {"coverage-line"},
}

// ScopedReviewPreset is the built-in scoped review preset, in full.
func ScopedReviewPreset() ReviewPreset {
	p := LegatoV1ReviewPreset()
	p.Name = ReviewPresetScoped
	for stage, names := range scopedStages {
		choices := make([]ReviewModuleChoice, 0, len(names))
		for _, name := range names {
			choices = append(choices, ReviewModuleChoice{Module: name})
		}
		p.Stages[stage] = choices
	}
	return p
}

// The scoped variants (LEG-1102): scoped with one stage changed each, so
// the repository's review eval can compare each module against scoped on
// its own. legato-v1 stays the default and scoped is unchanged.
const (
	ReviewPresetScopedFingerprints = "scoped+fingerprints"
	ReviewPresetScopedGroups       = "scoped+groups"
	ReviewPresetScopedNits         = "scoped+nits"
)

// scopedVariants are each scoped variant's one changed stage, in the
// catalog's order.
var scopedVariants = []struct {
	name  string
	stage ReviewStage
	names []string
}{
	{ReviewPresetScopedFingerprints, ReviewBaselineStage, []string{"fingerprints"}},
	{ReviewPresetScopedGroups, ReviewPartitionStage, []string{ReviewPartitionDirectoryGroups}},
	// repeat-nit first: coverage-line counts the nits it left out.
	{ReviewPresetScopedNits, ReviewFindingPostProcessorsStage, []string{"repeat-nit", "coverage-line"}},
}

// ScopedVariantReviewPresets are the scoped variants, in full.
func ScopedVariantReviewPresets() []ReviewPreset {
	out := make([]ReviewPreset, 0, len(scopedVariants))
	for _, v := range scopedVariants {
		p := ScopedReviewPreset()
		p.Name = v.name
		choices := make([]ReviewModuleChoice, 0, len(v.names))
		for _, name := range v.names {
			choices = append(choices, ReviewModuleChoice{Module: name})
		}
		p.Stages[v.stage] = choices
		out = append(out, p)
	}
	return out
}

// builtinPresetAbout is what the catalog says of each built-in preset:
// its description, and the built-in preset it extends.
var builtinPresetAbout = map[string]struct{ description, extends string }{
	ReviewPresetLegatoV1: {description: "The review pass Legato has always run: one reviewer, every pull request of the loop."},
	ReviewPresetScoped: {description: "legato-v1 with the change's files classified and listed with its size, " +
		"widened to the whole change when the reviewer's configuration or a base changed, and a coverage line in each review.",
		extends: ReviewPresetLegatoV1},
	ReviewPresetScopedFingerprints: {description: "scoped with the fingerprints Baseline: after a rebase, a pass reviews only the files whose change differs from the last pass's.",
		extends: ReviewPresetScoped},
	ReviewPresetScopedGroups: {description: "scoped with the directory-groups Partition: a large change is reviewed in parts, one reviewer per group of directories.",
		extends: ReviewPresetScoped},
	ReviewPresetScopedNits: {description: "scoped with the repeat-nit post-processor: a nit an earlier finding of the loop already covers is kept on the pass and never posted.",
		extends: ReviewPresetScoped},
}
