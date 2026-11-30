package service

import (
	"cmp"
	"fmt"
	"net/url"
	"slices"
	"strconv"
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
		if !slices.Contains([]string{"from", "to", "group_by", "nested", "api_equivalent"}, name) && !slices.Contains(groups, name) {
			return UsageQuery{}, fmt.Errorf("%w: no parameter %q", ErrUsageQuery, name)
		}
	}
	q := UsageQuery{GroupBy: cmp.Or(values.Get("group_by"), UsageByWorkflow), Nested: cmp.Or(values.Get("nested"), UsageNestedRollup), Filter: usageFilters(values)}
	var err error
	if text := values.Get("api_equivalent"); text != "" {
		if q.APIEquivalent, err = strconv.ParseBool(text); err != nil {
			return UsageQuery{}, fmt.Errorf("%w: api_equivalent %q is not true or false", ErrUsageQuery, text)
		}
	}
	if q.From, q.To, err = usageRange(values, q.Filter, now); err != nil {
		return UsageQuery{}, err
	}
	return q, q.Check()
}

// usageFilters are the values asked for in each group.
func usageFilters(values url.Values) map[string][]string {
	filters := map[string][]string{}
	for _, group := range UsageGroups() {
		for _, value := range strings.Split(values.Get(group), ",") {
			if value = strings.TrimSpace(value); value != "" {
				filters[group] = append(filters[group], value)
			}
		}
	}
	return filters
}

// usageRange is the range asked for, else the default.
func usageRange(values url.Values, filters map[string][]string, now time.Time) (from, to time.Time, err error) {
	local := now.Local()
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.Local)
	from, to = today.AddDate(0, 0, 1-usageDefaultDays), today.AddDate(0, 0, 1)
	for _, group := range []string{UsageByRun, UsageByLoop, UsageByExecution, UsageByAgent, UsageByTask} {
		if len(filters[group]) > 0 {
			from = time.Time{}
		}
	}
	if text := values.Get("from"); text != "" {
		if from, _, err = usageTime(text); err != nil {
			return from, to, err
		}
	}
	if text := values.Get("to"); text != "" {
		day := false
		if to, day, err = usageTime(text); day {
			to = to.AddDate(0, 0, 1)
		}
	}
	return from, to, err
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
