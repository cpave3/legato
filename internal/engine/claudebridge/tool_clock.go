package claudebridge

import (
	"time"

	"github.com/cpave3/legato/internal/leaf/toolclock"
)

// toolReportEvery is how often a bridge reports its agent's tool calls.
const toolReportEvery = 30 * time.Second

// newToolClock follows the agent's tool calls for onTools, nil for nobody.
func newToolClock(onTools func(toolclock.Report)) *toolclock.Clock {
	if onTools == nil {
		return nil
	}
	return toolclock.New(toolReportEvery, onTools)
}

// followTools tells the clock of the tool calls among native events.
func followTools(clock *toolclock.Clock, events []nativeEvent, now time.Time) {
	if clock == nil {
		return
	}
	for _, event := range events {
		id, _ := event["callId"].(string)
		switch event["type"] {
		case "tool_call_start":
			clock.Start(id, now)
		case "tool_call_result", "tool_call_error":
			clock.End(id, now)
		case "run_finished":
			clock.Reset(now)
		}
	}
}
