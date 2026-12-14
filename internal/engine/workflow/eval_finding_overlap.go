package workflow

import (
	"errors"
	"fmt"
	"path"
	"sort"
)

// The finding_overlap check (LEG-1089): a review's recall of seeded
// findings. Each seeded finding (an item of the reference) is matched by
// a finding at Of in the same path (both cleaned, without a leading "./")
// whose lines overlap its lines (intersection over union, above 0 and at
// least MinIoU); a seeded finding marked blocking only by a finding marked
// blocking. Matching is one to one, the highest IoU first (then the earlier
// seed, then the earlier finding), so one wide finding finds one seed. A
// finding with no path or no line matches nothing. The evidence lists each match
// and each miss.

// lineSpan is a finding's place: its path and its lines, start to end.
type lineSpan struct {
	path       string
	start, end int
	blocking   bool
}

func (r *scoreReader) findingOverlap(c FindingOverlapCheck) (bool, float64, string, error) {
	if r.in.LineIoU == nil {
		return false, 0, "", errors.New("finding_overlap needs a line overlap, which this scoring was not given")
	}
	at := "reference." + c.Reference
	seeds, err := r.list(at)
	if err != nil {
		return false, 0, "", err
	}
	given, err := r.list(c.Findings())
	if err != nil {
		return false, 0, "", err
	}
	if len(seeds) == 0 {
		return false, 0, "", &unknownError{path: at, reason: "it has no seeded findings to find"}
	}
	counted := seedsOfCase(seeds, r.in.Case)
	if len(counted) == 0 {
		return false, 0, "", &unknownError{path: at, reason: fmt.Sprintf("it has no seeded findings for case %q", r.in.Case)}
	}
	findings := make([]lineSpan, len(given))
	for i, item := range given {
		findings[i], _ = findingSpan(item)
	}
	matches, misses, err := r.matchSeeds(at, seeds, counted, findings, c.MinIoU)
	if err != nil {
		return false, 0, "", err
	}
	r.evidence = map[string]any{"matches": orEmpty(matches), "misses": orEmpty(misses)}
	recall := float64(len(matches)) / float64(len(counted))
	return false, recall, fmt.Sprintf("%d of %d seeded findings of reference %s found in %s (recall %.0f%%)", len(matches), len(counted), c.Reference, c.Findings(), recall*100), nil
}

// seedsOfCase are the indexes of the seeded findings a trial of the case
// counts: those that name no case, and those that name it (LEG-1095). A
// run of no case counts only those of no case.
func seedsOfCase(seeds []any, trialCase string) []int {
	var out []int
	for i, item := range seeds {
		fields, _ := item.(map[string]any)
		named, _ := fields["case"].(string)
		if named == "" || named == trialCase {
			out = append(out, i)
		}
	}
	return out
}

// matchSeeds matches the counted seeded findings (indexes into seeds) to
// the findings one to one: the places found, each with its finding and
// IoU, and those missed, in the reference's order, each named by its
// index in the reference.
func (r *scoreReader) matchSeeds(at string, seeds []any, counted []int, findings []lineSpan, minIoU float64) (matches, misses []any, err error) {
	spans := make([]lineSpan, len(counted))
	for i, index := range counted {
		seed, ok := seedSpan(seeds[index])
		if !ok {
			return nil, nil, &badPathError{fmt.Sprintf("%s[%d] is not a seeded finding: it needs path, start and end", at, index)}
		}
		spans[i] = seed
	}
	assigned := assignFindings(r.candidates(spans, findings, minIoU), len(spans))
	for i, seed := range spans {
		place := map[string]any{"reference": counted[i], "path": seed.path, "start": seed.start, "end": seed.end}
		if pair, ok := assigned[i]; ok {
			place["finding"], place["iou"] = pair.finding, pair.iou
			matches = append(matches, place)
			continue
		}
		misses = append(misses, place)
	}
	return matches, misses, nil
}

// overlapPair is a seeded finding a finding may match, with their IoU.
type overlapPair struct {
	seed, finding int
	iou           float64
}

// candidates is every pair of a seeded finding and a finding that may
// match it: the same path, a blocking seed only with a blocking finding,
// and an IoU above 0 and at least minIoU.
func (r *scoreReader) candidates(seeds, findings []lineSpan, minIoU float64) []overlapPair {
	var pairs []overlapPair
	for i, seed := range seeds {
		for j, f := range findings {
			if f.path == "" || f.path != seed.path || seed.blocking && !f.blocking {
				continue
			}
			if iou := r.in.LineIoU(seed.start, seed.end, f.start, f.end); iou > 0 && iou >= minIoU {
				pairs = append(pairs, overlapPair{seed: i, finding: j, iou: iou})
			}
		}
	}
	return pairs
}

// assignFindings matches each seeded finding to at most one finding and
// each finding to at most one seeded finding, greedily: the highest IoU
// first, then the earlier seeded finding, then the earlier finding.
func assignFindings(pairs []overlapPair, seeds int) map[int]overlapPair {
	sort.SliceStable(pairs, func(a, b int) bool {
		if pairs[a].iou != pairs[b].iou {
			return pairs[a].iou > pairs[b].iou
		}
		if pairs[a].seed != pairs[b].seed {
			return pairs[a].seed < pairs[b].seed
		}
		return pairs[a].finding < pairs[b].finding
	})
	assigned := make(map[int]overlapPair, seeds)
	used := map[int]bool{}
	for _, pair := range pairs {
		if _, done := assigned[pair.seed]; done || used[pair.finding] {
			continue
		}
		assigned[pair.seed], used[pair.finding] = pair, true
	}
	return assigned
}

// list is the list a path reads.
func (r *scoreReader) list(path string) ([]any, error) {
	value, err := r.must(path)
	if err != nil {
		return nil, err
	}
	items, ok := value.([]any)
	if !ok {
		return nil, &badPathError{fmt.Sprintf("%s is not a list", path)}
	}
	return items, nil
}

func orEmpty(items []any) []any {
	if items == nil {
		return []any{}
	}
	return items
}

// seedSpan reads a seeded finding: path, start and end, and blocking.
func seedSpan(item any) (lineSpan, bool) {
	fields, ok := item.(map[string]any)
	if !ok {
		return lineSpan{}, false
	}
	path := cleanPath(fields["path"])
	start, hasStart := lineOf(fields["start"])
	end, hasEnd := lineOf(fields["end"])
	blocking, _ := fields["blocking"].(bool)
	return lineSpan{path: path, start: start, end: end, blocking: blocking}, path != "" && hasStart && hasEnd
}

// findingSpan reads a finding: path, and start and end, or a captured
// review's line and start_line; blocking when it says so.
func findingSpan(item any) (lineSpan, bool) {
	fields, ok := item.(map[string]any)
	if !ok {
		return lineSpan{}, false
	}
	path := cleanPath(fields["path"])
	end, hasEnd := lineOf(fields["end"])
	if !hasEnd {
		end, hasEnd = lineOf(fields["line"])
	}
	start, hasStart := lineOf(fields["start"])
	if !hasStart {
		start, _ = lineOf(fields["start_line"])
	}
	blocking, _ := fields["blocking"].(bool)
	return lineSpan{path: path, start: start, end: end, blocking: blocking}, path != "" && hasEnd
}

// cleanPath is a finding's path as the two sides compare it: cleaned
// (path.Clean), without a leading "./"; "" for no path.
func cleanPath(value any) string {
	p, _ := value.(string)
	if p == "" {
		return ""
	}
	p = path.Clean(p) // which drops a leading "./"
	if p == "." {
		return ""
	}
	return p
}

// lineOf is a line number a value gives: a whole number of 1 or more.
func lineOf(value any) (int, bool) {
	n, ok := numberOf(value)
	if !ok || n < 1 || n != float64(int(n)) {
		return 0, false
	}
	return int(n), true
}
