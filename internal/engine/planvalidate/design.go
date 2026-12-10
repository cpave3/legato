package planvalidate

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	gast "github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

// Design is the kind of a fenced `design` block: an embed of one of the
// task's designs (LEG-1051), never sent to the Node validator.
const Design Kind = "design"

// The names a design and its frames may have, as the design service checks
// them (service.designNamePattern, designFrameIDPattern).
var (
	designNameRE    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	designFrameIDRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
)

// DesignEmbed is a fenced `design` block of a plan: the name of a design of
// the plan's task and, when it names any, the IDs of the frames to show.
// No frames means every frame of the design.
//
//	```design
//	name: sidebar
//	frames: [collapsed, expanded]
//	```
type DesignEmbed struct {
	// Index counts the design blocks of the document from 1; Line is the
	// one-based line of the block's opening fence.
	Index int `json:"index"`
	Line  int `json:"line"`
	// EndLine is the line of its closing fence.
	EndLine int      `json:"end_line"`
	Name    string   `json:"name"`
	Frames  []string `json:"frames,omitempty"`
}

// DesignEmbeds lists the design blocks of a Markdown document in order, and
// what is wrong with any that cannot be read, at its line of the document.
func DesignEmbeds(source []byte) ([]DesignEmbed, []Diagnostic) {
	document := goldmark.DefaultParser().Parse(text.NewReader(source))
	var embeds []DesignEmbed
	var diagnostics []Diagnostic
	index := 0
	_ = gast.Walk(document, func(node gast.Node, entering bool) (gast.WalkStatus, error) {
		if !entering {
			return gast.WalkContinue, nil
		}
		fence, ok := node.(*gast.FencedCodeBlock)
		if !ok || !strings.EqualFold(string(fence.Language(source)), string(Design)) {
			return gast.WalkContinue, nil
		}
		index++
		openingLine := lineAtOffset(source, fence.Info.Segment.Start)
		closingLine := closingFenceLine(source, openingLine)
		if closingLine == 0 {
			diagnostics = append(diagnostics, Diagnostic{Kind: Design, Index: index, Line: openingLine, Message: "unclosed design fence"})
			return gast.WalkContinue, nil
		}
		embed, problems := ParseDesignEmbed(string(fence.Lines().Value(source)))
		for _, problem := range problems {
			if problem.Line > 0 {
				problem.Line += openingLine
			} else {
				problem.Line = openingLine
			}
			problem.Kind, problem.Index = Design, index
			diagnostics = append(diagnostics, problem)
		}
		if len(problems) == 0 {
			embed.Index, embed.Line, embed.EndLine = index, openingLine, closingLine
			embeds = append(embeds, embed)
		}
		return gast.WalkContinue, nil
	})
	return embeds, diagnostics
}

// ParseDesignEmbed reads the text inside one design block: lines of
// `key: value`, blank lines and `#` comments. `name` is required; `frames`
// is a list, `[a, b]` or `a, b`. A problem's Line counts the block's lines
// from 1, 0 for the block as a whole.
func ParseDesignEmbed(body string) (DesignEmbed, []Diagnostic) {
	var embed DesignEmbed
	var problems []Diagnostic
	seen := map[string]bool{}
	for i, raw := range strings.Split(strings.TrimRight(body, "\n"), "\n") {
		if problem := embed.readLine(strings.TrimSpace(raw), seen); problem != "" {
			problems = append(problems, Diagnostic{Line: i + 1, Message: problem})
		}
	}
	if embed.Name == "" && len(problems) == 0 {
		problems = append(problems, Diagnostic{Message: "a design block needs name: the design's name"})
	}
	return embed, problems
}

// readLine reads one line of a design block into the embed, and says what
// is wrong with it, "" when nothing is.
func (embed *DesignEmbed) readLine(line string, seen map[string]bool) string {
	if line == "" || strings.HasPrefix(line, "#") {
		return ""
	}
	key, value, ok := strings.Cut(line, ":")
	key, value = strings.TrimSpace(key), strings.TrimSpace(value)
	switch {
	case !ok || key == "":
		return "write each line as key: value, such as name: sidebar"
	case seen[key]:
		return key + " is given twice"
	}
	seen[key] = true
	switch key {
	case "name":
		if !designNameRE.MatchString(value) {
			return fmt.Sprintf("%q is not a design name: the name `legato design submit` gave it", value)
		}
		embed.Name = value
	case "frames":
		frames, problem := designFrameList(value)
		embed.Frames = frames
		return problem
	default:
		return fmt.Sprintf("unknown field %q: a design block has name and frames", key)
	}
	return ""
}

// designFrameList reads `[a, b]` or `a, b` as frame IDs.
func designFrameList(value string) ([]string, string) {
	if strings.HasPrefix(value, "[") {
		if !strings.HasSuffix(value, "]") {
			return nil, "frames opens with [ and does not end with ]"
		}
		value = strings.TrimSuffix(strings.TrimPrefix(value, "["), "]")
	}
	if strings.TrimSpace(value) == "" {
		return nil, "frames names no frame: leave it out to show every frame"
	}
	var frames []string
	for _, part := range strings.Split(value, ",") {
		id := strings.Trim(strings.TrimSpace(part), `"'`)
		if id == "" {
			return nil, "frames has an empty frame between its commas"
		}
		if !designFrameIDRE.MatchString(id) {
			return nil, fmt.Sprintf("%q is not a frame ID: name a frame by the id design.json gives it", id)
		}
		frames = append(frames, id)
	}
	return frames, ""
}
