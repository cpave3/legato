package service

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/store"
)

type ReeveUsageQuery struct {
	From     string `json:"from,omitempty" jsonschema:"RFC3339 inclusive, defaults to 7 days before to"`
	To       string `json:"to,omitempty" jsonschema:"RFC3339 exclusive, defaults to now"`
	Workflow string `json:"workflow,omitempty"`
	Run      string `json:"run_id,omitempty"`
	Step     string `json:"step,omitempty" jsonschema:"full path, including loop numbers"`
	Role     string `json:"role,omitempty"`
	Agent    string `json:"agent,omitempty" jsonschema:"task slot address or agent tool"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	Repo     string `json:"repo,omitempty" jsonschema:"owner/name"`
	PR       int    `json:"pr,omitempty" jsonschema:"pull request number, requires repo"`
	Offset   int    `json:"offset,omitempty"`
}

type supervisionUsage struct {
	From          time.Time        `json:"from"`
	To            time.Time        `json:"to"`
	Total         *UsageTotals     `json:"attributable"`
	LocalTokens   *int64           `json:"known_local_tokens"`
	ActualUSD     *float64         `json:"actual_spend_usd"`
	MissingPrices int              `json:"unpriced_requests"`
	Ambiguous     int              `json:"ambiguous_requests_excluded"`
	Coverage      string           `json:"coverage"`
	Rows          []usageBreakdown `json:"breakdown"`
	Next          int              `json:"next_offset,omitempty"`
}

type usageBreakdown struct {
	UsageTotals
	Role      string         `json:"role"`
	Agent     string         `json:"agent"`
	Tool      string         `json:"tool"`
	Provider  string         `json:"provider"`
	Model     string         `json:"model"`
	Repo      string         `json:"repo"`
	PR        int            `json:"pr,omitempty"`
	Run       string         `json:"run_id,omitempty"`
	Workflow  string         `json:"workflow,omitempty"`
	Path      string         `json:"path,omitempty"`
	Attempt   string         `json:"attempt_id,omitempty"`
	Execution string         `json:"execution_id"`
	Pass      int            `json:"review_pass,omitempty"`
	Rework    bool           `json:"repeat_pass_or_retry"`
	Number    int            `json:"attempt_number,omitempty"`
	WallMS    *Signal[int64] `json:"whole_attempt_wall_ms"`
	WorkingMS *Signal[int64] `json:"whole_attempt_working_ms"`
	Unpriced  int            `json:"unpriced_requests"`
}

// A loop is more specific than a task. Never split a stack evenly or
// charge its full usage to every PR.
type usagePRs map[string]map[int]bool

func indexUsagePRs(prs []store.WorkPR) usagePRs {
	index := usagePRs{}
	for _, p := range prs {
		for _, key := range []string{"task:" + p.TaskID, "task:" + p.AuthorTask, "loop:" + p.LoopID} {
			if strings.HasSuffix(key, ":") {
				continue
			}
			id := strings.ToLower(p.Repo) + "#" + key
			if index[id] == nil {
				index[id] = map[int]bool{}
			}
			index[id][p.Number] = true
		}
	}
	return index
}

func (index usagePRs) forSpan(s store.UsageSpan) map[int]bool {
	prefix := strings.ToLower(s.Repo) + "#"
	if numbers := index[prefix+"loop:"+s.LoopID]; len(numbers) > 0 {
		return numbers
	}
	return index[prefix+"task:"+s.TaskID]
}

func usageProvider(item usageItem) string {
	if prefix, _, ok := strings.Cut(item.sum.Model, "/"); ok {
		return prefix
	}
	if name, _, _ := strings.Cut(item.sum.Subscription, ":"); name != "" {
		return name
	}
	return "unknown"
}

func (q ReeveUsageQuery) match(i usageItem) bool {
	s := i.span
	if q.Agent != "" && q.Agent != AgentSlotKey(s.AgentTaskID, s.Slot) && q.Agent != i.sum.Tool {
		return false
	}
	if q.Provider != "" && q.Provider != usageProvider(i) {
		return false
	}
	if q.Repo != "" && !strings.EqualFold(q.Repo, s.Repo) {
		return false
	}
	if q.Step != "" && q.Step != s.StepPath && !slices.ContainsFunc(s.Calls(), func(c store.UsageCall) bool { return c.StepPath == q.Step }) {
		return false
	}
	return q.Workflow == "" || slices.ContainsFunc(s.Calls(), func(c store.UsageCall) bool { return c.Workflow == q.Workflow })
}

// Supervision uses the report's event/rollup boundary, window shares and
// call chain. Only span sums contribute tokens. Traces supply timing alone.
func (r *TokenUsageReports) Supervision(ctx context.Context, q ReeveUsageQuery) (*supervisionUsage, error) {
	if q.Offset < 0 || q.PR < 0 || q.PR > 0 && !strings.Contains(q.Repo, "/") {
		return nil, fmt.Errorf("give owner/name with pr and a nonnegative offset")
	}
	to := time.Now()
	var err error
	if q.To != "" {
		to, err = time.Parse(time.RFC3339, q.To)
		if err != nil {
			return nil, err
		}
	}
	from := to.AddDate(0, 0, -7)
	if q.From != "" {
		from, err = time.Parse(time.RFC3339, q.From)
		if err != nil {
			return nil, err
		}
	}
	filters := map[string][]string{}
	for k, v := range map[string]string{UsageByRole: q.Role, UsageByRun: q.Run, UsageByModel: q.Model} {
		if v != "" {
			filters[k] = []string{v}
		}
	}
	query := UsageQuery{From: from, To: to, GroupBy: UsageByRun, Nested: UsageNestedRollup, Filter: filters, APIEquivalent: true}
	if err := query.Check(); err != nil {
		return nil, err
	}
	if err := r.checkRange(ctx, query); err != nil {
		return nil, err
	}
	view := usageView{q: query, names: r.names}
	spans, err := r.db.UsageSpans(ctx)
	if err != nil {
		return nil, err
	}
	items, err := r.items(ctx, view, spans)
	if err != nil {
		return nil, err
	}
	prs, err := r.db.ListWorkPRs(ctx)
	if err != nil {
		return nil, err
	}
	index := indexUsagePRs(prs)
	out := &supervisionUsage{From: from, To: to, Coverage: "Recorded requests only. Actual spend is unavailable. API equivalent uses list prices and is absent for incomplete pricing. Null timing means no matching trace on this page. Timing covers whole attempts and must not be summed across models. Only explicitly local providers count as local. Null local tokens means none identified."}
	type group struct {
		id              int64
		model, provider string
	}
	groups := map[group]*usageBreakdown{}
	var total UsageTotals
	for _, i := range items {
		if !q.match(i) {
			continue
		}
		s := i.span
		numbers := index.forSpan(s)
		if q.PR > 0 && !numbers[q.PR] {
			continue
		}
		if q.PR > 0 && len(numbers) > 1 {
			out.Ambiguous += i.sum.Requests
			continue
		}
		provider := usageProvider(i)
		k := group{i.sum.SpanID, i.sum.Model, provider}
		row := groups[k]
		if row == nil {
			row = &usageBreakdown{Role: s.Role, Agent: AgentSlotKey(s.AgentTaskID, s.Slot), Tool: i.sum.Tool, Provider: provider, Model: i.sum.Model, Repo: s.Repo, Run: s.RunID, Workflow: s.Workflow, Path: s.StepPath, Attempt: s.AttemptID, Execution: s.ExecutionID, Pass: s.Pass, Rework: s.Pass > 1}
			if len(numbers) == 1 {
				for n := range numbers {
					row.PR = n
				}
			}
			groups[k] = row
		}
		row.add(i)
		total.add(i)
	}
	if total.Requests > 0 {
		view.finish(&total)
		out.Total = &total
		out.MissingPrices = total.unpriced
	} else {
		out.Coverage = "No attributable requests in this window. Check capture, provider coverage and PR links. Actual spend unknown."
	}
	keys := make([]group, 0, len(groups))
	for k, row := range groups {
		if slices.Contains([]string{"local", "ollama", "llamacpp", "llama.cpp", "lmstudio"}, row.Provider) {
			if out.LocalTokens == nil {
				out.LocalTokens = new(int64)
			}
			*out.LocalTokens += row.Tokens
		}
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b group) int {
		if a.id != b.id {
			return int(a.id - b.id)
		}
		if a.model != b.model {
			return strings.Compare(a.model, b.model)
		}
		return strings.Compare(a.provider, b.provider)
	})
	if q.Offset > len(keys) {
		return nil, fmt.Errorf("offset out of range")
	}
	end := q.Offset + min(30, len(keys)-q.Offset)
	if end < len(keys) {
		out.Next = end
	}
	traces := map[string]map[string]AttemptTrace{}
	for _, k := range keys[q.Offset:end] {
		row := groups[k]
		view.finish(&row.UsageTotals)
		row.Unpriced = row.unpriced
		if row.Attempt != "" && row.Run != "" {
			if _, ok := traces[row.Run]; !ok && len(traces) < 4 {
				traces[row.Run] = map[string]AttemptTrace{}
				if trace, err := NewTraceReader(r.db).Trace(ctx, row.Run); err == nil {
					for _, step := range trace.Steps {
						for _, a := range step.Attempts {
							traces[row.Run][a.ID] = a
						}
					}
				}
			}
			if a, ok := traces[row.Run][row.Attempt]; ok {
				row.Number = a.Number
				row.Rework = row.Rework || a.Number > 1
				row.WallMS = &a.WallMS
				row.WorkingMS = &a.WorkingMS
			}
		}
		out.Rows = append(out.Rows, *row)
	}
	return out, nil
}
