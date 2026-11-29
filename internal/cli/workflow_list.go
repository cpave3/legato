package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
)

// listWidth is how wide `legato workflow list` writes, and listLines how
// many lines of a description it shows before cutting it short.
const (
	listWidth = 80
	listLines = 3
)

// listedDefinition is a definition as `legato workflow list --json` gives
// it: every field of the definition, and its runs.
type listedDefinition struct {
	*workflowengine.Definition
	Runs service.WorkflowRunSummary `json:"runs"`
}

// WorkflowList writes the workflows whose name, title, description or tags
// hold every word of query (workflowengine.Matches): as JSON, the
// definitions in full with their runs and the files that did not load;
// else, for each, its name, title, tags, its description cut to a few
// lines, and its runs (LEG-717).
func WorkflowList(w io.Writer, result workflowengine.DiscoveryResult, runs map[string]service.WorkflowRunSummary, query string, jsonMode bool) error {
	listed := []listedDefinition{}
	for _, definition := range result.Definitions {
		if workflowengine.Matches(definition, query) {
			listed = append(listed, listedDefinition{Definition: definition, Runs: runs[definition.Name]})
		}
	}
	if jsonMode {
		errors := result.Errors
		if errors == nil {
			errors = []workflowengine.DiscoveryError{}
		}
		return json.NewEncoder(w).Encode(struct {
			Definitions []listedDefinition              `json:"definitions"`
			Errors      []workflowengine.DiscoveryError `json:"errors"`
		}{listed, errors})
	}
	_, err := io.WriteString(w, listText(listed, result.Errors, query))
	return err
}

// listText is the list as text: each definition's heading, description and
// runs, then the files that did not load.
func listText(listed []listedDefinition, problems []workflowengine.DiscoveryError, query string) string {
	var b strings.Builder
	if len(listed) == 0 && query != "" {
		fmt.Fprintf(&b, "No workflow matches %q.\n", query)
	}
	for i, item := range listed {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(listHeading(item.Definition) + "\n")
		description := strings.Join(strings.Fields(item.Description), " ")
		if description == "" {
			description = "(no description)"
		}
		for _, line := range wrapLines(description, listWidth-2, listLines) {
			b.WriteString("  " + line + "\n")
		}
		b.WriteString("  runs: " + runsLine(item.Runs) + "\n")
	}
	if len(problems) > 0 {
		b.WriteString("\n")
	}
	for _, problem := range problems {
		fmt.Fprintf(&b, "! %s: %s\n", problem.Path, problem.Error)
	}
	return b.String()
}

func listHeading(definition *workflowengine.Definition) string {
	parts := []string{definition.Name}
	if definition.Title != "" && definition.Title != definition.Name {
		parts = append(parts, definition.Title)
	}
	if len(definition.Tags) > 0 {
		parts = append(parts, "["+strings.Join(definition.Tags, ", ")+"]")
	}
	if definition.IsBuiltIn() {
		parts = append(parts, "built-in")
	}
	return strings.Join(parts, "  ")
}

func runsLine(runs service.WorkflowRunSummary) string {
	if runs.Total == 0 {
		return "none"
	}
	parts := []string{fmt.Sprint(runs.Total), fmt.Sprintf("%d in %d days", runs.Last30Days, service.RecentRunDays)}
	if runs.Running > 0 {
		parts = append(parts, fmt.Sprintf("%d running", runs.Running))
	}
	if runs.LastRunAt != "" {
		at := runs.LastRunAt
		if parsed, err := time.Parse(time.RFC3339, at); err == nil {
			at = parsed.Local().Format("2006-01-02 15:04")
		}
		parts = append(parts, "last "+at+" "+runs.LastStatus)
	}
	return strings.Join(parts, " · ")
}

// wrapLines wraps text at width, keeping at most limit lines; text cut
// short ends with an ellipsis.
func wrapLines(text string, width, limit int) []string {
	var lines []string
	line := ""
	for _, word := range strings.Fields(text) {
		if line != "" && len([]rune(line))+1+len([]rune(word)) > width {
			lines = append(lines, line)
			line = ""
		}
		if line != "" {
			line += " "
		}
		line += word
	}
	if line != "" {
		lines = append(lines, line)
	}
	if len(lines) <= limit {
		return lines
	}
	lines = lines[:limit]
	last := []rune(lines[limit-1])
	if len(last)+1 > width {
		last = last[:width-1]
	}
	lines[limit-1] = strings.TrimRight(string(last), " ,.;:") + "…"
	return lines
}
