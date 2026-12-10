package changeset

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestFromJSONRefusesWhatIsNotAChangeSet(t *testing.T) {
	t.Parallel()
	for _, in := range []string{
		``, `null`, `{}`, `"x"`, `3`, `[`, `[1] [2]`,
		`["a"]`, `[[]]`, `[["a"]]`, `[[1, 2]]`, `[[1, "a", null]]`, `[null]`, `[true]`,
		`[-1]`, `[[-2]]`, `[1.5]`, `[[2.5, "x"]]`, `[1e300]`, `[4294967296]`,
		`[[0, "a\nb"]]`,
		// Zero-length parts that change nothing, which CodeMirror never writes.
		`[0]`, `[1, 0]`, `[[0]]`, `[[0, ""]]`,
	} {
		if c, err := FromJSON([]byte(in)); err == nil {
			t.Errorf("FromJSON(%s) = %v, want an error", in, c.sections)
		}
	}
}

func TestFromJSONReadsWhatCodeMirrorWrites(t *testing.T) {
	t.Parallel()
	c, err := FromJSON([]byte(`[2, [1, "x", "😀"], [3], 1.0]`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Length() != 7 || c.NewLength() != 7 {
		t.Errorf("Length %d NewLength %d, want 7 and 7", c.Length(), c.NewLength())
	}
	got, err := c.Apply("ab-1234")
	if err != nil || got != "abx\n😀4" {
		t.Errorf("Apply = %q, %v", got, err)
	}
	var inStruct struct{ Changes ChangeSet }
	if err := json.Unmarshal([]byte(`{"Changes": [1, [0, "z"]]}`), &inStruct); err != nil {
		t.Fatal(err)
	}
	if out, _ := json.Marshal(inStruct); string(out) != `{"Changes":[1,[0,"z"]]}` {
		t.Errorf("struct round trip = %s", out)
	}
	if out, _ := json.Marshal(ChangeSet{}); string(out) != `[]` {
		t.Errorf("zero value = %s, want []", out)
	}
}

func TestApplyRefusesADocumentOfAnotherLength(t *testing.T) {
	t.Parallel()
	c, _ := FromJSON([]byte(`[1, [1, "b"]]`))
	// "😀" is two UTF-16 units, the length the set needs; "ab" also is,
	// "abc" and "é" are not.
	for doc, ok := range map[string]bool{"ab": true, "😀": true, "abc": false, "é": false} {
		_, err := c.Apply(doc)
		if ok != (err == nil) {
			t.Errorf("Apply(%q) error %v", doc, err)
		}
		if err != nil && !errors.Is(err, ErrLength) {
			t.Errorf("Apply(%q) error %v is not ErrLength", doc, err)
		}
	}
	if _, err := c.Invert("abc"); !errors.Is(err, ErrLength) {
		t.Errorf("Invert error %v", err)
	}
	other, _ := FromJSON([]byte(`[3]`))
	if _, err := c.Compose(other); !errors.Is(err, ErrLength) {
		t.Errorf("Compose error %v", err)
	}
	if _, err := c.Map(other, false); !errors.Is(err, ErrLength) {
		t.Errorf("Map error %v", err)
	}
	if _, err := c.MapPos(3, 1); err == nil {
		t.Error("MapPos past the end gave no error")
	}
}

func TestOfRefusesARangeOutsideTheDocument(t *testing.T) {
	t.Parallel()
	for _, ch := range []Change{{From: -1, To: 0}, {From: 2, To: 1}, {From: 0, To: 4}} {
		if _, err := Of([]Change{ch}, 3); err == nil {
			t.Errorf("Of(%+v) gave no error", ch)
		}
	}
}

func TestOfSplitsInsertedLinesAsCodeMirrorDoes(t *testing.T) {
	t.Parallel()
	c, err := Of([]Change{{From: 1, To: 1, Insert: "x\r\ny\rz"}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if out, _ := json.Marshal(c); string(out) != `[1,[0,"x","y","z"]]` {
		t.Errorf("Of = %s", out)
	}
}

func TestUTF16HelpersCountAstralCharactersAsTwo(t *testing.T) {
	t.Parallel()
	s := "a😀é\nb" // bytes: a=0, 😀=1..4, é=5..6, \n=7, b=8
	if n := UTF16Len(s); n != 6 {
		t.Errorf("UTF16Len = %d, want 6", n)
	}
	for _, c := range []struct{ byteIndex, utf16 int }{{0, 0}, {1, 1}, {5, 3}, {7, 4}, {8, 5}, {9, 6}} {
		if got := UTF16Offset(s, c.byteIndex); got != c.utf16 {
			t.Errorf("UTF16Offset(%d) = %d, want %d", c.byteIndex, got, c.utf16)
		}
		if got := ByteOffset(s, c.utf16); got != c.byteIndex {
			t.Errorf("ByteOffset(%d) = %d, want %d", c.utf16, got, c.byteIndex)
		}
	}
	// Inside the surrogate pair: the start of the emoji.
	if got := ByteOffset(s, 2); got != 1 {
		t.Errorf("ByteOffset(2) = %d, want 1", got)
	}
	if got := ByteOffset(s, 99); got != len(s) {
		t.Errorf("ByteOffset past the end = %d", got)
	}
}

// ChangeSet.empty(length).toJSON() is [length], or [] for an empty document.
func TestIdentityChangesNothing(t *testing.T) {
	t.Parallel()
	for length, want := range map[int]string{0: `[]`, 7: `[7]`} {
		c := Identity(length)
		if out, _ := json.Marshal(c); string(out) != want || !c.Empty() || c.Length() != length || c.NewLength() != length {
			t.Errorf("Identity(%d) = %s, empty %v", length, out, c.Empty())
		}
	}
}

func TestFromJSONRefusesAnythingAfterTheArray(t *testing.T) {
	t.Parallel()
	for _, input := range []string{`[1]]`, `[1]}`, `[1] [2]`, `[1] x`} {
		if _, err := FromJSON([]byte(input)); err == nil {
			t.Errorf("%s was read", input)
		}
	}
	if _, err := FromJSON([]byte(" [1] \n")); err != nil {
		t.Errorf("white space after the array: %v", err)
	}
}
