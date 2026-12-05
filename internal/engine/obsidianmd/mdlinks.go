package obsidianmd

import (
	"bytes"
	"net/url"
	"sort"
	"strings"
)

// mdLinks finds Markdown links in a body's text. It matches every bracket
// once, up front, and notes where a link-shaped [ stands, so telling
// whether a link's text holds another link never scans the text again.
type mdLinks struct {
	textOf, body []byte
	// dests is textOf with code spans and raw HTML shown: in a destination
	// they are text.
	dests     []byte
	reference func(string) (string, bool)
	// closes maps the index of each [ that is closed to the index of its ].
	closes map[int]int
	// shaped lists, in order, each [ (not an image's) followed by a
	// destination, whether or not its own text holds a link.
	shaped []int
}

func newMDLinks(textOf, dests, body []byte, reference func(string) (string, bool)) *mdLinks {
	m := &mdLinks{textOf: textOf, dests: dests, body: body, reference: reference, closes: matchBrackets(textOf)}
	for open := range m.closes {
		if open > 0 && textOf[open-1] == '!' {
			continue
		}
		if _, _, ok := m.destination(open); ok {
			m.shaped = append(m.shaped, open)
		}
	}
	sort.Ints(m.shaped)
	return m
}

// matchBrackets pairs each [ with the ] that closes it, nesting brackets
// and skipping backslash escapes, within one block.
func matchBrackets(textOf []byte) map[int]int {
	closes := map[int]int{}
	var open []int
	for i := 0; i < len(textOf); i++ {
		switch textOf[i] {
		case '\\':
			i++
		case outside:
			open = open[:0]
		case '[':
			open = append(open, i)
		case ']':
			if len(open) > 0 {
				closes[open[len(open)-1]] = i
				open = open[:len(open)-1]
			}
		}
	}
	return closes
}

// at reads a Markdown link or image at start (CommonMark): [text](dest
// "title"), or [text][ref], [text][] and [text] with a [ref]: dest
// definition. It reports false when there is no link there; CommonMark lets
// no link hold another, so a [ whose text holds one is not a link.
func (m *mdLinks) at(start int) (foundLink, bool) {
	kind := LinkMarkdown
	open := start
	if m.textOf[start] == '!' {
		open++
		kind = LinkEmbed
	}
	closing, ok := m.closes[open]
	if !ok || m.holdsLink(open, closing) {
		return foundLink{}, false
	}
	dest, end, ok := m.destination(open)
	if !ok {
		return foundLink{}, false
	}
	linkText := string(m.body[open+1 : closing])
	f := foundLink{start: start, end: end}
	target, subpath, internal := destination(dest)
	f.link = Link{Kind: kind, Raw: string(m.body[start:end]), Path: target, Subpath: subpath, Display: strings.TrimSpace(linkText)}
	f.ok = internal && isNote(target)
	return f, true
}

// holdsLink says a link-shaped [ stands between open and closing.
func (m *mdLinks) holdsLink(open, closing int) bool {
	i := sort.SearchInts(m.shaped, open+1)
	return i < len(m.shaped) && m.shaped[i] < closing
}

// destination reads what follows the ] that closes the [ at open: an
// inline destination, or a reference a definition names.
func (m *mdLinks) destination(open int) (string, int, bool) {
	closing := m.closes[open]
	if dest, end, ok := inlineDestination(m.dests, m.body, closing+1); ok {
		return dest, end, true
	}
	return m.referenceDestination(open, closing)
}

// inlineDestination reads (dest "title") at at: dest bare with balanced
// parentheses or in <angle brackets>, the title in double quotes, single
// quotes or parentheses.
func inlineDestination(textOf, body []byte, at int) (string, int, bool) {
	if at >= len(textOf) || textOf[at] != '(' {
		return "", 0, false
	}
	i := skipSpace(textOf, at+1)
	read := bareDestination
	if i < len(textOf) && textOf[i] == '<' {
		read = angleDestination
	}
	from, to, next, ok := read(textOf, i)
	if !ok {
		return "", 0, false
	}
	i, ok = skipTitle(textOf, next)
	if !ok || i >= len(textOf) || textOf[i] != ')' {
		return "", 0, false
	}
	return string(body[from:to]), i + 1, true
}

// angleDestination reads <dest> at i: the bounds of dest and the index
// after the closing >.
func angleDestination(textOf []byte, i int) (from, to, next int, ok bool) {
	for j := i + 1; j < len(textOf); j++ {
		switch textOf[j] {
		case '>':
			return i + 1, j, j + 1, true
		case '\\':
			j++
		case '<', '\n', hidden, outside:
			return 0, 0, 0, false
		}
	}
	return 0, 0, 0, false
}

// maxParens is how deep parentheses may nest in a bare destination, as in
// cmark: CommonMark lets a parser limit it. It also bounds the work: the
// destinations of brackets inside another's destination nest no deeper, so
// scanning every bracket's destination stays linear in the text.
const maxParens = 32

// bareDestination reads a destination at i that ends at white space or at
// a ) that closes no ( of its own.
func bareDestination(textOf []byte, i int) (from, to, next int, ok bool) {
	j, depth := i, 0
	for ; j < len(textOf); j++ {
		c := textOf[j]
		if c == '\\' {
			j++
			continue
		}
		if c <= ' ' || c == ')' && depth == 0 {
			break
		}
		if c == '(' {
			if depth++; depth > maxParens {
				return 0, 0, 0, false
			}
		} else if c == ')' {
			depth--
		}
	}
	if j > len(textOf) {
		return 0, 0, 0, false
	}
	return i, j, j, true
}

// skipTitle skips the white space after a destination that ends at
// afterDest and, when there is white space, a "title", 'title' or (title).
func skipTitle(textOf []byte, afterDest int) (int, bool) {
	i := skipSpace(textOf, afterDest)
	if i >= len(textOf) || i == afterDest || strings.IndexByte(`"'(`, textOf[i]) < 0 {
		return i, true
	}
	closer := textOf[i]
	if closer == '(' {
		closer = ')'
	}
	for j := i + 1; j < len(textOf); j++ {
		switch textOf[j] {
		case closer:
			return skipSpace(textOf, j+1), true
		case '\\':
			j++
		case outside:
			return 0, false
		}
	}
	return 0, false
}

// skipSpace skips spaces and tabs, and at most one line ending.
func skipSpace(textOf []byte, i int) int {
	newline := false
	for i < len(textOf) {
		switch textOf[i] {
		case ' ', '\t', '\r':
		case '\n':
			if newline {
				return i
			}
			newline = true
		default:
			return i
		}
		i++
	}
	return i
}

// maxLabel is the longest link label CommonMark allows, in bytes here.
const maxLabel = 999

// referenceDestination reads [text][ref], [text][] or [text] whose label a
// definition names.
func (m *mdLinks) referenceDestination(open, closing int) (string, int, bool) {
	from, to, end := open+1, closing, closing+1
	if labelEnd, ok := m.closes[closing+1]; ok {
		if len(bytes.TrimSpace(m.body[closing+2:labelEnd])) > 0 {
			from, to = closing+2, labelEnd
		}
		end = labelEnd + 1
	}
	if m.reference == nil || to-from > maxLabel {
		return "", 0, false
	}
	label := string(m.body[from:to])
	if strings.TrimSpace(label) == "" || strings.HasPrefix(label, "^") {
		return "", 0, false
	}
	dest, ok := m.reference(label)
	if !ok {
		return "", 0, false
	}
	return dest, end, true
}

// destination reads a Markdown link's destination into a note's path and
// subpath, split at the first # and then percent-decoded. A destination
// with a URL scheme, or a network path (//host), is not internal.
func destination(dest string) (target, subpath string, internal bool) {
	dest = unescape(dest)
	if hasScheme(dest) || strings.HasPrefix(dest, "//") {
		return "", "", false
	}
	target = dest
	if hash := strings.IndexByte(dest, '#'); hash >= 0 {
		target, subpath = dest[:hash], dest[hash+1:]
	}
	return notePath(percentDecode(target)), strings.TrimSpace(percentDecode(subpath)), true
}

// hasScheme reports a URL scheme (RFC 3986: a letter, then letters, digits,
// +, - or .) of at least two characters before the colon: a single letter
// is a Windows drive.
func hasScheme(dest string) bool {
	colon := strings.IndexByte(dest, ':')
	if colon < 2 {
		return false
	}
	for i, c := range dest[:colon] {
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		if !letter && (i == 0 || !(c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.')) {
			return false
		}
	}
	return true
}

// percentDecode decodes percent-escapes, leaving a string with a broken one
// as written.
func percentDecode(s string) string {
	decoded, err := url.PathUnescape(s)
	if err != nil {
		return s
	}
	return decoded
}

// unescape removes CommonMark's backslash escapes of ASCII punctuation.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && isPunct(s[i+1]) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isPunct(c byte) bool {
	return c >= '!' && c <= '/' || c >= ':' && c <= '@' || c >= '[' && c <= '`' || c >= '{' && c <= '~'
}
