package obsidianmd

import (
	"bytes"
	"sort"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// Doc is what a note says of itself.
type Doc struct {
	// Frontmatter is the frontmatter's top-level mapping, nil when the file
	// has none or it does not parse.
	Frontmatter *yaml.Node
	// FrontmatterErr says why a frontmatter block could not be read: it
	// does not parse, is not a mapping, or repeats a key. Tags, aliases and
	// links are then read from the body alone.
	FrontmatterErr error
	// Body is the file after the frontmatter's closing delimiter line, or
	// the whole file without a BOM when it has no frontmatter.
	Body string
	// BodyLine is the 1-based line Body begins on.
	BodyLine int
	// Tags are distinct by key: the frontmatter's first, then the body's,
	// in file order.
	Tags []Tag
	// Aliases are distinct, in order.
	Aliases []string
	// Headings are in file order, setext headings included.
	Headings []Heading
	// H1 is the text of the first level-1 heading.
	H1 string
	// Links are every link to a note, in file order, the frontmatter's
	// first.
	Links []Link
}

// Heading is one heading of a note.
type Heading struct {
	Level int
	// Text is the heading's source text without its opening #s, its
	// closing #s and the spaces around it; for a setext heading, its
	// title line trimmed.
	Text string
	// Line is 1-based, counted from the top of the file.
	Line int
}

// Parse reads a note. Lines are 1-based and counted from the top of the
// file, frontmatter included.
func Parse(src []byte) Doc {
	fm := findBlock(src)
	doc := Doc{BodyLine: fm.bodyLine, Body: string(src[fm.bodyStart:])}
	tags := &tagSet{}
	if fm.present {
		_, mapping, err := readFrontmatter(src[fm.start:fm.end])
		if err != nil {
			doc.FrontmatterErr = err
		} else {
			doc.Frontmatter = mapping
			frontmatterTags(mapping, tags)
			doc.Aliases = frontmatterAliases(mapping)
			// The YAML's line 1 is the file's line 2, after the opening "---".
			doc.Links = frontmatterLinks(mapping, 1)
		}
	}
	body := readBody(src, fm.bodyStart)
	doc.Headings = body.headings
	for _, heading := range body.headings {
		if heading.Level == 1 {
			doc.H1 = heading.Text
			break
		}
	}
	doc.Links = append(doc.Links, body.links...)
	for _, tag := range body.tags {
		tags.add(tag)
	}
	doc.Tags = tags.tags
	return doc
}

// lines finds the line of a byte offset in a file.
type lines []int

func newLines(src []byte) lines {
	starts := lines{0}
	for i, c := range src {
		if c == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

// at is the 1-based line of offset.
func (l lines) at(offset int) int {
	return sort.Search(len(l), func(i int) bool { return l[i] > offset })
}

// precededBySpace reports a position at the start of the file or after
// white space: where a # can open a tag.
func precededBySpace(src []byte, at int) bool {
	before := bytes.TrimPrefix(src[:at], bom)
	if len(before) == 0 {
		return true
	}
	r, _ := utf8.DecodeLastRune(before)
	return unicode.IsSpace(r)
}
