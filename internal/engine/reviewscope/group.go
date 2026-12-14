package reviewscope

import (
	"slices"
	"strings"
)

// Batch is one chunk of the paths under one first-level directory.
type Batch struct {
	// Dir is the first-level directory; "" for files at the root.
	Dir string
	// Part counts from 1 to Parts, the number of batches of Dir.
	Part, Parts int
	// Paths are sorted by byte order.
	Paths []string
}

// GroupByDirectory groups paths by their first-level directory, the
// directories in byte order (the root's files, Dir "", first) and the paths
// of each in byte order, and cuts each group into batches of at most max
// paths. A max of zero or less does not cut. The input is not changed.
func GroupByDirectory(paths []string, max int) []Batch {
	sorted := slices.Clone(paths)
	slices.SortFunc(sorted, func(a, b string) int {
		if c := strings.Compare(firstDir(a), firstDir(b)); c != 0 {
			return c
		}
		return strings.Compare(a, b)
	})
	var out []Batch
	for start := 0; start < len(sorted); {
		dir := firstDir(sorted[start])
		end := start
		for end < len(sorted) && firstDir(sorted[end]) == dir {
			end++
		}
		out = append(out, chunk(dir, sorted[start:end], max)...)
		start = end
	}
	return out
}

func chunk(dir string, paths []string, max int) []Batch {
	size := len(paths)
	if max > 0 && max < size {
		size = max
	}
	parts := (len(paths) + size - 1) / size
	out := make([]Batch, 0, parts)
	for i := 0; i < parts; i++ {
		lo, hi := i*size, min((i+1)*size, len(paths))
		out = append(out, Batch{Dir: dir, Part: i + 1, Parts: parts, Paths: slices.Clone(paths[lo:hi])})
	}
	return out
}

func firstDir(p string) string {
	dir, _, found := strings.Cut(p, "/")
	if !found {
		return ""
	}
	return dir
}
