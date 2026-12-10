package changeset

import (
	"strings"
	"unicode/utf8"
)

// maxDiffCells bounds the line diff's table: past 2,000 × 2,000 differing
// lines, Diff replaces everything between the common prefix and suffix.
const maxDiffCells = 2000 * 2000

// Diff returns a change set that turns before into after: a line diff (the
// longest common subsequence of lines, after the common first and last
// lines), then, in each block of replaced lines, only what lies between the
// common prefix and suffix of its characters, so a changed word is a change
// to that word. Past 2,000 × 2,000 differing lines it is one replacement
// between the texts' common prefix and suffix. Diff(a, b).Apply(a) is b for
// any valid UTF-8; unlike Of, it keeps a \r as it is.
func Diff(before, after string) ChangeSet {
	a, b := splitLines(before), splitLines(after)
	p := 0
	for p < len(a) && p < len(b) && a[p] == b[p] {
		p++
	}
	s := 0
	for s < len(a)-p && s < len(b)-p && a[len(a)-1-s] == b[len(b)-1-s] {
		s++
	}
	midA, midB := a[p:len(a)-s], b[p:len(b)-s]

	var hunks []hunk
	switch {
	case len(midA) == 0 && len(midB) == 0:
	case len(midA) == 0 || len(midB) == 0 || len(midA)*len(midB) > maxDiffCells:
		hunks = []hunk{{0, len(midA), 0, len(midB)}}
	default:
		hunks = lcsHunks(midA, midB)
	}

	d := differ{before: before}
	offA, offB := joinedLen(a[:p]), joinedLen(b[:p])
	var last hunk
	for _, h := range hunks {
		offA += joinedLen(midA[last.toA:h.fromA])
		offB += joinedLen(midB[last.toB:h.fromB])
		endA := offA + joinedLen(midA[h.fromA:h.toA])
		endB := offB + joinedLen(midB[h.fromB:h.toB])
		d.replace(offA, endA, after[offB:endB])
		offA, offB, last = endA, endB, h
	}
	return d.finish()
}

// hunk is a block of lines midA[fromA:toA] replaced by midB[fromB:toB].
type hunk struct{ fromA, toA, fromB, toB int }

// splitLines splits s after each \n, keeping it, so the lines join to s.
func splitLines(s string) []string {
	lines := strings.SplitAfter(s, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func joinedLen(lines []string) int {
	n := 0
	for _, l := range lines {
		n += len(l)
	}
	return n
}

// lcsHunks returns the blocks of lines outside a longest common
// subsequence of a and b. len(a) × len(b) is at most maxDiffCells, so no
// common subsequence is longer than 2,000 and a uint16 holds it.
func lcsHunks(a, b []string) []hunk {
	ids := map[string]int{}
	intern := func(lines []string) []int {
		out := make([]int, len(lines))
		for i, l := range lines {
			id, ok := ids[l]
			if !ok {
				id = len(ids)
				ids[l] = id
			}
			out[i] = id
		}
		return out
	}
	x, y := intern(a), intern(b)
	n, m := len(x), len(y)
	w := m + 1
	// lcs[i*w+j] is the length of a longest common subsequence of x[i:]
	// and y[j:].
	lcs := make([]uint16, (n+1)*w)
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if x[i] == y[j] {
				lcs[i*w+j] = lcs[(i+1)*w+j+1] + 1
			} else {
				lcs[i*w+j] = max(lcs[(i+1)*w+j], lcs[i*w+j+1])
			}
		}
	}
	var hunks []hunk
	i, j, fromA, fromB := 0, 0, 0, 0
	for i < n && j < m {
		switch {
		case x[i] == y[j]:
			if fromA < i || fromB < j {
				hunks = append(hunks, hunk{fromA, i, fromB, j})
			}
			i++
			j++
			fromA, fromB = i, j
		case lcs[(i+1)*w+j] >= lcs[i*w+j+1]:
			i++
		default:
			j++
		}
	}
	if fromA < n || fromB < m {
		hunks = append(hunks, hunk{fromA, n, fromB, m})
	}
	return hunks
}

// differ builds the change set of a Diff, change by change in order,
// keeping a cursor that turns byte offsets in before into UTF-16 positions.
type differ struct {
	before         string
	byteAt, unitAt int
	sections       []int
	inserted       [][]uint16
	unitsDone      int
}

func (d *differ) unitPos(byteIndex int) int {
	d.unitAt += UTF16Len(d.before[d.byteAt:byteIndex])
	d.byteAt = byteIndex
	return d.unitAt
}

// replace replaces before[from:to] with insert, less their common prefix
// and suffix characters.
func (d *differ) replace(from, to int, insert string) {
	old := d.before[from:to]
	pre := 0
	for pre < len(old) && pre < len(insert) {
		r1, n1 := utf8.DecodeRuneInString(old[pre:])
		r2, n2 := utf8.DecodeRuneInString(insert[pre:])
		if r1 != r2 || n1 != n2 || old[pre:pre+n1] != insert[pre:pre+n2] {
			break
		}
		pre += n1
	}
	suf := 0
	for suf < len(old)-pre && suf < len(insert)-pre {
		r1, n1 := utf8.DecodeLastRuneInString(old[:len(old)-suf])
		r2, n2 := utf8.DecodeLastRuneInString(insert[:len(insert)-suf])
		if r1 != r2 || n1 != n2 || n1 > len(old)-pre-suf || n2 > len(insert)-pre-suf ||
			old[len(old)-suf-n1:len(old)-suf] != insert[len(insert)-suf-n2:len(insert)-suf] {
			break
		}
		suf += n1
	}
	if pre+suf == len(old) && pre+suf == len(insert) {
		return
	}
	fromU := d.unitPos(from + pre)
	toU := d.unitPos(to - suf)
	text := units(insert[pre : len(insert)-suf])
	addSection(&d.sections, fromU-d.unitsDone, -1, false)
	addSection(&d.sections, toU-fromU, len(text), false)
	addInsert(&d.inserted, d.sections, text)
	d.unitsDone = toU
}

func (d *differ) finish() ChangeSet {
	addSection(&d.sections, d.unitPos(len(d.before))-d.unitsDone, -1, false)
	return ChangeSet{sections: d.sections, inserted: d.inserted}
}
