package obsidianmd

import (
	"bytes"
	"path"
	"strings"

	"golang.org/x/text/unicode/norm"
	"gopkg.in/yaml.v3"
)

// LinkKind is how a link to a note is written.
type LinkKind string

const (
	// LinkWikilink is [[target#sub|display]].
	LinkWikilink LinkKind = "wikilink"
	// LinkEmbed is ![[target]], or a Markdown image ![alt](target).
	LinkEmbed LinkKind = "embed"
	// LinkMarkdown is [text](target), or a reference-style [text][ref].
	LinkMarkdown LinkKind = "markdown"
	// LinkFrontmatter is a [[target]] in a string value of the frontmatter.
	LinkFrontmatter LinkKind = "frontmatter"
)

// Link is one link to a note (Obsidian Help › Internal links, Embed files).
// Links to attachments, links with no path (to a heading of the same note)
// and links with a URL scheme are not Links.
type Link struct {
	Kind LinkKind
	// Raw is the link's source text: [[…]] with a leading ! for an embed,
	// or […](…) (with a leading ! for an image).
	Raw string
	// Path is the note the link names: trimmed, NFC-normalised and, for a
	// Markdown link, percent-decoded. A written .md is kept.
	Path string
	// Subpath is what follows the first #: "Heading", "H1#H2", "^block".
	Subpath string
	// Display is a wikilink's text after its first | (or \|), or a
	// Markdown link's text or alt text.
	Display string
	// Line is 1-based, counted from the top of the file.
	Line int
}

// attachments are the extensions of files that are not notes (Obsidian
// Help › Accepted file formats). Any other dot-suffix is part of a note's
// name: [[2026.01.02]], [[Mr. Smith]].
var attachments = map[string]bool{
	"png": true, "jpg": true, "jpeg": true, "gif": true, "bmp": true, "svg": true, "webp": true, "avif": true,
	"mp3": true, "wav": true, "m4a": true, "ogg": true, "3gp": true, "flac": true,
	"webm": true, "mp4": true, "ogv": true, "mov": true, "mkv": true,
	"pdf": true, "canvas": true, "base": true,
}

// isNote reports a path a Link may name: not empty, not an attachment.
func isNote(p string) bool {
	if p == "" {
		return false
	}
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(p), "."))
	return !attachments[ext]
}

// foundLink is a stretch of link syntax: every one is hidden from the tag
// scan, and those that name a note are Links.
type foundLink struct {
	start, end int
	link       Link
	ok         bool
}

// wikilink reads the inside of [[…]] (Obsidian Help › Internal links): the
// display text after the first | (\| as written in a table), the subpath
// after the first #.
func wikilink(inner string) (target, subpath, display string) {
	target = inner
	if bar := strings.IndexByte(inner, '|'); bar >= 0 {
		target, display = inner[:bar], strings.TrimSpace(inner[bar+1:])
		target = strings.TrimSuffix(target, `\`)
	}
	if hash := strings.IndexByte(target, '#'); hash >= 0 {
		target, subpath = target[:hash], strings.TrimSpace(target[hash+1:])
	}
	return notePath(target), subpath, display
}

func notePath(p string) string {
	return norm.NFC.String(strings.TrimSpace(p))
}

// scanLinks finds wikilinks, embeds and Markdown links in a body's text.
// dests is that text with code and HTML shown, for reading destinations.
// reference looks up a link label's definition; nil when there are none.
func scanLinks(textOf, dests, body []byte, reference func(label string) (string, bool)) []foundLink {
	var found []foundLink
	markdown := newMDLinks(textOf, dests, body, reference)
	wikis := &wikiCloser{textOf: textOf, next: -1}
	for i := 0; i < len(textOf); {
		c := textOf[i]
		switch {
		case c == '\\':
			i += 2
			continue
		case c == '!' && bytes.HasPrefix(textOf[i+1:], []byte("[[")), c == '[' && bytes.HasPrefix(textOf[i+1:], []byte("[")):
			if f, ok := scanWikilink(textOf, body, i, wikis); ok {
				found = append(found, f)
				i = f.end
				continue
			}
		}
		if c == '[' || c == '!' && i+1 < len(textOf) && textOf[i+1] == '[' {
			if f, ok := markdown.at(i); ok {
				found = append(found, f)
				i = f.end
				continue
			}
		}
		i++
	}
	return found
}

// wikiCloser finds the next ]] after a position, remembering the last one
// found, so a body full of [[ is searched once rather than once for each.
type wikiCloser struct {
	textOf []byte
	next   int // the last ]] found, or -1; len(textOf) when there is none
}

func (w *wikiCloser) after(from int) (int, bool) {
	if w.next < from {
		w.next = len(w.textOf)
		if at := bytes.Index(w.textOf[from:], []byte("]]")); at >= 0 {
			w.next = from + at
		}
	}
	return w.next, w.next < len(w.textOf)
}

func scanWikilink(textOf, body []byte, start int, closer *wikiCloser) (foundLink, bool) {
	open := start
	kind := LinkWikilink
	if textOf[start] == '!' {
		open++
		kind = LinkEmbed
	}
	inside := open + 2
	end, ok := closer.after(inside)
	if !ok {
		return foundLink{}, false
	}
	if bytes.ContainsAny(textOf[inside:end], "\n\x00\x01") {
		return foundLink{}, false
	}
	target, subpath, display := wikilink(string(body[inside:end]))
	f := foundLink{start: start, end: end + 2}
	f.link = Link{Kind: kind, Raw: string(body[start : end+2]), Path: target, Subpath: subpath, Display: display}
	f.ok = isNote(target)
	return f, true
}

// frontmatterLinks finds every [[…]] in the string values of a mapping, at
// any depth (Obsidian Help › Properties: links in text and list properties
// must be quoted). lineOffset turns a YAML line into a file line.
func frontmatterLinks(node *yaml.Node, lineOffset int) []Link {
	var links []Link
	var walk func(*yaml.Node)
	walk = func(n *yaml.Node) {
		switch n.Kind {
		case yaml.MappingNode:
			for i := 1; i < len(n.Content); i += 2 {
				walk(n.Content[i])
			}
		case yaml.SequenceNode:
			for _, item := range n.Content {
				walk(item)
			}
		case yaml.ScalarNode:
			if n.ShortTag() == "!!str" {
				links = append(links, stringLinks(n.Value, n.Line+lineOffset)...)
			}
		}
	}
	walk(node)
	return links
}

func stringLinks(value string, line int) []Link {
	var links []Link
	for i := 0; ; {
		open := strings.Index(value[i:], "[[")
		if open < 0 {
			return links
		}
		open += i
		closing := strings.Index(value[open+2:], "]]")
		if closing < 0 {
			return links
		}
		end := open + 2 + closing
		inner := value[open+2 : end]
		i = end + 2
		if strings.Contains(inner, "\n") {
			continue
		}
		target, subpath, display := wikilink(inner)
		if isNote(target) {
			links = append(links, Link{Kind: LinkFrontmatter, Raw: value[open:i], Path: target, Subpath: subpath, Display: display, Line: line})
		}
	}
}
