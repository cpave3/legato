package workflow

import (
	"encoding/json"
	"fmt"
	"strconv"
)

// The overlap check (LEG-913, spec LEG-905 § Scorers): the share of a
// reference snapshot's keys (the items Where keeps) found among the keys
// of the items at a path of the outputs. It is consistency with a
// baseline, never recall: the reference is what was known before the run.

// overlap scores an OverlapCheck: a ratio, whose pass only a threshold
// derives (ScoreScorer).
func (r *scoreReader) overlap(o OverlapCheck) (bool, float64, string, error) {
	at := "reference." + o.Reference
	reference, err := r.must(at)
	if err != nil {
		return false, 0, "", err
	}
	items, ok := reference.([]any)
	if !ok {
		return false, 0, "", &badPathError{fmt.Sprintf("%s is not a list", at)}
	}
	outputs, err := r.must(o.Of)
	if err != nil {
		return false, 0, "", err
	}
	given, ok := outputs.([]any)
	if !ok {
		return false, 0, "", &badPathError{fmt.Sprintf("%s is not a list", o.Of)}
	}
	found := map[string]bool{}
	for _, item := range given {
		// An output item without its key matches nothing.
		if key, ok := overlapKey(item, o.Key); ok {
			found[key] = true
		}
	}
	wanted := map[string]bool{}
	for i, item := range items {
		if o.Where != nil {
			kept, err := o.Where.evaluate(func(field string) (any, bool, error) {
				path, err := ParsePath(field)
				if err != nil {
					return nil, false, &badPathError{err.Error()}
				}
				value, ok := reach(item, path)
				return value, ok, nil
			})
			if err != nil {
				return false, 0, "", err
			}
			if !kept {
				continue
			}
		}
		key, ok := overlapKey(item, o.ReferenceKey)
		if !ok {
			name := o.ReferenceKey
			if name == "" {
				name = "a key (give reference_key)"
			}
			return false, 0, "", &badPathError{fmt.Sprintf("%s[%d] has no %s", at, i, name)}
		}
		wanted[key] = true
	}
	if len(wanted) == 0 {
		return false, 0, "", &unknownError{path: at, reason: "the reference has no keys to find"}
	}
	hits := 0
	for key := range wanted {
		if found[key] {
			hits++
		}
	}
	ratio := float64(hits) / float64(len(wanted))
	return false, ratio, fmt.Sprintf("%d of %d keys of reference %s found in %s (%.0f%%)", hits, len(wanted), o.Reference, o.Of, ratio*100), nil
}

// overlapKey is an item's key as text: the value at path in it, or the
// item itself when path is "" and it is not an object or a list. Numbers
// compare by value, so 1 and 1.0 are one key.
func overlapKey(item any, path string) (string, bool) {
	value := item
	if path != "" {
		parsed, err := ParsePath(path)
		if err != nil {
			return "", false
		}
		var ok bool
		if value, ok = reach(item, parsed); !ok || value == nil {
			return "", false
		}
	}
	switch v := value.(type) {
	case string:
		return "s:" + v, true
	case bool:
		return "b:" + strconv.FormatBool(v), true
	case map[string]any, []any:
		if path == "" {
			return "", false
		}
		data, err := json.Marshal(v)
		return "j:" + string(data), err == nil
	}
	if n, ok := numberOf(value); ok {
		return "n:" + strconv.FormatFloat(n, 'g', -1, 64), true
	}
	if value == nil {
		return "", false
	}
	return "v:" + fmt.Sprint(value), true
}
