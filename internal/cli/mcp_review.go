package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/cpave3/legato/internal/engine/mcpserver"
	"github.com/cpave3/legato/internal/service"
)

// MCPReviews takes a reviewer's result for its card's review pass
// (ReviewPassService).
type MCPReviews interface {
	Submit(ctx context.Context, taskID, executionID string, sub service.ReviewSubmission) (service.ReviewSubmitResult, error)
	// SubmitBrief takes a briefer's review brief.
	SubmitBrief(ctx context.Context, taskID, executionID string, sub service.BriefSubmission) (service.BriefSubmitResult, error)
}

type reviewPlaceInput struct {
	Path      string `json:"path" jsonschema:"the file, relative to the repository's root"`
	Line      int    `json:"line" jsonschema:"the line; for a range, its last line"`
	StartLine int    `json:"start_line,omitempty" jsonschema:"the first line of a range"`
	Side      string `json:"side,omitempty" jsonschema:"RIGHT (the default) for a line of the pull request's head, LEFT for a deleted line"`
}

type reviewFindingInput struct {
	PR       int               `json:"pr" jsonschema:"the pull request's number"`
	Severity string            `json:"severity" jsonschema:"blocking (must be fixed before merging, by the brief's bar) or nit (optional)"`
	Title    string            `json:"title" jsonschema:"one line"`
	Body     string            `json:"body" jsonschema:"the finding, as Markdown"`
	Place    *reviewPlaceInput `json:"place,omitempty" jsonschema:"where it is, when it is about particular lines"`
	// FailureScenario is required on a blocking finding.
	FailureScenario string `json:"failure_scenario,omitempty" jsonschema:"required when blocking: what happens, and what goes wrong (who or what triggers it, and the result)"`
	Critical        string `json:"critical,omitempty" jsonschema:"on a later pass only, for a new blocking finding not on lines that changed since the last posted pass and are in the pull request's own diff: why it cannot wait"`
}

type reviewRulingInput struct {
	Finding string `json:"finding" jsonschema:"the ID of an earlier blocking finding, as the brief lists it (f-…)"`
	Status  string `json:"status" jsonschema:"resolved (fixed, or you accept the author's answer) or open"`
	Reason  string `json:"reason,omitempty" jsonschema:"why: how it was fixed or why you accept the answer, or why it is still open; required"`
}

type submitReviewInput struct {
	Summary  string               `json:"summary,omitempty" jsonschema:"your overview of the pass, as Markdown"`
	Findings []reviewFindingInput `json:"findings,omitempty" jsonschema:"every problem found, each on one pull request"`
	Rulings  []reviewRulingInput  `json:"rulings,omitempty" jsonschema:"a ruling on every earlier blocking finding the brief lists"`
	Unable   string               `json:"unable,omitempty" jsonschema:"instead of all the rest: why you cannot review"`
}

func (m *mcpTools) submitReview() mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Definition{
		Name:  "submit_review",
		Title: "Submit the review",
		Description: "Hands your review pass to Legato, which posts it to GitHub; you never post yourself. " +
			"Give a summary and findings: each with the pull request's number, severity blocking or nit, a one-line title, a body, a failure_scenario when blocking, " +
			"and a place (path and line at the pinned head, optional start_line, side RIGHT or LEFT) when it is about particular lines. " +
			"On a later pass, give a ruling on every earlier blocking finding the brief lists: resolved or open, each with a reason. " +
			"The verdict follows from them: any blocking finding or open ruling means changes, otherwise clean. " +
			"If you cannot review, give only unable and the reason. If Legato lists problems, fix them and call it again.",
	}, func(ctx context.Context, in submitReviewInput) (mcpserver.Result, error) {
		session, err := m.session(ctx)
		if err != nil {
			return mcpserver.Result{}, err
		}
		if !service.IsReviewerSlot(session.Slot) && !service.IsShadowReviewerSlot(session.Slot) {
			return mcpserver.Result{}, fmt.Errorf("only a review pass's reviewer submits a review")
		}
		sub := service.ReviewSubmission{Summary: in.Summary, Unable: in.Unable}
		for _, f := range in.Findings {
			finding := service.SubmittedFinding{PR: f.PR, Severity: f.Severity, Title: f.Title, Body: f.Body, FailureScenario: f.FailureScenario, Critical: f.Critical}
			if f.Place != nil {
				finding.Place = &service.ReviewPlace{Path: f.Place.Path, Line: f.Place.Line, StartLine: f.Place.StartLine, Side: strings.ToUpper(f.Place.Side)}
			}
			sub.Findings = append(sub.Findings, finding)
		}
		for _, r := range in.Rulings {
			sub.Rulings = append(sub.Rulings, service.SubmittedRuling{Finding: r.Finding, Status: r.Status, Reason: r.Reason})
		}
		result, err := m.opts.Reviews.Submit(ctx, m.opts.TaskID, session.ExecutionID, sub)
		if err != nil {
			return mcpserver.Result{}, err
		}
		return mcpserver.Result{Text: result.Message, Data: result}, nil
	})
}

// reviewerSession says whether the server's session is a reviewer's: only
// it is offered submit_review.
func (m *mcpTools) reviewerSession() bool {
	if m.opts.Reviews == nil || m.opts.Store == nil {
		return false
	}
	session, err := m.session(context.Background())
	return err == nil && service.IsReviewerSlot(session.Slot)
}

// shadowReviewerSession says whether a shadow session is a shadow pass's
// reviewer's (LEG-1092): only it, of the shadows, is offered submit_review.
func (m *mcpTools) shadowReviewerSession() bool {
	if m.opts.Reviews == nil || m.opts.Store == nil {
		return false
	}
	session, err := m.session(context.Background())
	return err == nil && service.IsShadowReviewerSlot(session.Slot)
}

type briefSourceInput struct {
	Type string `json:"type" jsonschema:"finding, triage, plan, path_rule, test, diff or requirements"`
	Ref  string `json:"ref,omitempty" jsonschema:"the finding's ID, the open question, the plan line, the path rule's label, the test file or the changed file"`
	Text string `json:"text,omitempty" jsonschema:"the source's own words, when they help"`
}

type briefAnchorInput struct {
	PR        int    `json:"pr" jsonschema:"the pull request's number"`
	Path      string `json:"path" jsonschema:"the file, relative to the repository's root"`
	StartLine int    `json:"start_line" jsonschema:"the first line"`
	EndLine   int    `json:"end_line,omitempty" jsonschema:"the last line; start_line when left out"`
	Side      string `json:"side,omitempty" jsonschema:"RIGHT (the default) for lines of the approved head, LEFT for deleted lines of the base"`
}

type briefItemInput struct {
	Kind     string `json:"kind" jsonschema:"decision, irreversible, unverified, deviation, disputed or follow_up"`
	Severity string `json:"severity" jsonschema:"high, medium or low"`
	Title    string `json:"title" jsonschema:"one line"`
	WhyHuman string `json:"why_human" jsonschema:"why an agent could not or should not settle it; not what changed"`
	// Recommendation is optional: an item written without one is valid.
	Recommendation string             `json:"recommendation,omitempty" jsonschema:"what you recommend the operator do, in one or two sentences of plain text"`
	Check          string             `json:"check" jsonschema:"how the operator verifies it in under two minutes"`
	Source         briefSourceInput   `json:"source" jsonschema:"what it came from"`
	Anchors        []briefAnchorInput `json:"anchors,omitempty" jsonschema:"the lines it is about, at the approved heads"`
}

type submitBriefInput struct {
	Items   []briefItemInput `json:"items,omitempty" jsonschema:"what needs the operator, most important first, at most 7"`
	Nothing string           `json:"nothing,omitempty" jsonschema:"instead of items: why nothing needs the operator"`
}

func (m *mcpTools) submitBrief() mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Definition{
		Name:  "submit_brief",
		Title: "Submit the review brief",
		Description: "Hands your review brief to Legato: at most 7 items that need the operator, each with a kind, a severity, a one-line title, " +
			"why_human (why an agent could not or should not settle it; what changed is not a reason), a recommendation when you have one (what the operator should do, in one or two sentences), a check that takes under two minutes, " +
			"its source and anchors at the approved heads. An item is about the change: CI and check state, mergeability, required reviews and merge order are never items. When nothing needs the operator, give only nothing and why. " +
			"If Legato lists problems, fix them and call it again.",
	}, func(ctx context.Context, in submitBriefInput) (mcpserver.Result, error) {
		session, err := m.session(ctx)
		if err != nil {
			return mcpserver.Result{}, err
		}
		if session.Slot != service.SlotBriefer {
			return mcpserver.Result{}, fmt.Errorf("only a review brief's briefer submits a brief")
		}
		sub := service.BriefSubmission{Nothing: in.Nothing}
		for _, item := range in.Items {
			submitted := service.SubmittedBriefItem{Kind: item.Kind, Severity: item.Severity, Title: item.Title, WhyHuman: item.WhyHuman, Recommendation: item.Recommendation,
				Check: item.Check, Source: service.BriefSource{Type: item.Source.Type, Ref: item.Source.Ref, Text: item.Source.Text}}
			for _, a := range item.Anchors {
				submitted.Anchors = append(submitted.Anchors, service.SubmittedBriefAnchor{PR: a.PR, Path: a.Path, StartLine: a.StartLine, EndLine: a.EndLine, Side: strings.ToUpper(a.Side)})
			}
			sub.Items = append(sub.Items, submitted)
		}
		result, err := m.opts.Reviews.SubmitBrief(ctx, m.opts.TaskID, session.ExecutionID, sub)
		if err != nil {
			return mcpserver.Result{}, err
		}
		return mcpserver.Result{Text: result.Message, Data: result}, nil
	})
}

// brieferSession says whether the server's session is a briefer's: only it
// is offered submit_brief.
func (m *mcpTools) brieferSession() bool {
	if m.opts.Reviews == nil || m.opts.Store == nil {
		return false
	}
	session, err := m.session(context.Background())
	return err == nil && session.Slot == service.SlotBriefer
}
