package obsidianmd_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/obsidianmd"
	"gopkg.in/yaml.v3"
)

func edit(t *testing.T, src string, set ...obsidianmd.Field) string {
	t.Helper()
	out, err := obsidianmd.EditFrontmatter([]byte(src), set)
	if err != nil {
		t.Fatalf("EditFrontmatter: %v", err)
	}
	return string(out)
}

// Obsidian Help › Properties: properties are the YAML at the top of a note;
// an edit keeps the keys it does not change.
func TestEditFrontmatterChangesOnlyTheKeysGiven(t *testing.T) {
	t.Parallel()
	src := "---\n# about the note\ncreated: 2026-01-02 # first written\ntitle: \"Quoted\"\nstatus: draft # still drafting\ntags: [a, b]\nunknown:\n  nested: 1 # kept\n---\n# Body\n\n  keep  this  \n"
	got := edit(t, src,
		obsidianmd.Field{Key: "status", Value: obsidianmd.Str("done")},
		obsidianmd.Field{Key: "created", Value: obsidianmd.Str("2030-01-01"), OnlyIfMissing: true},
		obsidianmd.Field{Key: "aliases", Value: obsidianmd.List("One", "Two")},
	)
	want := "---\n# about the note\ncreated: 2026-01-02 # first written\ntitle: \"Quoted\"\nstatus: done # still drafting\ntags: [a, b]\nunknown:\n  nested: 1 # kept\naliases:\n  - One\n  - Two\n---\n# Body\n\n  keep  this  \n"
	if got != want {
		t.Errorf("%s: got\n%s\nwant\n%s", helpProperties, got, want)
	}
}

func TestEditFrontmatterReplacesAListWithABlockList(t *testing.T) {
	t.Parallel()
	got := edit(t, "---\ntags: [a, b]\nother: [x, y]\n---\n", obsidianmd.Field{Key: "tags", Value: obsidianmd.List("c")})
	want := "---\ntags:\n  - c\nother: [x, y]\n---\n"
	if got != want {
		t.Errorf("%s: got\n%s\nwant\n%s", helpProperties, got, want)
	}
}

func TestEditFrontmatterWritesNestedMaps(t *testing.T) {
	t.Parallel()
	got := edit(t, "---\na: 1\n---\nbody", obsidianmd.Field{Key: "legato", Value: obsidianmd.Map(
		obsidianmd.KV{Key: "task", Value: obsidianmd.Str("LEG-1")},
		obsidianmd.KV{Key: "year", Value: obsidianmd.Str("2026")},
	)})
	want := "---\na: 1\nlegato:\n  task: LEG-1\n  year: \"2026\"\n---\nbody"
	if got != want {
		t.Errorf("%s: got\n%s\nwant\n%s", undocumented, got, want)
	}
}

func TestEditFrontmatterAddsFrontmatterToAFileWithNone(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, src, want string }{
		{"plain", "# Title\n", "---\ncreated: 2026-01-02\n---\n# Title\n"},
		{"empty file", "", "---\ncreated: 2026-01-02\n---\n"},
		{"after a BOM", "\ufeffText", "\ufeff---\ncreated: 2026-01-02\n---\nText"},
		{"with the file's CRLF", "Text\r\nmore\r\n", "---\r\ncreated: 2026-01-02\r\n---\r\nText\r\nmore\r\n"},
		{"a thematic break is not frontmatter", "---\nnot closed\n", "---\ncreated: 2026-01-02\n---\n---\nnot closed\n"},
	}
	date := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!timestamp", Value: "2026-01-02"}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := edit(t, tc.src, obsidianmd.Field{Key: "created", Value: date, OnlyIfMissing: true})
			if got != tc.want {
				t.Errorf("%s: got %q, want %q", helpProperties, got, tc.want)
			}
		})
	}
}

func TestEditFrontmatterKeepsTheBlocksForm(t *testing.T) {
	t.Parallel()
	cases := []struct{ name, src, want string }{
		{"a BOM in front of the block", "\ufeff---\na: 1\n---\nx", "\ufeff---\na: 1\nb: two\n---\nx"},
		{"CRLF line endings", "---\r\na: 1\r\n---\r\nx\r\n", "---\r\na: 1\r\nb: two\r\n---\r\nx\r\n"},
		{"a closing delimiter at the end of the file", "---\na: 1\n---", "---\na: 1\nb: two\n---"},
		{"an empty block", "---\n---\nx", "---\nb: two\n---\nx"},
		{"a block of only comments keeps its comment", "---\n# just a comment\n---\nx", "---\n# just a comment\nb: two\n---\nx"},
		{"JSON frontmatter comes back as YAML", "---\n{\"a\": 1, \"l\": [1, 2]}\n---\nx", "---\n\"a\": 1\n\"l\": [1, 2]\nb: two\n---\nx"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := edit(t, tc.src, obsidianmd.Field{Key: "b", Value: obsidianmd.Str("two")})
			if got != tc.want {
				t.Errorf("%s: got %q, want %q", undocumented, got, tc.want)
			}
		})
	}
}

func TestEditFrontmatterLeavesTheBodyByteForByte(t *testing.T) {
	t.Parallel()
	body := "\n\n# H\r\n\ttabs\x00 and   spaces   \n---\nnot: frontmatter\n---\n\xff\xfe no newline"
	got := edit(t, "---\na: 1\n---"+"\n"+body, obsidianmd.Field{Key: "a", Value: obsidianmd.Str("2")})
	if !strings.HasSuffix(got, "\n---\n"+body) {
		t.Errorf("%s: body changed: %q", undocumented, got)
	}
}

func TestEditFrontmatterReturnsTheFileWhenNothingChanges(t *testing.T) {
	t.Parallel()
	src := "---\ncreated:   2026-01-02\n\n\nb:    x\n---\nbody"
	for name, tc := range map[string]struct {
		src string
		set []obsidianmd.Field
	}{
		"no fields":                     {src, nil},
		"only a missing-only":           {src, []obsidianmd.Field{{Key: "created", Value: obsidianmd.Str("later"), OnlyIfMissing: true}}},
		"no fields, broken frontmatter": {"---\na: [unclosed\n---\nbody", nil},
	} {
		src := tc.src
		got, err := obsidianmd.EditFrontmatter([]byte(src), tc.set)
		if err != nil || string(got) != src {
			t.Errorf("%s: %s: got %q, %v; want the file unchanged", undocumented, name, got, err)
		}
	}
}

func TestEditFrontmatterKeepsWhatAnAliasOfAReplacedValueSaid(t *testing.T) {
	t.Parallel()
	// Undocumented in Obsidian Help; follows LEG-833: an alias in a key the
	// edit leaves alone keeps its value when the anchor's value is replaced.
	got := edit(t, "---\ntags: &t [old]\nnested:\n  inner: &i x\nbackup: *t\nother: *i\n---\nbody\n",
		obsidianmd.Field{Key: "tags", Value: obsidianmd.List("new")},
		obsidianmd.Field{Key: "nested", Value: obsidianmd.Str("flat")},
	)
	doc := obsidianmd.Parse([]byte(got))
	if doc.FrontmatterErr != nil {
		t.Fatalf("%s: the edit wrote frontmatter that does not parse: %v\n%s", undocumented, doc.FrontmatterErr, got)
	}
	var fields struct {
		Tags   []string
		Backup []string
		Other  string
		Nested string
	}
	if err := doc.Frontmatter.Decode(&fields); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(fields.Tags) != "[new]" || fmt.Sprint(fields.Backup) != "[old]" || fields.Other != "x" || fields.Nested != "flat" {
		t.Errorf("%s: got %+v from\n%s", undocumented, fields, got)
	}
}

func TestEditFrontmatterRefusesAliasesItCannotCopy(t *testing.T) {
	t.Parallel()
	// Undocumented in Obsidian Help; follows LEG-833: an alias to a replaced
	// value is copied, so one that refers to itself, or nested aliases that
	// would copy into a huge block, are refused rather than expanded.
	var bomb strings.Builder
	bomb.WriteString("---\nold:\n  - &a0 [x, x]\n")
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&bomb, "  - &a%d [*a%d, *a%d]\n", i, i-1, i-1)
	}
	bomb.WriteString("backup: *a40\n---\nbody\n")
	for name, src := range map[string]string{
		"an alias in its own anchor": "---\nold: &a [*a]\nbackup: *a\n---\nbody\n",
		"nested aliases":             bomb.String(),
	} {
		_, err := obsidianmd.EditFrontmatter([]byte(src), []obsidianmd.Field{{Key: "old", Value: obsidianmd.Str("new")}})
		if !errors.Is(err, obsidianmd.ErrBrokenFrontmatter) {
			t.Errorf("%s: %s: err = %v, want ErrBrokenFrontmatter", undocumented, name, err)
		}
	}
}

func TestEditFrontmatterTheLastOfARepeatedKeyWins(t *testing.T) {
	t.Parallel()
	got := edit(t, "---\na: 1\n---\n",
		obsidianmd.Field{Key: "b", Value: obsidianmd.Str("first")},
		obsidianmd.Field{Key: "b", Value: obsidianmd.Str("last")},
	)
	if want := "---\na: 1\nb: last\n---\n"; got != want {
		t.Errorf("%s: got %q, want %q", undocumented, got, want)
	}
}

func TestEditFrontmatterDoesNotChangeTheCallersNode(t *testing.T) {
	t.Parallel()
	value := obsidianmd.Str("new")
	edit(t, "---\na: old # note\n---\n", obsidianmd.Field{Key: "a", Value: value})
	if value.LineComment != "" {
		t.Errorf("%s: the caller's node took the old line comment %q", undocumented, value.LineComment)
	}
}

func TestEditFrontmatterRefuses(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		src    string
		set    []obsidianmd.Field
		broken bool
	}{
		{"frontmatter that does not parse", "---\na: [unclosed\n---\nbody", []obsidianmd.Field{{Key: "a", Value: obsidianmd.Str("x")}}, true},
		{"frontmatter that is not a mapping", "---\n- a\n---\n", []obsidianmd.Field{{Key: "a", Value: obsidianmd.Str("x")}}, true},
		{"frontmatter with a repeated key", "---\na: 1\na: 2\n---\n", []obsidianmd.Field{{Key: "b", Value: obsidianmd.Str("x")}}, true},
		{"a field with no value", "---\na: 1\n---\n", []obsidianmd.Field{{Key: "a"}}, false},
		{"a field with no key", "---\na: 1\n---\n", []obsidianmd.Field{{Value: obsidianmd.Str("x")}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := obsidianmd.EditFrontmatter([]byte(tc.src), tc.set)
			if err == nil {
				t.Fatalf("%s: EditFrontmatter = %q, want an error", undocumented, out)
			}
			if got := errors.Is(err, obsidianmd.ErrBrokenFrontmatter); got != tc.broken {
				t.Errorf("%s: errors.Is(%v, ErrBrokenFrontmatter) = %v, want %v", undocumented, err, got, tc.broken)
			}
		})
	}
}

func TestMaterializeCopiesWhatAliasesSayWithoutAnchors(t *testing.T) {
	t.Parallel()
	doc := obsidianmd.Parse([]byte("---\nblock:\n  first: &f {task: T1}\n  again: *f\n---\n"))
	block := doc.Frontmatter.Content[1]
	before, err := yaml.Marshal(block)
	if err != nil {
		t.Fatal(err)
	}
	copied, err := obsidianmd.Materialize(block)
	if err != nil {
		t.Fatal(err)
	}
	got, err := yaml.Marshal(copied)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "first: {task: T1}\nagain: {task: T1}\n" {
		t.Errorf("materialized:\n%s", got)
	}
	if after, _ := yaml.Marshal(block); string(after) != string(before) {
		t.Errorf("the node given changed:\n%s", after)
	}

	looped := obsidianmd.Parse([]byte("---\nblock: &a [*a]\n---\n"))
	if _, err := obsidianmd.Materialize(looped.Frontmatter.Content[1]); err == nil {
		t.Error("an alias inside its own anchor was materialized")
	}
}
