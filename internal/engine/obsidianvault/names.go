package obsidianvault

import (
	"fmt"
	"strings"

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
