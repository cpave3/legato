package service

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/cpave3/legato/internal/engine/store"
)

// A loop runs the review preset it froze from the frozen canonical form
// (LEG-1074), never from the catalog by name, so an edit or delete of the
// preset since leaves an open loop as it was. Each module is taken from
// the registry at the version it froze; one the registry lacks refuses the
// whole preset.

// canonicalPreset is a preset's canonical form as Canonical writes it.
type canonicalPreset struct {
	Name    string           `json:"name"`
	Version int              `json:"version"`
	Stages  []canonicalStage `json:"stages"`
}

type canonicalStage struct {
	Stage   ReviewStage       `json:"stage"`
	Module  *canonicalModule  `json:"module"`
	Modules []canonicalModule `json:"modules"`
}

type canonicalModule struct {
	Module  string         `json:"module"`
	Version int            `json:"version"`
	Options map[string]any `json:"options"`
}

// thawReviewPreset is a frozen preset resolved again from its canonical
// form, its modules from reg. Its canonical form, and so its digest, are
// the frozen ones.
func thawReviewPreset(frozen store.ReviewLoopPreset, reg *ReviewModuleRegistry) (ResolvedReviewPreset, error) {
	var form canonicalPreset
	if err := json.Unmarshal([]byte(frozen.Resolved), &form); err != nil {
		return ResolvedReviewPreset{}, fmt.Errorf("its frozen form does not read: %w", err)
	}
	if form.Name != frozen.Name {
		return ResolvedReviewPreset{}, fmt.Errorf("its frozen form names %q", form.Name)
	}
	out := ResolvedReviewPreset{Name: form.Name, Version: form.Version, stages: map[ReviewStage][]ResolvedReviewModule{},
		canonical: []byte(frozen.Resolved)}
	if out.Digest() != frozen.Digest {
		return ResolvedReviewPreset{}, errors.New("its frozen form does not match its digest")
	}
	for _, st := range form.Stages {
		modules, err := thawReviewStage(st, reg)
		if err != nil {
			return ResolvedReviewPreset{}, err
		}
		out.stages[st.Stage] = modules
	}
	return out, nil
}

// thawReviewStage is one frozen review stage's modules, from reg.
func thawReviewStage(st canonicalStage, reg *ReviewModuleRegistry) ([]ResolvedReviewModule, error) {
	frozen := st.Modules
	if st.Module != nil {
		frozen = []canonicalModule{*st.Module}
	}
	out := make([]ResolvedReviewModule, 0, len(frozen))
	for _, m := range frozen {
		got, ok := reg.Lookup(st.Stage, m.Module)
		if !ok || got.Version != m.Version {
			return nil, fmt.Errorf("the review modules have no %s at version %d", ReviewModuleRef{Stage: st.Stage, Name: m.Module}, m.Version)
		}
		options := m.Options
		if options == nil {
			options = map[string]any{}
		}
		out = append(out, ResolvedReviewModule{ReviewModule: got, Options: options})
	}
	return out, nil
}
