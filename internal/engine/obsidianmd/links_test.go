package obsidianmd_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/obsidianmd"
)

func TestParseReadsLinks(t *testing.T) {
	t.Parallel()
	type L = obsidianmd.Link
	const (
		wiki  = obsidianmd.LinkWikilink
		embed = obsidianmd.LinkEmbed
		md    = obsidianmd.LinkMarkdown
		fm    = obsidianmd.LinkFrontmatter
	)
	cases := []struct {
		name string
		cite string
		src  string
		want []L
	}{
		{"a wikilink with a heading and display text", helpInternalLinks,
			"[[Note#Heading|shown]]",
			[]L{{Kind: wiki, Raw: "[[Note#Heading|shown]]", Path: "Note", Subpath: "Heading", Display: "shown", Line: 1}}},
		{"an embed", helpEmbeds,
			"![[Note#^block]]",
			[]L{{Kind: embed, Raw: "![[Note#^block]]", Path: "Note", Subpath: "^block", Line: 1}}},
		{"chained subheadings split at the first #", helpInternalLinks,
			"[[P#A#B]]",
			[]L{{Kind: wiki, Raw: "[[P#A#B]]", Path: "P", Subpath: "A#B", Line: 1}}},
		{"a block reference", helpInternalLinks,
			"[[Note#^abc123]]",
			[]L{{Kind: wiki, Raw: "[[Note#^abc123]]", Path: "Note", Subpath: "^abc123", Line: 1}}},
		{"an escaped \\| separates display text in a table", helpInternalLinks,
			"| a |\n|---|\n| [[Note\\|shown]] |",
			[]L{{Kind: wiki, Raw: `[[Note\|shown]]`, Path: "Note", Display: "shown", Line: 3}}},
		{"the path is trimmed and NFC-normalised", undocumented,
			"[[ Cafe\u0301 ]]",
			[]L{{Kind: wiki, Raw: "[[ Cafe\u0301 ]]", Path: "Caf\u00e9", Line: 1}}},
		{"dots that are not an attachment's extension are part of a name", undocumented,
			"[[2026.01.02]] [[Mr. Smith]] [[Note.md]]",
			[]L{
				{Kind: wiki, Raw: "[[2026.01.02]]", Path: "2026.01.02", Line: 1},
				{Kind: wiki, Raw: "[[Mr. Smith]]", Path: "Mr. Smith", Line: 1},
				{Kind: wiki, Raw: "[[Note.md]]", Path: "Note.md", Line: 1},
			}},
		{"links to attachments are left out", helpEmbeds,
			"![[photo.PNG]] [[doc.pdf]] [[board.canvas]] ![alt](img.jpg) [x](a.mp4)", nil},
		{"same-page links are left out", helpInternalLinks,
			"[[#Heading]] [[#^block|b]] [x](#heading)", nil},
		{"an internal Markdown link, percent-decoded, with its .md kept", helpInternalLinks,
			"[My note](My%20Note.md#My%20Heading)",
			[]L{{Kind: md, Raw: "[My note](My%20Note.md#My%20Heading)", Path: "My Note.md", Subpath: "My Heading", Display: "My note", Line: 1}}},
		{"angle-bracket destinations and titles", undocumented,
			`[a](<My Note.md> "A title") [b](Other 'title')`,
			[]L{
				{Kind: md, Raw: `[a](<My Note.md> "A title")`, Path: "My Note.md", Display: "a", Line: 1},
				{Kind: md, Raw: `[b](Other 'title')`, Path: "Other", Display: "b", Line: 1},
			}},
		{"a broken percent-escape is left as written", undocumented,
			"[x](100%zz)",
			[]L{{Kind: md, Raw: "[x](100%zz)", Path: "100%zz", Display: "x", Line: 1}}},
		{"an image of a note is an embed and its Raw keeps the !", helpEmbeds,
			"![alt](Note)",
			[]L{{Kind: embed, Raw: "![alt](Note)", Path: "Note", Display: "alt", Line: 1}}},
		{"external links are left out", helpInternalLinks,
			"[a](https://x.com) [b](http://x) [c](mailto:a@b.c) [d](obsidian://open?vault=v) [e](file:///x) [f](zotero://select) [g](Meeting:%20notes.md)", nil},
		{"a one-letter scheme is a Windows drive", undocumented,
			`[a](C:\notes\Note.md)`,
			[]L{{Kind: md, Raw: `[a](C:\notes\Note.md)`, Path: `C:\notes\Note.md`, Display: "a", Line: 1}}},
		{"a reference-style link takes its definition's destination and its own line", undocumented,
			"intro\n\nsee [the note][ref] and [ref]\n\n[ref]: <Other Note.md#Part>",
			[]L{
				{Kind: md, Raw: "[the note][ref]", Path: "Other Note.md", Subpath: "Part", Display: "the note", Line: 3},
				{Kind: md, Raw: "[ref]", Path: "Other Note.md", Subpath: "Part", Display: "ref", Line: 3},
			}},
		{"a link inside link text wins, as CommonMark says (links never nest)", helpBasicSyntax,
			"[a [b](c)](d) and [x [y][r]](z)\n\n[r]: q",
			[]L{
				{Kind: md, Raw: "[b](c)", Path: "c", Display: "b", Line: 1},
				{Kind: md, Raw: "[y][r]", Path: "q", Display: "y", Line: 1},
			}},
		{"an image inside link text leaves the link whole", helpBasicSyntax,
			"[![alt](pic.png) see](Note)",
			[]L{{Kind: md, Raw: "[![alt](pic.png) see](Note)", Path: "Note", Display: "![alt](pic.png) see", Line: 1}}},
		{"code and HTML in a destination are its text, after any white space", helpBasicSyntax,
			"[a]( <My Note.md>) [b](\t<B>) [c](\n<C>) [d](file`name`.md) [e](E \"t `x` <y>\")",
			[]L{
				{Kind: md, Raw: "[a]( <My Note.md>)", Path: "My Note.md", Display: "a", Line: 1},
				{Kind: md, Raw: "[b](\t<B>)", Path: "B", Display: "b", Line: 1},
				{Kind: md, Raw: "[c](\n<C>)", Path: "C", Display: "c", Line: 1},
				{Kind: md, Raw: "[d](file`name`.md)", Path: "file`name`.md", Display: "d", Line: 2},
				{Kind: md, Raw: "[e](E \"t `x` <y>\")", Path: "E", Display: "e", Line: 2},
			}},
		{"a ] in code is not the link's", helpBasicSyntax,
			"[a `](b)` c](d) `[e](f)`",
			[]L{{Kind: md, Raw: "[a `](b)` c](d)", Path: "d", Display: "a `](b)` c", Line: 1}}},
		{"links in code, comments and math are ignored", helpBasicSyntax,
			"`[[a]]`\n\n```\n[[b]]\n```\n\n%% [[c]] %%\n\n$[[d]]$ [[e]]",
			[]L{{Kind: wiki, Raw: "[[e]]", Path: "e", Line: 9}}},
		{"lines count from the top of the file, frontmatter included", helpInternalLinks,
			"---\nrelated: \"[[FM#Part|f]]\"\nlist:\n  - nested:\n      - \"see [[Deep]] and [[pic.png]]\"\nn: 3\n---\n\nBody [[B]]\n\n[m](M)",
			[]L{
				{Kind: fm, Raw: "[[FM#Part|f]]", Path: "FM", Subpath: "Part", Display: "f", Line: 2},
				{Kind: fm, Raw: "[[Deep]]", Path: "Deep", Line: 5},
				{Kind: wiki, Raw: "[[B]]", Path: "B", Line: 9},
				{Kind: md, Raw: "[m](M)", Path: "M", Display: "m", Line: 11},
			}},
		{"every occurrence is kept", helpInternalLinks,
			"[[A]] [[A]]",
			[]L{{Kind: wiki, Raw: "[[A]]", Path: "A", Line: 1}, {Kind: wiki, Raw: "[[A]]", Path: "A", Line: 1}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := obsidianmd.Parse([]byte(tc.src)).Links
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s: links of %q =\n%+v\nwant\n%+v", tc.cite, tc.src, got, tc.want)
			}
		})
	}
}

func TestParseReadsDeeplyNestedBracketsInBoundedTime(t *testing.T) {
	t.Parallel()
	// Undocumented in Obsidian Help; follows LEG-833: nested brackets with no
	// destination are plain text, and finding that must not repeat work for
	// each level of nesting (a page of 64 levels must not hang).
	src := strings.Repeat("[a ", 64) + "x" + strings.Repeat("]", 64) + " [[Note]] " + strings.Repeat("[b ", 64) + "[c](C)" + strings.Repeat("](d)", 64)
	got := obsidianmd.Parse([]byte(src)).Links
	want := []obsidianmd.Link{
		{Kind: obsidianmd.LinkWikilink, Raw: "[[Note]]", Path: "Note", Line: 1},
		{Kind: obsidianmd.LinkMarkdown, Raw: "[c](C)", Path: "C", Display: "c", Line: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: links =\n%+v\nwant\n%+v", undocumented, got, want)
	}
}

func TestParseLimitsParenthesesInADestination(t *testing.T) {
	t.Parallel()
	// Undocumented in Obsidian Help; follows LEG-833 and CommonMark, which
	// lets a parser limit nested parentheses in a destination (cmark: 32).
	// Within the limit a destination nests; past it, as in half a megabyte of
	// "[x](" and ")", only the innermost 33 "[x](" make a link (its
	// destination is the next 32, in 32 nested parentheses).
	nested := "[a](" + strings.Repeat("(", 31) + "b" + strings.Repeat(")", 31) + ")"
	got := obsidianmd.Parse([]byte(nested)).Links
	want := []obsidianmd.Link{{Kind: obsidianmd.LinkMarkdown, Raw: nested, Path: strings.Repeat("(", 31) + "b" + strings.Repeat(")", 31), Display: "a", Line: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s: links of 31 nested parentheses = %+v, want %+v", undocumented, got, want)
	}
	deep := strings.Repeat("[x](", 1<<17) + strings.Repeat(")", 1<<17)
	inner := strings.Repeat("[x](", 33) + strings.Repeat(")", 33)
	got = obsidianmd.Parse([]byte(deep)).Links
	if len(got) != 1 || got[0].Raw != inner {
		t.Errorf("%s: links in parentheses nested past the limit = %d, want only the innermost %q", undocumented, len(got), inner)
	}
}

func TestParseKeepsHeadingsThatStartWithMathOrAComment(t *testing.T) {
	t.Parallel()
	src := "# $E=mc^2$\n\n## %%note%% Visible\n"
	doc := obsidianmd.Parse([]byte(src))
	want := []obsidianmd.Heading{
		{Level: 1, Text: "$E=mc^2$", Line: 1},
		{Level: 2, Text: "%%note%% Visible", Line: 3},
	}
	if !reflect.DeepEqual(doc.Headings, want) || doc.H1 != "$E=mc^2$" {
		t.Errorf("%s: Headings = %+v, H1 = %q; want %+v and H1 %q", helpBasicSyntax, doc.Headings, doc.H1, want, "$E=mc^2$")
	}
}

func TestParseReadsHeadings(t *testing.T) {
	t.Parallel()
	src := "---\na: 1\n---\nSetext two\n---\n\n# First `code` #\n\n%%\n# Hidden\n%%\n\n## Closing ##\n\nSetext one\n===\n"
	doc := obsidianmd.Parse([]byte(src))
	want := []obsidianmd.Heading{
		{Level: 2, Text: "Setext two", Line: 4},
		{Level: 1, Text: "First `code`", Line: 7},
		{Level: 2, Text: "Closing", Line: 13},
		{Level: 1, Text: "Setext one", Line: 15},
	}
	if !reflect.DeepEqual(doc.Headings, want) {
		t.Errorf("%s: Headings = %+v, want %+v", helpBasicSyntax, doc.Headings, want)
	}
	if doc.H1 != "First `code`" {
		t.Errorf("H1 = %q, want the first level-1 heading", doc.H1)
	}
}
