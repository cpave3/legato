package service

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"math"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/engine/transcript"
)

// Token usage: what each model request of Legato's agents used (LEG-734).
// Claude Code's is read from its transcripts here; Chimera's is reported by
// Legato's mod (RecordChimeraUsage). See docs/ai/token-usage.md.

// Token usage reading.
const (
	tokenUsageInterval = 15 * time.Second
	// tokenUsageTail is how long after an execution ends its transcripts
	// are still read: a subagent or a last write outlives the session.
	tokenUsageTail = 10 * time.Minute
	// tokenUsageBatch is how much of a transcript one transaction records.
	tokenUsageBatch = 8 << 20
	// tokenUsageSkew is how much earlier than its execution's start a
	// request may be stamped.
	tokenUsageSkew = 2 * time.Second

	maxTranscriptPath = 4096
)

// NoteUsageTranscript notes a session file a Claude Code hook named, live in
// an execution: its requests are read later, by the process that captures
// usage. hook names the managed hook whose own session it is. A path that
// cannot be a session file is ignored.
func NoteUsageTranscript(ctx context.Context, s *store.Store, path, executionID, hook string, at time.Time) error {
	if executionID == "" || !sessionFileShape(path) {
		return nil
	}
	return s.AddUsageTranscript(ctx, path, executionID, hook, at)
}

func sessionFileShape(path string) bool {
	return len(path) <= maxTranscriptPath && filepath.IsAbs(path) && filepath.Clean(path) == path &&
		strings.HasSuffix(path, ".jsonl") && !strings.ContainsFunc(path, unicode.IsControl)
}

// TokenUsageCaptureOptions are what reading usage needs.
type TokenUsageCaptureOptions struct {
	Store *store.Store
	// Price is a model's price, false when none is known
	// (config.UsageConfig.Price).
	Price func(model string) (config.UsagePrice, bool)
	// Roots are the Claude Code folders (~/.claude and each account's); a
	// session file is opened only in one's projects.
	Roots []string
	// Upstreams says which upstream served the requests through Manticore;
	// nil without Manticore.
	Upstreams UsageUpstreams
	// EventDays and RollupDays are the retention.
	EventDays, RollupDays int
	Now                   func() time.Time
}

// TokenUsageCapture reads the transcripts hooks named, prices what has no
// price yet and keeps the retention. One process of a data folder runs it.
type TokenUsageCapture struct {
	opts   TokenUsageCaptureOptions
	passed bool
	pruned time.Time
	failed map[string]bool
	// askedUpstreams is when Manticore was last asked, answeredUpstreams when
	// it last answered.
	askedUpstreams    time.Time
	answeredUpstreams time.Time
	upstreamsFailed   bool
}

func NewTokenUsageCapture(opts TokenUsageCaptureOptions) *TokenUsageCapture {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	return &TokenUsageCapture{opts: opts, failed: map[string]bool{}}
}

// Run reads every 15 seconds and prunes once a day, until ctx ends.
func (c *TokenUsageCapture) Run(ctx context.Context) {
	ticker := time.NewTicker(tokenUsageInterval)
	defer ticker.Stop()
	for {
		if err := c.Read(ctx); err != nil && ctx.Err() == nil {
			log.Printf("token usage: %v", err)
		}
		if now := c.opts.Now(); now.Sub(c.pruned) >= 24*time.Hour {
			if err := c.Prune(ctx); err != nil && ctx.Err() == nil {
				log.Printf("token usage: pruning: %v", err)
			}
			c.pruned = now
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Prune keeps the retention.
func (c *TokenUsageCapture) Prune(ctx context.Context) error {
	if c.opts.EventDays <= 0 || c.opts.RollupDays <= 0 {
		return nil
	}
	now := c.opts.Now()
	return c.opts.Store.PruneUsage(ctx, now.AddDate(0, 0, -c.opts.EventDays), now.AddDate(0, 0, -c.opts.RollupDays))
}

// Read reads what was written since the last read. The first read of a
// process covers every transcript it knows of, so what was written while no
// Legato ran is read too.
func (c *TokenUsageCapture) Read(ctx context.Context) error {
	began := c.opts.Now()
	var since time.Time
	if c.passed {
		since = c.opts.Now().Add(-tokenUsageTail)
	}
	live, err := c.opts.Store.LiveUsageTranscripts(ctx, since)
	if err != nil {
		return err
	}
	roots := resolvedProjects(c.opts.Roots)
	for _, t := range live {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !inProjects(t.Path, roots) {
			continue
		}
		c.readFile(ctx, t, t.Runs)
		c.readSubagents(ctx, t, roots)
	}
	c.passed = true
	// A threshold score waits for a pass that began after its run ended
	// (LEG-912): this one has read what was written before it began.
	return errors.Join(c.attribute(ctx), c.price(ctx), c.opts.Store.MarkTokenUsagePass(ctx, began.UnixMilli()))
}

func (c *TokenUsageCapture) readSubagents(ctx context.Context, t store.UsageTranscript, roots []string) {
	files := transcript.SubagentFiles(t.Path)
	if len(files) == 0 {
		return
	}
	marks, err := c.opts.Store.UsageTranscriptsUnder(ctx, strings.TrimSuffix(t.Path, ".jsonl")+"/")
	if err != nil {
		log.Printf("token usage: %v", err)
		return
	}
	for _, file := range files {
		mark := marks[file]
		mark.Path = file
		if inProjects(file, roots) {
			c.readFile(ctx, mark, t.Runs)
		}
	}
}

// readFile records one file's new requests, a batch at a time. A file that
// cannot be read is tried again on the next pass, and said once.
func (c *TokenUsageCapture) readFile(ctx context.Context, t store.UsageTranscript, runs []store.UsageTranscriptRun) {
	mark := transcript.UsageMark{}
	if t.State != "" {
		_ = json.Unmarshal([]byte(t.State), &mark)
	}
	mark.Offset = t.ReadTo
	for ctx.Err() == nil {
		next, err := c.readBatch(ctx, t.Path, mark, runs)
		if err != nil {
			c.sayFailed(ctx, t.Path, err)
			return
		}
		if next == mark {
			delete(c.failed, t.Path)
			return
		}
		mark = next
	}
}

// readBatch records a file's next requests, and says how far it read.
func (c *TokenUsageCapture) readBatch(ctx context.Context, path string, mark transcript.UsageMark, runs []store.UsageTranscriptRun) (transcript.UsageMark, error) {
	requests, next, err := transcript.ReadUsage(path, mark, tokenUsageBatch)
	if err != nil || next == mark {
		return mark, err
	}
	state, err := json.Marshal(next)
	if err != nil {
		return mark, err
	}
	return next, c.opts.Store.RecordTranscriptUsage(ctx, c.events(requests, runs), path, next.Offset, string(state))
}

func (c *TokenUsageCapture) sayFailed(ctx context.Context, path string, err error) {
	if errors.Is(err, transcript.ErrNotFound) || ctx.Err() != nil || c.failed[path] {
		return
	}
	log.Printf("token usage: reading a transcript: %v", err)
	c.failed[path] = true
}

// events are the requests as the store keeps them, each with the execution
// that ran when it was made; one from before the first is not Legato's.
func (c *TokenUsageCapture) events(requests []transcript.Request, runs []store.UsageTranscriptRun) []store.UsageEvent {
	var events []store.UsageEvent
	for _, r := range requests {
		run, ok := executionRunAt(runs, r.At)
		if !ok {
			continue
		}
		event := store.UsageEvent{ExecutionID: run.ExecutionID, At: r.At, Tool: "claude-code", Model: r.Model, RequestID: r.ID,
			InputTokens: r.InputTokens, OutputTokens: r.OutputTokens, CacheReadTokens: r.CacheReadTokens, CacheWriteTokens: r.CacheWriteTokens,
			Subagent: r.Subagent, Compaction: r.Compaction, Estimated: r.Estimated, Hook: run.Hook != ""}
		if price, known := c.opts.Price(r.Model); known {
			cost := requestCost(price, r)
			event.CostMicroUSD = &cost
		}
		events = append(events, event)
	}
	return events
}

func executionRunAt(runs []store.UsageTranscriptRun, at time.Time) (store.UsageTranscriptRun, bool) {
	var found store.UsageTranscriptRun
	ok := false
	for _, run := range runs {
		if !run.StartedAt.After(at.Add(tokenUsageSkew)) && (!ok || run.StartedAt.After(found.StartedAt)) {
			found, ok = run, true
		}
	}
	return found, ok
}

// requestCost is a request's cost in millionths of a dollar: a price per
// million tokens is that many of them per token.
func requestCost(p config.UsagePrice, r transcript.Request) int64 {
	short := r.CacheWriteTokens - r.CacheWrite1hTokens
	cost := float64(r.InputTokens)*p.Input + float64(r.OutputTokens)*p.Output + float64(r.CacheReadTokens)*p.CacheRead +
		float64(short)*p.CacheWrite + float64(r.CacheWrite1hTokens)*p.CacheWrite1h
	if p.LongOver > 0 && r.InputTokens+r.CacheReadTokens+r.CacheWriteTokens > p.LongOver {
		cost *= p.LongFactor
	}
	if r.Fast {
		cost *= config.UsageFastFactor
	}
	return int64(math.Round(cost))
}

// price gives the requests whose model had no price the one it has now:
// those Chimera reported, and those from before usage.prices named it.
func (c *TokenUsageCapture) price(ctx context.Context) error {
	models, err := c.opts.Store.UnpricedUsageModels(ctx)
	if err != nil {
		return err
	}
	for _, model := range models {
		p, ok := c.opts.Price(model)
		if !ok {
			continue
		}
		rates := store.UsageRates{Input: p.Input, Output: p.Output, CacheRead: p.CacheRead, CacheWrite: p.CacheWrite, LongOver: p.LongOver, LongFactor: p.LongFactor}
		if err := c.opts.Store.PriceUsage(ctx, model, rates); err != nil {
			return err
		}
	}
	return nil
}

// resolvedProjects are the folders of Claude Code's session files, with
// links followed.
func resolvedProjects(roots []string) []string {
	var out []string
	for _, root := range roots {
		if resolved, err := filepath.EvalSymlinks(filepath.Join(root, "projects")); err == nil {
			out = append(out, resolved+string(filepath.Separator))
		}
	}
	return out
}

// inProjects says whether a session file is in one of the folders, with
// links followed: an agent names the path and can write there.
func inProjects(path string, projects []string) bool {
	if !sessionFileShape(path) {
		return false
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	for _, root := range projects {
		if strings.HasPrefix(resolved, root) {
			return true
		}
	}
	return false
}
