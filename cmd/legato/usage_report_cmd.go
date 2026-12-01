package main

import (
	"cmp"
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
	if parsed.Present["api-equivalent"] {
		values.Set("api_equivalent", "true")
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
	report, err := service.NewTokenUsageReports(db, cfg.ClaudeAccounts...).Report(context.Background(), query)
	if errors.Is(err, service.ErrUsageQuery) {
		return renderCommandError(command, usageError("invalid_report", err.Error()), jsonMode)
	}
	if err != nil {
		return renderCommandError(command, &commandError{Code: "usage_failed", Message: err.Error(), Exit: exitInternal}, jsonMode)
	}
	return writeCommandSuccess(command, report, formatUsageReport(report, query.APIEquivalent), jsonMode)
}

// formatUsageReport is the report as text: the totals, the headline, then a
// line per group.
func formatUsageReport(r *service.UsageReport, priced bool) string {
	if r.Totals.Requests == 0 {
		return "No token usage in this range.\n"
	}
	var b strings.Builder
	writeUsageHeadline(&b, r)
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "%s\tTOKENS\tINPUT\tOUTPUT\tCACHE READ\tCACHE WRITE\tCACHE HITS\tREQUESTS\tSUBSCRIPTION SHARE", strings.ToUpper(r.GroupBy))
	if priced {
		fmt.Fprint(w, "\tAPI-EQUIVALENT")
	}
	fmt.Fprintln(w)
	for _, row := range r.Rows {
		label := row.Label
		if row.Detail != "" {
			label += "  " + clipText(row.Detail, 50)
		}
		writeUsageRow(w, label, row.UsageTotals, priced)
		for _, v := range row.Versions {
			writeUsageRow(w, "  "+v.Label, v.UsageTotals, priced)
		}
	}
	_ = w.Flush()
	return b.String()
}

func writeUsageRow(w io.Writer, label string, t service.UsageTotals, priced bool) {
	cache := "-"
	if t.CacheHitRatio != nil {
		cache = fmt.Sprintf("%.0f%%", *t.CacheHitRatio*100)
	}
	fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%d\t%s", label, shortTokens(t.Tokens), shortTokens(t.InputTokens), shortTokens(t.OutputTokens),
		shortTokens(t.CacheReadTokens), shortTokens(t.CacheWriteTokens), cache, t.Requests, cmp.Or(strings.Join(shareWords(t), ", "), "-"))
	if priced {
		usd := "-"
		if t.APIEquivalentUSD != nil {
			usd = fmt.Sprintf("$%.2f", *t.APIEquivalentUSD)
		}
		fmt.Fprintf(w, "\t%s", usd)
	}
	fmt.Fprintln(w)
}

// shareWords are the shares of the subscriptions' windows: "3.1% of Claude ·
// Work weekly".
func shareWords(t service.UsageTotals) []string {
	var words []string
	for _, sub := range t.Subscriptions {
		for _, w := range sub.Windows {
			words = append(words, fmt.Sprintf("%s of %s %s", percentText(w.Percent), sub.Name, w.Label))
		}
	}
	return words
}

// percentText is a share of a window to a tenth of a point.
func percentText(percent float64) string {
	switch {
	case percent < 0.1:
		return "<0.1%"
	case percent < 10:
		return fmt.Sprintf("%.1f%%", percent)
	}
	return fmt.Sprintf("%.0f%%", percent)
}

func writeUsageHeadline(b *strings.Builder, r *service.UsageReport) {
	t := r.Totals
	fmt.Fprintf(b, "%s tokens in %d requests: %s input, %s output, %s cache read, %s cache write.\n", shortTokens(t.Tokens), t.Requests,
		shortTokens(t.InputTokens), shortTokens(t.OutputTokens), shortTokens(t.CacheReadTokens), shortTokens(t.CacheWriteTokens))
	if t.CacheHitRatio != nil {
		fmt.Fprintf(b, "Cache hits %.0f%%. ", *t.CacheHitRatio*100)
	}
	h := r.Headline
	fmt.Fprintf(b, "Review %s, build %s, other %s.\n", shortTokens(h.Review.Tokens), shortTokens(h.Build.Tokens), shortTokens(h.Other.Tokens))
	if h.TokensPerMergedPR != nil {
		fmt.Fprintf(b, "%s per merged pull request (%d merged).\n", shortTokens(*h.TokensPerMergedPR), h.MergedPRs)
	}
	if h.Runs.Runs > 0 {
		fmt.Fprintf(b, "%d workflow runs: median %s, p90 %s.\n", h.Runs.Runs, shortTokens(h.Runs.MedianTokens), shortTokens(h.Runs.P90Tokens))
	}
	for _, words := range shareWords(t) {
		fmt.Fprintf(b, "Used %s.\n", words)
	}
	b.WriteString("\n")
}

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
