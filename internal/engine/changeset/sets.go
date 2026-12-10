package changeset

import "fmt"

// errMismatch is what CodeMirror throws as "Mismatched change set lengths".
var errMismatch = fmt.Errorf("%w: mismatched change set lengths", ErrLength)

// addSection is CodeMirror's addSection: it appends a section, joining it
// to the last one where they are of one kind.
func addSection(sections *[]int, n, ins int, forceJoin bool) {
	if n == 0 && ins <= 0 {
		return
	}
	s := *sections
	last := len(s) - 2
	switch {
	case last >= 0 && ins <= 0 && ins == s[last+1]:
		s[last] += n
	case last >= 0 && n == 0 && s[last] == 0:
		s[last+1] += ins
	case forceJoin && last >= 0:
		s[last] += n
		s[last+1] += ins
	default:
		*sections = append(s, n, ins)
	}
}

// addInsert is CodeMirror's addInsert: it records the text of the last
// section, adding to it when that section already has text. It never
// writes into a slice it did not make, as texts are shared between sets.
func addInsert(values *[][]uint16, sections []int, value []uint16) {
	if len(value) == 0 {
		return
	}
	index := (len(sections) - 2) >> 1
	v := *values
	if index < len(v) {
		last := v[len(v)-1]
		joined := make([]uint16, 0, len(last)+len(value))
		v[len(v)-1] = append(append(joined, last...), value...)
		return
	}
	for len(v) < index {
		v = append(v, nil)
	}
	*values = append(v, value)
}

// sectionIter is CodeMirror's SectionIter.
type sectionIter struct {
	set            *ChangeSet
	i, n, ins, off int
}

func newIter(set *ChangeSet) *sectionIter {
	it := &sectionIter{set: set}
	it.next()
	return it
}

func (it *sectionIter) next() {
	if s := it.set.sections; it.i < len(s) {
		it.n, it.ins = s[it.i], s[it.i+1]
		it.i += 2
	} else {
		it.n, it.ins = 0, -2
	}
	it.off = 0
}

func (it *sectionIter) done() bool { return it.ins == -2 }

func (it *sectionIter) len2() int {
	if it.ins < 0 {
		return it.n
	}
	return it.ins
}

func (it *sectionIter) text() []uint16 { return it.set.text((it.i - 2) >> 1) }

func (it *sectionIter) textBit(n int) []uint16 {
	t := it.text()
	from, to := min(it.off, len(t)), min(it.off+n, len(t))
	return t[from:to:to]
}

func (it *sectionIter) forward(n int) {
	if n == it.n {
		it.next()
	} else {
		it.n -= n
		it.off += n
	}
}

func (it *sectionIter) forward2(n int) {
	switch {
	case it.ins == -1:
		it.forward(n)
	case n == it.ins:
		it.next()
	default:
		it.ins -= n
		it.off += n
	}
}

// mapSet is CodeMirror's mapSet: a copy of setA that applies to the
// document after setB, both starting from the same document.
// codeeval-ignore debt/complexity: a line-for-line port of @codemirror/state's mapSet, kept in its shape so it reads against the original; the fixtures the JS library makes hold it to it.
func mapSet(setA, setB ChangeSet, before bool) (ChangeSet, error) {
	var sections []int
	var insert [][]uint16
	a, b := newIter(&setA), newIter(&setB)
	for inserted := -1; ; {
		switch {
		case a.done() && b.n > 0 || b.done() && a.n > 0:
			return ChangeSet{}, errMismatch
		case a.ins == -1 && b.ins == -1:
			// Move across ranges skipped by both sets.
			n := min(a.n, b.n)
			addSection(&sections, n, -1, false)
			a.forward(n)
			b.forward(n)
		// codeeval-ignore readability/mixed-condition: CodeMirror's own condition, as written there, so the port reads against it.
		case b.ins >= 0 && (a.ins < 0 || inserted == a.i || a.off == 0 && (b.n < a.n || b.n == a.n && !before)):
			// A change in B that comes before the next change in A: skip
			// it, and the changes in A it covers.
			n := b.n
			addSection(&sections, b.ins, -1, false)
			for n > 0 {
				if a.done() {
					return ChangeSet{}, errMismatch
				}
				piece := min(a.n, n)
				if a.ins >= 0 && inserted < a.i && a.n <= piece {
					addSection(&sections, 0, a.ins, false)
					addInsert(&insert, sections, a.text())
					inserted = a.i
				}
				a.forward(piece)
				n -= piece
			}
			b.next()
		case a.ins >= 0:
			// The part of a change in A up to the start of the next
			// non-deletion change in B.
			n, left := 0, a.n
			for left > 0 {
				if b.ins == -1 {
					piece := min(left, b.n)
					n += piece
					left -= piece
					b.forward(piece)
				} else if b.ins == 0 && b.n < left {
					left -= b.n
					b.next()
				} else {
					break
				}
			}
			if inserted < a.i {
				addSection(&sections, n, a.ins, false)
				addInsert(&insert, sections, a.text())
			} else {
				addSection(&sections, n, 0, false)
			}
			inserted = a.i
			a.forward(a.n - left)
		case a.done() && b.done():
			return ChangeSet{sections: sections, inserted: insert}, nil
		default:
			return ChangeSet{}, errMismatch
		}
	}
}

// composeSets is CodeMirror's composeSets: setA, then setB.
// codeeval-ignore debt/complexity: a line-for-line port of @codemirror/state's composeSets, kept in its shape so it reads against the original; the fixtures the JS library makes hold it to it.
func composeSets(setA, setB ChangeSet) (ChangeSet, error) {
	var sections []int
	var insert [][]uint16
	a, b := newIter(&setA), newIter(&setB)
	for open := false; ; {
		switch {
		case a.done() && b.done():
			return ChangeSet{sections: sections, inserted: insert}, nil
		case a.ins == 0: // A deletion in A.
			addSection(&sections, a.n, 0, open)
			a.next()
		case b.n == 0 && !b.done(): // An insertion in B.
			addSection(&sections, 0, b.ins, open)
			addInsert(&insert, sections, b.text())
			b.next()
		case a.done() || b.done():
			return ChangeSet{}, errMismatch
		default:
			n, sectionLen := min(a.len2(), b.n), len(sections)
			lenA := a.n
			if a.off != 0 {
				lenA = 0
			}
			switch {
			case a.ins == -1:
				insB := b.ins
				if b.ins != -1 && b.off != 0 {
					insB = 0
				}
				addSection(&sections, n, insB, open)
				if insB != 0 {
					addInsert(&insert, sections, b.text())
				}
			case b.ins == -1:
				addSection(&sections, lenA, n, open)
				addInsert(&insert, sections, a.textBit(n))
			default:
				insB := b.ins
				if b.off != 0 {
					insB = 0
				}
				addSection(&sections, lenA, insB, open)
				if b.off == 0 {
					addInsert(&insert, sections, b.text())
				}
			}
			// codeeval-ignore readability/mixed-condition: CodeMirror's own condition, as written there, so the port reads against it.
			open = (a.ins > n || b.ins >= 0 && b.n > n) && (open || len(sections) > sectionLen)
			a.forward2(n)
			b.forward(n)
		}
	}
}
