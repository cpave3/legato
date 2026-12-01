package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/cpave3/legato/internal/service"
)

// What `legato work list` and `show` print. --json is the answer as it came:
// the operator's is the API's, an agent's the less it may read.

// workListing is an answer to work.list, the operator's or an agent's.
type workListing struct {
	service.WorkView
	Own    *service.WorkItem   `json:"own"`
	Others []service.WorkBrief `json:"others"`
}

func runWorkListContract(args []string) int {
	return runWorkRead("list", args, func(raw json.RawMessage) (string, error) {
		var listing workListing
		err := json.Unmarshal(raw, &listing)
		return listing.text(), err
	})
}

func runWorkShowContract(args []string) int {
	return runWorkRead("show", args, func(raw json.RawMessage) (string, error) {
		var item service.WorkItemView
		err := json.Unmarshal(raw, &item)
		return workItemText(item), err
	})
}

func runWorkRead(verb string, args []string, text func(json.RawMessage) (string, error)) int {
	c, err := parseWorkCall(verb, args)
	if err == nil {
		_, laneErr := service.ParseWorkLane(c.in.Lane)
		if laneErr != nil {
			err = usageError("lane_invalid", laneErr.Error())
		}
	}
	var raw json.RawMessage
	if err == nil {
		err = c.do(&raw)
	}
	var said string
	if err == nil {
		var readErr error
		if said, readErr = text(raw); readErr != nil {
			err = workError("", readErr.Error())
		}
	}
	if err != nil {
		return renderCommandError(c.command, err, c.json())
	}
	return writeCommandSuccess(c.command, raw, said, c.json())
}

// workLaneTitles are the lanes' headings, in the order they are read.
var workLaneTitles = []struct{ lane, title string }{
	{service.WorkLaneNeedsYou, "Needs you"}, {service.WorkLaneStalled, "Stalled"}, {service.WorkLaneBlocked, "Blocked"},
	{service.WorkLaneMoving, "Moving"}, {service.WorkLaneDone, "Done today"},
}

func (l workListing) text() string {
	lines := []string{asOfText(l.AsOf, l.Sources)}
	for _, lane := range workLaneTitles {
		items := slices.DeleteFunc(slices.Clone(l.Items), func(item service.WorkItem) bool { return item.Lane != lane.lane })
		if len(items) == 0 {
			continue
		}
		if lane.lane == service.WorkLaneNeedsYou {
			l.rank(items)
		}
		lines = append(lines, fmt.Sprintf("%s (%d)", lane.title, l.Lanes[lane.lane]))
		for _, item := range items {
			lines = append(lines, "  "+workItemLine(item))
		}
	}
	if l.Own != nil {
		lines = append(lines, "Yours: "+workItemLine(*l.Own))
	}
	for _, other := range l.Others {
		lines = append(lines, "  "+plainLine(fmt.Sprintf("%s · %s [%s]", other.Key, words(other.State), other.Title)))
	}
	if len(lines) == 1 {
		lines = append(lines, "No work items.")
	}
	return strings.Join(lines, "\n")
}

// rank puts Needs you in its rank, what is last known after.
func (l workListing) rank(items []service.WorkItem) {
	at := func(item service.WorkItem) int {
		return slices.Index(slices.Concat(l.NeedsYou.Items, l.NeedsYou.MayNeedYou), item.TaskID)
	}
	slices.SortStableFunc(items, func(a, b service.WorkItem) int { return cmp.Compare(at(a), at(b)) })
}

// workItemLine is a work item on one line: its key and state, its decision's
// verb, its reason and its title.
func workItemLine(item service.WorkItem) string {
	line := fmt.Sprintf("%s · %s", item.Key, words(item.State))
	if item.Decision != nil {
		line += " · " + item.Decision.Verb
		if item.Decision.LastKnown {
			line += " (last known)"
		}
	}
	if item.Reason != "" {
		line += ": " + item.Reason
	}
	return plainLine(line + " [" + item.Title + "]")
}

func workItemText(item service.WorkItemView) string {
	// Another's item is its key, title and state.
	if item.Rule == "" {
		return plainLine(fmt.Sprintf("%s · %s [%s]", item.Key, words(item.State), item.Title))
	}
	lines := []string{plainLine(item.Key + " · " + item.Title), asOfText(item.AsOf, item.Sources),
		plainLine(fmt.Sprintf("State: %s (%s): %s", words(item.State), item.Rule, item.Reason))}
	if item.Decision != nil {
		lines = append(lines, plainLine("Decision: "+item.Decision.Verb+" ("+item.Decision.Target+")"))
	}
	if item.Stall != nil && item.Stall.Nudge != nil {
		lines = append(lines, plainLine("Nudge: "+item.Stall.Nudge.Label))
	}
	for _, condition := range item.Conditions {
		lines = append(lines, plainLine(fmt.Sprintf("Waits for %s (%s)", condition.Label, condition.Source)))
	}
	if item.Unblocks.Count > 0 {
		lines = append(lines, fmt.Sprintf("Unblocks: %d", item.Unblocks.Count))
	}
	for _, change := range item.History[:min(len(item.History), 10)] {
		lines = append(lines, plainLine(fmt.Sprintf("%s %s → %s: %s", change.At, cmp.Or(words(change.FromState), "new"), words(change.ToState), change.Reason)))
	}
	return strings.Join(lines, "\n")
}

// asOfText says when the answer was true, and which sources are behind.
func asOfText(at time.Time, sources []service.WorkSource) string {
	var behind []string
	for _, source := range sources {
		if source.Behind {
			behind = append(behind, source.Name)
		}
	}
	said := "As of " + at.UTC().Format("2006-01-02 15:04:05 UTC")
	if at.IsZero() {
		said = "Not worked out yet"
	}
	if len(behind) > 0 {
		said += " (behind: " + strings.Join(behind, ", ") + ")"
	}
	return said
}

func words(state string) string { return strings.ReplaceAll(state, "_", " ") }

// plainLine is text on one line, without what a terminal would act on.
func plainLine(text string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && !unicode.IsSpace(r) || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, text)), " ")
}
