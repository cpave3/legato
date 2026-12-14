// Package changeset is a Go port of the parts of CodeMirror 6's ChangeSet
// (@codemirror/state 6.7.6) a server needs to be the authority for
// @codemirror/collab: a change set read from and written as ChangeSet.toJSON's
// JSON, applied to a document, composed, mapped over another change set
// (operational transformation), inverted, and built from changes or from a
// diff of two texts.
//
// Every position and length in a change set counts UTF-16 code units, as
// CodeMirror does; documents and inserted text are Go strings (UTF-8), and
// UTF16Len, UTF16Offset and ByteOffset convert between the two. CodeMirror
// joins lines with \n; a document is expected to hold no \r, as an editor
// with the default line separator never does.
//
// It follows CodeMirror's algorithms (mapSet, composeSets, addSection,
// addInsert) step for step, so its results match the JavaScript library's
// to the JSON; testdata/gen.mjs writes the fixtures that hold it to that.
// Where CodeMirror throws, it returns an error; it never panics on input.
package changeset

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// ChangeSet is a group of changes to a document of one length. Its zero
// value is the empty change set of an empty document. A ChangeSet is never
// changed in place: every method returns a new one.
type ChangeSet struct {
	// sections are pairs: a length in the document before, then -1 for a
	// part left as it is, or the length of what replaces it.
	sections []int
	// inserted holds, at each section's index, the text it inserts, as
	// UTF-16 code units with \n between lines. It may be shorter than the
	// sections; a missing entry is empty.
	inserted [][]uint16
}

// Change replaces From to To (UTF-16 positions in the document before) with
// Insert. To must not be less than From.
type Change struct {
	From   int    `json:"from"`
	To     int    `json:"to"`
	Insert string `json:"insert"`
}

// Range is a changed range: FromA to ToA in the document before, replaced
// by FromB to ToB in the document after.
type Range struct {
	FromA, ToA, FromB, ToB int
}

// ErrLength is returned when a document or change set does not have the
// length a change set needs.
var ErrLength = errors.New("changeset: length mismatch")

// ErrInvalid is returned for JSON that is not a change set.
var ErrInvalid = errors.New("changeset: invalid JSON representation of ChangeSet")

func (c ChangeSet) text(index int) []uint16 {
	if index < len(c.inserted) {
		return c.inserted[index]
	}
	return nil
}

// Length is the length of the document before the changes.
func (c ChangeSet) Length() int {
	n := 0
	for i := 0; i < len(c.sections); i += 2 {
		n += c.sections[i]
	}
	return n
}

// NewLength is the length of the document after the changes.
func (c ChangeSet) NewLength() int {
	n := 0
	for i := 0; i < len(c.sections); i += 2 {
		if ins := c.sections[i+1]; ins < 0 {
			n += c.sections[i]
		} else {
			n += ins
		}
	}
	return n
}

// Empty is true when the change set changes nothing.
func (c ChangeSet) Empty() bool {
	return len(c.sections) == 0 || len(c.sections) == 2 && c.sections[1] < 0
}

// Apply applies the changes to doc, which must be Length() long.
func (c ChangeSet) Apply(doc string) (string, error) {
	u := units(doc)
	if len(u) != c.Length() {
		return "", fmt.Errorf("%w: applying a change set of length %d to a document of length %d", ErrLength, c.Length(), len(u))
	}
	out := make([]uint16, 0, c.NewLength())
	pos := 0
	for i := 0; i < len(c.sections); i += 2 {
		n, ins := c.sections[i], c.sections[i+1]
		if ins < 0 {
			out = append(out, u[pos:pos+n]...)
		} else {
			out = append(out, c.text(i>>1)...)
		}
		pos += n
	}
	return unitString(out), nil
}

// Invert returns the change set that takes the document these changes make
// back to doc, the document before them.
func (c ChangeSet) Invert(doc string) (ChangeSet, error) {
	u := units(doc)
	if len(u) != c.Length() {
		return ChangeSet{}, fmt.Errorf("%w: inverting a change set of length %d over a document of length %d", ErrLength, c.Length(), len(u))
	}
	sections := append([]int(nil), c.sections...)
	var inserted [][]uint16
	for i, pos := 0, 0; i < len(sections); i += 2 {
		n, ins := sections[i], sections[i+1]
		if ins >= 0 {
			sections[i], sections[i+1] = ins, n
			for index := i >> 1; len(inserted) < index; {
				inserted = append(inserted, nil)
			}
			if n > 0 {
				inserted = append(inserted, u[pos:pos+n:pos+n])
			} else {
				inserted = append(inserted, nil)
			}
		}
		pos += n
	}
	return ChangeSet{sections: sections, inserted: inserted}, nil
}

// Compose returns the change set that does c and then other, which must
// start from the document c makes.
func (c ChangeSet) Compose(other ChangeSet) (ChangeSet, error) {
	if c.NewLength() != other.Length() {
		return ChangeSet{}, fmt.Errorf("%w: composing a change set to length %d with one of length %d", ErrLength, c.NewLength(), other.Length())
	}
	if c.Empty() {
		return other, nil
	}
	if other.Empty() {
		return c, nil
	}
	return composeSets(c, other)
}

// Map maps c over other, both starting from the same document, giving a
// change set that applies after other. When before is true, c is ordered as
// if it came before other (CodeMirror's ChangeSet.map(other, before)).
// a.Compose(b.Map(a, false)) and b.Compose(a.Map(b, true)) make the same
// document.
func (c ChangeSet) Map(other ChangeSet, before bool) (ChangeSet, error) {
	if c.Length() != other.Length() {
		return ChangeSet{}, fmt.Errorf("%w: mapping a change set of length %d over one of length %d", ErrLength, c.Length(), other.Length())
	}
	if other.Empty() {
		return c, nil
	}
	return mapSet(c, other, before)
}

// MapPos maps a position in the document before to the document after, as
// ChangeDesc.mapPos does with MapMode.Simple. assoc says which side a
// position where text was inserted sticks to: below zero before the
// insertion, otherwise after it.
func (c ChangeSet) MapPos(pos, assoc int) (int, error) {
	if pos < 0 {
		return 0, fmt.Errorf("changeset: position %d is out of range", pos)
	}
	posA, posB := 0, 0
	for i := 0; i < len(c.sections); i += 2 {
		n, ins := c.sections[i], c.sections[i+1]
		endA := posA + n
		if ins < 0 {
			if endA > pos {
				return posB + (pos - posA), nil
			}
			posB += n
		} else {
			if endA > pos || endA == pos && assoc < 0 && n == 0 {
				if pos == posA || assoc < 0 {
					return posB, nil
				}
				return posB + ins, nil
			}
			posB += ins
		}
		posA = endA
	}
	if pos > posA {
		return 0, fmt.Errorf("changeset: position %d is out of range for a change set of length %d", pos, posA)
	}
	return posB, nil
}

// ChangedRanges lists the changed ranges in order, adjacent changes joined
// (ChangeDesc.iterChangedRanges without individual).
func (c ChangeSet) ChangedRanges() []Range {
	var out []Range
	s := c.sections
	for posA, posB, i := 0, 0, 0; i < len(s); {
		n, ins := s[i], s[i+1]
		i += 2
		if ins < 0 {
			posA += n
			posB += n
			continue
		}
		endA, endB := posA, posB
		for {
			endA += n
			endB += ins
			if i == len(s) || s[i+1] < 0 {
				break
			}
			n, ins = s[i], s[i+1]
			i += 2
		}
		out = append(out, Range{FromA: posA, ToA: endA, FromB: posB, ToB: endB})
		posA, posB = endA, endB
	}
	return out
}

// Identity is the change set that changes nothing in a document of the
// given UTF-16 length (CodeMirror's ChangeSet.empty).
func Identity(length int) ChangeSet {
	if length <= 0 {
		return ChangeSet{}
	}
	return ChangeSet{sections: []int{length, -1}}
}

// Of builds a change set from changes to a document of the given length,
// as CodeMirror's ChangeSet.of does with an array of {from, to, insert}:
// in any order, each in the positions of the document before, a later one
// that starts before an earlier one's end mapped over it. Inserted text is
// split at \r\n, \r and \n and joined with \n.
func Of(changes []Change, length int) (ChangeSet, error) {
	if length < 0 {
		return ChangeSet{}, fmt.Errorf("changeset: negative document length %d", length)
	}
	var (
		sections []int
		inserted [][]uint16
		pos      int
		total    *ChangeSet
	)
	flush := func(force bool) error {
		if !force && len(sections) == 0 {
			return nil
		}
		if pos < length {
			addSection(&sections, length-pos, -1, false)
		}
		set := ChangeSet{sections: sections, inserted: inserted}
		if total == nil {
			total = &set
		} else {
			mapped, err := set.Map(*total, false)
			if err != nil {
				return err
			}
			next, err := total.Compose(mapped)
			if err != nil {
				return err
			}
			total = &next
		}
		sections, inserted, pos = nil, nil, 0
		return nil
	}
	for _, ch := range changes {
		if ch.From > ch.To || ch.From < 0 || ch.To > length {
			return ChangeSet{}, fmt.Errorf("changeset: invalid change range %d to %d (in a document of length %d)", ch.From, ch.To, length)
		}
		text := units(normalizeLines(ch.Insert))
		if ch.From == ch.To && len(text) == 0 {
			continue
		}
		if ch.From < pos {
			if err := flush(false); err != nil {
				return ChangeSet{}, err
			}
		}
		if ch.From > pos {
			addSection(&sections, ch.From-pos, -1, false)
		}
		addSection(&sections, ch.To-ch.From, len(text), false)
		addInsert(&inserted, sections, text)
		pos = ch.To
	}
	if err := flush(total == nil); err != nil {
		return ChangeSet{}, err
	}
	return *total, nil
}

// MarshalJSON writes the change set as CodeMirror's ChangeSet.toJSON does:
// a number for a part left as it is, [length] for a deletion, and
// [length, line, line...] for a replacement.
func (c ChangeSet) MarshalJSON() ([]byte, error) {
	parts := make([]any, 0, len(c.sections)/2)
	for i := 0; i < len(c.sections); i += 2 {
		n, ins := c.sections[i], c.sections[i+1]
		switch {
		case ins < 0:
			parts = append(parts, n)
		case ins == 0:
			parts = append(parts, []any{n})
		default:
			part := []any{n}
			for _, line := range strings.Split(unitString(c.text(i>>1)), "\n") {
				part = append(part, line)
			}
			parts = append(parts, part)
		}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(parts); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// UnmarshalJSON reads what MarshalJSON writes; see FromJSON.
func (c *ChangeSet) UnmarshalJSON(data []byte) error {
	set, err := FromJSON(data)
	if err != nil {
		return err
	}
	*c = set
	return nil
}

// maxLength bounds any one length read from JSON, so sums cannot overflow.
const maxLength = math.MaxInt32

// FromJSON reads a change set from ChangeSet.toJSON's JSON. It refuses what
// CodeMirror refuses, and also negative or fractional lengths, lengths past
// 2³¹-1, inserted lines that hold a \n, and parts that change nothing in no
// length (0, [0], [0, ""]), none of which CodeMirror writes; on the last,
// its own map and compose can fail where sets of equal length never do.
// codeeval-ignore debt/complexity: one pass that refuses each malformed form ChangeSet.fromJSON's input can take, in the order it reads them; splitting it scatters those checks.
func FromJSON(data []byte) (ChangeSet, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var parts []any
	if err := dec.Decode(&parts); err != nil || parts == nil {
		return ChangeSet{}, ErrInvalid
	}
	// Nothing may follow the array, a stray ] or } included.
	if _, err := dec.Token(); err != io.EOF {
		return ChangeSet{}, ErrInvalid
	}
	var c ChangeSet
	for i, part := range parts {
		if num, ok := part.(json.Number); ok {
			n, err := length(num)
			if err != nil || n == 0 {
				return ChangeSet{}, ErrInvalid
			}
			c.sections = append(c.sections, n, -1)
			continue
		}
		arr, ok := part.([]any)
		if !ok || len(arr) == 0 {
			return ChangeSet{}, ErrInvalid
		}
		num, ok := arr[0].(json.Number)
		if !ok {
			return ChangeSet{}, ErrInvalid
		}
		n, err := length(num)
		if err != nil {
			return ChangeSet{}, err
		}
		lines := make([]string, 0, len(arr)-1)
		for _, e := range arr[1:] {
			line, ok := e.(string)
			if !ok || strings.ContainsRune(line, '\n') {
				return ChangeSet{}, ErrInvalid
			}
			lines = append(lines, line)
		}
		text := units(strings.Join(lines, "\n"))
		if len(text) > maxLength || n == 0 && len(text) == 0 {
			return ChangeSet{}, ErrInvalid
		}
		if len(text) == 0 {
			c.sections = append(c.sections, n, 0)
			continue
		}
		for len(c.inserted) < i {
			c.inserted = append(c.inserted, nil)
		}
		c.inserted = append(c.inserted, text)
		c.sections = append(c.sections, n, len(text))
	}
	return c, nil
}

func length(num json.Number) (int, error) {
	n, err := strconv.ParseInt(string(num), 10, 64)
	if err != nil {
		f, ferr := strconv.ParseFloat(string(num), 64)
		if ferr != nil || f != math.Trunc(f) || f < 0 || f > maxLength {
			return 0, ErrInvalid
		}
		n = int64(f)
	}
	if n < 0 || n > maxLength {
		return 0, ErrInvalid
	}
	return int(n), nil
}
