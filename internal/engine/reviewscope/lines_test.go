package reviewscope

import "testing"

func TestLinesMakesARangeFromAFindingsStartAndEnd(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		start, end int
		want       LineRange
		valid      bool
	}{
		"a range":                 {3, 7, LineRange{3, 7}, true},
		"one line":                {5, 5, LineRange{5, 5}, true},
		"no start is its end":     {0, 9, LineRange{9, 9}, true},
		"a start past its end":    {8, 4, LineRange{4, 8}, true},
		"no line at all":          {0, 0, LineRange{0, 0}, false},
		"a negative start is end": {-2, 6, LineRange{6, 6}, true},
	} {
		got := Lines(c.start, c.end)
		if got != c.want || got.Valid() != c.valid {
			t.Errorf("%s: Lines(%d, %d) = %+v valid %v; want %+v valid %v", name, c.start, c.end, got, got.Valid(), c.want, c.valid)
		}
	}
}

func TestOverlapCountsTheLinesTwoRangesShare(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		a, b    LineRange
		overlap int
		iou     float64
	}{
		"the same range":       {LineRange{10, 14}, LineRange{10, 14}, 5, 1},
		"one inside the other": {LineRange{10, 19}, LineRange{12, 13}, 2, 0.2},
		"touching at one line": {LineRange{1, 4}, LineRange{4, 7}, 1, 1.0 / 7},
		"apart":                {LineRange{1, 4}, LineRange{5, 7}, 0, 0},
		"an invalid range":     {LineRange{0, 0}, LineRange{1, 3}, 0, 0},
		"half over":            {LineRange{1, 4}, LineRange{3, 6}, 2, 2.0 / 6},
	} {
		if got := Overlap(c.a, c.b); got != c.overlap {
			t.Errorf("%s: Overlap = %d; want %d", name, got, c.overlap)
		}
		if got := Overlap(c.b, c.a); got != c.overlap {
			t.Errorf("%s: Overlap reversed = %d; want %d", name, got, c.overlap)
		}
		if got := IoU(c.a, c.b); got != c.iou {
			t.Errorf("%s: IoU = %v; want %v", name, got, c.iou)
		}
		if got := Overlaps(c.a, c.b); got != (c.overlap > 0) {
			t.Errorf("%s: Overlaps = %v", name, got)
		}
	}
}
