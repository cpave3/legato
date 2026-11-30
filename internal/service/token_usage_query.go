package service

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"
)

// usageDefaultDays is how many days, today included, a report covers when it
// names no from.
const usageDefaultDays = 7

// UsageQueryFrom reads a report's query as the API and the CLI take it: from
// and to (a local day, to included, or an RFC 3339 time), group_by, nested,
// and a filter for each group (values separated by commas). Without from it
// covers the last 7 days, or all that is kept when it is of named runs,
// loops, executions, agents or tasks.
func UsageQueryFrom(values url.Values, now time.Time) (UsageQuery, error) {
	groups := UsageGroups()
	for name := range values {
		if !slices.Contains([]string{"from", "to", "group_by", "nested"}, name) && !slices.Contains(groups, name) {
			return UsageQuery{}, fmt.Errorf("%w: no parameter %q", ErrUsageQuery, name)
		}
	}
	q := UsageQuery{GroupBy: values.Get("group_by"), Nested: values.Get("nested"), Filter: map[string][]string{}}
	if q.GroupBy == "" {
		q.GroupBy = UsageByWorkflow
	}
	if q.Nested == "" {
		q.Nested = UsageNestedRollup
	}
	whole := false
	for _, group := range groups {
		for _, value := range strings.Split(values.Get(group), ",") {
			if value = strings.TrimSpace(value); value != "" {
				q.Filter[group] = append(q.Filter[group], value)
				whole = whole || slices.Contains([]string{UsageByRun, UsageByLoop, UsageByExecution, UsageByAgent, UsageByTask}, group)
			}
		}
	}
	local := now.Local()
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.Local)
	q.To = today.AddDate(0, 0, 1)
	if !whole {
		q.From = today.AddDate(0, 0, 1-usageDefaultDays)
	}
	var err error
	if from := values.Get("from"); from != "" {
		if q.From, _, err = usageTime(from); err != nil {
			return UsageQuery{}, err
		}
	}
	if to := values.Get("to"); to != "" {
		day := false
		if q.To, day, err = usageTime(to); err != nil {
			return UsageQuery{}, err
		}
		if day {
			q.To = q.To.AddDate(0, 0, 1)
		}
	}
	return q, q.Check()
}

func usageTime(text string) (at time.Time, day bool, err error) {
	if at, err = time.ParseInLocation(time.DateOnly, text, time.Local); err == nil {
		return at, true, nil
	}
	if at, err = time.Parse(time.RFC3339, text); err == nil {
		return at, false, nil
	}
	return time.Time{}, false, fmt.Errorf("%w: %q is neither a day (2026-11-30) nor an RFC 3339 time", ErrUsageQuery, text)
}
