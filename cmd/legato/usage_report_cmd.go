package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/service"
)

// usageFilterFlags are a flag for each of the report's groups.
func usageFilterFlags() []commandFlag {
	var flags []commandFlag
	for _, group := range service.UsageGroups() {
		flags = append(flags, valueFlag(group, "value", "Only usage of this "+group+" (several with commas; none for usage without one)"))
	}
	return flags
}

// runUsageReportCmd prints what agents' model requests used, as GET
// /api/report/usage answers it.
func runUsageReportCmd(args []string) int {
	const command = "usage.report"
	parsed, parseErr := parseCommandArgs(args, commandFlagSpecs("usage", "report"))
	jsonMode := parsed.Present["json"]
	if parseErr != nil {
		return renderCommandError(command, parseErr, jsonMode)
	}
	if len(parsed.Positionals) != 0 {
		return renderCommandError(command, usageError("unexpected_argument", "usage report accepts no positional arguments"), jsonMode)
	}
	values := url.Values{}
	for _, name := range append([]string{"from", "to", "group-by", "nested"}, service.UsageGroups()...) {
		if parsed.Present[name] {
			values.Set(strings.ReplaceAll(name, "-", "_"), parsed.Values[name])
		}
	}
	query, err := service.UsageQueryFrom(values, time.Now())
	if err != nil {
		return renderCommandError(command, usageError("invalid_report", err.Error()), jsonMode)
	}
	cfg, err := config.Load()
	if err != nil {
		return renderCommandError(command, &commandError{Code: "config_failed", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
	}
	db, err := openStore(cfg)
	if err != nil {
		return renderCommandError(command, &commandError{Code: "database_failed", Message: err.Error(), Exit: exitEnvironment}, jsonMode)
	}
	defer db.Close()
	report, err := service.NewTokenUsageReports(db).Report(context.Background(), query)
	if errors.Is(err, service.ErrUsageQuery) {
		return renderCommandError(command, usageError("invalid_report", err.Error()), jsonMode)
	}
	if err != nil {
		return renderCommandError(command, &commandError{Code: "usage_failed", Message: err.Error(), Exit: exitInternal}, jsonMode)
	}
	return writeCommandSuccess(command, report, formatUsageReport(report), jsonMode)
}

// formatUsageReport is the report as text: the totals, the headline, then a
// line per group.
func formatUsageReport(r *service.UsageReport) string {
	if r.Totals.Requests == 0 {
		return "No token usage in this range.\n"
	}
	var b strings.Builder
	writeUsageHeadline(&b, r)
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "%s\tTOKENS\tREQUESTS\tCACHE\tCOST\n", strings.ToUpper(r.GroupBy))
	for _, row := range r.Rows {
		label := row.Label
		if row.Detail != "" {
			label += "  " + clipText(row.Detail, 50)
		}
		writeUsageRow(w, label, row.UsageTotals)
		for _, v := range row.Versions {
			writeUsageRow(w, "  "+v.Label, v.UsageTotals)
		}
	}
	_ = w.Flush()
	return b.String()
}

func writeUsageRow(w io.Writer, label string, t service.UsageTotals) {
	cache := "-"
	if t.CacheHitRatio != nil {
		cache = fmt.Sprintf("%.0f%%", *t.CacheHitRatio*100)
	}
	fmt.Fprintf(w, "%s\t%s\t%d\t%s\t%s\n", label, shortTokens(t.Tokens), t.Requests, cache, rowDollars(t))
}

func writeUsageHeadline(b *strings.Builder, r *service.UsageReport) {
	fmt.Fprintf(b, "%s tokens in %d requests, about %s", shortTokens(r.Totals.Tokens), r.Totals.Requests, dollars(r.Totals.CostUSD))
	if r.Totals.Unpriced > 0 {
		fmt.Fprintf(b, " (%d requests of models with no price left out)", r.Totals.Unpriced)
	}
	b.WriteString("\n")
	if r.Totals.CacheHitRatio != nil {
		fmt.Fprintf(b, "Cache hits %.0f%%. ", *r.Totals.CacheHitRatio*100)
	}
	h := r.Headline
	fmt.Fprintf(b, "Review %s, build %s, other %s.\n", dollars(h.Review.CostUSD), dollars(h.Build.CostUSD), dollars(h.Other.CostUSD))
	if h.CostPerMergedPR != nil {
		fmt.Fprintf(b, "%s per merged pull request (%d merged).\n", dollars(*h.CostPerMergedPR), h.MergedPRs)
	}
	if h.Runs.Runs > 0 {
		fmt.Fprintf(b, "%d workflow runs: median %s, p90 %s.\n", h.Runs.Runs, dollars(h.Runs.MedianUSD), dollars(h.Runs.P90USD))
	}
	b.WriteString("\n")
}

// rowDollars is a cost, with a + when some requests have no price.
func rowDollars(t service.UsageTotals) string {
	if t.Unpriced == t.Requests {
		return "no price"
	}
	if t.Unpriced > 0 {
		return dollars(t.CostUSD) + "+"
	}
	return dollars(t.CostUSD)
}

func dollars(usd float64) string { return fmt.Sprintf("$%.2f", usd) }

func shortTokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1e3)
	}
	return fmt.Sprint(n)
}

func clipText(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
