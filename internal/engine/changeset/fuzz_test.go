package changeset

import (
	"strings"
	"testing"
)

// Any two change sets read from JSON can be combined without a panic or a
// hang: an error is the only way to fail.
func FuzzOperationsNeverPanic(f *testing.F) {
	for _, seed := range [][2]string{
		{`[5,[6],5,[5,"𝒳"]]`, `[11,[7,"xx"],3]`},
		{`[[0,"a"],[0],0,[2],[0,"b"]]`, `[[0],[2,"x"],[0,"y"]]`},
		{`[0,[0],[1,""],1]`, `[2,[0,"q"]]`},
		{`[]`, `[[0,"a","b"]]`},
	} {
		f.Add(seed[0], seed[1])
	}
	f.Fuzz(func(t *testing.T, x, y string) {
		a, errA := FromJSON([]byte(x))
		b, errB := FromJSON([]byte(y))
		if errA != nil || errB != nil {
			return
		}
		doc := strings.Repeat("a", a.Length())
		if out, err := a.Apply(doc); err != nil || UTF16Len(out) != a.NewLength() {
			t.Fatalf("Apply: %q %v", out, err)
		}
		_, _ = a.Invert(doc)
		// Lengths that fit, so the algorithms run past the length check.
		if _, err := a.Compose(padTo(b, a.NewLength())); err != nil && b.Length() <= a.NewLength() {
			t.Fatalf("Compose %s with %s: %v", x, y, err)
		}
		for _, before := range []bool{false, true} {
			if _, err := a.Map(padTo(b, a.Length()), before); err != nil && b.Length() <= a.Length() {
				t.Fatalf("Map %s over %s: %v", x, y, err)
			}
		}
		_, _ = a.MapPos(a.Length()/2, -1)
		_ = a.ChangedRanges()
		if _, err := FromJSON(must(a.MarshalJSON())); err != nil {
			t.Fatalf("round trip of %s: %v", x, err)
		}
	})
}

// padTo leaves c's document longer by an unchanged tail, up to length.
func padTo(c ChangeSet, length int) ChangeSet {
	if n := length - c.Length(); n > 0 {
		c.sections = append(append([]int(nil), c.sections...), n, -1)
	}
	return c
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}
