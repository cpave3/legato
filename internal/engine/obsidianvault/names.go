package obsidianvault

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Fold is the one rule for comparing names without regard to case: NFC,
// then lower case. Names found on disk are folded the same way, so a file a
// Mac stored in NFD matches its NFC spelling.
func Fold(s string) string {
	return strings.ToLower(norm.NFC.String(s))
}

// segments splits a /-separated path relative to the root and applies the
// containment rules every operation applies: no leading /, no empty
// segment, no segment that starts with "." (so neither ".." nor
// ".obsidian"). The segments are returned as given.
func segments(path string) ([]string, error) {
	if path == "" {
		return nil, &NameError{Rule: RuleInvalidPath, Detail: "the path is empty"}
	}
	if strings.HasPrefix(path, "/") {
		return nil, &NameError{Rule: RuleInvalidPath, Detail: fmt.Sprintf("%q is absolute", path)}
	}
	parts := strings.Split(path, "/")
	for _, part := range parts {
		switch {
		case part == "":
			return nil, &NameError{Rule: RuleInvalidPath, Detail: fmt.Sprintf("%q has an empty segment", path)}
		case strings.HasPrefix(part, "."):
			return nil, &NameError{Rule: RuleInvalidPath, Detail: fmt.Sprintf("segment %q starts with a dot", part)}
		}
	}
	return parts, nil
}

// pagePath applies the containment rules to a page path, normalises each
// segment to NFC and adds ".md" unless the name already ends in it (in any
// case).
func pagePath(path string) ([]string, error) {
	segs, err := segments(path)
	if err != nil {
		return nil, err
	}
	for i, seg := range segs {
		segs[i] = norm.NFC.String(seg)
	}
	if last := len(segs) - 1; !hasMDExt(segs[last]) {
		segs[last] += ".md"
	}
	return segs, nil
}

// hasMDExt says whether a name ends in ".md", in any case.
func hasMDExt(name string) bool {
	return len(name) >= 3 && strings.EqualFold(name[len(name)-3:], ".md")
}

// Longest names a create writes.
const (
	maxNameRunes   = 120 // a page's name, without ".md", after NFC
	maxSegmentSize = 255 // bytes in any segment, the page's with ".md"
)

// checkNewName applies the name rules to a name Legato is about to write:
// a page's final segment (with its ".md") when page is true, else a folder.
func checkNewName(seg string, page bool) error {
	name := seg
	if page {
		name = seg[:len(seg)-3]
	}
	if bad := badChars(name); bad != "" {
		return &NameError{Rule: RuleInvalidPath, Detail: fmt.Sprintf("%q contains %s", name, bad)}
	}
	if r, _ := utf8.DecodeRuneInString(name); unicode.IsSpace(r) {
		return &NameError{Rule: RuleInvalidPath, Detail: fmt.Sprintf("%q starts with a space", name)}
	}
	if r, _ := utf8.DecodeLastRuneInString(name); unicode.IsSpace(r) {
		return &NameError{Rule: RuleInvalidPath, Detail: fmt.Sprintf("%q ends with a space", name)}
	}
	if strings.HasSuffix(name, ".") {
		return &NameError{Rule: RuleInvalidPath, Detail: fmt.Sprintf("%q ends with a dot", name)}
	}
	if n := utf8.RuneCountInString(name); page && n > maxNameRunes {
		return &NameError{Rule: RuleNameTooLong, Detail: fmt.Sprintf("%q is %d characters, over %d", name, n, maxNameRunes)}
	}
	if len(seg) > maxSegmentSize {
		return &NameError{Rule: RuleNameTooLong, Detail: fmt.Sprintf("%q is %d bytes, over %d", seg, len(seg), maxSegmentSize)}
	}
	return nil
}

// badChars lists the characters of a name that no new name may hold, each
// once: / \ : * ? " < > | and the control characters.
func badChars(name string) string {
	var bad []string
	seen := map[rune]bool{}
	for _, r := range name {
		if seen[r] {
			continue
		}
		switch {
		case strings.ContainsRune(`/\:*?"<>|`, r):
			bad = append(bad, fmt.Sprintf("%q", string(r)))
		case r < 0x20 || r == 0x7f:
			bad = append(bad, fmt.Sprintf("%U", r))
		default:
			continue
		}
		seen[r] = true
	}
	return strings.Join(bad, " ")
}

// CheckPageName applies the rules Create applies to a new page's name,
// given without ".md", so a caller can check a name before it writes. A
// name is one segment: a "/" in it is invalid_path.
func CheckPageName(name string) error {
	if strings.HasPrefix(name, ".") {
		return &NameError{Rule: RuleInvalidPath, Detail: fmt.Sprintf("%q starts with a dot", name)}
	}
	return checkNewName(norm.NFC.String(name)+".md", true)
}

// CheckFolderName applies the rules Create applies to a new folder's name.
func CheckFolderName(name string) error {
	switch {
	case name == "":
		return &NameError{Rule: RuleInvalidPath, Detail: "a folder name is empty"}
	case strings.HasPrefix(name, "."):
		return &NameError{Rule: RuleInvalidPath, Detail: fmt.Sprintf("%q starts with a dot", name)}
	}
	return checkNewName(norm.NFC.String(name), false)
}
