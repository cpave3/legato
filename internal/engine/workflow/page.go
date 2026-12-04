package workflow

import (
	"fmt"
	"regexp"
)

// Page says which pages the browser extension's sidebar offers the
// workflow on (LEG-795). Without it, a page offers every workflow whose
// inputs its values fill, by name and type. Kinds limits it to those kinds
// of page (github.pr, jira.issue, site:<host>, ...); off keeps it off every
// page, for a workflow only Legato starts.
type Page struct {
	Kinds []string `yaml:"kinds,omitempty" json:"kinds,omitempty"`
	Off   bool     `yaml:"off,omitempty" json:"off,omitempty"`
}

// pageKindPattern matches a kind of page as Legato's page registry names
// it: <site>.<kind>, or site:<host> for a site Legato does not read.
var pageKindPattern = regexp.MustCompile(`^(?:[a-z][a-z0-9-]*\.[a-z][a-z0-9_-]*|site:[A-Za-z0-9.-]+(?::\d+)?)$`)

// OfferedOn reports whether a page of a kind may offer the workflow.
func (d *Definition) OfferedOn(kind string) bool {
	if d.Page == nil {
		return true
	}
	if d.Page.Off {
		return false
	}
	for _, k := range d.Page.Kinds {
		if k == kind {
			return true
		}
	}
	return false
}

// pageProblem is what is wrong with the workflow's page block.
func (d *Definition) pageProblem() error {
	if d.Page == nil {
		return nil
	}
	switch {
	case d.Page.Off && len(d.Page.Kinds) > 0:
		return fmt.Errorf("page takes kinds or off: true, not both")
	case !d.Page.Off && len(d.Page.Kinds) == 0:
		return fmt.Errorf("page needs kinds or off: true")
	}
	seen := map[string]bool{}
	for _, kind := range d.Page.Kinds {
		if !pageKindPattern.MatchString(kind) {
			return fmt.Errorf("page kind %q must be <site>.<kind>, such as github.pr, or site:<host>", kind)
		}
		if seen[kind] {
			return fmt.Errorf("page kind %q is listed twice", kind)
		}
		seen[kind] = true
	}
	return nil
}

// ValidPageKind reports whether a kind of page is named as the page
// registry names them: <site>.<kind>, or site:<host>.
func ValidPageKind(kind string) bool { return pageKindPattern.MatchString(kind) }
