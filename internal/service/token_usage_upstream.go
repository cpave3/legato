package service

import (
	"cmp"
	"context"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/manticore"
	"github.com/cpave3/legato/internal/engine/store"
)

// UsageUpstreams says which upstream served the requests of a span of time
// (manticore.Client).
type UsageUpstreams interface {
	Requests(ctx context.Context, from, to time.Time) ([]manticore.Request, error)
}

const (
	// usageManticoreModel begins Chimera's name of a model it reaches through
	// Manticore.
	usageManticoreModel = "manticore/"
	// upstreamGap is the least time between two reads of Manticore, and
	// upstreamKept how far back it is asked about at most.
	upstreamGap  = time.Minute
	upstreamKept = 24 * time.Hour
	// upstreamNear is how far apart Chimera's and Manticore's times of one
	// request may be, and upstreamWait how long Manticore, while it answers,
	// is asked again about one it does not know.
	upstreamNear = 10 * time.Minute
	upstreamWait = 15 * time.Minute
)

// attribute asks Manticore which upstream served the requests that went
// through it: their model is an alias of Manticore's, which says nothing of
// the subscription. One Manticore does not know stays unknown.
func (c *TokenUsageCapture) attribute(ctx context.Context) error {
	now := c.opts.Now()
	if c.opts.Upstreams == nil || now.Sub(c.askedUpstreams) < upstreamGap {
		return nil
	}
	// What came since shortly before it last answered: an outage hides none.
	since := now.Add(-upstreamKept)
	if answered := c.answeredUpstreams.Add(-upstreamWait); answered.After(since) {
		since = answered
	}
	pending, err := c.opts.Store.ListUnattributedUsage(ctx, usageManticoreModel, since)
	if err != nil || len(pending) == 0 {
		return err
	}
	first, last := time.UnixMilli(pending[0].AtMS), time.UnixMilli(pending[len(pending)-1].AtMS)
	c.askedUpstreams = now
	served, err := c.opts.Upstreams.Requests(ctx, first.Add(-upstreamNear), last.Add(upstreamNear))
	if err != nil {
		if !c.upstreamsFailed {
			log.Printf("token usage: asking Manticore which upstream served requests: %v", err)
		}
		c.upstreamsFailed = true
		return nil
	}
	c.upstreamsFailed, c.answeredUpstreams = false, now
	byModel := map[string][]manticore.Request{}
	for _, r := range served {
		byModel[r.Model] = append(byModel[r.Model], r)
	}
	found := map[int64]string{}
	for _, p := range pending {
		if subscription := servedBy(p, byModel[strings.TrimPrefix(p.Model, usageManticoreModel)]); subscription != "" {
			found[p.ID] = subscription
		}
	}
	return c.opts.Store.SetUsageSubscriptions(ctx, found)
}

// servedBy is the subscription of the request of Manticore's that is nearest
// in tokens, then in time; "" with none near in time.
func servedBy(p store.UnattributedUsage, served []manticore.Request) string {
	at := time.UnixMilli(p.AtMS)
	near := slices.DeleteFunc(slices.Clone(served), func(r manticore.Request) bool { return r.At.Sub(at).Abs() > upstreamNear })
	if len(near) == 0 {
		return ""
	}
	apart := func(r manticore.Request) int64 {
		return max(r.PromptTokens-p.PromptTokens, p.PromptTokens-r.PromptTokens) + max(r.CompletionTokens-p.OutputTokens, p.OutputTokens-r.CompletionTokens)
	}
	best := slices.MinFunc(near, func(a, b manticore.Request) int {
		return cmp.Or(cmp.Compare(apart(a), apart(b)), cmp.Compare(a.At.Sub(at).Abs(), b.At.Sub(at).Abs()))
	})
	return upstreamSubscription(best.Upstream)
}

// upstreamSubscription is the subscription behind an upstream of Manticore's.
// Its Codex and OpenCode Go upstreams are taken to use the accounts whose
// meters Legato reads; another is only known by its name.
func upstreamSubscription(upstream string) string {
	switch name := strings.ToLower(strings.TrimSpace(upstream)); {
	case name == "codex":
		return UsageProviderCodex
	case name == "opencode" || name == "opencode-go":
		return UsageProviderOpenCode
	case usageText(name):
		return usageManticore + name
	}
	return ""
}
