// Package linediff writes the unified diff of two texts, line by line.
//
// It is a leaf package: it imports only the standard library, so any
// Legato package, an engine package included, may use it (see
// docs/adr/0001-stdlib-leaf-packages.md). It is for showing a person or an
// agent what changed in a document; it is not a patch tool: a missing
// newline at the end is not marked.
package linediff

import (
	"fmt"
	"strings"
)

// TooLarge is what Unified returns for texts whose changed parts are too
// large to compare line by line.
const TooLarge = "(The change is too large to show as a diff: read the whole text.)\n"

// maxCells bounds the comparison's table: the changed lines of one text
// times those of the other.
const maxCells = 16 << 20

type op struct {
	kind byte // ' ', '-' or '+'
	line string
}

// Unified is the unified diff from before to after, under the names given,
// with context lines of context around each change; "" when they hold the
// same lines.
func Unified(nameBefore, nameAfter, before, after string, context int) string {
	a, b := lines(before), lines(after)
	ops, ok := script(a, b)
	if !ok {
		return TooLarge
	}
	var changes []int
	for i, o := range ops {
		if o.kind != ' ' {
			changes = append(changes, i)
		}
	}
	if len(changes) == 0 {
		return ""
	}
	var out strings.Builder
	fmt.Fprintf(&out, "--- %s\n+++ %s\n", nameBefore, nameAfter)
	for i := 0; i < len(changes); {
		lo := max(changes[i]-context, 0)
		j := i
		for j+1 < len(changes) && changes[j+1]-changes[j] <= 2*context {
			j++
		}
		hi := min(changes[j]+context+1, len(ops))
		writeHunk(&out, ops, lo, hi)
		i = j + 1
	}
	return out.String()
}

// writeHunk writes the hunk of ops[lo:hi].
func writeHunk(out *strings.Builder, ops []op, lo, hi int) {
	oldStart, newStart := 1, 1
	for _, o := range ops[:lo] {
		if o.kind != '+' {
			oldStart++
		}
		if o.kind != '-' {
			newStart++
		}
	}
	oldCount, newCount := 0, 0
	for _, o := range ops[lo:hi] {
		if o.kind != '+' {
			oldCount++
		}
		if o.kind != '-' {
			newCount++
		}
	}
	fmt.Fprintf(out, "@@ -%s +%s @@\n", rangeOf(oldStart, oldCount), rangeOf(newStart, newCount))
	for _, o := range ops[lo:hi] {
		out.WriteByte(o.kind)
		out.WriteString(o.line)
		out.WriteByte('\n')
	}
}

// rangeOf is a hunk's range as diff writes it: the count left out when it
// is 1, and the line before when it is 0.
func rangeOf(start, count int) string {
	switch count {
	case 0:
		return fmt.Sprintf("%d,0", start-1)
	case 1:
		return fmt.Sprint(start)
	}
	return fmt.Sprintf("%d,%d", start, count)
}

func lines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

// script is the edit script from a to b, by their longest common
// subsequence of lines; false when the changed parts are too large.
func script(a, b []string) ([]op, bool) {
	prefix, suffix := common(a, b)
	midA, midB := a[prefix:len(a)-suffix], b[prefix:len(b)-suffix]
	if len(midA)*len(midB) > maxCells {
		return nil, false
	}
	ops := same(nil, a[:prefix])
	ops = walk(ops, midA, midB, lcsTable(midA, midB))
	return same(ops, a[len(a)-suffix:]), true
}

// common are how many lines a and b share at their start, and after that
// at their end.
func common(a, b []string) (prefix, suffix int) {
	for prefix < len(a) && prefix < len(b) && a[prefix] == b[prefix] {
		prefix++
	}
	for suffix < len(a)-prefix && suffix < len(b)-prefix && a[len(a)-1-suffix] == b[len(b)-1-suffix] {
		suffix++
	}
	return prefix, suffix
}

// same appends lines both texts hold.
func same(ops []op, lines []string) []op {
	for _, line := range lines {
		ops = append(ops, op{' ', line})
	}
	return ops
}

// lcsTable is the table whose [i][j] is the longest common subsequence of
// a[i:] and b[j:].
func lcsTable(a, b []string) [][]int32 {
	lcs := make([][]int32, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int32, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	return lcs
}

// walk appends the edit script from a to b along the table, a removal
// before an addition where either keeps the subsequence.
func walk(ops []op, a, b []string, lcs [][]int32) []op {
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			ops = append(ops, op{' ', a[i]})
			i, j = i+1, j+1
		case i < len(a) && (j == len(b) || lcs[i+1][j] >= lcs[i][j+1]):
			ops = append(ops, op{'-', a[i]})
			i++
		default:
			ops = append(ops, op{'+', b[j]})
			j++
		}
	}
	return ops
}
