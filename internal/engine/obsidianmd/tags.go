package obsidianmd

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Tag is one distinct tag of a note.
type Tag struct {
	// Key is the tag NFC-normalised then lower-cased as Obsidian's
	// toLowerCase does it (strings.ToLower: ß stays ß). Nested parts are
	// kept: "inbox/to-read".
	Key string
	// Display is the tag as its first occurrence wrote it, without the #.
	Display string
}

// isTagRune reports a character a tag may hold (Obsidian Help › Tags):
// letters, numbers, marks, _, - and /, symbols of category So (emoji) and
// the joiners and modifiers that build an emoji out of several (U+200D,
// U+FE0F, the skin tones U+1F3FB–U+1F3FF).
func isTagRune(r rune) bool {
	switch {
	case unicode.IsLetter(r), unicode.IsNumber(r), unicode.IsMark(r):
		return true
	case r == '_', r == '-', r == '/':
		return true
	case unicode.Is(unicode.So, r):
		return true
	case r == 0x200D, r == 0xFE0F, r >= 0x1F3FB && r <= 0x1F3FF:
		return true
	}
	return false
}

// validTag checks a tag without its #: every character a tag character, at
// least one of them a letter, a mark or a category So symbol, so a tag of
// only digits, -, _ or / is none. A trailing / is trimmed.
func validTag(s string) (string, bool) {
	s = strings.TrimRight(s, "/")
	if s == "" {
		return "", false
	}
	meaningful := false
	for _, r := range s {
		if !isTagRune(r) {
			return "", false
		}
		if unicode.IsLetter(r) || unicode.IsMark(r) || unicode.Is(unicode.So, r) {
			meaningful = true
		}
	}
	return s, meaningful
}

// tagRun returns the tag characters at the start of b.
func tagRun(b []byte) []byte {
	n := 0
	for n < len(b) {
		r, size := utf8.DecodeRune(b[n:])
		if r == utf8.RuneError || !isTagRune(r) {
			break
		}
		n += size
	}
	return b[:n]
}

// tagSet keeps tags distinct by key, in the order first seen.
type tagSet struct {
	tags []Tag
	seen map[string]bool
}

func (s *tagSet) add(display string) {
	key := strings.ToLower(norm.NFC.String(display))
	if s.seen == nil {
		s.seen = map[string]bool{}
	}
	if s.seen[key] {
		return
	}
	s.seen[key] = true
	s.tags = append(s.tags, Tag{Key: key, Display: display})
}
