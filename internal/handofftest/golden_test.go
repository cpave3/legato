package handofftest

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

var updateGoldens = flag.Bool("update", false, "rewrite testdata/reviews/*.golden from what the code says now")

// goldenDir holds the review-pass goldens: today's reviewer brief,
// submission refusals, composed review and rebase carry, byte for byte
// (LEG-1064), so the review modules that replace them (LEG-1055) can be
// held to the same output.
const goldenDir = "testdata/reviews"

// assertGolden compares got with testdata/reviews/<name>.golden, whole
// bytes. With -update it writes got there instead, and only when it
// differs, so -update on unchanged code changes no file.
func assertGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join(goldenDir, name+".golden")
	want, err := os.ReadFile(path)
	if *updateGoldens {
		if err == nil && bytes.Equal(want, []byte(got)) {
			return
		}
		if err := os.MkdirAll(goldenDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err != nil {
		t.Fatalf("%s: %v (go test ./internal/handofftest -run %s -update writes it)", path, err, t.Name())
	}
	if !bytes.Equal(want, []byte(got)) {
		t.Errorf("%s differs from what the code says now (go test ./internal/handofftest -run %s -update rewrites it):\n--- want\n%s\n--- got\n%s", path, t.Name(), want, got)
	}
}

// scrub replaces each value of a run that is made afresh every time (a
// task ID, a finding ID, a temporary folder) with its stable name, longest
// first so no value is replaced inside a longer one.
func scrub(s string, names map[string]string) string {
	values := make([]string, 0, len(names))
	for v := range names {
		if v != "" {
			values = append(values, v)
		}
	}
	sort.Slice(values, func(i, j int) bool {
		if len(values[i]) != len(values[j]) {
			return len(values[i]) > len(values[j])
		}
		return values[i] < values[j]
	})
	pairs := make([]string, 0, 2*len(values))
	for _, v := range values {
		pairs = append(pairs, v, names[v])
	}
	return strings.NewReplacer(pairs...).Replace(s)
}
