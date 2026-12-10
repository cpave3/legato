package changeset

import (
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// UTF16Len is the length of s in UTF-16 code units, the unit CodeMirror
// counts in. An invalid UTF-8 byte counts as one unit, as the U+FFFD it
// decodes to.
func UTF16Len(s string) int {
	n := 0
	for _, r := range s {
		n += runeUnits(r)
	}
	return n
}

// UTF16Offset is the UTF-16 position of the byte index byteIndex of s. A
// byte index inside a character counts that whole character; one past the
// end of s is UTF16Len(s).
func UTF16Offset(s string, byteIndex int) int {
	n := 0
	for i, r := range s {
		if i >= byteIndex {
			break
		}
		n += runeUnits(r)
	}
	return n
}

// ByteOffset is the byte index in s of the UTF-16 position utf16Pos. A
// position inside a surrogate pair gives the start of its character, a
// negative one 0, and one past the end len(s).
func ByteOffset(s string, utf16Pos int) int {
	n := 0
	for i, r := range s {
		next := n + runeUnits(r)
		if next > utf16Pos {
			return i
		}
		n = next
	}
	return len(s)
}

func runeUnits(r rune) int {
	if r >= 0x10000 && r <= utf8.MaxRune {
		return 2
	}
	return 1
}

// units is s as UTF-16 code units.
func units(s string) []uint16 { return utf16.Encode([]rune(s)) }

// unitString turns UTF-16 code units back into a Go string; a lone
// surrogate becomes U+FFFD, which keeps the length.
func unitString(u []uint16) string { return string(utf16.Decode(u)) }

// normalizeLines splits text as CodeMirror's default line separator does
// (\r\n, \r or \n) and joins it with \n.
func normalizeLines(s string) string {
	if !strings.ContainsRune(s, '\r') {
		return s
	}
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}
