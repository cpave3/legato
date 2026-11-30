package service

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/bmatcuk/doublestar/v4"

	"github.com/cpave3/legato/internal/engine/store"
)

// The review brief's collector: what Legato finds without a model before
// the briefer reads anything. collectBriefSignals is a pure function of
// what briefInputs gathered (review_brief_step.go), so each source is
// tested on its own.

// BriefSignals are what the collector found, given to the briefer as data.
// Each is about the change: the state of CI or of the pull request itself
// (checks, conflicts, required reviews) is no signal, since Ship and the
// pull request's own status show it.
type BriefSignals struct {
	// Findings are the loop's findings a person may want to see: blocking
	// ones disputed (answered without a fix and ruled resolved), any
	// closed without a fix, and nits still open.
	Findings []BriefFindingSignal `json:"findings"`
	// Triage are the triage's open questions; Plan the approved plan.
	Triage []BriefTextSignal `json:"triage"`
	Plan   []BriefTextSignal `json:"plan"`
	// Paths are changed files under a sensitive path; Tests test files
	// the change deleted or weakened.
	Paths []BriefPathSignal `json:"paths"`
	Tests []BriefPathSignal `json:"tests"`
	// ApprovalWithheld: a pull request got a COMMENT, not an APPROVE,
	// because its author is outside the repository.
	ApprovalWithheld bool `json:"approval_withheld"`
	// Heads are the approved head of each pull request.
	Heads map[int]string `json:"heads"`
	// Errors are sources that could not be read: a missing signal, never a
	// failure of the brief.
	Errors []string `json:"errors,omitempty"`
}

// BriefFindingSignal is one finding of the loop, and why it is a signal:
// disputed, waived (closed without a fix) or open_nit.
type BriefFindingSignal struct {
	ID         string `json:"id"`
	Reason     string `json:"reason"`
	PR         int    `json:"pr"`
	Pass       int    `json:"pass"`
	Severity   string `json:"severity"`
	Title      string `json:"title"`
	Path       string `json:"path,omitempty"`
	Line       int    `json:"line,omitempty"`
	Status     string `json:"status"`
	Ruling     string `json:"ruling,omitempty"`
	Answer     string `json:"answer,omitempty"`
	AnswerNote string `json:"answer_note,omitempty"`
}

// The reasons a finding is a signal.
const (
	briefFindingDisputed = "disputed"
	briefFindingWaived   = "waived"
	briefFindingOpenNit  = "open_nit"
)

// BriefTextSignal is a piece of text: a triage open question or a plan.
type BriefTextSignal struct {
	Ref  string `json:"ref"`
	Text string `json:"text"`
}

// BriefPathSignal is a changed file: under a sensitive path (Kind and
// Label, the rule's), or a test deleted or weakened.
type BriefPathSignal struct {
	PR      int    `json:"pr"`
	Path    string `json:"path"`
	Rule    string `json:"rule,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Label   string `json:"label"`
	Added   int    `json:"added,omitempty"`
	Deleted int    `json:"deleted,omitempty"`
}

// FileStat is one file of a diff, as git diff --numstat counts it; Removed
// says the diff deletes the file.
type FileStat struct {
	Path    string
	Added   int
	Deleted int
	Binary  bool
	Removed bool
}

// briefPlan is an approved plan and its latest revision's text.
type briefPlan struct {
	ID, Title, Summary, Body string
}

// briefLayer is one pull request of the loop at its approved head and what
// it changed. An error is a source that could not be read.
type briefLayer struct {
	PR       int
	Head     string
	Stats    []FileStat
	StatsErr string
}

// briefInputs are what the collector reads.
type briefInputs struct {
	Repo             string
	Findings         []store.ReviewLoopFinding
	Items            []store.ReviewLoopItem
	ApprovalWithheld bool
	Task             *store.Task
	Notes            []store.TaskNote
	Plan             *briefPlan
	Layers           []briefLayer
	Errors           []string
}

// briefPlanLimit is the most of a plan's text given to the briefer.
const briefPlanLimit = 8 << 10

// collectBriefSignals reads the signals from what was gathered.
func collectBriefSignals(in briefInputs) BriefSignals {
	out := BriefSignals{Findings: []BriefFindingSignal{}, Triage: []BriefTextSignal{}, Plan: []BriefTextSignal{}, Paths: []BriefPathSignal{},
		Tests: []BriefPathSignal{}, Heads: map[int]string{}, ApprovalWithheld: in.ApprovalWithheld}
	out.Errors = append(out.Errors, in.Errors...)
	out.Findings = briefFindings(in.Findings, in.Items)
	out.Triage = triageOpenQuestions(in.Task, in.Notes)
	if in.Plan != nil {
		text := strings.TrimSpace(strings.Join(nonEmptyTexts(in.Plan.Title, in.Plan.Summary, in.Plan.Body), "\n\n"))
		if len(text) > briefPlanLimit {
			text = text[:briefPlanLimit] + "\n…(cut)"
		}
		out.Plan = append(out.Plan, BriefTextSignal{Ref: in.Plan.ID, Text: text})
	}
	rules := briefPathRulesFor(in.Repo)
	for _, layer := range in.Layers {
		out.Heads[layer.PR] = layer.Head
		if layer.StatsErr != "" {
			out.Errors = append(out.Errors, fmt.Sprintf("#%d's diff: %s", layer.PR, layer.StatsErr))
		}
		for _, stat := range layer.Stats {
			if isTestFile(stat.Path) {
				switch {
				case stat.Removed:
					out.Tests = append(out.Tests, BriefPathSignal{PR: layer.PR, Path: stat.Path, Label: "test deleted", Added: stat.Added, Deleted: stat.Deleted})
				case stat.Deleted > stat.Added:
					out.Tests = append(out.Tests, BriefPathSignal{PR: layer.PR, Path: stat.Path, Label: "test weakened: loses more lines than it gains", Added: stat.Added, Deleted: stat.Deleted})
				}
				continue
			}
			if rule, ok := matchBriefPathRule(rules, stat.Path); ok {
				out.Paths = append(out.Paths, BriefPathSignal{PR: layer.PR, Path: stat.Path, Rule: rule.Glob, Kind: rule.Kind, Label: rule.Label, Added: stat.Added, Deleted: stat.Deleted})
			}
		}
	}
	return out
}

func nonEmptyTexts(texts ...string) []string {
	var out []string
	for _, t := range texts {
		if t = strings.TrimSpace(t); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// briefFindings are the findings a person may want to see. An item the
// author answered without a fix (replied or skipped) makes its finding
// disputed (blocking) or waived (a nit); a nit still open with no answer
// is an open nit. Fixed findings are not signals.
func briefFindings(findings []store.ReviewLoopFinding, items []store.ReviewLoopItem) []BriefFindingSignal {
	answers := map[string]store.ReviewLoopItem{}
	for _, item := range items {
		if item.SourceID != "" && item.Answer != "" {
			answers[item.SourceID] = item // the newest answer wins
		}
	}
	out := []BriefFindingSignal{}
	for _, f := range findings {
		signal := BriefFindingSignal{ID: f.ID, PR: f.PR, Pass: f.Pass, Severity: f.Severity, Title: f.Title, Path: f.Path, Line: f.Line, Status: f.Status, Ruling: f.Ruling}
		answer, answered := answers[f.ID]
		if answered {
			signal.Answer, signal.AnswerNote = answer.Answer, answer.AnswerNote
		}
		switch {
		case answered && (answer.Answer == AnswerReplied || answer.Answer == AnswerSkipped) && f.Severity == SeverityBlocking:
			signal.Reason = briefFindingDisputed
		case answered && (answer.Answer == AnswerReplied || answer.Answer == AnswerSkipped):
			signal.Reason = briefFindingWaived
		case f.Severity == SeverityNit && f.Status == "open" && !(answered && answer.Answer == AnswerFixed):
			signal.Reason = briefFindingOpenNit
		default:
			continue
		}
		out = append(out, signal)
	}
	return out
}

// triageHeading is a triage note's first line.
var triageHeading = regexp.MustCompile(`(?i)^#\s+triage\b`)

// openQuestionsHeading is the heading of a triage's open questions.
var openQuestionsHeading = regexp.MustCompile(`(?i)open questions`)

// triageOpenQuestions are the open questions of a task's triage: in its
// metadata's triage (Markdown), else in its newest note that starts with a
// "# Triage" heading. None when neither has a section of open questions.
func triageOpenQuestions(task *store.Task, notes []store.TaskNote) []BriefTextSignal {
	text := ""
	if task != nil && task.Metadata != nil {
		var meta map[string]any
		if json.Unmarshal([]byte(*task.Metadata), &meta) == nil {
			text, _ = meta["triage"].(string)
		}
	}
	if strings.TrimSpace(text) == "" {
		for i := len(notes) - 1; i >= 0; i-- {
			if triageHeading.MatchString(strings.TrimSpace(notes[i].Body)) {
				text = notes[i].Body
				break
			}
		}
	}
	section := markdownSection(text, openQuestionsHeading)
	out := []BriefTextSignal{}
	for i, q := range markdownListItems(section) {
		out = append(out, BriefTextSignal{Ref: fmt.Sprintf("triage open question %d", i+1), Text: q})
	}
	return out
}

// markdownSection is the text under the first heading whose title matches,
// up to the next heading of the same or a higher level; "" when none.
func markdownSection(text string, title *regexp.Regexp) string {
	lines := strings.Split(text, "\n")
	level, start := 0, -1
	for i, line := range lines {
		n := headingLevel(line)
		if n == 0 {
			continue
		}
		if start >= 0 && n <= level {
			return strings.TrimSpace(strings.Join(lines[start:i], "\n"))
		}
		if start < 0 && title.MatchString(line) {
			level, start = n, i+1
		}
	}
	if start < 0 {
		return ""
	}
	return strings.TrimSpace(strings.Join(lines[start:], "\n"))
}

// headingLevel is a Markdown ATX heading's level, 0 for any other line.
func headingLevel(line string) int {
	n := 0
	for n < len(line) && line[n] == '#' {
		n++
	}
	if n == 0 || n > 6 || n >= len(line) || line[n] != ' ' {
		return 0
	}
	return n
}

var listItemStart = regexp.MustCompile(`^(?:[-*+]|\d+[.)])\s+`)

// markdownListItems splits a section into its top-level list items, each
// with the lines under it; a section with no list is one item.
func markdownListItems(section string) []string {
	if strings.TrimSpace(section) == "" {
		return nil
	}
	var items []string
	current := ""
	for _, line := range strings.Split(section, "\n") {
		if listItemStart.MatchString(line) {
			if strings.TrimSpace(current) != "" {
				items = append(items, strings.TrimSpace(current))
			}
			current = listItemStart.ReplaceAllString(line, "")
			continue
		}
		current += "\n" + line
	}
	if strings.TrimSpace(current) != "" {
		items = append(items, strings.TrimSpace(current))
	}
	return items
}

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
