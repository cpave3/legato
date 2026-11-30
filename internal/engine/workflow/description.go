package workflow

import (
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

// A workflow's description is what a skill's description is (LEG-717): the
// text a person or an agent reads to choose it, so it says what the
// workflow does, when to pick it and what it needs. A file without one
// still loads; Check warns of it.

// DescriptionProblem says what is wrong with a workflow's description for
// finding it, or "" when nothing is: it has none, or it only repeats the
// title or the name.
func DescriptionProblem(definition *Definition) string {
	description := comparable(definition.Description)
	switch {
	case description == "":
		return "the workflow has no description: say what it does, when to use it and what it needs, so people and agents can find it by what it is for"
	case description == comparable(definition.Title) || description == comparable(definition.Name):
		return "the description only repeats the title: say what the workflow does, when to use it and what it needs, so people and agents can find it by what it is for"
	}
	return ""
}

// comparable is text as DescriptionProblem compares it: lower case, with
// only its letters and digits.
func comparable(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, text)
}

// DescriptionDiagnostics warns of a description DescriptionProblem finds
// wanting, at the description, else at the title. It is apart from Check,
// as the chat and call checks are, so a file checked for its structure
// alone is not told of it; validate and the editor add it.
func DescriptionDiagnostics(data []byte, definition *Definition) []Diagnostic {
	var root yaml.Node
	if definition == nil || yaml.Unmarshal(data, &root) != nil {
		return nil
	}
	problem := DescriptionProblem(definition)
	if problem == "" {
		return nil
	}
	path := "description"
	if strings.TrimSpace(definition.Description) == "" {
		path = "title"
	}
	d := diagnosticAt(&root, path, problem)
	d.Severity = SeverityWarning
	return []Diagnostic{d}
}

// Matches says whether every word of query is in the workflow's name,
// title, description or tags, ignoring case; a word ending in s also
// matches without it, so "reviews" finds "review-pr". An empty query
// matches every workflow.
func Matches(definition *Definition, query string) bool {
	text := strings.ToLower(strings.Join(append([]string{definition.Name, definition.Title, definition.Description}, definition.Tags...), "\n"))
	for _, word := range strings.Fields(strings.ToLower(query)) {
		if strings.Contains(text, word) {
			continue
		}
		if stem := strings.TrimSuffix(word, "s"); len(stem) > 2 && stem != word && strings.Contains(text, stem) {
			continue
		}
		return false
	}
	return true
}

// IsBuiltIn says whether the workflow is one of Legato's own, not a file.
func (d *Definition) IsBuiltIn() bool {
	return strings.HasPrefix(d.Source, builtInSourcePrefix)
}
