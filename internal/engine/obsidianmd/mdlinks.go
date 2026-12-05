package obsidianmd

import (
	"net/url"
	"strings"
)

// scanMarkdownLink reads a Markdown link or image at start (CommonMark):
// [text](dest "title"), or [text][ref], [text][] and [text] with a
// [ref]: dest definition. It reports false when there is no link there.
func scanMarkdownLink(textOf, body []byte, start int, reference func(string) (string, bool)) (foundLink, bool) {
	kind := LinkMarkdown
	open := start
	if textOf[start] == '!' {
		open++
		kind = LinkEmbed
	}
	closing, ok := closingBracket(textOf, open)
	if !ok {
		return foundLink{}, false
	}
	linkText := string(body[open+1 : closing])
	dest, end, ok := inlineDestination(textOf, body, closing+1)
	if !ok {
		dest, end, ok = referenceDestination(textOf, body, closing, linkText, reference)
	}
	if !ok {
		return foundLink{}, false
	}
	f := foundLink{start: start, end: end}
	target, subpath, internal := destination(dest)
	f.link = Link{Kind: kind, Raw: string(body[start:end]), Path: target, Subpath: subpath, Display: strings.TrimSpace(linkText)}
	f.ok = internal && isNote(target)
	return f, true
}

// closingBracket finds the ] that closes the [ at open, nesting brackets and
// skipping backslash escapes, within one block.
func closingBracket(textOf []byte, open int) (int, bool) {
	depth := 0
	for i := open + 1; i < len(textOf); i++ {
		switch textOf[i] {
		case '\\':
			i++
		case outside:
			return 0, false
		case '[':
			depth++
		case ']':
			if depth == 0 {
				return i, true
			}
			depth--
		}
	}
	return 0, false
}

// inlineDestination reads (dest "title") at at: dest bare with balanced
// parentheses or in <angle brackets>, the title in "", '' or ().
func inlineDestination(textOf, body []byte, at int) (string, int, bool) {
	if at >= len(textOf) || textOf[at] != '(' {
		return "", 0, false
	}
	i := skipSpace(textOf, at+1)
	var dest string
	if i < len(textOf) && textOf[i] == '<' {
		j := i + 1
		for ; j < len(textOf) && textOf[j] != '>'; j++ {
			switch textOf[j] {
			case '\\':
				j++
			case '<', '\n', hidden, outside:
				return "", 0, false
			}
		}
		if j >= len(textOf) {
			return "", 0, false
		}
		dest = string(body[i+1 : j])
		i = j + 1
	} else {
		j, depth := i, 0
	bare:
		for ; j < len(textOf); j++ {
			switch c := textOf[j]; {
			case c == '\\':
				j++
			case c == '(':
				depth++
			case c == ')':
				if depth == 0 {
					break bare
				}
				depth--
			case c <= ' ':
				break bare
			}
		}
		if j > len(textOf) {
			return "", 0, false
		}
		dest = string(body[i:j])
		i = j
	}
	afterDest := i
	i = skipSpace(textOf, i)
	if i < len(textOf) && i > afterDest && strings.IndexByte(`"'(`, textOf[i]) >= 0 {
		closer := textOf[i]
		if closer == '(' {
			closer = ')'
		}
		j := i + 1
		for ; j < len(textOf) && textOf[j] != closer; j++ {
			if textOf[j] == '\\' {
				j++
			} else if textOf[j] == outside {
				return "", 0, false
			}
		}
		if j >= len(textOf) {
			return "", 0, false
		}
		i = skipSpace(textOf, j+1)
	}
	if i >= len(textOf) || textOf[i] != ')' {
		return "", 0, false
	}
	return dest, i + 1, true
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

// referenceDestination reads [text][ref], [text][] or [text] whose label a
// definition names.
func referenceDestination(textOf, body []byte, closing int, linkText string, reference func(string) (string, bool)) (string, int, bool) {
	label, end := linkText, closing+1
	if closing+1 < len(textOf) && textOf[closing+1] == '[' {
		labelEnd, ok := closingBracket(textOf, closing+1)
		if ok {
			if written := string(body[closing+2 : labelEnd]); strings.TrimSpace(written) != "" {
				label = written
			}
			end = labelEnd + 1
		}
	}
	if strings.TrimSpace(label) == "" || strings.HasPrefix(label, "^") {
		return "", 0, false
	}
	dest, ok := reference(label)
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
