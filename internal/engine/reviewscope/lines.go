package reviewscope

// LineRange is a range of lines of one file, Start to End, both included
// and counted from 1. A range with no line (End below 1) is not Valid and
// overlaps nothing.
type LineRange struct {
	Start, End int
}

// Lines is the range of a finding that names its last line, end, and
// perhaps its first, start: a start of 0 or less is the end's line alone,
// and a start past the end is swapped with it.
func Lines(start, end int) LineRange {
	if start <= 0 {
		start = end
	}
	if start > end {
		start, end = end, start
	}
	if end <= 0 {
		return LineRange{}
	}
	return LineRange{Start: start, End: end}
}

// Valid says the range has at least one line.
func (r LineRange) Valid() bool { return r.Start >= 1 && r.End >= r.Start }

// Len is how many lines the range holds.
func (r LineRange) Len() int {
	if !r.Valid() {
		return 0
	}
	return r.End - r.Start + 1
}

// Overlap is how many lines two ranges share.
func Overlap(a, b LineRange) int {
	if !a.Valid() || !b.Valid() {
		return 0
	}
	return max(0, min(a.End, b.End)-max(a.Start, b.Start)+1)
}

// Overlaps says two ranges share a line.
func Overlaps(a, b LineRange) bool { return Overlap(a, b) > 0 }

// IoU is the lines two ranges share over the lines either holds
// (intersection over union): 1 for the same range, 0 for ranges apart.
func IoU(a, b LineRange) float64 {
	shared := Overlap(a, b)
	if shared == 0 {
		return 0
	}
	return float64(shared) / float64(a.Len()+b.Len()-shared)
}
