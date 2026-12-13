package service

import "fmt"

// ReviewPresetLegatoV1 is the built-in review preset: today's review pass.
// Loops and passes from before review presets read as it.
const ReviewPresetLegatoV1 = "legato-v1"

// legatoV1Stages are legato-v1's modules by review stage, in order. Every
// one is at version 1, and deterministic but the runner and the publisher.
var legatoV1Stages = map[ReviewStage][]string{
	ReviewSkipStage:      {"rebase-carry"},
	ReviewBaselineStage:  {"last-posted-pass"},
	ReviewPartitionStage: {"one-reviewer"},
	ReviewPromptSectionsStage: {"header", "role", "checkout", "pull-requests", "task", "since-last-pass", "rebase",
		"blocking-bar", "what-to-do", "unable"},
	ReviewerRunnerStage:        {"agent"},
	ReviewSubmissionRulesStage: {"shape", "placement", "since-last-pass", "rulings"},
	ReviewPublisherStage:       {"github"},
}

// legatoV1Impls are the legato-v1 modules' implementations, by reference:
// every module of the preset has one.
var legatoV1Impls = map[ReviewModuleRef]any{
	{Stage: ReviewPromptSectionsStage, Name: "header"}:           v1PromptSection(v1Header),
	{Stage: ReviewPromptSectionsStage, Name: "role"}:             v1PromptSection(v1Role),
	{Stage: ReviewPromptSectionsStage, Name: "checkout"}:         v1PromptSection(v1Checkout),
	{Stage: ReviewPromptSectionsStage, Name: "pull-requests"}:    v1PromptSection(v1PullRequests),
	{Stage: ReviewPromptSectionsStage, Name: "task"}:             v1PromptSection(v1Task),
	{Stage: ReviewPromptSectionsStage, Name: "since-last-pass"}:  v1PromptSection(v1SinceLastPass),
	{Stage: ReviewPromptSectionsStage, Name: "rebase"}:           v1PromptSection(v1Rebase),
	{Stage: ReviewPromptSectionsStage, Name: "blocking-bar"}:     v1PromptSection(v1BlockingBar),
	{Stage: ReviewPromptSectionsStage, Name: "what-to-do"}:       v1PromptSection(v1WhatToDo),
	{Stage: ReviewPromptSectionsStage, Name: "unable"}:           v1PromptSection(v1UnableSection),
	{Stage: ReviewSubmissionRulesStage, Name: "shape"}:           submissionShape{},
	{Stage: ReviewSubmissionRulesStage, Name: "placement"}:       submissionPlacement{},
	{Stage: ReviewSubmissionRulesStage, Name: "since-last-pass"}: submissionSinceLastPass{},
	{Stage: ReviewSubmissionRulesStage, Name: "rulings"}:         submissionRulings{},
	{Stage: ReviewPartitionStage, Name: "one-reviewer"}:          oneReviewerPartition{},
	{Stage: ReviewPublisherStage, Name: "github"}:                githubReviewPublisher{},
	{Stage: ReviewSkipStage, Name: "rebase-carry"}:               rebaseCarry{},
	{Stage: ReviewBaselineStage, Name: "last-posted-pass"}:       lastPostedPassBaseline{},
	{Stage: ReviewerRunnerStage, Name: "agent"}:                  agentReviewerRunner{},
}

// BuiltinReviewModules is a registry of the built-in review modules:
// legato-v1's, then those no built-in preset holds yet (the File annotators,
// LEG-1081, the Widening modules of review_widening.go, LEG-1082, the
// capture Publisher of pure trials, LEG-1088, and the fingerprints Baseline
// module, LEG-1097). A new one each call, so a caller may add to it.
func BuiltinReviewModules() *ReviewModuleRegistry {
	r := NewReviewModuleRegistry()
	register := func(m ReviewModule) {
		if err := r.Register(m); err != nil {
			panic(fmt.Sprintf("built-in review module: %v", err)) // a programming error, held by its tests
		}
	}
	for _, stage := range ReviewStages {
		for _, name := range legatoV1Stages[stage] {
			m := ReviewModule{Stage: stage, Name: name, Version: 1,
				Deterministic: stage != ReviewerRunnerStage && stage != ReviewPublisherStage}
			m.Impl = legatoV1Impls[m.Ref()]
			register(m)
		}
	}
	for _, m := range builtinFileAnnotators {
		m.Stage, m.Version, m.Deterministic = ReviewFileAnnotatorsStage, 1, true
		register(m)
	}
	for _, m := range scopeSectionModules() { // scope-manifest and size-tier (LEG-1083)
		register(m)
	}
	for _, m := range builtinWideningModules {
		register(m)
	}
	register(captureReviewPublisherModule()) // the pure trials' publisher (LEG-1088)
	register(ReviewModule{Stage: ReviewBaselineStage, Name: "fingerprints", Version: 1, Deterministic: true, Impl: fingerprintsBaseline{}})
	register(ReviewModule{Stage: ReviewFindingPostProcessorsStage, Name: "coverage-line", Version: 1, Deterministic: true, Impl: coverageLine{},
		// It counts the repeated nits repeat-nit left out.
		After: []ReviewModuleRef{{Stage: ReviewFindingPostProcessorsStage, Name: "repeat-nit"}}})
	register(directoryGroupsModule()) // LEG-1099
	register(repeatNitModule())       // LEG-1101
	return r
}

// LegatoV1ReviewPreset is the built-in legato-v1 review preset.
func LegatoV1ReviewPreset() ReviewPreset {
	p := ReviewPreset{Name: ReviewPresetLegatoV1, Version: 1, Stages: map[ReviewStage][]ReviewModuleChoice{}}
	for stage, names := range legatoV1Stages {
		for _, name := range names {
			p.Stages[stage] = append(p.Stages[stage], ReviewModuleChoice{Module: name})
		}
	}
	return p
}
