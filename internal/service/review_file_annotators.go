package service

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/cpave3/legato/internal/engine/reviewscope"
)

// The built-in File annotators (LEG-1081): skim-builtin, gitattributes,
// path-risk and size. Each is deterministic and only classifies the files
// of the pass's list (review_pass_files.go): nothing is hidden from the
// reviewer. None is in legato-v1; a preset names them. The stage stacks
// what they say (combineReviewFiles): tags unioned, review beats skim, and
// a test or a migration is never skimmed.

// reviewSizeMaxLines is the size annotator's max_lines when a preset
// gives none: a file with more changed lines (added and deleted) is large.
const reviewSizeMaxLines = 400

// builtinFileAnnotators are the built-in File annotators, in the order
// they are registered, each with its options.
var builtinFileAnnotators = []ReviewModule{
	{Name: "skim-builtin", Impl: skimBuiltinAnnotator{}},
	{Name: "gitattributes", Impl: gitattributesAnnotator{}},
	{Name: "path-risk", Impl: pathRiskAnnotator{}},
	{Name: "size", Impl: sizeAnnotator{}, OptionsSchema: ReviewOptionsSchema{Options: []ReviewOption{{
		Name: "max_lines", Kind: ReviewOptionWholeNumber, Min: 1, Default: reviewSizeMaxLines,
		Description: "A file with more changed lines than this (added and deleted) is tagged large.",
	}}}},
}

// skimBuiltinAnnotator skims the files of reviewscope's built-in skim list
// (lockfiles, generated, vendored and built files), tagged with each
// list entry's reason, and binary files, tagged binary.
type skimBuiltinAnnotator struct{}

func (skimBuiltinAnnotator) Annotate(_ context.Context, in ReviewFileInput) ([]ReviewFileAnnotation, error) {
	rules := reviewscope.SkimRules()
	var out []ReviewFileAnnotation
	for _, f := range in.Files {
		a := ReviewFileAnnotation{PR: f.PR, Path: f.Path, Class: ReviewFileClassSkim}
		for _, m := range reviewscope.Classify(rules, f.Path) {
			a.Tags = unionTags(a.Tags, []string{m.Reason})
			a.Reasons = append(a.Reasons, fmt.Sprintf("%s (%s)", m.Reason, m.Glob))
		}
		if f.Binary {
			a.Tags = unionTags(a.Tags, []string{"binary"})
			a.Reasons = append(a.Reasons, "binary file")
		}
		if len(a.Tags) > 0 {
			out = append(out, a)
		}
	}
	return out, nil
}

// ReviewAttributesReader is a ReviewCheckout that also reads the
// .gitattributes that apply to some paths, for the gitattributes File
// annotator.
type ReviewAttributesReader interface {
	Gitattributes(ctx context.Context, dir string, paths []string) (reviewscope.Attributes, error)
}

// Gitattributes reads the .gitattributes files of the checkout's working
// tree that apply to paths: the files the reviewer reads in it. Links are
// not followed (reviewscope.ReadGitattributes).
func (GitReviewCheckout) Gitattributes(_ context.Context, dir string, paths []string) (reviewscope.Attributes, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return reviewscope.Attributes{}, err
	}
	defer root.Close()
	return reviewscope.ReadGitattributes(root.FS(), paths)
}

// gitattributesAnnotator skims a file .gitattributes marks
// linguist-generated (tagged linguist-generated) or -diff (tagged no-diff).
type gitattributesAnnotator struct{}

func (gitattributesAnnotator) Annotate(ctx context.Context, in ReviewFileInput) ([]ReviewFileAnnotation, error) {
	reader, ok := in.Checkout.(ReviewAttributesReader)
	if !ok {
		return nil, errors.New("this checkout cannot read .gitattributes")
	}
	paths := make([]string, 0, len(in.Files))
	for _, f := range in.Files {
		paths = append(paths, f.Path)
	}
	attrs, err := reader.Gitattributes(ctx, in.Dir, paths)
	if err != nil {
		return nil, fmt.Errorf("reading .gitattributes: %w", err)
	}
	var out []ReviewFileAnnotation
	for _, f := range in.Files {
		marks := attrs.Check(f.Path)
		a := ReviewFileAnnotation{PR: f.PR, Path: f.Path, Class: ReviewFileClassSkim}
		if marks.Generated {
			a.Tags = append(a.Tags, "linguist-generated")
			a.Reasons = append(a.Reasons, ".gitattributes marks it linguist-generated")
		}
		if marks.NoDiff {
			a.Tags = append(a.Tags, "no-diff")
			a.Reasons = append(a.Reasons, ".gitattributes marks it -diff")
		}
		if len(a.Tags) > 0 {
			out = append(out, a)
		}
	}
	return out, nil
}

// pathRiskAnnotator tags a file the review brief's path rules name (the
// first rule it falls under, briefPathRulesFor the loop's repository) with
// the rule's kind, and classes it review: it is never skimmed.
type pathRiskAnnotator struct{}

func (pathRiskAnnotator) Annotate(_ context.Context, in ReviewFileInput) ([]ReviewFileAnnotation, error) {
	rules := briefPathRulesFor(in.Loop.Repo)
	var out []ReviewFileAnnotation
	for _, f := range in.Files {
		rule, ok := matchBriefPathRule(rules, f.Path)
		if !ok {
			continue
		}
		out = append(out, ReviewFileAnnotation{PR: f.PR, Path: f.Path, Class: ReviewFileClassReview,
			Tags: []string{rule.Kind}, Reasons: []string{fmt.Sprintf("%s (%s)", rule.Label, rule.Glob)}})
	}
	return out, nil
}

// sizeAnnotator tags a file whose changed lines (added and deleted) are
// more than its max_lines option large. It gives no class.
type sizeAnnotator struct{}

func (sizeAnnotator) Annotate(_ context.Context, in ReviewFileInput) ([]ReviewFileAnnotation, error) {
	limit := reviewOptionInt(in.Options, "max_lines", reviewSizeMaxLines)
	var out []ReviewFileAnnotation
	for _, f := range in.Files {
		if n := f.Added + f.Deleted; !f.Binary && n > limit {
			out = append(out, ReviewFileAnnotation{PR: f.PR, Path: f.Path, Tags: []string{"large"},
				Reasons: []string{fmt.Sprintf("%d changed lines, over max_lines %d", n, limit)}})
		}
	}
	return out, nil
}
