package service

import (
	"context"
	"log"

	"github.com/cpave3/legato/internal/engine/store"
)

// What the Shipping page shows of a loop's progress (LEG-788): its passes,
// so a second approval or a step back to draft reads as progress, and the
// brief that waits for the operator, with its first things. The page words
// them; nothing here decides a state.

// ShippingPass is one pass of a loop as the page shows it: its head, its
// verdict and what it found. A pass discarded because a head moved is not
// listed: its number is pinned again.
type ShippingPass struct {
	Pass int `json:"pass"`
	// State is the pass's (reviewing, submitted, posting, posted, unable);
	// Verdict clean or changes once it submitted.
	State   string `json:"state"`
	Verdict string `json:"verdict,omitempty"`
	// Head is the commit the review's checkout was at (a stack's top),
	// Heads each pull request's head the pass pinned, by number.
	Head  string         `json:"head,omitempty"`
	Heads map[int]string `json:"heads,omitempty"`
	// Findings are those it found, Blocking how many of them block.
	Findings  int    `json:"findings,omitempty"`
	Blocking  int    `json:"blocking,omitempty"`
	StartedAt string `json:"started_at,omitempty"`
	EndedAt   string `json:"ended_at,omitempty"`
	// Digest is the review preset's digest the pass ran under ("" when not
	// recorded), PresetChanged how it differs from its baseline pass's (the
	// module versions that changed, when its manifest names them), and
	// Given that the pass has a manifest and prompt to open
	// (GET /api/review-loops/{loop}/passes/{n}; LEG-1076).
	Digest        string                      `json:"digest,omitempty"`
	PresetChanged *ReviewManifestPresetChange `json:"preset_changed,omitempty"`
	Given         bool                        `json:"given,omitempty"`
	// SizeTier is the change's size tier its manifest records (normal,
	// large, huge), "" when its preset has no size-tier section (LEG-1083).
	SizeTier string `json:"size_tier,omitempty"`
	// Repeated are the nits the pass left out as repeats of earlier
	// findings (repeat-nit, LEG-1101): kept, never posted, and not counted
	// in Findings.
	Repeated []ReviewRepeatedNitView `json:"repeated,omitempty"`
}

// ReviewRepeatedNitView is a repeated nit as the run page lists it: where
// it is, and the earlier finding it repeats, by ID, pass and title.
type ReviewRepeatedNitView struct {
	PR           int    `json:"pr"`
	Title        string `json:"title"`
	Path         string `json:"path,omitempty"`
	StartLine    int    `json:"start_line,omitempty"`
	Line         int    `json:"line,omitempty"`
	Repeats      string `json:"repeats"`
	RepeatsPass  int    `json:"repeats_pass,omitempty"`
	RepeatsTitle string `json:"repeats_title,omitempty"`
}

// ShippingBrief is a loop's newest brief while things of it wait for the
// operator: how many, the first of them, and where to work through it.
type ShippingBrief struct {
	ID      string              `json:"id"`
	Link    string              `json:"link"`
	Pending int                 `json:"pending"`
	Items   []ShippingBriefItem `json:"items"`
}

// ShippingBriefItem is one thing of a brief, in its own words.
type ShippingBriefItem struct {
	Kind     string `json:"kind"`
	Severity string `json:"severity,omitempty"`
	Title    string `json:"title"`
}

// shippingBriefItems is how many of a brief's things a row shows.
const shippingBriefItems = 3

// ShippingAuthorReeve is an author agent that asked the Reeve and has no
// answer yet.
const ShippingAuthorReeve = "reeve"

// shippingProgress is a loop's passes, and while it is active the brief
// that waits.
func shippingProgress(ctx context.Context, db *store.Store, loopID string, active bool) ([]ShippingPass, *ShippingBrief) {
	passes := shippingPasses(ctx, db, loopID)
	if !active {
		return passes, nil
	}
	return passes, shippingBrief(ctx, db, loopID)
}

// shippingPasses are a loop's passes, first first, with what each found.
func shippingPasses(ctx context.Context, db *store.Store, loopID string) []ShippingPass {
	passes, err := db.ListReviewLoopPasses(ctx, loopID)
	if err != nil || len(passes) == 0 {
		return nil
	}
	findings, _ := db.ListReviewLoopFindings(ctx, loopID)
	repeated := repeatedNitsByPass(ctx, db, loopID, findings)
	out := make([]ShippingPass, 0, len(passes))
	for _, p := range passes {
		if p.State == ReviewPassDiscarded {
			continue
		}
		row := ShippingPass{Pass: p.Pass, State: p.State, Verdict: p.Verdict, Head: p.HeadSHA, StartedAt: p.StartedAt, EndedAt: p.EndedAt,
			Repeated: repeated[p.Pass]}
		for _, pin := range p.Pins {
			if pin.HeadSHA == "" {
				continue
			}
			if row.Heads == nil {
				row.Heads = map[int]string{}
			}
			row.Heads[pin.Number] = pin.HeadSHA
		}
		for _, f := range findings {
			if f.Pass != p.Pass {
				continue
			}
			row.Findings++
			if f.Severity == SeverityBlocking {
				row.Blocking++
			}
		}
		out = append(out, row)
	}
	givenPasses(out, passes)
	return out
}

// repeatedNitsByPass are a loop's repeated nits by pass, each with the
// earlier finding it repeats, from the loop's findings.
func repeatedNitsByPass(ctx context.Context, db *store.Store, loopID string, findings []store.ReviewLoopFinding) map[int][]ReviewRepeatedNitView {
	nits, err := db.ListReviewLoopRepeatedNits(ctx, loopID)
	if err != nil {
		// The page still shows the loop; it lists no repeated nits until
		// the next read works.
		log.Printf("review loop %s: reading its repeated nits: %v", loopID, err)
		return nil
	}
	if len(nits) == 0 {
		return nil
	}
	byID := map[string]store.ReviewLoopFinding{}
	for _, f := range findings {
		byID[f.ID] = f
	}
	out := map[int][]ReviewRepeatedNitView{}
	for _, n := range nits {
		view := ReviewRepeatedNitView{PR: n.PR, Title: n.Title, Path: n.Path, StartLine: n.StartLine, Line: n.Line, Repeats: n.Repeats}
		if earlier, ok := byID[n.Repeats]; ok {
			view.RepeatsPass, view.RepeatsTitle = earlier.Pass, earlier.Title
		}
		out[n.Pass] = append(out[n.Pass], view)
	}
	return out
}

// shippingBrief is a loop's newest written brief while things of it wait,
// nil otherwise.
func shippingBrief(ctx context.Context, db *store.Store, loopID string) *ShippingBrief {
	brief, err := db.LatestWrittenReviewBrief(ctx, loopID)
	if err != nil || brief == nil || brief.State != BriefReady {
		return nil
	}
	items, err := db.ListReviewBriefItems(ctx, brief.ID)
	if err != nil {
		return nil
	}
	pending := briefPending(items)
	if pending == 0 {
		return nil
	}
	out := &ShippingBrief{ID: brief.ID, Link: "/review/brief/" + loopID, Pending: pending, Items: []ShippingBriefItem{}}
	for _, item := range items {
		if len(out.Items) == shippingBriefItems {
			break
		}
		if !briefItemPending(item) {
			continue
		}
		out.Items = append(out.Items, ShippingBriefItem{Kind: item.Kind, Severity: item.Severity, Title: item.Title})
	}
	return out
}
