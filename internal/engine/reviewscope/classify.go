package reviewscope

import (
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

// Rule is a glob and the reason a path that matches it is given.
//
// A glob with no slash matches a path's last element at any depth
// ("go.sum", "*.pb.go"); a glob with a slash matches the whole path from the
// repository's root ("vendor/**", "**/dist/**").
type Rule struct {
	Glob   string
	Reason string
}

// Match is a rule that a path matched.
type Match struct {
	Glob   string
	Reason string
}

// Reasons of the built-in skim list.
const (
	ReasonLockfile  = "lockfile"
	ReasonGenerated = "generated"
	ReasonVendored  = "vendored"
	ReasonBuilt     = "built"
)

// skimRules is Legato's own list of files a reviewer may skim. It is not
// copied from any other tool's list.
var skimRules = []Rule{
	{"go.sum", ReasonLockfile},
	{"pnpm-lock.yaml", ReasonLockfile},
	{"package-lock.json", ReasonLockfile},
	{"yarn.lock", ReasonLockfile},
	{"Cargo.lock", ReasonLockfile},
	{"poetry.lock", ReasonLockfile},
	{"uv.lock", ReasonLockfile},
	{"Gemfile.lock", ReasonLockfile},
	{"composer.lock", ReasonLockfile},

	{"*.pb.go", ReasonGenerated},
	{"*_pb2.py", ReasonGenerated},
	{"*.gen.*", ReasonGenerated},
	{"*.generated.*", ReasonGenerated},
	{"*.min.js", ReasonGenerated},
	{"*.min.css", ReasonGenerated},
	{"*.snap", ReasonGenerated},

	// Vendored and built folders are matched at any depth: a monorepo's
	// packages keep their own.
	{"**/vendor/**", ReasonVendored},
	{"**/node_modules/**", ReasonVendored},
	{"**/dist/**", ReasonBuilt},
	{"**/build/**", ReasonBuilt},
}

// SkimRules returns a copy of the built-in skim list.
func SkimRules() []Rule {
	return append([]Rule(nil), skimRules...)
}

// CheckRules reports the first rule with an empty or malformed glob, or with
// no reason.
func CheckRules(rules []Rule) error {
	for i, r := range rules {
		switch {
		case r.Glob == "":
			return fmt.Errorf("rule %d: empty glob", i)
		case !doublestar.ValidatePattern(r.Glob):
			return fmt.Errorf("rule %d: malformed glob %q", i, r.Glob)
		case strings.TrimSpace(r.Reason) == "":
			return fmt.Errorf("rule %d (%s): %w", i, r.Glob, errNoReason)
		}
	}
	return nil
}

var errNoReason = errors.New("no reason")

// Classify returns every rule that p matches, in the rules' order. A rule
// whose glob is malformed matches nothing; CheckRules finds it.
func Classify(rules []Rule, p string) []Match {
	var out []Match
	for _, r := range rules {
		if matchGlob(r.Glob, p) {
			out = append(out, Match(r))
		}
	}
	return out
}

func matchGlob(glob, p string) bool {
	if glob == "" {
		return false
	}
	target := p
	if !strings.Contains(glob, "/") {
		target = path.Base(p)
	}
	ok, err := doublestar.Match(glob, target)
	return err == nil && ok
}
