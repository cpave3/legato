package workflow

import (
	"errors"
	"fmt"
)

// The finding_overlap check (LEG-1089): a review's recall of seeded
// findings. Each seeded finding (an item of the reference) is matched by
// the finding at Of in the same path whose lines overlap its lines most
// (intersection over union, at least MinIoU; the first on a tie); a seeded
// finding marked blocking only by a finding marked blocking. A finding
// with no path or no line matches nothing. The evidence lists each match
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
	findings := make([]lineSpan, len(given))
	for i, item := range given {
		findings[i], _ = findingSpan(item)
	}
	matches, misses, err := r.matchSeeds(at, seeds, findings, c.MinIoU)
	if err != nil {
		return false, 0, "", err
	}
	r.evidence = map[string]any{"matches": orEmpty(matches), "misses": orEmpty(misses)}
	recall := float64(len(matches)) / float64(len(seeds))
	return false, recall, fmt.Sprintf("%d of %d seeded findings of reference %s found in %s (recall %.0f%%)", len(matches), len(seeds), c.Reference, c.Findings(), recall*100), nil
}

// matchSeeds matches each seeded finding to the findings: the places
// found, each with its finding and IoU, and those missed.
func (r *scoreReader) matchSeeds(at string, seeds []any, findings []lineSpan, minIoU float64) (matches, misses []any, err error) {
	for i, item := range seeds {
		seed, ok := seedSpan(item)
		if !ok {
			return nil, nil, &badPathError{fmt.Sprintf("%s[%d] is not a seeded finding: it needs path, start and end", at, i)}
		}
		place := map[string]any{"reference": i, "path": seed.path, "start": seed.start, "end": seed.end}
		if j, iou := r.bestMatch(seed, findings, minIoU); j >= 0 {
			place["finding"], place["iou"] = j, iou
			matches = append(matches, place)
			continue
		}
		misses = append(misses, place)
	}
	return matches, misses, nil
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

// bestMatch is the finding that matches seed best, with its IoU; -1 when
// none does.
func (r *scoreReader) bestMatch(seed lineSpan, findings []lineSpan, minIoU float64) (int, float64) {
	best, bestIoU := -1, 0.0
	for j, f := range findings {
		if f.path == "" || f.path != seed.path || seed.blocking && !f.blocking {
			continue
		}
		iou := r.in.LineIoU(seed.start, seed.end, f.start, f.end)
		if iou > 0 && iou >= minIoU && iou > bestIoU {
			best, bestIoU = j, iou
		}
	}
	return best, bestIoU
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
	path, _ := fields["path"].(string)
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
	path, _ := fields["path"].(string)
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

// lineOf is a line number a value gives: a whole number of 1 or more.
func lineOf(value any) (int, bool) {
	n, ok := numberOf(value)
	if !ok || n < 1 || n != float64(int(n)) {
		return 0, false
	}
	return int(n), true
}
