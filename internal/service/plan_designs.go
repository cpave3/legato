package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/engine/planvalidate"
	"github.com/cpave3/legato/internal/engine/store"
)

// Plans embed designs (LEG-1051): a fenced `design` block names a design of
// the plan's task and, optionally, frames of it. Submitting a revision
// checks the design and frames are there and pins the revision each design
// has then, so reading that plan revision later shows the design as it was.

// planDesignPin is one design a plan revision embeds, as plan_revisions
// keeps it: the design and the revision it had at submit.
type planDesignPin struct {
	Name     string `json:"name"`
	DesignID string `json:"design_id"`
	Revision int    `json:"revision"`
}

// PlanDesign is a design a plan revision embeds, as the plan page draws it:
// the revision pinned at submit, every frame of that revision (a block
// shows those it names), and the design's latest revision, so the page can
// say when there is a newer one. Missing is a design withdrawn since: the
// page names it and draws no frame.
type PlanDesign struct {
	Name           string        `json:"name"`
	DesignID       string        `json:"design_id,omitempty"`
	Title          string        `json:"title,omitempty"`
	Status         string        `json:"status,omitempty"`
	Revision       int           `json:"revision,omitempty"`
	LatestRevision int           `json:"latest_revision,omitempty"`
	Frames         []DesignFrame `json:"frames,omitempty"`
	Missing        bool          `json:"missing,omitempty"`
}

// PlanDesignProblems checks the design blocks of a plan's Markdown against
// the task's designs as they are now: each block can be read, its design is
// the task's and the frames it names are in the design's latest revision.
// It is what `legato plan validate` asks; submitting checks the same.
func PlanDesignProblems(ctx context.Context, s *store.Store, taskID string, markdown []byte) ([]planvalidate.Diagnostic, error) {
	_, problems, err := pinPlanDesigns(ctx, s, taskID, markdown)
	return problems, err
}

// pinPlanDesigns reads a plan's design blocks and pins each design they
// name to its latest revision, or says what is wrong with each block. An
// error is the store's.
func pinPlanDesigns(ctx context.Context, s *store.Store, taskID string, markdown []byte) ([]planDesignPin, []planvalidate.Diagnostic, error) {
	embeds, problems := planvalidate.DesignEmbeds(markdown)
	var pins []planDesignPin
	for _, embed := range embeds {
		problem := func(format string, args ...any) {
			problems = append(problems, planvalidate.Diagnostic{Kind: planvalidate.Design, Index: embed.Index, Line: embed.Line, Message: fmt.Sprintf(format, args...)})
		}
		design, err := s.GetDesignByTaskName(ctx, taskID, embed.Name)
		if errors.Is(err, store.ErrNotFound) {
			problem("the task has no design named %q: submit it first with legato design submit, then embed it", embed.Name)
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		revision, err := s.GetDesignRevision(ctx, design.ID, design.LatestRevision)
		if err != nil {
			return nil, nil, err
		}
		manifest, err := decodeDesignManifest(revision.ManifestJSON)
		if err != nil {
			return nil, nil, err
		}
		ids := make([]string, 0, len(manifest.Frames))
		for _, frame := range manifest.Frames {
			ids = append(ids, frame.ID)
		}
		for _, frame := range embed.Frames {
			if !slices.Contains(ids, frame) {
				problem("design %q revision %d has no frame %q (its frames: %s)", embed.Name, revision.Revision, frame, strings.Join(ids, ", "))
			}
		}
		if !slices.ContainsFunc(pins, func(pin planDesignPin) bool { return pin.Name == embed.Name }) {
			pins = append(pins, planDesignPin{Name: embed.Name, DesignID: design.ID, Revision: revision.Revision})
		}
	}
	// In the order of the document, a block that cannot be read among the
	// others.
	slices.SortStableFunc(problems, func(a, b planvalidate.Diagnostic) int { return a.Line - b.Line })
	return pins, problems, nil
}

// draftDesignPins pins the designs a draft embeds, or refuses it with each
// problem at its line.
func (p *PlanService) draftDesignPins(ctx context.Context, draft planDraft) ([]planDesignPin, error) {
	pins, problems, err := pinPlanDesigns(ctx, p.store, draft.taskID, []byte(draft.markdown))
	if err != nil || len(problems) == 0 {
		return pins, err
	}
	messages := make([]string, 0, len(problems))
	for _, problem := range problems {
		messages = append(messages, planvalidate.FormatDiagnostic(draft.label, problem))
	}
	return nil, fmt.Errorf("validate %s:\n%s", draft.label, strings.Join(messages, "\n"))
}

// encodePlanDesignPins is the designs column of a revision: empty for none.
func encodePlanDesignPins(pins []planDesignPin) string {
	if len(pins) == 0 {
		return ""
	}
	raw, _ := json.Marshal(pins)
	return string(raw)
}

// planDesigns reads the designs a revision pinned, each at its pinned
// revision.
func (p *PlanService) planDesigns(ctx context.Context, revision store.PlanRevision) ([]PlanDesign, error) {
	if revision.Designs == "" {
		return nil, nil
	}
	var pins []planDesignPin
	if err := json.Unmarshal([]byte(revision.Designs), &pins); err != nil {
		// The column is only ever written by encodePlanDesignPins: a value
		// it cannot read shows the plan without its designs, never fails it.
		log.Printf("plans: reading the designs of plan revision %s: %v", revision.ID, err)
		return nil, nil
	}
	designs := make([]PlanDesign, 0, len(pins))
	for _, pin := range pins {
		shown := PlanDesign{Name: pin.Name, DesignID: pin.DesignID, Revision: pin.Revision}
		design, err := p.store.GetDesign(ctx, pin.DesignID)
		if errors.Is(err, store.ErrNotFound) {
			shown.Missing = true
			designs = append(designs, shown)
			continue
		}
		if err != nil {
			return nil, err
		}
		shown.Title, shown.Status, shown.LatestRevision = design.Title, design.Status, design.LatestRevision
		pinned, err := p.store.GetDesignRevision(ctx, pin.DesignID, pin.Revision)
		if errors.Is(err, store.ErrNotFound) {
			shown.Missing = true
			designs = append(designs, shown)
			continue
		}
		if err != nil {
			return nil, err
		}
		manifest, err := decodeDesignManifest(pinned.ManifestJSON)
		if err != nil {
			return nil, err
		}
		shown.Frames = designFrames(pinned.ID, manifest)
		designs = append(designs, shown)
	}
	return designs, nil
}

// PlanMarkdownForTerminal is a plan's Markdown with each design block
// replaced by a line naming the design, the revision the plan pinned and
// the frames it shows, with where to see it: the TUI has no canvas. webURL
// is the web UI's address, empty when unknown.
func PlanMarkdownForTerminal(markdown string, designs []PlanDesign, webURL string) string {
	embeds, _ := planvalidate.DesignEmbeds([]byte(markdown))
	if len(embeds) == 0 {
		return markdown
	}
	lines := strings.Split(markdown, "\n")
	for i := len(embeds) - 1; i >= 0; i-- {
		embed := embeds[i]
		if embed.Line < 1 || embed.EndLine > len(lines) || embed.EndLine < embed.Line {
			continue
		}
		var design *PlanDesign
		for j := range designs {
			if designs[j].Name == embed.Name {
				design = &designs[j]
				break
			}
		}
		replaced := append([]string{planDesignLine(embed, design, webURL)}, lines[embed.EndLine:]...)
		lines = append(lines[:embed.Line-1], replaced...)
	}
	return strings.Join(lines, "\n")
}

func planDesignLine(embed planvalidate.DesignEmbed, design *PlanDesign, webURL string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "> Design **%s**", embed.Name)
	if design == nil {
		b.WriteString(": not pinned to this plan revision")
		return b.String()
	}
	if design.Title != "" && design.Title != embed.Name {
		fmt.Fprintf(&b, " (%s)", design.Title)
	}
	fmt.Fprintf(&b, ", revision %d", design.Revision)
	if design.Missing {
		b.WriteString(": withdrawn since, so its frames no longer show")
		return b.String()
	}
	if design.LatestRevision > design.Revision {
		fmt.Fprintf(&b, " (revision %d is newer)", design.LatestRevision)
	}
	if len(embed.Frames) > 0 {
		fmt.Fprintf(&b, ", frames %s", strings.Join(embed.Frames, ", "))
	} else {
		b.WriteString(", every frame")
	}
	if webURL == "" {
		b.WriteString(": open it on the web UI's Designs page")
	} else {
		fmt.Fprintf(&b, ": %s/designs/%s?revision=%d", strings.TrimRight(webURL, "/"), url.PathEscape(design.DesignID), design.Revision)
	}
	return b.String()
}
