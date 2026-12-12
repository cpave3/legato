package service

import (
	"context"
	"errors"
	"log"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/store"
)

// The Shipping page's Refresh (LEG-714). Legato reads GitHub on its own
// clocks: the steward's watch every minute or five, the pull request waits
// every two minutes, PR tracking every ten, and a loop with no steward, once
// approved, not at all. So a merge could take minutes to reach the page, or
// never for a loop waiting at a gate. RefreshShipping reads GitHub now for
// every pull request the page lists as active, as the reviewer App, in one
// read per loop (ReviewWatchSession.Watch, the one read of LEG-725), keeps
// what it found where every surface reads it and on the loops' records,
// asks the loops and the waits to catch up, and has the work items it read
// worked out again.

// ShippingRefreshGap is the least time between two reads of GitHub for the
// page: a second press, or a second phone, within it gets the last read.
const ShippingRefreshGap = 10 * time.Second

// The codes of a refresh's errors.
const (
	// ShippingRefreshRateLimited is GitHub refusing the read for a rate
	// limit; RetryAt says until when.
	ShippingRefreshRateLimited = "rate_limited"
	// ShippingRefreshUnreachable is GitHub not answering, or answering
	// with a server error.
	ShippingRefreshUnreachable = "unreachable"
	// ShippingRefreshRefused is GitHub refusing the read otherwise: the
	// reviewer App not installed, or not allowed to read.
	ShippingRefreshRefused = "refused"
	// ShippingRefreshUnavailable is this Legato having no reviewer App to
	// read with.
	ShippingRefreshUnavailable = "unavailable"
)

// ShippingRefresh is the page's list after a refresh, with when GitHub was
// read and what refused the read.
type ShippingRefresh struct {
	ShippingView
	// RefreshedAt is when GitHub was last read for the page (RFC 3339).
	RefreshedAt string                 `json:"refreshed_at"`
	Errors      []ShippingRefreshError `json:"errors,omitempty"`
}

// ShippingRefreshError is one repository's read that failed.
type ShippingRefreshError struct {
	Repo    string `json:"repo,omitempty"`
	Code    string `json:"code"`
	Message string `json:"message"`
	// RetryAt is when a rate limit ends (RFC 3339).
	RetryAt string `json:"retry_at,omitempty"`
}

type shippingRefreshState struct {
	mu     sync.Mutex
	at     time.Time
	errors []ShippingRefreshError
}

// shippingPRWaits is the workflow service's check of the github.pr.wait
// steps, which reads GitHub for each.
type shippingPRWaits interface {
	CheckPRWaits(ctx context.Context) error
}

// RefreshShipping reads GitHub for the page's active loops, at most once in
// ShippingRefreshGap, and lists the loops as Shipping does.
func (c *ReviewRunCaller) RefreshShipping(ctx context.Context) (ShippingRefresh, error) {
	c.refresh.mu.Lock()
	now := c.engine.opts.Now()
	if c.refresh.at.IsZero() || now.Sub(c.refresh.at) >= ShippingRefreshGap {
		errs, err := c.readShippingPRs(ctx)
		if err != nil {
			c.refresh.mu.Unlock()
			return ShippingRefresh{}, err
		}
		c.refresh.at, c.refresh.errors = now, errs
	}
	at, errs := c.refresh.at, c.refresh.errors
	c.refresh.mu.Unlock()
	view, err := c.Shipping(ctx)
	if err != nil {
		return ShippingRefresh{}, err
	}
	return ShippingRefresh{ShippingView: view, RefreshedAt: at.UTC().Format(time.RFC3339), Errors: errs}, nil
}

// readShippingPRs reads every active loop's layers from GitHub and keeps
// them, then wakes what waits on them: the steward's watch of each loop
// read (due at once), the pull request waits, and the review engine's
// tick. A repository GitHub refused is not asked again in the same read.
func (c *ReviewRunCaller) readShippingPRs(ctx context.Context) ([]ShippingRefreshError, error) {
	view, err := c.Shipping(ctx)
	if err != nil {
		return nil, err
	}
	var active []ShippingLoop
	for _, loop := range view.Loops {
		if loop.active() && len(loop.Layers) > 0 {
			active = append(active, loop)
		}
	}
	if len(active) == 0 {
		return nil, nil
	}
	github, ok := c.opts.GitHub.(ReviewWatchGitHub)
	if !ok || github == nil {
		return []ShippingRefreshError{{Code: ShippingRefreshUnavailable, Message: "Legato has no reviewer App to read the pull requests with"}}, nil
	}
	db := c.engine.db
	refused := map[string]bool{}
	var errs []ShippingRefreshError
	var hosts []string
	var read []events.PRRef
	for _, loop := range active {
		if _, trial := TrialReviewRun(loop.Repo); refused[loop.Repo] || trial {
			continue // a pure trial's has nothing on GitHub to read
		}
		numbers := make([]int, 0, len(loop.Layers))
		for _, layer := range loop.Layers {
			numbers = append(numbers, layer.Number)
		}
		at := c.engine.opts.Now()
		session := github.WatchSession(loop.Repo)
		layers, err := session.Watch(ctx, numbers)
		session.Close()
		if err != nil {
			refused[loop.Repo] = true
			errs = append(errs, c.shippingRefreshError(loop, err))
			continue
		}
		recordPRStatuses(ctx, db, nil, loop.Repo, at, layers)
		read = append(read, prRefs(loop.Repo, numbers...)...)
		if loop.Open {
			// The check items the heads read now settle close at once.
			if err := c.engine.settleWatchedChecks(ctx, loop.LoopID, layers); err != nil {
				return nil, err
			}
		}
		statuses := make([]store.ReviewLoopPRStatus, 0, len(layers))
		for _, layer := range layers {
			statuses = append(statuses, store.ReviewLoopPRStatus{Number: layer.Number, State: layer.State, Draft: layer.Draft, Mergeable: layerMergeability(layer)})
		}
		if err := db.RefreshReviewLoopPRs(ctx, loop.LoopID, statuses); err != nil {
			return nil, err
		}
		// The steward reads the loop on the engine's next tick, whatever
		// its cadence.
		c.engine.watchSchedule.Forget(loop.LoopID)
		if rec, err := db.GetReviewLoop(ctx, loop.LoopID); err == nil && rec != nil && rec.HostTask != "" {
			hosts = append(hosts, rec.HostTask)
		}
	}
	c.catchUp(ctx, hosts, read)
	c.workOutRead(ctx, active, read)
	return errs, nil
}

// catchUp wakes what waits on the pull requests just read: the pull request
// waits (a caller waiting for the merge ends at once), the steward's
// watches (EventPRStatusUpdated brings them forward), and the review
// engine, which a run's change ticks.
func (c *ReviewRunCaller) catchUp(ctx context.Context, hosts []string, read []events.PRRef) {
	if waits, ok := c.workflows.(shippingPRWaits); ok {
		if err := waits.CheckPRWaits(ctx); err != nil {
			log.Printf("shipping: checking the pull request waits: %v", err)
		}
	}
	publishPRStatuses(c.engine.opts.Bus, c.engine.opts.Now(), read)
	for _, host := range hosts {
		c.Changed(host)
	}
}

// workOutRead has the items the read was of worked out again: the loops', and
// those of their pull requests.
func (c *ReviewRunCaller) workOutRead(ctx context.Context, loops []ShippingLoop, read []events.PRRef) {
	work, ok := c.workReader().(interface {
		WorkOutRead(ctx context.Context, cards, prs []string) error
	})
	if !ok || len(read) == 0 {
		return
	}
	prs := map[string]bool{}
	for _, pr := range read {
		prs[WorkPRID(pr.Repo, pr.Number)] = true
	}
	var cards []string
	for _, loop := range loops {
		if loop.Task != nil && slices.ContainsFunc(loop.Layers, func(l ShippingLayer) bool { return prs[WorkPRID(loop.Repo, l.Number)] }) {
			cards = append(cards, loop.Task.ID)
		}
	}
	if err := work.WorkOutRead(ctx, cards, slices.Sorted(maps.Keys(prs))); err != nil {
		log.Printf("shipping: working out the items that were read: %v", err)
	}
}

// shippingRefreshError is a loop's failed read, as the page says it. A
// rate limit also holds the steward's watches of the loop until it ends.
func (c *ReviewRunCaller) shippingRefreshError(loop ShippingLoop, err error) ShippingRefreshError {
	out := ShippingRefreshError{Repo: loop.Repo, Code: ShippingRefreshUnreachable, Message: err.Error()}
	var limit *GitHubRateLimit
	var refused *GitHubError
	switch {
	case errors.As(err, &limit):
		out.Code = ShippingRefreshRateLimited
		if !limit.RetryAt.IsZero() {
			out.RetryAt = limit.RetryAt.UTC().Format(time.RFC3339)
			c.engine.watchSchedule.Limited(loop.LoopID, limit.RetryAt)
		}
	case errors.As(err, &refused) && refused.Status >= 400 && refused.Status < 500:
		out.Code = ShippingRefreshRefused
	}
	return out
}
