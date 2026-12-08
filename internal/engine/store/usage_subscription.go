package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
)

// usageSubscription is the subscription that serves a tool's requests of a
// model, as far as Legato itself can tell: the ID of the usage reader whose
// meters it moves, or "" when only the provider between knows (Manticore) or
// no meter is of it.
func usageSubscription(tool, account, model string) string {
	switch tool {
	case "claude-code":
		if account == "" || account == "default" {
			return "claude"
		}
		return "claude:" + account
	case "codex":
		return "codex"
	}
	switch provider, _, _ := strings.Cut(model, "/"); provider {
	case "codex":
		return "codex"
	case "opencode", "opencode-go":
		return "opencode"
	}
	return ""
}

// UsageSubscriptionOf is the subscription (the ID of the usage reader whose
// meters it moves) an agent tool with an account draws on, as far as
// Legato can tell before any request: "" when only a model would tell.
func UsageSubscriptionOf(tool, account string) string {
	return usageSubscription(tool, account, "")
}

// UsageMeterReading is what one window of a subscription's limits read.
type UsageMeterReading struct {
	Meter    string
	Percent  float64
	ResetsAt time.Time
}

// UsageMeterMove is a rise of a meter, in points of its window: what the
// subscription's requests of (FromMS, ToMS] used of it, Legato's and others'.
type UsageMeterMove struct {
	ID       int64   `db:"id"`
	Provider string  `db:"provider"`
	Meter    string  `db:"meter"`
	FromMS   int64   `db:"from_ms"`
	ToMS     int64   `db:"to_ms"`
	Points   float64 `db:"points"`
}

// RecordUsageMeters keeps what a subscription's meters read at a time, and
// how they rose since. The first reading of a meter is only where it starts.
func (s *Store) RecordUsageMeters(ctx context.Context, provider string, at time.Time, readings []UsageMeterReading) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, r := range readings {
		if err := recordUsageMeter(ctx, tx, provider, at.UnixMilli(), r); err != nil {
			return fmt.Errorf("recording the meter %s.%s: %w", provider, r.Meter, err)
		}
	}
	return tx.Commit()
}

func recordUsageMeter(ctx context.Context, tx *sqlx.Tx, provider string, at int64, r UsageMeterReading) error {
	resets := int64(0)
	if !r.ResetsAt.IsZero() {
		resets = r.ResetsAt.UnixMilli()
	}
	var last struct {
		Percent  float64 `db:"percent"`
		ResetsMS int64   `db:"resets_ms"`
		ReadMS   int64   `db:"read_ms"`
		SinceMS  int64   `db:"since_ms"`
	}
	err := tx.GetContext(ctx, &last, `SELECT percent, resets_ms, read_ms, since_ms FROM usage_meters WHERE provider = ? AND meter = ?`, provider, r.Meter)
	first := errors.Is(err, sql.ErrNoRows)
	if err != nil && !first {
		return err
	}
	if !first && at <= last.ReadMS {
		return nil
	}
	since, points := last.SinceMS, r.Percent-last.Percent
	if last.ResetsMS > 0 && at >= last.ResetsMS && (resets == 0 || resets > last.ResetsMS+time.Minute.Milliseconds()) {
		// Another window: what the last one used after its last reading is
		// not known.
		since, points = last.ResetsMS, r.Percent
	}
	if first {
		since, points = at, 0
	}
	if points > 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO usage_meter_moves (provider, meter, from_ms, to_ms, points) VALUES (?, ?, ?, ?, ?)`,
			provider, r.Meter, since, at, points); err != nil {
			return err
		}
	}
	if points != 0 {
		since = at
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO usage_meters (provider, meter, percent, resets_ms, read_ms, since_ms) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (provider, meter) DO UPDATE SET percent = excluded.percent, resets_ms = excluded.resets_ms, read_ms = excluded.read_ms, since_ms = excluded.since_ms`,
		provider, r.Meter, r.Percent, resets, at, since)
	return err
}

// UsageMeterMoves lists the moves that reach into [from, to), oldest first.
func (s *Store) UsageMeterMoves(ctx context.Context, from, to time.Time) ([]UsageMeterMove, error) {
	var moves []UsageMeterMove
	err := s.db.SelectContext(ctx, &moves, `SELECT id, provider, meter, from_ms, to_ms, points FROM usage_meter_moves
		WHERE to_ms >= ? AND from_ms < ? ORDER BY to_ms, id`, from.UnixMilli(), to.UnixMilli())
	return moves, err
}

// UsageShare is what one group of a QueryUsage (UsageSum.Group) used of a
// meter of its subscription, in points of the meter's window.
type UsageShare struct {
	UsageGroupKey
	Meter  string  `db:"meter"`
	Points float64 `db:"points"`
}

// UsageGroupKey is what a QueryUsage groups requests by.
type UsageGroupKey struct {
	Day          string `db:"day"`
	SpanID       int64  `db:"span_id"`
	Tool         string `db:"tool"`
	Model        string `db:"model"`
	Subscription string `db:"subscription"`
	Subagent     bool   `db:"subagent"`
	Compaction   bool   `db:"compaction"`
	Estimated    bool   `db:"estimated"`
}

// Group is the group a sum is of.
func (s UsageSum) Group() UsageGroupKey {
	return UsageGroupKey{s.Day, s.SpanID, s.Tool, s.Model, s.Subscription, s.Subagent, s.Compaction, s.Estimated}
}

// usageWeight is how much a request counts for in the share of a meter's
// rise: its tokens by what they cost beside one another at list prices. No
// provider says how its meters weigh them.
const usageWeight = `(e.input_tokens + 1.25 * e.cache_write_tokens + 0.1 * e.cache_read_tokens + 5.0 * e.output_tokens)`

// UsageShares divides the meters' moves among the requests of their
// subscriptions, by weight, and sums the parts of those
// made in [from, to). A meter of one model family counts only its requests.
// Requests past their retention, kept as daily sums, have none, nor does a
// move that reaches back to them: it can no longer be divided.
func (s *Store) UsageShares(ctx context.Context, from, to time.Time) ([]UsageShare, error) {
	var shares []UsageShare
	err := s.db.SelectContext(ctx, &shares, `WITH parts AS (
			SELECT `+usageDay+` AS day, e.span_id, e.tool, e.model, e.subscription, e.subagent, e.compaction, e.estimated, e.at_ms, m.meter,
				m.points * `+usageWeight+` / NULLIF(SUM(`+usageWeight+`) OVER (PARTITION BY m.id), 0) AS points
			FROM usage_meter_moves m JOIN usage_events e ON e.at_ms > m.from_ms AND e.at_ms <= m.to_ms AND e.subscription = m.provider
				AND (m.meter NOT IN ('weekly_opus', 'weekly_sonnet') OR e.model LIKE '%' || substr(m.meter, 8) || '%')
			WHERE m.to_ms >= ? AND m.from_ms < ? AND m.from_ms >= COALESCE((SELECT MAX(before_ms) FROM usage_pruned), 0))
		SELECT day, span_id, tool, model, subscription, subagent, compaction, estimated, meter, SUM(points) AS points FROM parts
		WHERE at_ms >= ? AND at_ms < ? AND points > 0 GROUP BY 1, 2, 3, 4, 5, 6, 7, 8, 9`,
		from.UnixMilli(), to.UnixMilli(), from.UnixMilli(), to.UnixMilli())
	return shares, err
}

// UnattributedUsage is a request whose subscription is not known yet.
type UnattributedUsage struct {
	ID           int64  `db:"id"`
	AtMS         int64  `db:"at_ms"`
	Model        string `db:"model"`
	PromptTokens int64  `db:"prompt_tokens"`
	OutputTokens int64  `db:"output_tokens"`
}

// ListUnattributedUsage lists the requests since a time, of models that begin
// with prefix, whose subscription is not known, oldest first.
func (s *Store) ListUnattributedUsage(ctx context.Context, prefix string, since time.Time) ([]UnattributedUsage, error) {
	var rows []UnattributedUsage
	err := s.db.SelectContext(ctx, &rows, `SELECT id, at_ms, model, input_tokens + cache_read_tokens + cache_write_tokens AS prompt_tokens, output_tokens
		FROM usage_events WHERE subscription = '' AND at_ms >= ? AND substr(model, 1, ?) = ? ORDER BY at_ms, id`, since.UnixMilli(), len(prefix), prefix)
	return rows, err
}

// SetUsageSubscriptions says which subscription served requests, by ID.
func (s *Store) SetUsageSubscriptions(ctx context.Context, subscriptions map[int64]string) error {
	tx, err := s.db.BeginTxx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for id, subscription := range subscriptions {
		if _, err := tx.ExecContext(ctx, `UPDATE usage_events SET subscription = ? WHERE id = ? AND subscription = ''`, subscription, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UsageTimesOfSpans is when the first and the last kept request of spans was
// made; zero without any.
func (s *Store) UsageTimesOfSpans(ctx context.Context, ids []int64) (first, last time.Time, err error) {
	if len(ids) == 0 {
		return first, last, nil
	}
	query, args, err := sqlx.In(`SELECT COALESCE(MIN(at_ms), 0) AS first, COALESCE(MAX(at_ms), 0) AS last FROM usage_events WHERE span_id IN (?)`, ids)
	if err != nil {
		return first, last, err
	}
	var times struct {
		First int64 `db:"first"`
		Last  int64 `db:"last"`
	}
	if err := s.db.GetContext(ctx, &times, s.db.Rebind(query), args...); err != nil || times.First == 0 {
		return first, last, err
	}
	return time.UnixMilli(times.First), time.UnixMilli(times.Last), nil
}
