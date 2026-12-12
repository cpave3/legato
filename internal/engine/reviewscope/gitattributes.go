package reviewscope

import (
	"errors"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

// Marks is what .gitattributes says of one path.
type Marks struct {
	// Generated: linguist-generated is set, or set to "true".
	Generated bool
	// NoDiff: diff is unset (-diff, or the binary macro).
	NoDiff bool
}

// Git's own limits: a longer line is skipped, a larger file ignored.
const (
	maxAttrLine = 2048
	maxAttrFile = 100 << 20
)

// Attributes are the rules of one or more .gitattributes files, read as git
// reads them (gitattributes(5)) for the two attributes Marks reports. It
// does not read .git/info/attributes or the user's global file.
type Attributes struct {
	files  []attrFile // root first, then deeper
	macros map[string][]assign
}

type attrFile struct {
	dir   string // "" for the root
	lines []attrLine
}

type attrLine struct {
	pattern string
	assigns []assign
}

type state int

const (
	stateTrue state = iota
	stateFalse
	stateUnspecified
	stateValue
)

type assign struct {
	name  string
	state state
	value string
}

// ParseGitattributes reads the content of a repository's root
// .gitattributes. Lines it cannot read are skipped, as git skips them.
func ParseGitattributes(data []byte) Attributes {
	a := newAttributes()
	a.add("", data)
	return a
}

// ReadGitattributes reads the .gitattributes files that apply to paths from
// fsys, the repository's working tree (os.Root.FS gives one): the root's
// and those of each directory above a path. A missing file, one that is not
// a regular file (a link is not followed, as git does not follow one) or one
// over 100 MiB is left out; any other failure to read is returned. A
// directory that is missing, is not a directory (a link to one included) or
// cannot be looked at is skipped with everything under it, as git reads no
// .gitattributes through a link. Check a path only when its directory, or
// one under it, was among paths.
func ReadGitattributes(fsys fs.FS, paths []string) (Attributes, error) {
	dirs := map[string]bool{"": true}
	for _, p := range paths {
		for d := path.Dir(p); d != "." && d != "/" && fs.ValidPath(d); d = path.Dir(d) {
			dirs[d] = true
		}
	}
	ordered := make([]string, 0, len(dirs))
	for d := range dirs {
		ordered = append(ordered, d)
	}
	// Root first, then by depth, then by name: a deeper file wins.
	slices.SortFunc(ordered, func(x, y string) int {
		if dx, dy := depth(x), depth(y); dx != dy {
			return dx - dy
		}
		return strings.Compare(x, y)
	})
	a := newAttributes()
	skipped := map[string]bool{}
	for _, d := range ordered {
		if !isRealDir(fsys, d, skipped) {
			skipped[d] = true
			continue
		}
		data, err := readAttrFile(fsys, path.Join(d, ".gitattributes"))
		if err != nil {
			return Attributes{}, err
		}
		if data != nil {
			a.add(d, data)
		}
	}
	return a, nil
}

// isRealDir says whether dir is a directory of the tree itself, reached
// through no link. dirs are asked shallowest first, so a parent that was
// skipped is already in skipped. The root is always one.
func isRealDir(fsys fs.FS, dir string, skipped map[string]bool) bool {
	if dir == "" {
		return true
	}
	if parent := path.Dir(dir); parent != "." && skipped[parent] {
		return false
	}
	info, err := fs.Lstat(fsys, dir)
	return err == nil && info.IsDir()
}

func depth(dir string) int {
	if dir == "" {
		return 0
	}
	return strings.Count(dir, "/") + 1
}

func readAttrFile(fsys fs.FS, name string) ([]byte, error) {
	info, err := fs.Lstat(fsys, name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxAttrFile {
		return nil, nil
	}
	return fs.ReadFile(fsys, name)
}

func newAttributes() Attributes {
	return Attributes{macros: map[string][]assign{
		"binary": {{"diff", stateFalse, ""}, {"merge", stateFalse, ""}, {"text", stateFalse, ""}},
	}}
}

func (a *Attributes) add(dir string, data []byte) {
	f := attrFile{dir: dir}
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimRight(raw, "\r")
		if len(line) > maxAttrLine {
			continue
		}
		line = strings.TrimLeft(line, " \t")
		if line == "" || line[0] == '#' {
			continue
		}
		pattern, rest, ok := splitPattern(line)
		if !ok {
			continue
		}
		assigns, ok := parseAssigns(rest)
		if !ok {
			continue
		}
		if name, isMacro := strings.CutPrefix(pattern, "[attr]"); isMacro {
			// Git takes macros only from the root file.
			if dir == "" && validAttrName(name) {
				a.macros[name] = assigns
			}
			continue
		}
		if strings.HasPrefix(pattern, "!") {
			continue // negative patterns are not allowed in .gitattributes
		}
		f.lines = append(f.lines, attrLine{pattern: pattern, assigns: assigns})
	}
	a.files = append(a.files, f)
}

// splitPattern takes the pattern off the front of a line, unquoting a
// pattern that opens with a double quote.
func splitPattern(line string) (pattern, rest string, ok bool) {
	if line[0] != '"' {
		end := strings.IndexAny(line, " \t")
		if end < 0 {
			return line, "", true
		}
		return line[:end], line[end:], true
	}
	for i := 1; i < len(line); i++ {
		switch line[i] {
		case '\\':
			i++
		case '"':
			p, err := strconv.Unquote(line[:i+1])
			if err != nil {
				return "", "", false
			}
			return p, line[i+1:], true
		}
	}
	return "", "", false
}

func parseAssigns(s string) ([]assign, bool) {
	var out []assign
	for _, field := range strings.Fields(s) {
		var as assign
		switch {
		case strings.HasPrefix(field, "-"):
			as = assign{name: field[1:], state: stateFalse}
		case strings.HasPrefix(field, "!"):
			as = assign{name: field[1:], state: stateUnspecified}
		default:
			name, value, hasValue := strings.Cut(field, "=")
			as = assign{name: name, state: stateTrue}
			if hasValue {
				as = assign{name: name, state: stateValue, value: value}
			}
		}
		if !validAttrName(as.name) {
			return nil, false
		}
		out = append(out, as)
	}
	return out, true
}

func validAttrName(name string) bool {
	if name == "" || name[0] == '-' {
		return false
	}
	return strings.IndexFunc(name, func(r rune) bool { return !attrNameRune(r) }) < 0
}

// attrNameRune says whether git allows r in an attribute's name.
func attrNameRune(r rune) bool {
	switch {
	case r == '-', r == '.', r == '_':
		return true
	case '0' <= r && r <= '9', 'a' <= r && r <= 'z', 'A' <= r && r <= 'Z':
		return true
	}
	return false
}

// Check says whether the rules mark p linguist-generated or -diff. As git
// does, a deeper file's rules win over a shallower one's, a later line over
// an earlier one, and a later attribute on a line over an earlier one; a
// macro's attributes apply where the macro is set.
func (a Attributes) Check(p string) Marks {
	d := decision{macros: a.macros, decided: map[string]assign{}}
	for fi := len(a.files) - 1; fi >= 0; fi-- {
		d.file(a.files[fi], p)
	}
	gen := d.decided["linguist-generated"]
	diff, diffDecided := d.decided["diff"]
	return Marks{
		Generated: gen.name != "" && (gen.state == stateTrue || (gen.state == stateValue && gen.value == "true")),
		NoDiff:    diffDecided && diff.state == stateFalse,
	}
}

// decision gathers the attributes decided for one path, walking the rules
// from the strongest to the weakest so the first to decide an attribute wins.
type decision struct {
	macros  map[string][]assign
	decided map[string]assign
}

// file applies one .gitattributes file's lines to p, last line first.
func (d decision) file(f attrFile, p string) {
	rel, ok := under(f.dir, p)
	if !ok {
		return
	}
	for li := len(f.lines) - 1; li >= 0; li-- {
		line := f.lines[li]
		if !matchAttrPattern(line.pattern, rel) {
			continue
		}
		for ai := len(line.assigns) - 1; ai >= 0; ai-- {
			d.assign(line.assigns[ai])
		}
	}
}

// assign decides as.name unless something stronger already has, and expands
// a macro that is set.
func (d decision) assign(as assign) {
	if _, done := d.decided[as.name]; done {
		return
	}
	d.decided[as.name] = as
	if as.state != stateTrue {
		return
	}
	expansion := d.macros[as.name]
	for i := len(expansion) - 1; i >= 0; i-- {
		d.assign(expansion[i])
	}
}

// under gives p relative to dir, if p is inside it.
func under(dir, p string) (string, bool) {
	if dir == "" {
		return p, true
	}
	return strings.CutPrefix(p, dir+"/")
}

// matchAttrPattern matches as git's attributes do: a pattern that ends with
// a slash names a directory and so matches no file; one with no slash
// matches the last element at any depth; any other is matched from the
// file's directory with a leading slash dropped.
func matchAttrPattern(pattern, rel string) bool {
	if strings.HasSuffix(pattern, "/") {
		return false
	}
	target := rel
	if !strings.Contains(pattern, "/") {
		target = path.Base(rel)
	}
	ok, err := doublestar.Match(strings.TrimPrefix(pattern, "/"), target)
	return err == nil && ok
}
