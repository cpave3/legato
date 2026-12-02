package service

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	workflowengine "github.com/cpave3/legato/internal/engine/workflow"
)

// The EGM additions to refine (LEG-765): the spec template a new author
// drafts to, and the critic lenses. Both are adapted from Google's
// Elephant-Goldfish Model (Apache-2.0); refine_prompts/NOTICE.md says what
// was taken from where, and LICENSE-egm beside it is its licence.

//go:embed refine_prompts/*.md
var refinePrompts embed.FS

func refinePrompt(name string) string {
	raw, err := refinePrompts.ReadFile("refine_prompts/" + name)
	if err != nil {
		panic("refine prompt " + name + ": " + err.Error())
	}
	return strings.TrimSpace(string(raw))
}

// refineTemplateFile is the template's name in a new author's folder and in
// a refinement's.
const refineTemplateFile = "template.md"

// refineParaphraseFile is where the comprehension lens writes its
// paraphrase, in its folder.
const refineParaphraseFile = "paraphrase.md"

// The paraphrase's two headings, which the comprehension lens must write.
const (
	refineParaphraseProposes = "What this proposes"
	refineParaphraseExisting = "How the existing system works, per this document"
)

// refineTemplate is the template input's text: egm's (the default), none
// (""), or the file at an absolute path.
func refineTemplate(value string) (string, error) {
	switch value = strings.TrimSpace(value); {
	case value == "" || value == workflowengine.RefineTemplateEGM:
		return refinePrompt("template-egm.md") + "\n", nil
	case value == workflowengine.RefineTemplateNone:
		return "", nil
	case !filepath.IsAbs(value):
		return "", fmt.Errorf("with template must be egm, none or a template file's absolute path, not %q", value)
	}
	raw, err := os.ReadFile(value)
	if err != nil {
		return "", fmt.Errorf("with template: reading %s: %w", value, err)
	}
	if strings.TrimSpace(string(raw)) == "" {
		return "", fmt.Errorf("with template: %s is empty", value)
	}
	return string(raw), nil
}

var templateHeading = regexp.MustCompile(`(?m)^##\s+(.+?)\s*$`)

// templateSections are a template's section headings (its ## lines), in
// order.
func templateSections(template string) []string {
	var sections []string
	for _, match := range templateHeading.FindAllStringSubmatch(template, -1) {
		sections = append(sections, match[1])
	}
	return sections
}

// codeeval-ignore judgement/thin-wrapper: names the rule that decides the readiness lens's scope, which docs/ai/workflows.md cites
// templateSplits says whether a template ends in an Implementation section
// for the implementer, which the readiness lens judges and the others
// leave to it.
func templateSplits(template string) bool {
	return slices.ContainsFunc(templateSections(template), func(section string) bool {
		return strings.EqualFold(section, "Implementation")
	})
}

// refineLenses is the lenses input: a JSON list, or names separated by
// commas or spaces; questions alone when empty.
func refineLenses(value any) ([]string, error) {
	names, err := lensNames(value)
	if err != nil {
		return nil, err
	}
	var lenses []string
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if !slices.Contains(workflowengine.RefineLenses, name) {
			return nil, fmt.Errorf("with lenses: %q is not a lens; the lenses are %s", name, strings.Join(workflowengine.RefineLenses, ", "))
		}
		if slices.Contains(lenses, name) {
			return nil, fmt.Errorf("with lenses: %s is named twice", name)
		}
		lenses = append(lenses, name)
	}
	if len(lenses) == 0 {
		lenses = []string{workflowengine.RefineLensQuestions}
	}
	return lenses, nil
}

var errLensList = errors.New("with lenses must be a list of lens names")

// lensNames are the names the lenses input gives, unchecked.
func lensNames(value any) ([]string, error) {
	switch v := value.(type) {
	case nil:
		return nil, nil
	case []string:
		return v, nil
	case []any:
		names := make([]string, 0, len(v))
		for _, item := range v {
			name, ok := item.(string)
			if !ok {
				return nil, errLensList
			}
			names = append(names, name)
		}
		return names, nil
	case string:
		return lensNamesOfText(strings.TrimSpace(v))
	}
	return nil, errLensList
}

// lensNamesOfText reads lenses given as text: a JSON list, or names
// separated by commas or spaces.
func lensNamesOfText(text string) ([]string, error) {
	if !strings.HasPrefix(text, "[") {
		return strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ' ' || r == '\n' }), nil
	}
	var names []string
	if err := json.Unmarshal([]byte(text), &names); err != nil {
		return nil, errLensList
	}
	return names, nil
}

// lensSlug is a lens as a slot or folder names it.
func lensSlug(lens string) string { return strings.ReplaceAll(lens, "_", "-") }

// lensSlot is the slot a lens's critic runs in: the critic slot for the
// first lens, the critic slot and the lens for each other.
func (s *refineState) lensSlot(lens string) string {
	if len(s.Lenses) == 0 || lens == s.Lenses[0] {
		return s.CriticSlot
	}
	return s.CriticSlot + "-" + lensSlug(lens)
}

// criticSlots are the slots of every lens's critic.
func (s *refineState) criticSlots() []string {
	if len(s.Lenses) == 0 {
		return []string{s.CriticSlot}
	}
	slots := make([]string, 0, len(s.Lenses))
	for _, lens := range s.Lenses {
		slots = append(slots, s.lensSlot(lens))
	}
	return slots
}

// lensFolder is a critique attempt's folder for a lens's critic.
func (r *RefineSteps) lensFolder(state *refineState, attemptID, lens string) string {
	if len(state.Lenses) == 0 || lens == state.Lenses[0] {
		return r.scratch(attemptID)
	}
	return r.scratch(attemptID + "-" + lensSlug(lens))
}

// lensPrompt is what a lens looks for. The questions lens of an informed
// critic is the informed critic's own judgement.
func lensPrompt(lens string, goldfish bool) string {
	if lens == workflowengine.RefineLensQuestions && !goldfish {
		return "Judge whether the document is correct and complete against the brief and its context: what is wrong, missing or does not do what the brief asks."
	}
	return refinePrompt("lens-" + lensSlug(lens) + ".md")
}

// checkParaphrase is what is wrong with a comprehension critic's
// paraphrase, "" when nothing is.
func checkParaphrase(text string) string {
	if strings.TrimSpace(text) == "" {
		return "there is no " + refineParaphraseFile + " in your working folder: write your paraphrase there first"
	}
	for _, heading := range []string{refineParaphraseProposes, refineParaphraseExisting} {
		if !strings.Contains(text, heading) {
			return refineParaphraseFile + " has no heading \"" + heading + "\": write your paraphrase under both headings"
		}
	}
	return ""
}
