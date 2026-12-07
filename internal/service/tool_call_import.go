package service

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"time"

	"github.com/cpave3/legato/internal/engine/claudebridge"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/engine/transcript"
)

// TranscriptToolCallsAdapter is the TranscriptToolCalls capability
// (LEG-907): the transcripts of the sessions the adapter launches are laid
// out so their tool calls can be read back, the layout the transcripts the
// token usage capture notes have (usage_transcripts). Claude Code declares
// it. The one-off import (ImportTranscriptToolCalls) fills only the
// executions of adapters that declare it; the others' past calls stay
// not_captured. Read by capability, never by a tool's name.
type TranscriptToolCallsAdapter interface {
	TranscriptToolCalls() bool
}

// readsTranscriptToolCalls is whether an adapter's transcripts can be read
// for their tool calls.
func readsTranscriptToolCalls(adapter AIToolAdapter) bool {
	reader, ok := adapter.(TranscriptToolCallsAdapter)
	return ok && reader.TranscriptToolCalls()
}

// Why the import passes over a transcript, an execution or a call.
const (
	// A transcript outside the agent tools' projects folders (an agent
	// names the path, and could name any file).
	ToolCallImportOutsideProjects = "outside_projects"
	// A transcript no longer there.
	ToolCallImportMissing = "missing"
	// A transcript that could not be read.
	ToolCallImportUnreadable = "unreadable"
	// An execution whose adapter does not declare TranscriptToolCalls.
	ToolCallImportNoCapability = "no_capability"
	// An execution whose calls are captured from its native stream.
	ToolCallImportNativeCapture = "native_capture"
	// An execution still running: its own capture follows it, and its
	// transcript is still being written.
	ToolCallImportRunning = "running"
	// An execution Legato no longer has.
	ToolCallImportNoExecution = "no_execution"
	// A call made before the first execution its transcript was live in:
	// not Legato's.
	ToolCallImportBeforeExecution = "before_execution"
	// A call of a managed hook's own session, which is not the agent's.
	ToolCallImportHookSession = "hook_session"
)

// ToolCallImportReport is what an import read, filled and passed over,
// each passed-over count by its reason.
type ToolCallImportReport struct {
	TranscriptsRead int `json:"transcripts_read"`
	CallsRead       int `json:"calls_read"`
	// UnreadableLines are lines of the transcripts read that could not be
	// read; an execution they may have held calls of is captured partial.
	UnreadableLines  int `json:"unreadable_lines"`
	ExecutionsFilled int `json:"executions_filled"`
	// CallsImported are the calls written to the executions filled;
	// CallsAdded those of them that were not there before (none when the
	// import runs again on the same transcripts).
	CallsImported      int            `json:"calls_imported"`
	CallsAdded         int            `json:"calls_added"`
	SkippedTranscripts map[string]int `json:"skipped_transcripts"`
	SkippedExecutions  map[string]int `json:"skipped_executions"`
	SkippedCalls       map[string]int `json:"skipped_calls"`
}

// ToolCallImportOptions are what the import reads.
type ToolCallImportOptions struct {
	Store *store.Store
	// Adapters are the agent adapters by name (an execution's agent_kind).
	Adapters map[string]AIToolAdapter
	// Roots are the agent tools' folders whose projects a transcript must
	// be in, as for the token usage capture.
	Roots []string
}

// importedExecution is what the import gathered for one execution.
type importedExecution struct {
	calls      []store.AgentToolCall
	unreadable bool
}

// ImportTranscriptToolCalls is the one-off backfill of tool calls (LEG-907):
// it reads the transcripts the token usage capture knows of (read only),
// gives each call to the execution live in its transcript when it started,
// as that capture gives requests, and writes the calls of each ended
// execution whose adapter declares TranscriptToolCalls with source
// transcript and a capture record. It never replaces a native capture, and
// running it again changes nothing.
func ImportTranscriptToolCalls(ctx context.Context, opts ToolCallImportOptions) (ToolCallImportReport, error) {
	report := ToolCallImportReport{SkippedTranscripts: map[string]int{}, SkippedExecutions: map[string]int{}, SkippedCalls: map[string]int{}}
	transcripts, err := opts.Store.LiveUsageTranscripts(ctx, time.Time{})
	if err != nil {
		return report, err
	}
	roots := resolvedProjects(opts.Roots)
	gathered := map[string]*importedExecution{}
	for _, t := range transcripts {
		if ctx.Err() != nil {
			return report, ctx.Err()
		}
		if !inProjects(t.Path, roots) {
			if _, err := os.Lstat(t.Path); errors.Is(err, os.ErrNotExist) {
				report.SkippedTranscripts[ToolCallImportMissing]++
			} else {
				report.SkippedTranscripts[ToolCallImportOutsideProjects]++
			}
			continue
		}
		files := append([]string{t.Path}, transcript.SubagentFiles(t.Path)...)
		for _, file := range files {
			if file != t.Path && !inProjects(file, roots) {
				report.SkippedTranscripts[ToolCallImportOutsideProjects]++
				continue
			}
			read, err := transcript.ReadToolCalls(file)
			switch {
			case errors.Is(err, transcript.ErrNotFound):
				report.SkippedTranscripts[ToolCallImportMissing]++
				continue
			case err != nil:
				report.SkippedTranscripts[ToolCallImportUnreadable]++
				continue
			}
			report.TranscriptsRead++
			report.CallsRead += len(read.Calls)
			report.UnreadableLines += read.Unreadable
			gatherToolCalls(gathered, t.Runs, read, &report)
		}
	}

	ids := make([]string, 0, len(gathered))
	for id := range gathered {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if ctx.Err() != nil {
			return report, ctx.Err()
		}
		found := gathered[id]
		if reason, err := importSkip(ctx, opts, id); err != nil {
			return report, err
		} else if reason != "" {
			report.SkippedExecutions[reason]++
			report.SkippedCalls[reason] += len(found.calls)
			continue
		}
		execution, err := opts.Store.GetExecution(ctx, id)
		if err != nil {
			return report, err
		}
		partial := ""
		if found.unreadable {
			partial = store.ToolCaptureUnreadableLines
		}
		added, err := opts.Store.ImportTranscriptToolCalls(ctx, id, found.calls, execution.StartedAt, partial)
		if errors.Is(err, store.ErrNativeToolCapture) {
			report.SkippedExecutions[ToolCallImportNativeCapture]++
			report.SkippedCalls[ToolCallImportNativeCapture] += len(found.calls)
			continue
		}
		if err != nil {
			return report, err
		}
		report.ExecutionsFilled++
		report.CallsImported += len(found.calls)
		report.CallsAdded += added
	}
	return report, nil
}

// gatherToolCalls gives each call of a transcript to the execution live in
// it when the call started. Every execution the transcript was live in is
// gathered, one that made no call too: its calls are known, and are none.
func gatherToolCalls(gathered map[string]*importedExecution, runs []store.UsageTranscriptRun, read transcript.ToolCallRead, report *ToolCallImportReport) {
	for _, run := range runs {
		if run.Hook != "" {
			continue
		}
		found := gathered[run.ExecutionID]
		if found == nil {
			found = &importedExecution{}
			gathered[run.ExecutionID] = found
		}
		// A line that could not be read may have held a call of any
		// execution the transcript was live in.
		found.unreadable = found.unreadable || read.Unreadable > 0
	}
	for _, call := range read.Calls {
		run, ok := executionRunAt(runs, call.StartedAt)
		switch {
		case !ok:
			report.SkippedCalls[ToolCallImportBeforeExecution]++
		case run.Hook != "":
			report.SkippedCalls[ToolCallImportHookSession]++
		default:
			found := gathered[run.ExecutionID]
			found.calls = append(found.calls, transcriptToolCall(call))
		}
	}
}

// importSkip is why an execution is not filled, "" when it may be.
func importSkip(ctx context.Context, opts ToolCallImportOptions, executionID string) (string, error) {
	execution, err := opts.Store.GetExecution(ctx, executionID)
	if errors.Is(err, store.ErrNotFound) {
		return ToolCallImportNoExecution, nil
	}
	if err != nil {
		return "", err
	}
	if !readsTranscriptToolCalls(opts.Adapters[execution.AgentKind]) {
		return ToolCallImportNoCapability, nil
	}
	if execution.EndedAt == nil {
		return ToolCallImportRunning, nil
	}
	capture, err := opts.Store.GetToolCapture(ctx, executionID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	if capture != nil && capture.BeganMs != nil && capture.Source != store.ToolCallSourceTranscript {
		return ToolCallImportNativeCapture, nil
	}
	return "", nil
}

// transcriptToolCall is a transcript's call as the store keeps it, named
// and hashed as the session's bridge reports the same call on its native
// stream, so imported and native rows read alike.
func transcriptToolCall(call transcript.ToolCall) store.AgentToolCall {
	var input map[string]any
	_ = json.Unmarshal(call.Input, &input)
	name, args := claudebridge.NativeToolCall(call.Name, input)
	var encoded json.RawMessage
	if args != nil {
		encoded, _ = json.Marshal(args)
	}
	row := store.AgentToolCall{CallID: call.ID, RawName: call.Name, Subagent: call.Subagent, Source: store.ToolCallSourceTranscript}
	row.Name, row.MCPServer = NormalizeToolName(name)
	row.ArgsHash, row.ArgsSize = ToolCallArgsDigest(encoded)
	row.Path = ToolCallPath(row.Name, encoded)
	if !call.StartedAt.IsZero() {
		started := call.StartedAt.UnixMilli()
		row.StartedMs = &started
	}
	switch {
	case !call.Answered:
		// The execution ended without the call's result in its transcript.
		row.Outcome = store.ToolCallUnknown
	case call.Failed:
		row.Outcome = store.ToolCallError
	default:
		row.Outcome = store.ToolCallOK
	}
	if call.Answered && !call.EndedAt.IsZero() {
		ended := call.EndedAt.UnixMilli()
		row.EndedMs = &ended
	}
	return row
}
