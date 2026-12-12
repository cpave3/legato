package service

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/engine/reviewscope"
	"github.com/cpave3/legato/internal/engine/store"
)

// The directory-groups Partition (LEG-1099): the pass's files grouped by
// first-level directory through reviewscope, one review part per group,
// at most max_groups of them (merged in their sorted order past it). A
// directory whose files are all skimmed is no part of its own: it joins
// the group before it (the first group when none is before it); when
// every directory is skimmed, the pass is one part. A pull
// request with no files is in the first group. Deterministic: no clock,
// randomness or model. It is in no built-in preset.

// ReviewPartitionDirectoryGroups is the directory-groups Partition's name.
const ReviewPartitionDirectoryGroups = "directory-groups"

const reviewDirectoryGroupsMax = 4

// rootGroupKey is a group key's name for the files at the repository's
// root, which no first-level directory can be named.
const rootGroupKey = "."

func directoryGroupsModule() ReviewModule {
	return ReviewModule{Stage: ReviewPartitionStage, Name: ReviewPartitionDirectoryGroups, Version: 1, Deterministic: true,
		Impl: directoryGroupsPartition{}, OptionsSchema: ReviewOptionsSchema{Options: []ReviewOption{{
			Name: "max_groups", Kind: ReviewOptionWholeNumber, Min: 1, Default: reviewDirectoryGroupsMax,
			Description: "The most review parts a pass is split into; past it, directory groups are merged in their sorted order.",
		}}}}
}

type directoryGroupsPartition struct{}

// readsReviewFiles: a preset with directory-groups lists the pass's files,
// File annotators or not.
func (directoryGroupsPartition) readsReviewFiles() {}

func (directoryGroupsPartition) Partition(ctx context.Context, in ReviewPartitionInput) (ReviewPartition, error) {
	buckets := foldSkimmedDirs(directoryBuckets(in.Files))
	if len(buckets) <= 1 {
		return oneReviewerPartition{}.Partition(ctx, in)
	}
	merged := mergeDirBuckets(buckets, reviewOptionInt(in.Options, "max_groups", reviewDirectoryGroupsMax))
	groups := make([]ReviewGroup, len(merged))
	for i, b := range merged {
		groups[i] = ReviewGroup{Name: b.name(), PRs: layerOrder(in.Layers, b.prs), Files: b.paths}
	}
	groups[0].PRs = layerOrder(in.Layers, append(groups[0].PRs, prsWithoutFiles(in.Layers, in.Files)...))
	return ReviewPartition{Groups: groups}, nil
}

// dirBucket is one or more first-level directories' files.
type dirBucket struct {
	dirs  []string
	paths []string
	prs   []int
	// skimmed: every file of it is skimmed.
	skimmed bool
}

func (b dirBucket) name() string {
	names := make([]string, len(b.dirs))
	for i, d := range b.dirs {
		names[i] = d + "/"
		if d == "" {
			names[i] = "(root)"
		}
	}
	return strings.Join(names, ", ")
}

func (b dirBucket) join(o dirBucket) dirBucket {
	b.dirs = append(slices.Clone(b.dirs), o.dirs...)
	b.paths = append(slices.Clone(b.paths), o.paths...)
	slices.Sort(b.paths)
	b.prs = append(slices.Clone(b.prs), o.prs...)
	b.skimmed = b.skimmed && o.skimmed
	return b
}

// directoryBuckets are files by first-level directory, in reviewscope's
// order: the root's first, then each directory in byte order, each path
// once.
func directoryBuckets(files []ReviewFile) []dirBucket {
	prs, skimmed := map[string][]int{}, map[string]bool{}
	var paths []string
	for _, f := range files {
		if _, seen := skimmed[f.Path]; !seen {
			paths = append(paths, f.Path)
			skimmed[f.Path] = true
		}
		prs[f.Path] = append(prs[f.Path], f.PR)
		skimmed[f.Path] = skimmed[f.Path] && f.Class == ReviewFileClassSkim
	}
	var out []dirBucket
	for _, batch := range reviewscope.GroupByDirectory(paths, 0) {
		b := dirBucket{dirs: []string{batch.Dir}, paths: batch.Paths, skimmed: true}
		for _, p := range batch.Paths {
			b.prs = append(b.prs, prs[p]...)
			b.skimmed = b.skimmed && skimmed[p]
		}
		out = append(out, b)
	}
	return out
}

// foldSkimmedDirs joins each directory of skimmed files alone to the
// group before it, or to the first after it when it leads. When every
// directory is skimmed, they are all one group.
func foldSkimmedDirs(buckets []dirBucket) []dirBucket {
	var out, leading []dirBucket
	for _, b := range buckets {
		switch {
		case b.skimmed && len(out) > 0:
			out[len(out)-1] = out[len(out)-1].join(b)
		case b.skimmed:
			leading = append(leading, b)
		default:
			out = append(out, joinBuckets(append(leading, b)))
			leading = nil
		}
	}
	if len(out) == 0 && len(leading) > 0 {
		return []dirBucket{joinBuckets(leading)}
	}
	return out
}

// joinBuckets is buckets joined in order into one.
func joinBuckets(buckets []dirBucket) dirBucket {
	b := buckets[0]
	for _, o := range buckets[1:] {
		b = b.join(o)
	}
	return b
}

// mergeDirBuckets merges buckets, in order, into at most max groups as
// even in their number of directories as they can be, the earlier ones
// the larger.
func mergeDirBuckets(buckets []dirBucket, max int) []dirBucket {
	if max < 1 || len(buckets) <= max {
		return buckets
	}
	size, extra := len(buckets)/max, len(buckets)%max
	out := make([]dirBucket, 0, max)
	for at := 0; at < len(buckets); {
		n := size
		if len(out) < extra {
			n++
		}
		out = append(out, joinBuckets(buckets[at:at+n]))
		at += n
	}
	return out
}

// layerOrder are the layers' numbers among prs, in the pass's order, each
// once.
func layerOrder(layers []store.HandoffReviewPR, prs []int) []int {
	var out []int
	for _, l := range layers {
		if slices.Contains(prs, l.Number) {
			out = append(out, l.Number)
		}
	}
	return out
}

// prsWithoutFiles are the layers no file belongs to.
func prsWithoutFiles(layers []store.HandoffReviewPR, files []ReviewFile) []int {
	var out []int
	for _, l := range layers {
		if !slices.ContainsFunc(files, func(f ReviewFile) bool { return f.PR == l.Number }) {
			out = append(out, l.Number)
		}
	}
	return out
}

// reviewGroupKey is a group's key: the sorted set of first-level
// directories of its files (rootGroupKey for the root's). A group that
// names no files has none, and a part of it never resumes a conversation.
func reviewGroupKey(g ReviewGroup) []string {
	var out []string
	for _, p := range g.Files {
		dir, _, found := strings.Cut(p, "/")
		if !found {
			dir = rootGroupKey
		}
		if !slices.Contains(out, dir) {
			out = append(out, dir)
		}
	}
	slices.Sort(out)
	return out
}

// partScopeSection is what a part's brief adds for its part of a pass of
// several: its files (or, for a group that names none, its pull
// requests), and that the other parts cover the rest while the reviewer
// may still read any file. Nothing is hidden from the reviewer.
func partScopeSection(groups []ReviewGroup, i int) string {
	g := groups[i]
	var b strings.Builder
	fmt.Fprintf(&b, "\n## Your part of this review\n\nThis pass is reviewed in %d parts, each by its own reviewer. You review part %d of %d (%s):\n\n",
		len(groups), i+1, len(groups), scopePath(partHeading(g, i)))
	if len(g.Files) == 0 {
		fmt.Fprintf(&b, "- every file of %s\n", partPRList(g.PRs))
	}
	limit := min(len(g.Files), reviewScopeMaxFiles)
	for _, p := range g.Files[:limit] {
		fmt.Fprintf(&b, "- %s\n", scopeCode(scopePath(p)))
	}
	if rest := len(g.Files) - limit; rest > 0 {
		fmt.Fprintf(&b, "- and %d more files\n", rest)
	}
	b.WriteString("\nThe other parts cover the rest of the change: keep your findings to your part. You may still read any file, in your part or not, when it helps you judge yours.\n")
	return b.String()
}

func partPRList(prs []int) string {
	out := make([]string, len(prs))
	for i, pr := range prs {
		out[i] = fmt.Sprintf("#%d", pr)
	}
	return strings.Join(out, ", ")
}
