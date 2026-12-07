package cli

import (
	"fmt"
	"sort"
	"strings"

	"github.com/cpave3/legato/internal/service"
)

// ToolCallImportText is legato eval import-tool-calls's text: what was
// read, what was filled, and what was passed over, by reason.
func ToolCallImportText(r service.ToolCallImportReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Read %s with %s", plural(r.TranscriptsRead, "transcript"), plural(r.CallsRead, "tool call"))
	if r.UnreadableLines > 0 {
		fmt.Fprintf(&b, " (%s could not be read)", plural(r.UnreadableLines, "line"))
	}
	fmt.Fprintf(&b, ".\n%s filled with %s, %d of them new.\n", plural(r.ExecutionsFilled, "execution"), plural(r.CallsImported, "call"), r.CallsAdded)
	for _, skipped := range []struct {
		what    string
		reasons map[string]int
	}{{"transcript", r.SkippedTranscripts}, {"execution", r.SkippedExecutions}, {"call", r.SkippedCalls}} {
		reasons := make([]string, 0, len(skipped.reasons))
		for reason := range skipped.reasons {
			reasons = append(reasons, reason)
		}
		sort.Strings(reasons)
		for _, reason := range reasons {
			fmt.Fprintf(&b, "Skipped %s: %s\n", plural(skipped.reasons[reason], skipped.what), reason)
		}
	}
	return b.String()
}
