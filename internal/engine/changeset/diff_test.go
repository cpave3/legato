package changeset

import (
	"math/rand/v2"
	"strings"
	"testing"
	"time"
)

func mustApply(t *testing.T, c ChangeSet, doc string) string {
	t.Helper()
	out, err := c.Apply(doc)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	return out
}

func TestDiffChangesOnlyTheWordThatChanged(t *testing.T) {
	t.Parallel()
	before := "# Title\n\nThe quick brown fox jumps over the lazy dog.\nSecond line.\n"
	after := "# Title\n\nThe quick red fox jumps over the lazy dog.\nSecond line.\n"
	c := Diff(before, after)
	ranges := c.ChangedRanges()
	if len(ranges) != 1 {
		t.Fatalf("ChangedRanges = %v, want one", ranges)
	}
	r := ranges[0]
	at := UTF16Len("# Title\n\nThe quick ")
	if r != (Range{FromA: at, ToA: at + len("brown"), FromB: at, ToB: at + len("red")}) {
		t.Errorf("range = %+v, want brown → red at %d", r, at)
	}
	if got := mustApply(t, c, before); got != after {
		t.Errorf("Apply = %q", got)
	}
}

func TestDiffKeepsChangesInSeparateLinesApart(t *testing.T) {
	t.Parallel()
	before := "one 😀\ntwo\nthree\nfour\nfive\n"
	after := "one 😁\ntwo\nthree\nFOUR\nfive\nsix\n"
	c := Diff(before, after)
	if got := mustApply(t, c, before); got != after {
		t.Fatalf("Apply = %q", got)
	}
	if n := len(c.ChangedRanges()); n != 3 {
		t.Errorf("ChangedRanges = %v, want three changes", c.ChangedRanges())
	}
}

func TestDiffOfEqualTextsIsEmpty(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"", "a", "a\n😀\n"} {
		c := Diff(s, s)
		if !c.Empty() || c.Length() != UTF16Len(s) {
			t.Errorf("Diff(%q, same) = %v", s, c.sections)
		}
	}
}

// Property: Diff(a, b) applied to a is b, over random texts and edits.
func TestDiffRoundTrips(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(1048, 1))
	pieces := []string{"a", "b", " ", "\n", "\n", "😀", "é", "中", "\r", "word ", "line\n"}
	text := func(n int) string {
		var b strings.Builder
		for range rng.IntN(n + 1) {
			b.WriteString(pieces[rng.IntN(len(pieces))])
		}
		return b.String()
	}
	edit := func(s string) string {
		r := []rune(s)
		for range rng.IntN(4) {
			at := rng.IntN(len(r) + 1)
			end := min(len(r), at+rng.IntN(4))
			r = append(r[:at:at], append([]rune(text(3)), r[end:]...)...)
		}
		return string(r)
	}
	for i := range 2000 {
		a := text(40)
		b := text(40)
		if i%2 == 0 {
			b = edit(a)
		}
		c := Diff(a, b)
		if c.Length() != UTF16Len(a) || c.NewLength() != UTF16Len(b) {
			t.Fatalf("Diff(%q, %q): lengths %d %d", a, b, c.Length(), c.NewLength())
		}
		if got := mustApply(t, c, a); got != b {
			t.Fatalf("Diff(%q, %q).Apply = %q", a, b, got)
		}
	}
}

func TestDiffOfLargeTextsIsBounded(t *testing.T) {
	t.Parallel()
	var a, b strings.Builder
	for i := range 3000 {
		a.WriteString("| row " + strings.Repeat("x", i%7) + " | a |\n")
		b.WriteString("| row " + strings.Repeat("y", i%5) + " | b |\n")
	}
	start := time.Now()
	c := Diff("head\n"+a.String()+"tail\n", "head\n"+b.String()+"tail\n")
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("Diff took %v", took)
	}
	if got := mustApply(t, c, "head\n"+a.String()+"tail\n"); got != "head\n"+b.String()+"tail\n" {
		t.Error("large Diff does not round-trip")
	}
	if n := len(c.ChangedRanges()); n != 1 {
		t.Errorf("past the bound, ChangedRanges = %d, want one replacement", n)
	}
	r := c.ChangedRanges()[0]
	if r.FromA < len("head\n| row ") {
		t.Errorf("the replacement starts at %d, before the common prefix ends", r.FromA)
	}
}
