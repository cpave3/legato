package obsidianmd

import (
	"bytes"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// The bytes of a body that count for nothing are replaced in its text with
// one of two marks. Text that holds them is not a wikilink, a tag or a
// destination; a Markdown link's text may hold hidden bytes (code in a
// link's text) but not outside ones (another block).
const (
	// hidden marks code spans, inline HTML, %% comments and math.
	hidden = 0x00
	// outside marks what is in no block's text: code and HTML blocks,
	// fences, list and quote markers, a heading's #s, the space between
	// blocks, link reference definitions.
	outside = 0x01
)

// markdown parses with the extensions Obsidian has: GFM tables,
// strikethrough and task lists, and footnotes. The footnote transformer is
// left out: it drops definitions nothing refers to, and moves the rest.
// goldmark's inline link parser is left out too: links are read by hand
// (mdLinks), and its destination scan has no limit on nested parentheses,
// so a long line of "[a](b" took it time in the square of the line. So
// goldmark reads code and HTML in a destination as such; readBody gives
// destinations their text back.
// Reference definitions still come from its paragraph transformer.
var markdown = goldmark.New(
	goldmark.WithParser(parser.NewParser(
		parser.WithBlockParsers(parser.DefaultBlockParsers()...),
		parser.WithInlineParsers(
			util.Prioritized(parser.NewCodeSpanParser(), 100),
			util.Prioritized(parser.NewAutoLinkParser(), 300),
			util.Prioritized(parser.NewRawHTMLParser(), 400),
			util.Prioritized(parser.NewEmphasisParser(), 500),
		),
		parser.WithParagraphTransformers(parser.DefaultParagraphTransformers()...),
	)),
	goldmark.WithExtensions(extension.Table, extension.Strikethrough, extension.TaskList),
	goldmark.WithParserOptions(
		parser.WithBlockParsers(util.Prioritized(extension.NewFootnoteBlockParser(), 999)),
		parser.WithInlineParsers(util.Prioritized(extension.NewFootnoteParser(), 101)),
	),
)

type bodyRead struct {
	headings []Heading
	links    []Link
	tags     []string
}

// readBody reads the body that begins at start, in the order LEG-833 sets:
// goldmark finds code and raw HTML, then %% comments are paired in the
// text that is left, then math is found, then links and tags.
func readBody(src []byte, start int) bodyRead {
	body := src[start:]
	ctx := parser.NewContext()
	root := markdown.Parser().Parse(text.NewReader(body), parser.WithContext(ctx))
	textOf := bytes.Repeat([]byte{outside}, len(body))
	var headings []*ast.Heading
	var inline []span // code spans and raw HTML, hidden in textOf
	_ = ast.Walk(root, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := node.(type) {
		case *ast.CodeBlock, *ast.FencedCodeBlock, *ast.HTMLBlock:
			return ast.WalkSkipChildren, nil
		case *ast.CodeSpan:
			if code, ok := codeSpan(body, n); ok {
				inline = append(inline, code)
			}
			return ast.WalkSkipChildren, nil
		case *ast.RawHTML:
			for i := 0; i < n.Segments.Len(); i++ {
				segment := n.Segments.At(i)
				inline = append(inline, span{segment.Start, segment.Stop})
			}
			return ast.WalkSkipChildren, nil
		case *ast.Heading:
			headings = append(headings, n)
		}
		if node.Type() == ast.TypeBlock {
			for i := 0; i < node.Lines().Len(); i++ {
				segment := node.Lines().At(i)
				copy(textOf[segment.Start:segment.Stop], body[segment.Start:segment.Stop])
			}
		}
		return ast.WalkContinue, nil
	})
	for _, s := range inline {
		fill(textOf[s.start:s.end], hidden)
	}
	var removed []span
	removed = append(removed, hideComments(textOf)...)
	removed = append(removed, hideMath(textOf)...)

	read := bodyRead{}
	at := newLines(src)
	for _, heading := range headings {
		if h, ok := readHeading(body, heading, removed); ok {
			h.Line = at.at(start + heading.Lines().At(0).Start)
			read.headings = append(read.headings, h)
		}
	}
	var reference func(string) (string, bool)
	if len(ctx.References()) > 0 {
		reference = func(label string) (string, bool) {
			ref, ok := ctx.Reference(util.ToLinkReference([]byte(label)))
			if !ok {
				return "", false
			}
			return string(ref.Destination()), true
		}
	}
	// Without goldmark's link parser, code and HTML in a link's destination
	// were read as such; a destination is read with them as text.
	dests := bytes.Clone(textOf)
	for _, s := range inline {
		copy(dests[s.start:s.end], body[s.start:s.end])
	}
	linkSpans := scanLinks(textOf, dests, body, reference)
	for _, found := range linkSpans {
		fill(textOf[found.start:found.end], hidden)
		if found.ok {
			found.link.Line = at.at(start + found.start)
			read.links = append(read.links, found.link)
		}
	}
	read.tags = scanTags(textOf, src, start)
	return read
}

func fill(b []byte, mark byte) {
	for i := range b {
		b[i] = mark
	}
}

// codeSpan is where a code span is, with its backticks.
func codeSpan(body []byte, code *ast.CodeSpan) (span, bool) {
	first, last := -1, -1
	for child := code.FirstChild(); child != nil; child = child.NextSibling() {
		segment, ok := child.(*ast.Text)
		if !ok {
			continue
		}
		if first < 0 {
			first = segment.Segment.Start
		}
		last = segment.Segment.Stop
	}
	if first < 0 {
		return span{}, false
	}
	for first > 0 && body[first-1] == '`' {
		first--
	}
	for last < len(body) && body[last] == '`' {
		last++
	}
	return span{first, last}, true
}

// span is a range of a body's bytes.
type span struct{ start, end int }

func (s span) holds(at int) bool { return at >= s.start && at < s.end }

// readHeading reads a heading's text, or reports one inside a comment or
// math, or one with no text.
func readHeading(body []byte, heading *ast.Heading, removed []span) (Heading, bool) {
	segments := heading.Lines()
	if segments.Len() == 0 {
		return Heading{}, false
	}
	first := segments.At(0).Start
	lineStart := bytes.LastIndexByte(body[:first], '\n') + 1
	for _, r := range removed {
		// Inside a comment or math that began before the heading's line;
		// one that only opens the heading's text leaves the heading.
		if r.start < lineStart && r.holds(first) {
			return Heading{}, false
		}
	}
	var parts []string
	for i := 0; i < segments.Len(); i++ {
		segment := segments.At(i)
		if part := strings.TrimSpace(string(body[segment.Start:segment.Stop])); part != "" {
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return Heading{}, false
	}
	return Heading{Level: heading.Level, Text: strings.Join(parts, " ")}, true
}

// scanTags finds inline tags (Obsidian Help › Tags): a # at the start of a
// line or after white space in the source, followed by tag characters.
func scanTags(textOf, src []byte, start int) []string {
	var tags []string
	for i := 0; i < len(textOf); i++ {
		if textOf[i] != '#' || !precededBySpace(src, start+i) {
			continue
		}
		run := tagRun(textOf[i+1:])
		if tag, ok := validTag(string(run)); ok {
			tags = append(tags, tag)
		}
		i += len(run)
	}
	return tags
}
