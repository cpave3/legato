package obsidianvault

import (
	"errors"
	"io/fs"
	"os"
	"sort"
	"strings"
)

// Resolve finds the real file a path names: each folder along it is listed
// and its entries compared with the segment. An entry spelled exactly as
// the NFC input wins; otherwise the one entry that folds equal (Fold) is
// used, and two or more is *AmbiguousError. A missing path, a symbolic link
// anywhere along it, or a final entry that is not a regular file is
// ErrNotFound. The real path is /-separated, spelled as on disk.
func (v *Vault) Resolve(path string) (string, error) {
	segs, err := pagePath(path)
	if err != nil {
		return "", err
	}
	root, err := v.open(false)
	if err != nil {
		return "", err
	}
	defer root.Close()
	return resolve(root, segs)
}

func resolve(root *os.Root, segs []string) (string, error) {
	var real []string
	for i, seg := range segs {
		entries, err := readDir(root, real)
		if errors.Is(err, fs.ErrNotExist) {
			return "", ErrNotFound
		}
		if err != nil {
			return "", err
		}
		entry, err := pick(entries, seg, real)
		if err != nil {
			return "", err
		}
		if entry == nil || entry.Type()&fs.ModeSymlink != 0 {
			return "", ErrNotFound
		}
		last := i == len(segs)-1
		if (!last && !entry.IsDir()) || (last && !entry.Type().IsRegular()) {
			return "", ErrNotFound
		}
		real = append(real, entry.Name())
	}
	return strings.Join(real, "/"), nil
}

// pick chooses the entry for a segment: the exact spelling, else the only
// entry that folds equal. No match is nil.
func pick(entries []fs.DirEntry, seg string, dir []string) (fs.DirEntry, error) {
	exact, folded := matches(entries, seg)
	switch {
	case exact != nil:
		return exact, nil
	case len(folded) == 1:
		return folded[0], nil
	case len(folded) > 1:
		paths := make([]string, len(folded))
		for i, e := range folded {
			paths[i] = joinReal(dir, e.Name())
		}
		sort.Strings(paths)
		return nil, &AmbiguousError{Paths: paths}
	}
	return nil, nil
}

// matches finds the entry spelled exactly as seg (an NFC string), and every
// entry that folds equal to it, sorted by name.
func matches(entries []fs.DirEntry, seg string) (exact fs.DirEntry, folded []fs.DirEntry) {
	want := Fold(seg)
	for _, e := range entries {
		if e.Name() == seg {
			exact = e
		}
		if Fold(e.Name()) == want {
			folded = append(folded, e)
		}
	}
	sort.Slice(folded, func(i, j int) bool { return folded[i].Name() < folded[j].Name() })
	return exact, folded
}

// readDir lists a folder under the root, named by its real segments.
func readDir(root *os.Root, dir []string) ([]fs.DirEntry, error) {
	f, err := root.Open(osPath(dir))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.ReadDir(-1)
}

func joinReal(dir []string, name string) string {
	return strings.Join(append(append([]string(nil), dir...), name), "/")
}

// osPath is the name os.Root takes for real segments ("." for the root).
func osPath(segs []string) string {
	if len(segs) == 0 {
		return "."
	}
	return strings.Join(segs, string(os.PathSeparator))
}
