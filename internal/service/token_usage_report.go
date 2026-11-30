package service

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/store"
)

// The token usage report (LEG-734): what agents' model requests used, cut by
// what Legato knows they were for. See docs/ai/token-usage.md.

// Ways to group the report.
const (
	UsageByAgent     = "agent"
	UsageByTask      = "task"
	UsageByWorkflow  = "workflow"
	UsageByStep      = "step"
	UsageByRole      = "role"
	UsageByModel     = "model"
	UsageByRepo      = "repo"
	UsageByAccount   = "account"
	UsageByProfile   = "profile"
	UsageByTool      = "tool"
	UsageByDay       = "day"
	UsageByRun       = "run"
	UsageByLoop      = "loop"
	UsageByExecution = "execution"
	// UsageBySubscription is the subscription that served the requests.
	UsageBySubscription = "subscription"
)

// UsageGroups lists the groups, in the order the report offers them.
func UsageGroups() []string {
	return []string{UsageByAgent, UsageByTask, UsageByWorkflow, UsageByStep, UsageByRole, UsageByModel, UsageByRepo, UsageBySubscription, UsageByAccount, UsageByDay,
		UsageByRun, UsageByLoop, UsageByExecution, UsageByTool, UsageByProfile}
}

// How a nested run's steps (workflow.run) are read: as the step of the
// outermost run that called it, or as their own.
const (
	UsageNestedRollup = "rollup"
	UsageNestedOwn    = "own"
)

// ErrUsageQuery is a report that cannot be asked for.
var ErrUsageQuery = errors.New("invalid usage report")

// UsageQuery asks for a report of [From, To). Filter keeps only the usage
// with one of the values in each group it names.
type UsageQuery struct {
	From, To time.Time
	GroupBy  string
	Nested   string
	Filter   map[string][]string
	// APIEquivalent asks for what the requests would have cost at API list
	// prices. Subscriptions are not billed by token, so nobody pays it.
	APIEquivalent bool
}

// Check refuses a group or a filter the report does not have.
func (q UsageQuery) Check() error {
	groups := UsageGroups()
	if !slices.Contains(groups, q.GroupBy) {
		return fmt.Errorf("%w: group_by %q is not one of %s", ErrUsageQuery, q.GroupBy, strings.Join(groups, ", "))
	}
	if q.Nested != UsageNestedRollup && q.Nested != UsageNestedOwn {
		return fmt.Errorf("%w: nested %q is not rollup or own", ErrUsageQuery, q.Nested)
	}
	for name := range q.Filter {
		if !slices.Contains(groups, name) {
			return fmt.Errorf("%w: no filter %q", ErrUsageQuery, name)
		}
	}
	if !q.From.Before(q.To) {
		return fmt.Errorf("%w: from must be before to", ErrUsageQuery)
	}
	return nil
}

// UsageTotals is the usage of some requests; Estimated ones count tokens
// Legato estimated (compactions).
type UsageTotals struct {
	Requests         int   `json:"requests"`
	Tokens           int64 `json:"tokens"`
	InputTokens      int64 `json:"input_tokens"`
	OutputTokens     int64 `json:"output_tokens"`
	CacheReadTokens  int64 `json:"cache_read_tokens"`
	CacheWriteTokens int64 `json:"cache_write_tokens"`
	Estimated        int   `json:"estimated_requests"`
	SubagentTokens   int64 `json:"subagent_tokens"`
	CompactionTokens int64 `json:"compaction_tokens"`
	// CacheHitRatio is the part of the input read from the prompt cache,
	// 0 to 1; nil without input.
	CacheHitRatio *float64 `json:"cache_hit_ratio"`
	// Subscriptions are those that served the requests, the most tokens
	// first, with what was used of their windows.
	Subscriptions []UsageSubscription `json:"subscriptions"`
	// APIEquivalentUSD is what the requests would have cost at API list
	// prices: only when asked for, and nil when any has no price.
	APIEquivalentUSD *float64 `json:"api_equivalent_usd,omitempty"`

	microUSD int64
	unpriced int
	by       map[string]*UsageSubscription
}

// UsageSubscription is what some requests used of one subscription. ID is a
// usage reader's (claude, claude:work, codex, opencode), manticore:<upstream>
// for one no meter is read of, or "" when it is not known.
type UsageSubscription struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Requests int    `json:"requests"`
	Tokens   int64  `json:"tokens"`
	// Windows are the shares of the subscription's windows, in points of a
	// window: over several windows they add up past 100. None without a
	// meter, or before the meter rose for these requests.
	Windows []UsageWindowShare `json:"windows"`

	points map[string]float64
}

// UsageWindowShare is a share of one window of a subscription's limits.
type UsageWindowShare struct {
	Meter   string  `json:"meter"`
	Label   string  `json:"label"`
	Percent float64 `json:"percent"`
}

func (t *UsageTotals) add(item usageItem) {
	s := item.sum
	tokens := s.InputTokens + s.OutputTokens + s.CacheReadTokens + s.CacheWriteTokens
	t.Requests += s.Requests
	t.Tokens += tokens
	t.InputTokens += s.InputTokens
	t.OutputTokens += s.OutputTokens
	t.CacheReadTokens += s.CacheReadTokens
	t.CacheWriteTokens += s.CacheWriteTokens
	t.unpriced += s.Unpriced
	t.microUSD += s.CostMicroUSD
	if s.Estimated {
		t.Estimated += s.Requests
	}
	if s.Subagent {
		t.SubagentTokens += tokens
	}
	if s.Compaction {
		t.CompactionTokens += tokens
	}
	t.addSubscription(item, tokens)
}

func (t *UsageTotals) addSubscription(item usageItem, tokens int64) {
	if t.by == nil {
		t.by = map[string]*UsageSubscription{}
	}
	id := item.sum.Subscription
	if t.by[id] == nil {
		t.by[id] = &UsageSubscription{ID: id, points: map[string]float64{}}
	}
	t.by[id].Requests += item.sum.Requests
	t.by[id].Tokens += tokens
	for _, share := range item.shares {
		t.by[id].points[share.Meter] += share.Points
	}
}

// finish works out what the sums come to.
func (v usageView) finish(t *UsageTotals) {
	if input := t.InputTokens + t.CacheReadTokens + t.CacheWriteTokens; input > 0 {
		ratio := float64(t.CacheReadTokens) / float64(input)
		t.CacheHitRatio = &ratio
	}
	if v.q.APIEquivalent && t.Requests > 0 && t.unpriced == 0 {
		usd := float64(t.microUSD) / 1e6
		t.APIEquivalentUSD = &usd
	}
	t.Subscriptions = []UsageSubscription{}
	for _, sub := range t.by {
		sub.Name, sub.Windows = v.subscriptionName(sub.ID), usageWindowShares(sub.points)
		t.Subscriptions = append(t.Subscriptions, *sub)
	}
	slices.SortFunc(t.Subscriptions, func(a, b UsageSubscription) int {
		return cmp.Or(cmp.Compare(b.Tokens, a.Tokens), cmp.Compare(a.ID, b.ID))
	})
}

// usageWindowShares are a subscription's shares, in the meters' order.
func usageWindowShares(points map[string]float64) []UsageWindowShare {
	shares := []UsageWindowShare{}
	for _, meter := range config.UsageMeters() {
		if points[meter.Window] > 0 {
			shares = append(shares, UsageWindowShare{Meter: meter.Window, Label: meter.Long, Percent: points[meter.Window]})
		}
	}
	return shares
}

// subscriptionName names a subscription to the operator.
func (v usageView) subscriptionName(id string) string {
	if name := v.names[id]; name != "" {
		return name
	}
	if upstream, ok := strings.CutPrefix(id, usageManticore); ok {
		return upstream + " (Manticore)"
	}
	if account, ok := strings.CutPrefix(id, UsageProviderClaude+":"); ok {
		return "Claude · " + account
	}
	return cmp.Or(id, usageNoneLabel(UsageBySubscription))
}

// usageManticore begins the ID of a subscription Legato knows only as one of
// Manticore's upstreams.
const usageManticore = "manticore:"

// UsageVersionRow is a step's or a workflow's usage under one definition.
type UsageVersionRow struct {
	Digest string `json:"digest"`
	// Label is the local day the definition was first used, with a letter
	// when the workflow had several that day: v2026-11-30a.
	Label string `json:"label"`
	UsageTotals
}

// UsageSpread is a value's middle and its 90th percentile over runs.
type UsageSpread struct {
	Runs         int   `json:"runs"`
	MedianTokens int64 `json:"median_tokens"`
	P90Tokens    int64 `json:"p90_tokens"`
}

// UsageRow is one group's usage.
type UsageRow struct {
	Key string `json:"key"`
	// Label names it to the operator; Detail says more.
	Label  string `json:"label"`
	Detail string `json:"detail,omitempty"`
	UsageTotals
	// Runs is how the outermost runs in it spread, for a workflow or step.
	Runs *UsageSpread `json:"run_spread,omitempty"`
	// Versions are its definitions, newest first, when there were several.
	Versions []UsageVersionRow `json:"versions,omitempty"`
	// What it leads to, when every request in it has the same.
	TaskID   string `json:"task_id,omitempty"`
	RunID    string `json:"run_id,omitempty"`
	LoopID   string `json:"loop_id,omitempty"`
	Pass     int    `json:"pass,omitempty"`
	Workflow string `json:"workflow,omitempty"`
	Step     string `json:"step,omitempty"`
	Role     string `json:"role,omitempty"`
	Tool     string `json:"tool,omitempty"`
}

// UsageHeadline is the report in short.
type UsageHeadline struct {
	// MergedPRs are the pull requests of the tasks in the report that merged
	// in its range; TokensPerMergedPR what those tasks used for each, nil
	// with none.
	MergedPRs         int         `json:"merged_prs"`
	TokensPerMergedPR *int64      `json:"tokens_per_merged_pr"`
	Runs              UsageSpread `json:"run_spread"`
	TopRuns           []UsageRow  `json:"top_runs"`
	TopTasks          []UsageRow  `json:"top_tasks"`
	// Review is what review loops used (reviewers, briefers, and their
	// authors' rounds and steward work), Build what authors used outside
	// them, Other the rest (the Reeve, critics, hooks).
	Review UsageTotals `json:"review"`
	Build  UsageTotals `json:"build"`
	Other  UsageTotals `json:"other"`
}

// UsageReport is the usage of a range.
type UsageReport struct {
	From     time.Time     `json:"from"`
	To       time.Time     `json:"to"`
	GroupBy  string        `json:"group_by"`
	Nested   string        `json:"nested"`
	Totals   UsageTotals   `json:"totals"`
	Headline UsageHeadline `json:"headline"`
	Rows     []UsageRow    `json:"rows"`
}

// TokenUsageReports makes token usage reports.
type TokenUsageReports struct {
	db    *store.Store
	names map[string]string
}

// NewTokenUsageReports makes reports of db; accounts name the Claude
// subscriptions.
func NewTokenUsageReports(db *store.Store, accounts ...config.ClaudeAccount) *TokenUsageReports {
	r := &TokenUsageReports{db: db, names: map[string]string{}}
	for _, p := range UsageCatalog(accounts...) {
		r.names[p.Provider] = p.Name
	}
	return r
}

// usageRunsTop is how many runs and tasks the headline names.
const usageRunsTop = 5

type usageItem struct {
	sum    store.UsageSum
	span   store.UsageSpan
	shares []store.UsageShare
}

// Report makes the report a query asks for.
func (r *TokenUsageReports) Report(ctx context.Context, q UsageQuery) (*UsageReport, error) {
	if q.Nested == "" {
		q.Nested = UsageNestedRollup
	}
	if err := q.Check(); err != nil {
		return nil, err
	}
	if err := r.checkRange(ctx, q); err != nil {
		return nil, err
	}
	spans, err := r.db.UsageSpans(ctx)
	if err != nil {
		return nil, err
	}
	view := usageView{q: q, names: r.names}
	items, err := r.items(ctx, view, spans)
	if err != nil {
		return nil, err
	}
	versions, err := r.db.UsageVersions(ctx)
	if err != nil {
		return nil, err
	}
	merged, err := r.db.UsageMergedPRs(ctx, q.From, q.To)
	if err != nil {
		return nil, err
	}
	report := &UsageReport{From: q.From, To: q.To, GroupBy: q.GroupBy, Nested: q.Nested}
	for _, item := range items {
		report.Totals.add(item)
	}
	view.finish(&report.Totals)
	report.Rows = view.rows(items, q.GroupBy, usageLabels(versions))
	// A run in the headline is an outermost one, however the rows are read.
	outer := usageView{q: UsageQuery{Nested: UsageNestedRollup, APIEquivalent: q.APIEquivalent}, names: r.names}
	report.Headline = outer.headline(items, merged)
	return report, nil
}

// checkRange refuses a range that begins or ends within a day of which only
// the sum is kept: the sum cannot say what part of it is in the range.
func (r *TokenUsageReports) checkRange(ctx context.Context, q UsageQuery) error {
	kept, err := r.db.UsagePrunedBefore(ctx)
	if err != nil {
		return err
	}
	for _, at := range []time.Time{q.From, q.To} {
		local := at.Local()
		midnight := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.Local)
		if !at.IsZero() && at.Before(kept) && !at.Equal(midnight) {
			return fmt.Errorf("%w: usage from before %s is kept by day: ask for whole days there", ErrUsageQuery, kept.Local().Format(time.DateOnly))
		}
	}
	return nil
}

// items are the usage a query keeps.
func (r *TokenUsageReports) items(ctx context.Context, view usageView, spans map[int64]store.UsageSpan) ([]usageItem, error) {
	ids := view.spans(spans)
	read := func() ([]store.UsageSum, error) { return r.db.QueryUsage(ctx, view.q.From, view.q.To) }
	if len(ids) <= usageFewSpans {
		read = func() ([]store.UsageSum, error) { return r.db.QueryUsageOfSpans(ctx, ids, view.q.From, view.q.To) }
	}
	sums, err := read()
	if err != nil {
		return nil, err
	}
	var items []usageItem
	for _, sum := range sums {
		if item := (usageItem{sum: sum, span: spans[sum.SpanID]}); view.keeps(item) {
			items = append(items, item)
		}
	}
	return items, r.addShares(ctx, view, ids, items)
}

// addShares gives items what they used of their subscriptions' windows.
// Moves are read only around a few spans' own requests.
func (r *TokenUsageReports) addShares(ctx context.Context, view usageView, ids []int64, items []usageItem) error {
	from, to := view.q.From, view.q.To
	if len(ids) <= usageFewSpans {
		first, last, err := r.db.UsageTimesOfSpans(ctx, ids)
		if err != nil || first.IsZero() {
			return err
		}
		if first.After(from) {
			from = first
		}
		if last = last.Add(time.Millisecond); last.Before(to) {
			to = last
		}
	}
	shares, err := r.db.UsageShares(ctx, from, to)
	if err != nil {
		return err
	}
	byGroup := map[store.UsageGroupKey][]store.UsageShare{}
	for _, share := range shares {
		byGroup[share.UsageGroupKey] = append(byGroup[share.UsageGroupKey], share)
	}
	for i := range items {
		items[i].shares = byGroup[items[i].sum.Group()]
	}
	return nil
}

// usageFewSpans is how many spans are read by their own index: more are
// read by time.
const usageFewSpans = 400

// usageView reads spans as a query asks.
type usageView struct {
	q UsageQuery
	// names name the subscriptions a meter is read of.
	names map[string]string
}

// spans are the spans whose usage a query may keep: those that pass every
// filter a span can tell.
func (v usageView) spans(spans map[int64]store.UsageSpan) []int64 {
	told := usageView{q: UsageQuery{Nested: v.q.Nested, Filter: map[string][]string{}}}
	for group, values := range v.q.Filter {
		if group != UsageByModel && group != UsageByTool && group != UsageByDay && group != UsageBySubscription {
			told.q.Filter[group] = values
		}
	}
	var ids []int64
	for id, span := range spans {
		if told.keeps(usageItem{span: span}) {
			ids = append(ids, id)
		}
	}
	return ids
}

// call is the run a span is read under: its own, the one the query is of
// (with all it called), or the outermost. Empty outside workflows.
func (v usageView) call(span store.UsageSpan) store.UsageCall {
	calls := span.Calls()
	if len(calls) == 0 {
		return store.UsageCall{}
	}
	if v.q.Nested == UsageNestedOwn {
		return calls[len(calls)-1]
	}
	for _, call := range calls {
		if slices.Contains(v.q.Filter[UsageByRun], call.RunID) {
			return call
		}
	}
	return calls[0]
}

func (v usageView) workflow(span store.UsageSpan) (name, digest string) {
	call := v.call(span)
	return call.Workflow, call.Digest
}

// step is the key of a span's step: its workflow and folded path, "" for
// usage outside workflows.
func (v usageView) step(span store.UsageSpan) string {
	call := v.call(span)
	if call.Workflow == "" {
		return ""
	}
	return call.Workflow + "/" + FoldUsageStep(cmp.Or(call.StepPath, "(no step)"))
}

func (v usageView) run(span store.UsageSpan) string { return v.call(span).RunID }

func usageAccount(span store.UsageSpan) string {
	if span.Account == "" && span.Tool == "claude-code" {
		return "default"
	}
	return span.Account
}

// usageKeys are an item's value in each group.
var usageKeys = map[string]func(usageView, usageItem) string{
	UsageByAgent:        func(_ usageView, i usageItem) string { return AgentSlotKey(i.span.AgentTaskID, i.span.Slot) },
	UsageByTask:         func(_ usageView, i usageItem) string { return i.span.TaskID },
	UsageByWorkflow:     func(v usageView, i usageItem) string { name, _ := v.workflow(i.span); return name },
	UsageByStep:         func(v usageView, i usageItem) string { return v.step(i.span) },
	UsageByRole:         func(_ usageView, i usageItem) string { return i.span.Role },
	UsageByModel:        func(_ usageView, i usageItem) string { return i.sum.Model },
	UsageByRepo:         func(_ usageView, i usageItem) string { return i.span.Repo },
	UsageByAccount:      func(_ usageView, i usageItem) string { return usageAccount(i.span) },
	UsageByProfile:      func(_ usageView, i usageItem) string { return i.span.Profile },
	UsageByTool:         func(_ usageView, i usageItem) string { return i.sum.Tool },
	UsageByDay:          func(_ usageView, i usageItem) string { return i.sum.Day },
	UsageByRun:          func(v usageView, i usageItem) string { return v.run(i.span) },
	UsageByLoop:         func(_ usageView, i usageItem) string { return i.span.LoopID },
	UsageBySubscription: func(_ usageView, i usageItem) string { return i.sum.Subscription },
	UsageByExecution:    func(_ usageView, i usageItem) string { return i.span.ExecutionID },
}

// key is an item's value in a group.
func (v usageView) key(item usageItem, group string) string { return usageKeys[group](v, item) }

// keeps says whether an item passes the filters. A task is named by its ID
// or its provider's key, a step with its workflow or (when that is filtered
// too) without, and a run matches its own usage and that of runs nested in
// it. "none" is usage with no value.
func (v usageView) keeps(item usageItem) bool {
	for group, values := range v.q.Filter {
		have := v.filterNames(item, group)
		if len(values) > 0 && !slices.ContainsFunc(values, func(want string) bool { return want != "" && slices.Contains(have, want) }) {
			return false
		}
	}
	return true
}

// filterNames are the values a filter of a group may name an item by.
func (v usageView) filterNames(item usageItem, group string) []string {
	have := []string{cmp.Or(v.key(item, group), "none")}
	switch group {
	case UsageByTask:
		have = append(have, item.span.TaskKey)
	case UsageByRun:
		for _, call := range item.span.Calls() {
			have = append(have, call.RunID)
		}
	case UsageByStep:
		if workflow, _ := v.workflow(item.span); workflow != "" {
			have = append(have, strings.TrimPrefix(have[0], workflow+"/"))
		}
	}
	return have
}

type usageGroup struct {
	row      UsageRow
	items    []usageItem
	versions map[string]*UsageTotals
}

// rows are the groups' usage, the most tokens first (days in order).
func (v usageView) rows(items []usageItem, group string, labels map[string]string) []UsageRow {
	groups := map[string]*usageGroup{}
	for _, item := range items {
		key := v.key(item, group)
		g := groups[key]
		if g == nil {
			g = &usageGroup{row: UsageRow{Key: key}, versions: map[string]*UsageTotals{}}
			groups[key] = g
		}
		g.add(v, item)
	}
	rows := make([]UsageRow, 0, len(groups))
	for _, g := range groups {
		v.finish(&g.row.UsageTotals)
		v.lead(&g.row, g.items)
		v.name(&g.row, g.items[len(g.items)-1].span, group)
		if group == UsageByWorkflow || group == UsageByStep {
			g.breakDown(v, labels)
		}
		rows = append(rows, g.row)
	}
	slices.SortFunc(rows, func(a, b UsageRow) int {
		if group == UsageByDay {
			return cmp.Compare(a.Key, b.Key)
		}
		return cmp.Or(cmp.Compare(b.Tokens, a.Tokens), cmp.Compare(a.Key, b.Key))
	})
	return rows
}

func (g *usageGroup) add(v usageView, item usageItem) {
	g.row.add(item)
	g.items = append(g.items, item)
	_, digest := v.workflow(item.span)
	if digest == "" {
		return
	}
	if g.versions[digest] == nil {
		g.versions[digest] = &UsageTotals{}
	}
	g.versions[digest].add(item)
}

// breakDown gives a workflow's or a step's row its runs' spread, and its
// definitions when there were several.
func (g *usageGroup) breakDown(v usageView, labels map[string]string) {
	if g.row.Key != "" {
		spread := v.spread(g.items)
		g.row.Runs = &spread
	}
	if len(g.versions) < 2 {
		return
	}
	for digest, totals := range g.versions {
		v.finish(totals)
		g.row.Versions = append(g.row.Versions, UsageVersionRow{Digest: digest, Label: labels[g.row.Workflow+"\x00"+digest], UsageTotals: *totals})
	}
	slices.SortFunc(g.row.Versions, func(a, b UsageVersionRow) int {
		return cmp.Or(cmp.Compare(b.Label, a.Label), cmp.Compare(a.Digest, b.Digest))
	})
}

// lead says what a row leads to: what all of its usage has in common.
func (v usageView) lead(row *UsageRow, items []usageItem) {
	same := func(group string) string {
		first := v.key(items[0], group)
		for _, item := range items[1:] {
			if v.key(item, group) != first {
				return ""
			}
		}
		return first
	}
	row.TaskID, row.RunID, row.LoopID = same(UsageByTask), same(UsageByRun), same(UsageByLoop)
	row.Workflow, row.Role, row.Tool = same(UsageByWorkflow), same(UsageByRole), same(UsageByTool)
	row.Step = strings.TrimPrefix(same(UsageByStep), row.Workflow+"/")
	row.Pass = items[0].span.Pass
	for _, item := range items[1:] {
		if item.span.Pass != row.Pass {
			row.Pass = 0
		}
	}
}

// name names a row to the operator.
func (v usageView) name(row *UsageRow, span store.UsageSpan, group string) {
	if row.Key == "" {
		row.Label = usageNoneLabel(group)
		return
	}
	row.Label = row.Key
	task := cmp.Or(span.TaskKey, span.TaskID)
	switch group {
	case UsageByTask, UsageByRun, UsageByLoop:
		row.Label, row.Detail = cmp.Or(task, row.Key), span.TaskTitle
	case UsageByAgent, UsageByExecution:
		row.Label, row.Detail = cmp.Or(task, row.Key), span.TaskTitle
		if row.Role != "" {
			row.Label += " · " + row.Role
		}
	case UsageBySubscription:
		row.Label = v.subscriptionName(row.Key)
	case UsageByStep:
		row.Label, row.Detail = row.Step, row.Workflow
	}
}

func usageNoneLabel(group string) string {
	switch group {
	case UsageByWorkflow, UsageByStep, UsageByRun:
		return "Outside workflows"
	case UsageByLoop:
		return "Outside review loops"
	case UsageByTask, UsageByAgent:
		return "No task"
	case UsageByRepo:
		return "No repository"
	case UsageByAccount:
		return "No account"
	case UsageByProfile:
		return "No profile"
	case UsageBySubscription:
		return "Unknown subscription"
	}
	return "Unknown"
}

// spread is how the usage of the runs in items spreads.
func (v usageView) spread(items []usageItem) UsageSpread {
	runs := map[string]*UsageTotals{}
	for _, item := range items {
		id := v.run(item.span)
		if id == "" {
			continue
		}
		if runs[id] == nil {
			runs[id] = &UsageTotals{}
		}
		runs[id].add(item)
	}
	var tokens []int64
	for _, t := range runs {
		tokens = append(tokens, t.Tokens)
	}
	return UsageSpread{Runs: len(runs), MedianTokens: percentile(tokens, 50), P90Tokens: percentile(tokens, 90)}
}

// percentile is the nearest-rank percentile: a value that is there.
func percentile(values []int64, p float64) int64 {
	if len(values) == 0 {
		return 0
	}
	slices.Sort(values)
	return values[max(int(math.Ceil(p/100*float64(len(values))))-1, 0)]
}

func (v usageView) headline(items []usageItem, merged []store.UsageMergedPR) UsageHeadline {
	h := UsageHeadline{Runs: v.spread(items)}
	byTask := map[string]int64{}
	for _, item := range items {
		sum := item.sum
		byTask[item.span.TaskID] += sum.InputTokens + sum.OutputTokens + sum.CacheReadTokens + sum.CacheWriteTokens
		switch role := item.span.Role; {
		case item.span.LoopID != "" || role == store.UsageRoleReviewer || role == store.UsageRoleBriefer:
			h.Review.add(item)
		case role == store.UsageRoleAuthor:
			h.Build.add(item)
		default:
			h.Other.add(item)
		}
	}
	v.finish(&h.Review)
	v.finish(&h.Build)
	v.finish(&h.Other)
	prs, tasks := map[string]bool{}, map[string]bool{}
	for _, pr := range merged {
		if _, used := byTask[pr.TaskID]; used {
			prs[fmt.Sprintf("%s#%d", pr.Repo, pr.Number)] = true
			tasks[pr.TaskID] = true
		}
	}
	if h.MergedPRs = len(prs); h.MergedPRs > 0 {
		var tokens int64
		for task := range tasks {
			tokens += byTask[task]
		}
		each := tokens / int64(h.MergedPRs)
		h.TokensPerMergedPR = &each
	}
	h.TopRuns = topUsage(v.rows(items, UsageByRun, nil))
	h.TopTasks = topUsage(v.rows(items, UsageByTask, nil))
	return h
}

// topUsage are the rows of the most tokens that have a value.
func topUsage(rows []UsageRow) []UsageRow {
	top := []UsageRow{}
	for _, row := range rows {
		if row.Key != "" && len(top) < usageRunsTop {
			top = append(top, row)
		}
	}
	return top
}

// usageLabels names each workflow definition by the local day it was first
// used, with a letter when the workflow had several that day.
func usageLabels(versions []store.UsageVersion) map[string]string {
	days := map[string]int{}
	day := func(v store.UsageVersion) string { return time.UnixMilli(v.FirstMS).Local().Format(time.DateOnly) }
	for _, v := range versions {
		days[v.Workflow+"\x00"+day(v)]++
	}
	seen := map[string]int{}
	labels := map[string]string{}
	for _, v := range versions { // oldest first
		d := day(v)
		key := v.Workflow + "\x00" + d
		label := "v" + d
		if days[key] > 1 {
			label += usageLetter(seen[key])
		}
		seen[key]++
		labels[v.Workflow+"\x00"+v.Digest] = label
	}
	return labels
}

// usageLetter is a, b … z, then aa, ab …
func usageLetter(n int) string {
	letter := string(rune('a' + n%26))
	if n >= 26 {
		return usageLetter(n/26-1) + letter
	}
	return letter
}
