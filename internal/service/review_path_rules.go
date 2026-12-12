package service

import (
	"strings"

	"github.com/bmatcuk/doublestar/v4"
)

// The path rules a review reads (LEG-1081): the review brief's path
// signals (review_brief_collect.go) and the path-risk File annotator
// (review_file_annotators.go) share this one copy, as do the test and
// migration checks that keep a file from being skimmed.

// briefPathRule is a sensitive path: a change under Glob is a signal of
// Kind, described by Label.
type briefPathRule struct {
	Glob  string
	Kind  string
	Label string
}

// legatoPathRules are Legato's own sensitive paths.
var legatoPathRules = []briefPathRule{
	{"internal/engine/store/migrations/**", BriefKindIrreversible, "migration"},
	{"config/**", BriefKindIrreversible, "config default or setting"},
	{"internal/engine/credential/**", BriefKindIrreversible, "credentials and auth"},
	{"internal/engine/broker/**", BriefKindIrreversible, "credentials and auth"},
	{"internal/service/credential_*", BriefKindIrreversible, "credentials and auth"},
	{"**/credential*", BriefKindIrreversible, "credentials and auth"},
	{"**/auth/**", BriefKindIrreversible, "credentials and auth"},
	{"**/auth*", BriefKindIrreversible, "credentials and auth"},
	{"internal/server/route_class_table.go", BriefKindIrreversible, "public API"},
	{"site/**", BriefKindUnverified, "docs claims"},
	{"docs/**", BriefKindUnverified, "docs claims"},
	{"GLOSSARY.md", BriefKindUnverified, "docs claims"},
}

// genericPathRules are the sensitive paths of any other repository.
var genericPathRules = []briefPathRule{
	{"**/migrations/**", BriefKindIrreversible, "migration"},
	{"**/*.sql", BriefKindIrreversible, "migration"},
	{"**/config*", BriefKindIrreversible, "config default or setting"},
	{"**/credential*", BriefKindIrreversible, "credentials and auth"},
	{"**/auth*", BriefKindIrreversible, "credentials and auth"},
	{"**/*.md", BriefKindUnverified, "docs claims"},
}

// briefPathRulesFor are the path rules of a repository: Legato's own for
// cpave3/legato, the generic ones for any other.
func briefPathRulesFor(repo string) []briefPathRule {
	if strings.EqualFold(strings.TrimSpace(repo), "cpave3/legato") {
		return legatoPathRules
	}
	return genericPathRules
}

// matchBriefPathRule is the first rule a path falls under.
func matchBriefPathRule(rules []briefPathRule, path string) (briefPathRule, bool) {
	for _, rule := range rules {
		if ok, _ := doublestar.Match(rule.Glob, path); ok {
			return rule, true
		}
	}
	return briefPathRule{}, false
}

// isTestFile says whether a path is a test: Go, TypeScript or Python.
func isTestFile(path string) bool {
	base := path
	if i := strings.LastIndex(path, "/"); i >= 0 {
		base = path[i+1:]
	}
	switch {
	case strings.HasSuffix(base, "_test.go"), strings.HasSuffix(base, ".test.ts"), strings.HasSuffix(base, ".test.tsx"),
		strings.HasSuffix(base, "_test.py"):
		return true
	case strings.HasPrefix(base, "test_") && strings.HasSuffix(base, ".py"):
		return true
	}
	return false
}

// isMigrationPath says whether a path is a migration: it falls under a
// path rule, of Legato's or the generic ones, labelled "migration".
func isMigrationPath(path string) bool {
	for _, rules := range [][]briefPathRule{legatoPathRules, genericPathRules} {
		for _, rule := range rules {
			if rule.Label != "migration" {
				continue
			}
			if ok, _ := doublestar.Match(rule.Glob, path); ok {
				return true
			}
		}
	}
	return false
}

// neverSkimmed is why a file is never skimmed, whatever a File annotator
// says: "a test" or "a migration"; "" for any other file. (A file the
// path-risk annotator tags is never skimmed either: it classes it review.)
func neverSkimmed(path string) string {
	switch {
	case isTestFile(path):
		return "a test"
	case isMigrationPath(path):
		return "a migration"
	}
	return ""
}
