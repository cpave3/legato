package linediff_test

import (
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/leaf/linediff"
)

func TestUnchangedTextHasNoDiff(t *testing.T) {
	t.Parallel()
	if got := linediff.Unified("a", "b", "one\ntwo\n", "one\ntwo\n", 3); got != "" {
		t.Fatalf("diff = %q", got)
	}
}

func TestADiffShowsTheChangedLinesWithContext(t *testing.T) {
	t.Parallel()
	before := "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n"
	after := "1\n2\n3\n4\nfive\n6\n7\n8\n9\n10\neleven\n"
	got := linediff.Unified("before.md", "after.md", before, after, 1)
	want := "--- before.md\n+++ after.md\n@@ -4,3 +4,3 @@\n 4\n-5\n+five\n 6\n@@ -10 +10,2 @@\n 10\n+eleven\n"
	if got != want {
		t.Fatalf("diff =\n%s\nwant\n%s", got, want)
	}
}

func TestATextWrittenFromNothingIsAllAdded(t *testing.T) {
	t.Parallel()
	got := linediff.Unified("a", "b", "", "x\ny", 3)
	if !strings.Contains(got, "@@ -0,0 +1,2 @@\n+x\n+y\n") {
		t.Fatalf("diff = %q", got)
	}
}

func TestATooLargeDiffSaysSo(t *testing.T) {
	t.Parallel()
	before := strings.Repeat("a\n", 6000)
	after := strings.Repeat("b\n", 6000)
	if got := linediff.Unified("a", "b", before, after, 3); got != linediff.TooLarge {
		t.Fatalf("diff starts %q", got[:40])
	}
}
