package reviewscope

import (
	"reflect"
	"testing"
)

func TestGroupByDirectorySortsDirectoriesAndPaths(t *testing.T) {
	t.Parallel()
	got := GroupByDirectory([]string{
		"web/src/b.ts",
		"internal/x.go",
		"go.mod",
		"web/a.ts",
		"README.md",
		"cmd/legato/main.go",
	}, 0)
	want := []Batch{
		{Dir: "", Part: 1, Parts: 1, Paths: []string{"README.md", "go.mod"}},
		{Dir: "cmd", Part: 1, Parts: 1, Paths: []string{"cmd/legato/main.go"}},
		{Dir: "internal", Part: 1, Parts: 1, Paths: []string{"internal/x.go"}},
		{Dir: "web", Part: 1, Parts: 1, Paths: []string{"web/a.ts", "web/src/b.ts"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("GroupByDirectory =\n%v\nwant\n%v", got, want)
	}
}

func TestGroupByDirectoryCutsEachGroupIntoChunksOfAtMostN(t *testing.T) {
	t.Parallel()
	got := GroupByDirectory([]string{
		"a/5", "a/1", "b/1", "a/3", "a/2", "a/4",
	}, 2)
	want := []Batch{
		{Dir: "a", Part: 1, Parts: 3, Paths: []string{"a/1", "a/2"}},
		{Dir: "a", Part: 2, Parts: 3, Paths: []string{"a/3", "a/4"}},
		{Dir: "a", Part: 3, Parts: 3, Paths: []string{"a/5"}},
		{Dir: "b", Part: 1, Parts: 1, Paths: []string{"b/1"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("GroupByDirectory =\n%v\nwant\n%v", got, want)
	}
}

func TestGroupByDirectoryIsTheSameWhateverTheInputOrder(t *testing.T) {
	t.Parallel()
	a := GroupByDirectory([]string{"x/1", "y/2", "x/3", "z"}, 1)
	b := GroupByDirectory([]string{"z", "x/3", "y/2", "x/1"}, 1)
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("order changed the result:\n%v\n%v", a, b)
	}
}

func TestGroupByDirectoryOfNothingIsNothing(t *testing.T) {
	t.Parallel()
	if got := GroupByDirectory(nil, 3); len(got) != 0 {
		t.Fatalf("GroupByDirectory(nil) = %v", got)
	}
}

func TestGroupByDirectoryDoesNotChangeItsInput(t *testing.T) {
	t.Parallel()
	in := []string{"b/1", "a/1"}
	GroupByDirectory(in, 0)
	if in[0] != "b/1" {
		t.Fatalf("input reordered: %v", in)
	}
}
