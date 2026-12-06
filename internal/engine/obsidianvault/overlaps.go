package obsidianvault

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// Overlaps says whether two folders could hold the same files: a equals b,
// holds it, or lies inside it. Each is compared after its links are
// resolved; for a path that does not exist, the longest part that does is
// resolved and the rest kept cleaned, so a vault that is gone still
// compares. On macOS the comparison ignores case and Unicode normalisation,
// as APFS does; elsewhere it does not.
//
// When it cannot tell (a relative path, a link loop, a folder it may not
// look into) it says true: a caller must never take two syncs of one
// folder for two folders.
func Overlaps(a, b string) bool {
	ra, err := resolveExisting(a)
	if err != nil {
		return true
	}
	rb, err := resolveExisting(b)
	if err != nil {
		return true
	}
	return holds(ra, rb, foldPaths) || holds(rb, ra, foldPaths)
}

// resolveExisting resolves the links of the longest part of an absolute
// path that exists and joins the rest to it.
func resolveExisting(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("%q is not absolute", path)
	}
	path = filepath.Clean(path)
	var rest []string
	for {
		real, err := filepath.EvalSymlinks(path)
		if err == nil {
			return filepath.Join(append([]string{real}, rest...)...), nil
		}
		parent := filepath.Dir(path)
		if !errors.Is(err, fs.ErrNotExist) || parent == path {
			return "", err
		}
		rest = append([]string{filepath.Base(path)}, rest...)
		path = parent
	}
}

// holds says whether inner is outer or lies inside it, comparing whole
// path components, never prefixes of a string.
func holds(outer, inner string, fold bool) bool {
	o, i := components(outer), components(inner)
	if len(o) > len(i) {
		return false
	}
	for k := range o {
		if !foldEqual(o[k], i[k], fold) {
			return false
		}
	}
	return true
}

func components(path string) []string {
	return strings.FieldsFunc(path, func(r rune) bool { return r == filepath.Separator })
}

// foldEqual compares two path components: byte for byte, or with fold
// after NFC and without regard to case.
func foldEqual(a, b string, fold bool) bool {
	if !fold {
		return a == b
	}
	return strings.EqualFold(norm.NFC.String(a), norm.NFC.String(b))
}
