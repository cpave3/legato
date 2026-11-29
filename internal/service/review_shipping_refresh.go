package service

import (
	"context"
	"errors"
	"log"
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
// read per loop (ReviewWatchSession.Watch, the steward's own query), keeps
// what it found on the loops' records, and asks the loops and the waits to
// catch up.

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
	// live is each loop's last read, by loop ID, under liveMu (Shipping
	// reads it while mu is held).
	liveMu sync.Mutex
	live   map[string]shippingLive
}

// shippingLive is what Refresh last read of a loop's open layers: each
// one's head, and its counted checks as the steward counts them
// (countedWatchChecks), failing and failing on the base too by number.
type shippingLive struct {
	heads   map[int]string
	failing map[int][]string
	onBase  map[int][]string
	pending bool
}

// liveFromWatch is a loop's live facts from one read of its layers.
func liveFromWatch(layers []PRWatch, configured []string) shippingLive {
	live := shippingLive{heads: map[int]string{}, failing: map[int][]string{}, onBase: map[int][]string{}}
	for _, layer := range layers {
		if layer.State != "open" {
			continue
		}
		live.heads[layer.Number] = layer.HeadSHA
		for _, check := range countedWatchChecks(layer, configured) {
			switch check.State {
			case CheckFailing:
				live.failing[layer.Number] = append(live.failing[layer.Number], check.Name)
			case CheckFailingOnBase:
				live.onBase[layer.Number] = append(live.onBase[layer.Number], check.Name)
			case CheckPending:
				live.pending = true
			}
		}
	}
	if len(live.failing) == 0 {
		live.failing = nil
	}
	return live
}

// liveFacts is a loop's last read by Refresh, false before one.
func (c *ReviewRunCaller) liveFacts(loopID string) (shippingLive, bool) {
	c.refresh.liveMu.Lock()
	defer c.refresh.liveMu.Unlock()
	live, ok := c.refresh.live[loopID]
	return live, ok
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
		if (loop.Open || loop.Phase == ShippingWaitingForMerge) && len(loop.Layers) > 0 {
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
	configured := c.engine.config().RequiredChecks
	// Only the loops listed now are kept; one whose read failed keeps its
	// last.
	c.refresh.liveMu.Lock()
	previous := c.refresh.live
	c.refresh.liveMu.Unlock()
	live := map[string]shippingLive{}
	defer func() {
		c.refresh.liveMu.Lock()
		c.refresh.live = live
		c.refresh.liveMu.Unlock()
	}()
	refused := map[string]bool{}
	var errs []ShippingRefreshError
	var hosts []string
	for _, loop := range active {
		if refused[loop.Repo] {
			if last, ok := previous[loop.LoopID]; ok {
				live[loop.LoopID] = last
			}
			continue
		}
		numbers := make([]int, 0, len(loop.Layers))
		for _, layer := range loop.Layers {
			numbers = append(numbers, layer.Number)
		}
		session := github.WatchSession(loop.Repo)
		layers, err := session.Watch(ctx, numbers)
		session.Close()
		if err != nil {
			refused[loop.Repo] = true
			errs = append(errs, c.shippingRefreshError(loop, err))
			if last, ok := previous[loop.LoopID]; ok {
				live[loop.LoopID] = last
			}
			continue
		}
		live[loop.LoopID] = liveFromWatch(layers, configured)
		if loop.Open {
			// An open loop's CI state is its check items: those the
			// heads read now settle close at once.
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
	c.catchUp(ctx, hosts)
	return errs, nil
}

// catchUp wakes what waits on the pull requests just read: the pull request
// waits (a caller waiting for the merge ends at once), the steward's
// watches (EventPRStatusUpdated brings them forward), and the review
// engine, which a run's change ticks.
func (c *ReviewRunCaller) catchUp(ctx context.Context, hosts []string) {
	if waits, ok := c.workflows.(shippingPRWaits); ok {
		if err := waits.CheckPRWaits(ctx); err != nil {
			log.Printf("shipping: checking the pull request waits: %v", err)
		}
	}
	if bus := c.engine.opts.Bus; bus != nil {
		bus.Publish(events.Event{Type: events.EventPRStatusUpdated, At: c.engine.opts.Now()})
	}
	for _, host := range hosts {
		c.Changed(host)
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
