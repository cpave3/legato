package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/cpave3/legato/internal/engine/reviewscope"
)

// The scope-manifest and size-tier Prompt sections (LEG-1083). Both are
// deterministic and read only the pass's files (ReviewPromptInput.Files),
// as the File annotators left them; a preset that holds either lists the
// files even with no File annotator (reviewFilesReader), every one then
// classed review. Neither is in legato-v1: a preset names them in its
// Prompt sections. Nothing is hidden from the reviewer.

// The size tiers a change falls in.
const (
	ReviewSizeNormal = "normal"
	ReviewSizeLarge  = "large"
	ReviewSizeHuge   = "huge"
)

// The sections' option defaults: scope-manifest lists at most
// reviewScopeMaxFiles files; a change is normal under 800 lines and 40
// files, large up to 3000 lines and 150 files, else huge.
const (
	reviewScopeMaxFiles   = 200
	reviewSizeLargeLines  = 800
	reviewSizeLargeFiles  = 40
	reviewSizeHugeLines   = 3000
	reviewSizeHugeFiles   = 150
	reviewSizeTierSection = "size-tier"
)

// builtinScopeSections are the two Prompt sections, with their options.
var builtinScopeSections = []ReviewModule{
	{Name: "scope-manifest", Impl: scopeManifestSection{}, OptionsSchema: ReviewOptionsSchema{Options: []ReviewOption{{
		Name: "max_files", Kind: ReviewOptionWholeNumber, Min: 1, Default: reviewScopeMaxFiles,
		Description: "Past this many files, the rest are summed by directory.",
	}}}},
	{Name: reviewSizeTierSection, Impl: sizeTierSection{}, OptionsSchema: ReviewOptionsSchema{Options: []ReviewOption{
		{Name: "large_lines", Kind: ReviewOptionWholeNumber, Min: 1, Default: reviewSizeLargeLines,
			Description: "A change with at least this many changed lines (skimmed files left out) is large."},
		{Name: "large_files", Kind: ReviewOptionWholeNumber, Min: 1, Default: reviewSizeLargeFiles,
			Description: "A change with at least this many files (skimmed files left out) is large; also the most files in one directory group."},
		{Name: "huge_lines", Kind: ReviewOptionWholeNumber, Min: 1, Default: reviewSizeHugeLines,
			Description: "A change with more changed lines than this is huge."},
		{Name: "huge_files", Kind: ReviewOptionWholeNumber, Min: 1, Default: reviewSizeHugeFiles,
			Description: "A change with more files than this is huge."},
	}}},
}

// scopeSectionModules are builtinScopeSections, each marked as what it
// is: a deterministic Prompt section at version 1.
func scopeSectionModules() []ReviewModule {
	out := slices.Clone(builtinScopeSections)
	for i := range out {
		out[i].Stage, out[i].Version, out[i].Deterministic = ReviewPromptSectionsStage, 1, true
	}
	return out
}

// reviewFilesReader is a Prompt section that reads the pass's files: a
// pass whose preset holds one lists them, File annotators or not.
type reviewFilesReader interface{ readsReviewFiles() }

func (scopeManifestSection) readsReviewFiles() {}
func (sizeTierSection) readsReviewFiles()      {}

// presetReadsFiles says a Prompt section of preset, or its Partition
// (directory-groups, LEG-1099), reads the pass's files.
func presetReadsFiles(preset ResolvedReviewPreset) bool {
	if _, ok := preset.Module(ReviewPartitionStage).Impl.(reviewFilesReader); ok {
		return true
	}
	return slices.ContainsFunc(preset.Modules(ReviewPromptSectionsStage), func(m ResolvedReviewModule) bool {
		_, ok := m.Impl.(reviewFilesReader)
		return ok
	})
}

// groupFiles are the files of the pass's group: those of its pull
// requests (every one when it names none) and of its paths (every one when
// it names none), in the order the pass listed them.
func groupFiles(in ReviewPromptInput) []ReviewFile {
	var out []ReviewFile
	for _, f := range in.Files {
		if len(in.Group.PRs) > 0 && !slices.Contains(in.Group.PRs, f.PR) {
			continue
		}
		if in.Group.Files != nil && !slices.Contains(in.Group.Files, f.Path) {
			continue
		}
		out = append(out, f)
	}
	return out
}

// scopeLayers are the numbers of the pass's pull requests in its group,
// in order.
func scopeLayers(in ReviewPromptInput) []int {
	var out []int
	for _, l := range in.Layers {
		if len(in.Group.PRs) == 0 || slices.Contains(in.Group.PRs, l.Number) {
			out = append(out, l.Number)
		}
	}
	return out
}

// layerFiles are pr's files, review files first, then skimmed ones, each
// in the order listed.
func layerFiles(files []ReviewFile, pr int) []ReviewFile {
	var review, skim []ReviewFile
	for _, f := range files {
		switch {
		case f.PR != pr:
		case f.Class == ReviewFileClassSkim:
			skim = append(skim, f)
		default:
			review = append(review, f)
		}
	}
	return append(review, skim...)
}

// scopePath is a path as the prompt gives it: a control character (a
// newline in a file name) is shown as "?", so a name cannot start a line.
func scopePath(p string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, p)
}

// scopeCode is p as a Markdown code span that p cannot end early: fenced
// with one backtick more than its longest run of them, and padded with a
// space when it starts or ends with one.
func scopeCode(p string) string {
	p = scopePath(p)
	longest, run := 0, 0
	for _, r := range p {
		if r != '`' {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
	}
	fence := strings.Repeat("`", longest+1)
	if strings.HasPrefix(p, "`") || strings.HasSuffix(p, "`") {
		p = " " + p + " "
	}
	return fence + p + fence
}

// countOf is n of a thing, its plural with an s.
func countOf(n int, thing string) string {
	if n == 1 {
		return "1 " + thing
	}
	return fmt.Sprintf("%d %ss", n, thing)
}

// ---- scope-manifest ----

// scopeManifestSection lists, for each pull request, its files: those to
// review, then those to skim, each with its status, lines, tags and
// reasons and, on a pass with a baseline, whether it changed since. Past
// max_files, the rest are summed by first-level directory.
type scopeManifestSection struct{}

// scopeIntro says what the list is, and that nothing in it is hidden.
const scopeIntro = "Legato listed the files each pull request changes against its own base: those to review first, then those it marked to skim, each with the tags and reasons it gave. You may open any file, listed or not. A file to skim is one you may choose not to read closely, such as a lockfile or a generated or vendored file; it is not hidden from you, and a problem you find in it is still a finding.\n\n"

func (scopeManifestSection) Section(_ context.Context, in ReviewPromptInput) (string, error) {
	files := groupFiles(in)
	limit := reviewOptionInt(in.Options, "max_files", reviewScopeMaxFiles)
	var b strings.Builder
	b.WriteString("## Scope\n\n" + scopeIntro)
	if len(files) > limit {
		fmt.Fprintf(&b, "Legato listed %d of the %d files (its limit, max_files, is %d); the rest are summed by directory under their pull request.\n\n", limit, len(files), limit)
	}
	left := limit
	for _, pr := range scopeLayers(in) {
		ordered := layerFiles(files, pr)
		n := min(len(ordered), left)
		left -= n
		writeScopeLayer(&b, in.Baseline.Pass, pr, ordered[:n], ordered[n:])
	}
	return b.String(), nil
}

// writeScopeLayer writes one pull request's files: listed, then the rest
// summed by directory.
func writeScopeLayer(b *strings.Builder, since, pr int, listed, rest []ReviewFile) {
	fmt.Fprintf(b, "### #%d\n\n", pr)
	if len(listed)+len(rest) == 0 {
		b.WriteString("It changes no file.\n\n")
		return
	}
	var review, skim []ReviewFile
	for _, f := range listed {
		if f.Class == ReviewFileClassSkim {
			skim = append(skim, f)
		} else {
			review = append(review, f)
		}
	}
	writeScopeFiles(b, "To review:", review, since)
	writeScopeFiles(b, "To skim:", skim, since)
	if len(rest) > 0 {
		b.WriteString("Not listed, by directory:\n\n")
		for _, line := range scopeDirLines(rest, since) {
			b.WriteString(line)
		}
		b.WriteString("\n")
	}
}

func writeScopeFiles(b *strings.Builder, heading string, files []ReviewFile, since int) {
	if len(files) == 0 {
		return
	}
	b.WriteString(heading + "\n\n")
	for _, f := range files {
		b.WriteString(scopeFileLine(f, since))
	}
	b.WriteString("\n")
}

// scopeFileLine is one file's line.
func scopeFileLine(f ReviewFile, since int) string {
	facts := []string{f.Status}
	if f.Binary {
		facts = append(facts, "binary")
	} else {
		facts = append(facts, fmt.Sprintf("+%d/-%d", f.Added, f.Deleted))
	}
	if since > 0 {
		facts = append(facts, changedWords(f.ChangedSinceBaseline, since))
	}
	line := fmt.Sprintf("- %s (%s)", scopeCode(f.Path), strings.Join(facts, ", "))
	if len(f.Tags) > 0 {
		line += "; tags `" + strings.Join(f.Tags, "`, `") + "`"
	}
	for _, r := range f.Reasons {
		line += "; " + scopePath(r)
	}
	return line + "\n"
}

func changedWords(changed bool, since int) string {
	if changed {
		return fmt.Sprintf("changed since pass %d", since)
	}
	return fmt.Sprintf("unchanged since pass %d", since)
}

// scopeDirLines sums files by first-level directory (reviewscope's
// grouping, the root's first), one line each.
func scopeDirLines(files []ReviewFile, since int) []string {
	byPath := map[string]ReviewFile{}
	paths := make([]string, 0, len(files))
	for _, f := range files {
		byPath[f.Path] = f
		paths = append(paths, f.Path)
	}
	var out []string
	for _, batch := range reviewscope.GroupByDirectory(paths, 0) {
		var added, deleted, skim, changed int
		for _, p := range batch.Paths {
			f := byPath[p]
			added, deleted = added+f.Added, deleted+f.Deleted
			if f.Class == ReviewFileClassSkim {
				skim++
			}
			if f.ChangedSinceBaseline {
				changed++
			}
		}
		line := fmt.Sprintf("- %s: %s, +%d/-%d", dirName(batch.Dir), countOf(len(batch.Paths), "file"), added, deleted)
		if skim > 0 {
			line += fmt.Sprintf(", %d to skim", skim)
		}
		if since > 0 {
			line += fmt.Sprintf(", %d changed since pass %d", changed, since)
		}
		out = append(out, line+"\n")
	}
	return out
}

// dirName names a first-level directory as the prompt gives it.
func dirName(dir string) string {
	if dir == "" {
		return "the root"
	}
	return scopeCode(dir + "/")
}

// ---- size-tier ----

// sizeTierSection puts the change in a size tier by its changed lines and
// files, skimmed files left out. A large change is to be read one
// directory group at a time, in order; a huge one too, and its reviewer
// told to report unable rather than skim.
type sizeTierSection struct{}

// reviewSizeOf is the size of files under size-tier's options: the lines
// (added and deleted) and files to review, the files to skim, and the
// tier.
func reviewSizeOf(files []ReviewFile, options map[string]any) ReviewManifestSizeTier {
	var size ReviewManifestSizeTier
	for _, f := range files {
		if f.Class == ReviewFileClassSkim {
			size.Skimmed++
			continue
		}
		size.Files++
		size.Lines += f.Added + f.Deleted
	}
	size.Tier = reviewSizeTier(size.Lines, size.Files, options)
	return size
}

// reviewSizeTier is the tier of a change of lines and files: huge over
// huge_lines or huge_files, else normal under large_lines and
// large_files, else large. Huge is decided first, so thresholds set out of
// order give the larger tier.
func reviewSizeTier(lines, files int, options map[string]any) string {
	switch {
	case lines > reviewOptionInt(options, "huge_lines", reviewSizeHugeLines) || files > reviewOptionInt(options, "huge_files", reviewSizeHugeFiles):
		return ReviewSizeHuge
	case lines < reviewOptionInt(options, "large_lines", reviewSizeLargeLines) && files < reviewOptionInt(options, "large_files", reviewSizeLargeFiles):
		return ReviewSizeNormal
	default:
		return ReviewSizeLarge
	}
}

// manifestSizeTier is the size tier a pass's manifest records: its files'
// under the preset's size-tier section's options; nil when the preset has
// no size-tier section.
func manifestSizeTier(preset ResolvedReviewPreset, files []ReviewFile) *ReviewManifestSizeTier {
	for _, m := range preset.Modules(ReviewPromptSectionsStage) {
		if m.Name == reviewSizeTierSection {
			size := reviewSizeOf(files, m.Options)
			return &size
		}
	}
	return nil
}

// planSizeTier is the size tier a pass's manifest records: with one review
// part, the one the size-tier section tells its reviewer, of its group's
// files; with several, the whole pass's, each part's own tier being in its
// part (partSizeTier).
func planSizeTier(preset ResolvedReviewPreset, plan reviewPassPlan) *ReviewManifestSizeTier {
	var group ReviewGroup
	if len(plan.Groups) == 1 {
		group = plan.Groups[0]
	}
	return manifestSizeTier(preset, groupFiles(ReviewPromptInput{Files: plan.Files, Group: group}))
}

// partSizeTier is the size tier the size-tier section tells a review
// part's reviewer: of its group's files.
func partSizeTier(preset ResolvedReviewPreset, files []ReviewFile, group ReviewGroup) *ReviewManifestSizeTier {
	return manifestSizeTier(preset, groupFiles(ReviewPromptInput{Files: files, Group: group}))
}

var sizeTierWords = map[string]string{
	ReviewSizeNormal: "This change is normal in size",
	ReviewSizeLarge:  "This change is large",
	ReviewSizeHuge:   "This change is huge",
}

func (sizeTierSection) Section(_ context.Context, in ReviewPromptInput) (string, error) {
	files := groupFiles(in)
	size := reviewSizeOf(files, in.Options)
	var b strings.Builder
	fmt.Fprintf(&b, "## Size\n\n%s: %s changed (added and deleted) in %s, leaving out %s to skim.", sizeTierWords[size.Tier],
		countOf(size.Lines, "line"), countOf(size.Files, "file"), countOf(size.Skimmed, "file"))
	if size.Tier == ReviewSizeNormal {
		b.WriteString(" Review it as a whole.\n\n")
		return b.String(), nil
	}
	b.WriteString(" Work through it one directory group at a time, in turn, in this order, and finish each before you start the next. The files to skim are in no group.\n\n")
	limit := reviewOptionInt(in.Options, "large_files", reviewSizeLargeFiles)
	n := 1
	for _, pr := range scopeLayers(in) {
		for _, line := range sizeGroupLines(files, pr, limit) {
			fmt.Fprintf(&b, "%d. %s", n, line)
			n++
		}
	}
	if size.Tier == ReviewSizeHuge {
		b.WriteString("\nIt is too large to review well in one pass. If you cannot review all of it with care, call `submit_review` with `unable` and say it is too large: report unable rather than skim it to finish.\n")
	}
	b.WriteString("\n")
	return b.String(), nil
}

// sizeGroupLines are pr's directory groups of files to review
// (reviewscope.GroupByDirectory, at most limit paths each), one line each.
func sizeGroupLines(files []ReviewFile, pr, limit int) []string {
	var paths []string
	for _, f := range files {
		if f.PR == pr && f.Class != ReviewFileClassSkim {
			paths = append(paths, f.Path)
		}
	}
	var out []string
	for _, batch := range reviewscope.GroupByDirectory(paths, limit) {
		line := fmt.Sprintf("#%d %s", pr, dirName(batch.Dir))
		if batch.Parts > 1 {
			line += fmt.Sprintf(" (part %d of %d, %s to %s)", batch.Part, batch.Parts, scopeCode(batch.Paths[0]), scopeCode(batch.Paths[len(batch.Paths)-1]))
		}
		out = append(out, line+": "+countOf(len(batch.Paths), "file")+"\n")
	}
	return out
}
