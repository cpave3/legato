package obsidianmd_test

import (
	"reflect"
	"testing"

	"github.com/cpave3/legato/internal/engine/obsidianmd"
)

// The Obsidian Help pages the cases follow. A case whose behaviour Obsidian
// does not document says so and follows LEG-833.
const (
	helpProperties    = "Obsidian Help › Properties"
	helpTags          = "Obsidian Help › Tags"
	helpInternalLinks = "Obsidian Help › Internal links"
	helpEmbeds        = "Obsidian Help › Embed files"
	helpBasicSyntax   = "Obsidian Help › Basic formatting syntax"
	helpAdvanced      = "Obsidian Help › Advanced formatting syntax"
	undocumented      = "undocumented in Obsidian Help; follows LEG-833"
)

func TestParseReadsFrontmatter(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		cite     string
		src      string
		has      bool
		broken   bool
		tags     []obsidianmd.Tag
		aliases  []string
		body     string
		bodyLine int
	}{
		{
			name: "a list of tags gives one tag per item",
			cite: helpProperties,
			src:  "---\ntags:\n  - project\n  - '#inbox/to-read'\n---\nText\n",
			has:  true,
			tags: []obsidianmd.Tag{{Key: "project", Display: "project"}, {Key: "inbox/to-read", Display: "inbox/to-read"}},
			body: "Text\n", bodyLine: 6,
		},
		{
			name: "a scalar of tags splits on commas and white space",
			cite: helpProperties,
			src:  "---\ntags: one, two three,#four\n---\n",
			has:  true,
			tags: []obsidianmd.Tag{{Key: "one", Display: "one"}, {Key: "two", Display: "two"}, {Key: "three", Display: "three"}, {Key: "four", Display: "four"}},
			body: "", bodyLine: 4,
		},
		{
			name: "invalid frontmatter tags are dropped: a space, numbers only, a map",
			cite: helpTags,
			src:  "---\ntags:\n  - two words\n  - 2026\n  - {a: b}\n  - y1984\n---\n",
			has:  true,
			tags: []obsidianmd.Tag{{Key: "y1984", Display: "y1984"}},
			body: "", bodyLine: 8,
		},
		{
			name: "the legacy tag and alias keys are not read",
			cite: helpProperties,
			src:  "---\ntag: old\nalias: Old\nTags: upper\n---\n",
			has:  true,
			body: "", bodyLine: 6,
		},
		{
			name:    "aliases as a list and as a comma-separated scalar",
			cite:    helpProperties,
			src:     "---\naliases: First, Second , ,First\n---\n",
			has:     true,
			aliases: []string{"First", "Second"},
			body:    "", bodyLine: 4,
		},
		{
			name:    "a list of aliases keeps commas, reads numbers as text, NFC-normalises and deduplicates",
			cite:    helpProperties,
			src:     "---\naliases:\n  - Smith, John\n  - 1984\n  - Café\n  - Café\n---\n",
			has:     true,
			aliases: []string{"Smith, John", "1984", "Café"},
			body:    "", bodyLine: 8,
		},
		{
			name: "JSON frontmatter between the same delimiters",
			cite: helpProperties,
			src:  "---\n{\"tags\": [\"json\"], \"aliases\": [\"J\"]}\n---\nBody\n",
			has:  true, tags: []obsidianmd.Tag{{Key: "json", Display: "json"}}, aliases: []string{"J"},
			body: "Body\n", bodyLine: 4,
		},
		{
			name: "broken frontmatter reports an error and the body is still parsed",
			cite: helpProperties,
			src:  "---\ntags: [unclosed\n---\n#body\n",
			has:  false, broken: true,
			tags: []obsidianmd.Tag{{Key: "body", Display: "body"}},
			body: "#body\n", bodyLine: 4,
		},
		{
			name:   "frontmatter that is not a mapping is an error",
			cite:   undocumented,
			src:    "---\n- a\n- b\n---\nx\n",
			broken: true,
			body:   "x\n", bodyLine: 5,
		},
		{
			name:   "duplicate keys are an error",
			cite:   undocumented,
			src:    "---\ntags: a\ntags: b\n---\n",
			broken: true,
			body:   "", bodyLine: 5,
		},
		{
			name: "a --- with no closing line is a thematic break, not frontmatter",
			cite: helpProperties,
			src:  "---\ntags: a\n#body\n",
			tags: []obsidianmd.Tag{{Key: "body", Display: "body"}},
			body: "---\ntags: a\n#body\n", bodyLine: 1,
		},
		{
			name: "a leading blank line means no frontmatter",
			cite: helpProperties,
			src:  "\n---\ntags: a\n---\n",
			body: "\n---\ntags: a\n---\n", bodyLine: 1,
		},
		{
			name: "a UTF-8 BOM before the first line is allowed",
			cite: undocumented,
			src:  "\ufeff---\ntags: bom\n---\nx\n",
			has:  true, tags: []obsidianmd.Tag{{Key: "bom", Display: "bom"}},
			body: "x\n", bodyLine: 4,
		},
		{
			name: "CRLF and trailing spaces on the delimiter lines",
			cite: undocumented,
			src:  "--- \r\ntags: crlf\r\n---\t\r\nx\r\n",
			has:  true, tags: []obsidianmd.Tag{{Key: "crlf", Display: "crlf"}},
			body: "x\r\n", bodyLine: 4,
		},
		{
			name: "an empty block is an empty mapping",
			cite: undocumented,
			src:  "---\n---\nx",
			has:  true,
			body: "x", bodyLine: 3,
		},
		{
			name: "a block of only comments is an empty mapping",
			cite: undocumented,
			src:  "---\n# nothing yet\n---\n",
			has:  true,
			body: "", bodyLine: 4,
		},
		{
			name: "a closing delimiter at the end of the file",
			cite: undocumented,
			src:  "---\ntags: end\n---",
			has:  true, tags: []obsidianmd.Tag{{Key: "end", Display: "end"}},
			body: "", bodyLine: 4,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc := obsidianmd.Parse([]byte(tc.src))
			if got := doc.Frontmatter != nil; got != tc.has {
				t.Errorf("%s: Frontmatter present = %v, want %v", tc.cite, got, tc.has)
			}
			if got := doc.FrontmatterErr != nil; got != tc.broken {
				t.Errorf("%s: FrontmatterErr = %v, want an error: %v", tc.cite, doc.FrontmatterErr, tc.broken)
			}
			if !reflect.DeepEqual(doc.Tags, tc.tags) {
				t.Errorf("%s: Tags = %#v, want %#v", tc.cite, doc.Tags, tc.tags)
			}
			if !reflect.DeepEqual(doc.Aliases, tc.aliases) {
				t.Errorf("%s: Aliases = %#v, want %#v", tc.cite, doc.Aliases, tc.aliases)
			}
			if doc.Body != tc.body || doc.BodyLine != tc.bodyLine {
				t.Errorf("%s: Body = %q at line %d, want %q at line %d", tc.cite, doc.Body, doc.BodyLine, tc.body, tc.bodyLine)
			}
		})
	}
}

// Scalars are read through yaml.Node, so a date keeps the form it was
// written in (Obsidian Help › Properties: Date).
func TestParseKeepsScalarsAsWritten(t *testing.T) {
	t.Parallel()
	doc := obsidianmd.Parse([]byte("---\ncreated: 2026-01-02\nname: \"quoted\"\n---\n"))
	if doc.Frontmatter == nil || len(doc.Frontmatter.Content) != 4 {
		t.Fatalf("Frontmatter = %#v, want a mapping of two keys", doc.Frontmatter)
	}
	created := doc.Frontmatter.Content[1]
	if created.Value != "2026-01-02" || created.ShortTag() != "!!timestamp" {
		t.Errorf("created = %q %s, want 2026-01-02 as a timestamp", created.Value, created.ShortTag())
	}
}

func TestHasFrontmatter(t *testing.T) {
	t.Parallel()
	cases := map[string]bool{
		"---\na: 1\n---\nbody":   true,
		"\ufeff---\n---\n":       true,
		"---\nnever closed\n":    false,
		"\n---\na: 1\n---\n":     false,
		"text\n---\na: 1\n---\n": false,
		"---\nnot: [yaml\n---\n": true, // broken, but still a frontmatter block
		"":                       false,
	}
	for body, want := range cases {
		if got := obsidianmd.HasFrontmatter(body); got != want {
			t.Errorf("%s: HasFrontmatter(%q) = %v, want %v", helpProperties, body, got, want)
		}
	}
}
