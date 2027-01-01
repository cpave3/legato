// Package pibridge serves one Pi coding agent (`pi --mode rpc`) session to
// Legato in the native agent HTTP+SSE protocol Legato speaks to Chimera,
// Claude Code, Codex, and ACP bridges.
//
// Pi runs as a child process speaking LF-delimited JSONL RPC on stdin and
// stdout; stderr is Pi's diagnostic log. The bridge inspects initial state
// (and hydrates prior history on resume), routes messages/steering/abort/
// compaction/model changes to Pi, maps extension_ui_request dialogs to native
// permissions and questions, and streams conversation and tool activity over
// SSE. It knows nothing of Legato's store or services.
package pibridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/cpave3/legato/internal/leaf/evalsession"
	"github.com/cpave3/legato/internal/leaf/jsonreply"
	"github.com/cpave3/legato/internal/leaf/replaystream"
	"github.com/cpave3/legato/internal/leaf/toolclock"
)

// The activities a bridge reports.
const (
	ActivityWorking = "working"
	ActivityWaiting = "waiting"
	ActivityIdle    = "idle"
)

// IdentityError means the host could not record Pi's session ID.
type IdentityError struct{ Err error }

func (e *IdentityError) Error() string { return e.Err.Error() }
func (e *IdentityError) Unwrap() error { return e.Err }

// Opened describes the Pi session once Start has queried its initial state.
type Opened struct {
	SessionID   string
	SessionFile string
	CWD         string
	Resumed     bool
}

// Stop describes a cleanly ended Pi turn for managed Stop hooks.
type Stop struct {
	SessionID            string
	CWD                  string
	Seq                  int
	ContinuationActive   bool
	LastAssistantMessage string
}

// StopDecision is returned by Options.StopGate.
type StopDecision struct {
	Block  bool
	Reason string
}

// UsageReport carries one assistant model request's token usage from Pi.
type UsageReport struct {
	RequestID         string
	At                time.Time
	Model             string
	InputTokens       int64
	OutputTokens      int64
	CachedInputTokens int64
	Compaction        bool
}

// Options configures a Pi RPC Bridge.
type Options struct {
	Eval         *evalsession.Plan
	OnEval       func(evalsession.Report) error
	OnToolResult func() error
	Quaver       bool // Require the session extension before accepting work.
	TaskID       string
	Token        string
	CWD          string
	AgentInput   io.WriteCloser
	AgentOutput  io.Reader
	// Resumed says Pi was launched with --session <id> to resume a saved
	// conversation; Start hydrates its history via get_messages.
	Resumed bool
	// Prompt is an optional initial prompt sent once Start completes (fresh
	// sessions only).
	Prompt string

	OnIdentity    func(sessionID, cwd string) error
	OnActivity    func(activity string)
	OnTurnEnded   func(reason string)
	OnUserMessage func(text string)
	OnTools       func(toolclock.Report)
	OnUsage       func(UsageReport)
	OnEvent       func(map[string]any)
	OnSessionOpen func(ctx context.Context, opened Opened) string
	OnTurnStart   func()
	StopGate      func(ctx context.Context, stop Stop) StopDecision
	Now           func() time.Time
}

// Bridge drives one `pi --mode rpc` subprocess and serves Legato's native
// HTTP+SSE agent protocol.
type Bridge struct {
	eval  evalState
	opts  Options
	conn  *conn
	now   func() time.Time
	tools *toolclock.Clock

	ctx    context.Context
	cancel context.CancelFunc

	closeOnce sync.Once
	closed    chan struct{}
	ended     chan struct{}
	endErr    error

	activities chan string
	activityWG sync.WaitGroup

	mu         sync.Mutex
	session    *session
	stream     *replaystream.Stream
	started    bool
	activity   string
	gateCancel context.CancelFunc
	stops      int
	continuing bool
	usageSeq   int
	// settling says finishSettled is fetching final stats before it
	// publishes run_finished. While it holds, deliveries are held and a
	// new turn's session_started is deferred, so run_finished can never
	// land after the next turn has begun.
	settling      bool
	deferredStart bool
}

// New creates a Bridge over Pi's stdin and stdout. Call Start to initialize.
func New(opts Options) *Bridge {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	ctx, cancel := context.WithCancel(context.Background())
	b := &Bridge{
		opts:       opts,
		conn:       newConn(opts.AgentInput),
		now:        now,
		tools:      toolclock.New(toolclock.Every, opts.OnTools),
		ctx:        ctx,
		cancel:     cancel,
		closed:     make(chan struct{}),
		ended:      make(chan struct{}),
		activities: make(chan string, 64),
		session:    newSession(opts.CWD),
		stream:     replaystream.New(randomHex(4), replayLimit, subscriberBuffer),
	}
	b.activityWG.Add(1)
	go b.reportActivities()
	go b.read()
	return b
}

const callTimeout = 30 * time.Second

// Start queries Pi's state, models, thinking levels, commands, and (when
// resuming) prior messages, records the session identity, and delivers any
// held/initial prompt.
func (b *Bridge) Start(ctx context.Context) error {
	callCtx, stop := context.WithTimeout(ctx, callTimeout)
	defer stop()

	var state struct {
		Model         *piModel `json:"model"`
		ThinkingLevel string   `json:"thinkingLevel"`
		IsStreaming   bool     `json:"isStreaming"`
		IsCompacting  bool     `json:"isCompacting"`
		SessionFile   string   `json:"sessionFile"`
		SessionID     string   `json:"sessionId"`
	}
	if err := b.conn.call(callCtx, "get_state", nil, &state); err != nil {
		return b.failed(fmt.Errorf("starting Pi: %w", err))
	}
	if state.SessionID == "" {
		return b.failed(errors.New("Pi started without a session ID"))
	}

	if b.opts.Eval != nil {
		if err := b.checkEvalModel(state.Model); err != nil {
			return b.failed(err)
		}
		if state.IsStreaming || state.IsCompacting || b.opts.Resumed {
			return b.failed(errors.New("controlled trial requires a fresh idle session"))
		}
		b.mu.Lock()
		b.eval.report = evalsession.Report{Requested: b.opts.Eval.ContextWindow, Capacity: state.Model.LegatoCapacity, Observed: state.Model.ContextWindow, Reserve: max(8192, state.Model.MaxTokens) + 2048, Compactions: []evalsession.Compaction{}}
		b.mu.Unlock()
	}
	var modelsResp struct {
		Models []piModel `json:"models"`
	}
	_ = b.conn.call(callCtx, "get_available_models", nil, &modelsResp)

	var levelsResp struct {
		Levels []string `json:"levels"`
	}
	_ = b.conn.call(callCtx, "get_available_thinking_levels", nil, &levelsResp)

	cmdsResp, err := b.extensionCommands(callCtx)
	if err != nil {
		return b.failed(err)
	}
	var statsResp struct {
		ContextUsage *struct {
			Tokens        *int `json:"tokens"`
			ContextWindow int  `json:"contextWindow"`
		} `json:"contextUsage"`
	}
	_ = b.conn.call(callCtx, "get_session_stats", nil, &statsResp)

	var rawMessages []json.RawMessage
	if b.opts.Resumed {
		var msgsResp struct {
			Messages []json.RawMessage `json:"messages"`
		}
		if err := b.conn.call(callCtx, "get_messages", nil, &msgsResp); err != nil {
			// A resume that cannot read its history must not pass as one
			// with an empty conversation.
			return b.failed(fmt.Errorf("resuming the conversation: reading its history: %w", err))
		}
		rawMessages = msgsResp.Messages
	}

	b.mu.Lock()
	b.session.id = state.SessionID
	b.session.sessionFile = state.SessionFile
	b.session.running = state.IsStreaming
	b.session.compacting = state.IsCompacting
	if state.Model != nil {
		b.session.model = *state.Model
		if state.Model.ContextWindow > 0 {
			b.session.context.window = state.Model.ContextWindow
		}
	}
	b.session.models = modelsResp.Models
	b.session.thinkingLevel = state.ThinkingLevel
	b.session.thinkingLevels = levelsResp.Levels
	for _, c := range cmdsResp.Commands {
		if c.Source == "skill" {
			name := strings.TrimPrefix(c.Name, "skill:")
			b.session.skills = append(b.session.skills, skillInfo{Name: name, Description: c.Description, Source: "pi"})
		} else {
			b.session.commands = append(b.session.commands, commandInfo{Name: c.Name, Description: c.Description, Source: c.Source})
		}
	}
	if statsResp.ContextUsage != nil {
		b.session.applyUsage(statsResp.ContextUsage.Tokens, statsResp.ContextUsage.ContextWindow)
	}
	if len(rawMessages) > 0 {
		b.session.hydrateMessages(rawMessages)
	}
	b.started = true
	id, file, cwd := b.session.id, b.session.sessionFile, b.session.cwd
	b.mu.Unlock()

	if b.opts.OnIdentity != nil {
		if err := b.opts.OnIdentity(id, cwd); err != nil {
			return &IdentityError{Err: fmt.Errorf("saving Pi session %s for resume: %w", id, err)}
		}
	}

	if b.opts.OnSessionOpen != nil {
		if extra := b.opts.OnSessionOpen(b.ctx, Opened{SessionID: id, SessionFile: file, CWD: cwd, Resumed: b.opts.Resumed}); extra != "" {
			b.mu.Lock()
			b.session.appended = append([]string{extra}, b.session.appended...)
			b.mu.Unlock()
		}
	}

	var toSend []string
	if b.opts.Prompt != "" && !b.opts.Resumed {
		b.mu.Lock()
		b.publish(b.session.userMessage(b.opts.Prompt, true))
		b.mu.Unlock()
		toSend = append(toSend, b.opts.Prompt)
	}
	b.mu.Lock()
	held := b.session.held
	b.session.held = nil
	b.mu.Unlock()
	toSend = append(toSend, held...)
	if len(toSend) > 0 {
		b.submitPrompt(strings.Join(toSend, "\n\n"), false)
	}
	return nil
}

func (b *Bridge) failed(err error) error {
	b.mu.Lock()
	b.publish([]nativeEvent{{"type": "error", "error": err.Error()}})
	b.mu.Unlock()
	return err
}

// SessionID returns Pi's session ID once Start has completed.
func (b *Bridge) SessionID() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.session.id
}

// SessionFile returns Pi's session JSONL path once Start has completed.
func (b *Bridge) SessionFile() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.session.sessionFile
}

// Ended is closed when Pi's stdout has closed.
func (b *Bridge) Ended() <-chan struct{} { return b.ended }

// Err returns why Pi's stdout closed.
func (b *Bridge) Err() error {
	select {
	case <-b.ended:
		return b.endErr
	default:
		return nil
	}
}

func (b *Bridge) read() {
	err := b.conn.serve(b.opts.AgentOutput, b.handleRecord)
	b.endErr = err
	close(b.ended)
	select {
	case <-b.closed:
		return
	default:
	}
	b.mu.Lock()
	wasRunning := b.session.running
	b.session.running = false
	b.session.compacting = false
	out := b.session.closeOpenBlocks()
	expEvs, _ := b.session.expirePending()
	out = append(out, expEvs...)
	out = append(out, nativeEvent{"type": "error", "error": "Pi exited."})
	if wasRunning {
		out = append(out, nativeEvent{"type": "run_finished", "reason": "error"})
	}
	b.publish(out)
	b.reportActivity()
	b.mu.Unlock()
	if wasRunning && b.opts.OnTurnEnded != nil {
		b.opts.OnTurnEnded("failed")
	}
}

func (b *Bridge) handleRecord(typ string, raw json.RawMessage) {
	switch typ {
	case "agent_start":
		var notifyTurnStart bool
		b.mu.Lock()
		if !b.session.running {
			b.session.running = true
			b.session.lastErr = ""
			b.session.streamed = false
			if b.settling {
				// The previous turn's run_finished is still being
				// announced: start the new turn after it, not before.
				b.deferredStart = true
			} else {
				b.publish([]nativeEvent{{"type": "session_started"}})
				b.reportActivity()
				notifyTurnStart = !b.continuing
			}
		}
		b.mu.Unlock()
		if notifyTurnStart && b.opts.OnTurnStart != nil {
			go b.opts.OnTurnStart()
		}

	case "message_start":
		var ev struct {
			Message struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(raw, &ev) != nil {
			return
		}
		if ev.Message.Role == "user" {
			text := extractText(ev.Message.Content)
			if text == "" {
				return
			}
			b.mu.Lock()
			if !b.session.consumeEchoedUser(text) {
				b.publish(b.session.userMessage(text, false))
			}
			b.mu.Unlock()
		}

	case "message_update":
		var ev struct {
			Usage *struct {
				TotalTokens int `json:"totalTokens"`
			} `json:"usage"`
			AssistantMessageEvent struct {
				Type         string `json:"type"`
				ContentIndex int    `json:"contentIndex"`
				Delta        string `json:"delta"`
				Content      string `json:"content"`
			} `json:"assistantMessageEvent"`
		}
		if json.Unmarshal(raw, &ev) != nil {
			return
		}
		ame := ev.AssistantMessageEvent
		b.mu.Lock()
		var out []nativeEvent
		if ame.Type != "" {
			b.session.streamed = true
		}
		switch ame.Type {
		case "thinking_start":
			b.session.startBlock(ame.ContentIndex, itemReasoning)
		case "thinking_delta":
			out = b.session.deltaBlock(ame.ContentIndex, itemReasoning, ame.Delta)
		case "thinking_end":
			out = b.session.endBlock(ame.ContentIndex, itemReasoning, ame.Content)
		case "text_start":
			b.session.startBlock(ame.ContentIndex, itemAssistant)
		case "text_delta":
			out = b.session.deltaBlock(ame.ContentIndex, itemAssistant, ame.Delta)
		case "text_end":
			out = b.session.endBlock(ame.ContentIndex, itemAssistant, ame.Content)
		}
		if ev.Usage != nil && ev.Usage.TotalTokens > 0 {
			tok := ev.Usage.TotalTokens
			out = append(out, b.session.applyUsage(&tok, b.session.context.window)...)
		}
		b.publish(out)
		b.mu.Unlock()

	case "message_end":
		var ev struct {
			Message struct {
				Role         string           `json:"role"`
				Provider     string           `json:"provider"`
				Model        string           `json:"model"`
				ResponseID   string           `json:"responseId"`
				StopReason   string           `json:"stopReason"`
				ErrorMessage string           `json:"errorMessage"`
				Content      []piContentBlock `json:"content"`
				Usage        *struct {
					Input       int64 `json:"input"`
					Output      int64 `json:"output"`
					CacheRead   int64 `json:"cacheRead"`
					CacheWrite  int64 `json:"cacheWrite"`
					TotalTokens int   `json:"totalTokens"`
				} `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal(raw, &ev) != nil || ev.Message.Role != "assistant" {
			return
		}
		var usageReport *UsageReport
		b.mu.Lock()
		var out []nativeEvent
		// Ensure any streaming blocks are closed cleanly. A message that
		// streamed its content is already settled, however long it ran; a
		// message_end that saw no message_update at all (a non-streaming
		// provider) is the whole reply, emitted here whatever an earlier
		// one happened to say.
		if len(b.session.openBlocks) > 0 {
			out = append(out, b.session.closeOpenBlocks()...)
		} else if !b.session.streamed {
			for _, block := range ev.Message.Content {
				switch block.Type {
				case "thinking":
					if text := strings.TrimSpace(block.Thinking); text != "" {
						id := b.session.nextID("thought")
						b.session.add(item{kind: itemReasoning, id: id, text: text, settled: true})
						out = append(out, nativeEvent{"type": "reasoning_text_done", "id": id, "text": text})
					}
				case "text":
					if text := strings.TrimSpace(block.Text); text != "" {
						id := b.session.nextID("reply")
						b.session.add(item{kind: itemAssistant, id: id, text: block.Text, settled: true})
						out = append(out, nativeEvent{"type": "assistant_text_done", "id": id, "text": block.Text})
					}
				}
			}
		}
		b.session.streamed = false
		if ev.Message.StopReason == "error" && strings.TrimSpace(ev.Message.ErrorMessage) != "" {
			b.session.lastErr = strings.TrimSpace(ev.Message.ErrorMessage)
		}
		if ev.Message.Usage != nil {
			if n := len(b.eval.report.Compactions); n > 0 && b.eval.awaitingUsage {
				b.eval.awaitingUsage = false
				last := &b.eval.report.Compactions[n-1]
				if input := ev.Message.Usage.Input + ev.Message.Usage.CacheRead + ev.Message.Usage.CacheWrite; last.NextInput == nil && input > 0 {
					last.NextInput = &evalsession.Size{Tokens: int(input), Source: "provider"}
				}
			}
			if ev.Message.Usage.TotalTokens > 0 {
				tok := ev.Message.Usage.TotalTokens
				out = append(out, b.session.applyUsage(&tok, b.session.context.window)...)
			}
			if b.opts.OnUsage != nil && (ev.Message.Usage.Input > 0 || ev.Message.Usage.Output > 0 || ev.Message.Usage.CacheRead > 0) {
				b.usageSeq++
				reqID := ev.Message.ResponseID
				if reqID == "" {
					reqID = fmt.Sprintf("pi-%d", b.usageSeq)
				}
				model := ev.Message.Model
				if ev.Message.Provider != "" && model != "" && !strings.Contains(model, "/") {
					model = ev.Message.Provider + "/" + model
				}
				if model == "" {
					model = b.session.model.ref()
				}
				usageReport = &UsageReport{
					RequestID:         reqID,
					At:                b.now().UTC(),
					Model:             model,
					InputTokens:       ev.Message.Usage.Input + ev.Message.Usage.CacheRead,
					OutputTokens:      ev.Message.Usage.Output,
					CachedInputTokens: ev.Message.Usage.CacheRead,
				}
			}
		}
		b.publish(out)
		b.mu.Unlock()
		if usageReport != nil {
			go b.opts.OnUsage(*usageReport)
		}

	case "tool_execution_start":
		var ev struct {
			ToolCallID string         `json:"toolCallId"`
			ToolName   string         `json:"toolName"`
			Args       map[string]any `json:"args"`
		}
		if json.Unmarshal(raw, &ev) != nil || ev.ToolCallID == "" {
			return
		}
		b.mu.Lock()
		out := b.session.closeOpenBlocks()
		if b.opts.Eval != nil {
			b.eval.inFlight++
		}
		name, mapped, summary := mapToolCall(ev.ToolName, ev.Args)
		nowMs := b.now().UnixMilli()
		b.session.add(item{
			kind:    itemTool,
			id:      ev.ToolCallID,
			settled: true,
			tool: &toolCall{
				callID:    ev.ToolCallID,
				rawName:   ev.ToolName,
				name:      name,
				args:      mapped,
				summary:   summary,
				startedAt: nowMs,
			},
		})
		out = append(out, nativeEvent{
			"type":    "tool_call_start",
			"callId":  ev.ToolCallID,
			"name":    name,
			"rawName": ev.ToolName,
			"args":    mapped,
			"display": map[string]any{"summary": summary},
		})
		b.publish(toolclock.Follow(b.tools, out, b.now()))
		b.mu.Unlock()

	case "tool_execution_end":
		var ev struct {
			ToolCallID string          `json:"toolCallId"`
			ToolName   string          `json:"toolName"`
			Result     json.RawMessage `json:"result"`
			IsError    bool            `json:"isError"`
		}
		if json.Unmarshal(raw, &ev) != nil || ev.ToolCallID == "" {
			return
		}
		b.mu.Lock()
		var out []nativeEvent
		if b.opts.Eval != nil {
			b.eval.inFlight--
		}
		if idx, ok := b.session.byID[ev.ToolCallID]; ok && b.session.items[idx].tool != nil {
			tc := b.session.items[idx].tool
			res, parsed := mapToolResult(tc.name, ev.Result, ev.IsError)
			refineToolArgs(tc.rawName, tc.args, parsed)
			tc.result = res
			tc.endedAt = b.now().UnixMilli()
			out = append(out, nativeEvent{
				"type":   "tool_call_result",
				"callId": ev.ToolCallID,
				"name":   tc.name,
				"result": res,
			})
		} else {
			name, _, _ := mapToolCall(ev.ToolName, nil)
			res, _ := mapToolResult(name, ev.Result, ev.IsError)
			out = append(out, nativeEvent{
				"type":   "tool_call_result",
				"callId": ev.ToolCallID,
				"name":   name,
				"result": res,
			})
		}
		b.publish(toolclock.Follow(b.tools, out, b.now()))
		b.mu.Unlock()

		if b.opts.OnToolResult != nil {
			if err := b.opts.OnToolResult(); err != nil {
				b.mu.Lock()
				b.eval.failed = true
				b.session.lastErr = "trial verification: " + err.Error()
				b.mu.Unlock()
			}
		}
	case "agent_settled":
		if b.opts.Eval != nil {
			b.mu.Lock()
			if !b.session.running || b.eval.settling {
				b.mu.Unlock()
				return
			}
			b.eval.settling = true
			b.mu.Unlock()
		}
		var ev struct {
			Aborted bool `json:"aborted"`
		}
		_ = json.Unmarshal(raw, &ev)
		go b.finishSettled(ev.Aborted)

	case "compaction_start":
		var ev struct {
			Reason string `json:"reason"`
		}
		_ = json.Unmarshal(raw, &ev)
		if ev.Reason == "" {
			ev.Reason = "threshold"
		}
		b.mu.Lock()
		if b.opts.Eval != nil {
			b.eval.compactStart = b.now()
		}
		already := b.session.compacting
		b.session.compacting = true
		if !already {
			b.publish([]nativeEvent{{"type": "compaction_started", "reason": ev.Reason}})
			b.reportActivity()
		}
		b.mu.Unlock()

	case "compaction_end":
		var ev struct {
			Result *struct {
				TokensBefore         int `json:"tokensBefore"`
				Details              struct{ ProjectedTokens int }
				EstimatedTokensAfter int `json:"estimatedTokensAfter"`
			} `json:"result"`
			Aborted      bool   `json:"aborted"`
			ErrorMessage string `json:"errorMessage"`
		}
		_ = json.Unmarshal(raw, &ev)
		b.mu.Lock()
		b.session.compacting = false
		var out []nativeEvent
		if ev.Result != nil && !ev.Aborted && ev.ErrorMessage == "" {
			if b.opts.Eval != nil {
				after := ev.Result.EstimatedTokensAfter
				if b.opts.Quaver {
					after = ev.Result.Details.ProjectedTokens
				}
				if b.eval.compactStart.IsZero() {
					b.eval.failed = true
				} else {
					b.eval.report.Compactions = append(b.eval.report.Compactions, evalsession.Compaction{DurationMS: b.now().Sub(b.eval.compactStart).Milliseconds(), Before: estimateSize(ev.Result.TokensBefore), After: estimateSize(after)})
					b.eval.compactStart = time.Time{}
					b.eval.awaitingUsage = true
				}
			}
			fin := nativeEvent{"type": "compaction_finished"}
			if ev.Result.TokensBefore > 0 {
				fin["tokensBefore"] = ev.Result.TokensBefore
			}
			if b.opts.Quaver {
				ev.Result.EstimatedTokensAfter = ev.Result.Details.ProjectedTokens
			}
			if ev.Result.EstimatedTokensAfter > 0 {
				fin["tokensAfter"] = ev.Result.EstimatedTokensAfter
				tok := ev.Result.EstimatedTokensAfter
				out = append(out, b.session.applyUsage(&tok, b.session.context.window)...)
			} else {
				// Pi compacted without reporting a size after it: the old
				// fill says nothing about the compacted context.
				out = append(out, b.session.applyUsage(nil, b.session.context.window)...)
			}
			out = append(out, fin)
		} else {
			if b.opts.Eval != nil {
				b.eval.failed = true
			}
			msg := ev.ErrorMessage
			if msg == "" && ev.Aborted {
				msg = "compaction aborted"
			}
			if msg == "" {
				msg = "compaction failed"
			}
			out = append(out, nativeEvent{"type": "compaction_failed", "error": msg})
		}
		b.publish(out)
		b.reportActivity()
		// A manual compaction runs while no turn does, so anything
		// delivered during it waits for a settlement that never comes:
		// submit it now. A mid-turn compaction's held messages stay for
		// the turn's settlement.
		var held []string
		if !b.session.running && b.gateCancel == nil {
			held = b.session.held
			b.session.held = nil
		}
		b.mu.Unlock()
		if len(held) > 0 {
			go b.submitPrompt(strings.Join(held, "\n\n"), false)
		}

	case "thinking_level_changed":
		var ev struct {
			Level string `json:"level"`
		}
		if json.Unmarshal(raw, &ev) != nil || ev.Level == "" {
			return
		}
		b.mu.Lock()
		b.session.thinkingLevel = ev.Level
		st := b.session.settingsState()
		b.publish([]nativeEvent{{"type": "model_settings_changed", "model": b.session.model.ref(), "settingsState": st}})
		b.mu.Unlock()

	case "auto_retry_end":
		var ev struct {
			Success    bool   `json:"success"`
			FinalError string `json:"finalError"`
		}
		if json.Unmarshal(raw, &ev) == nil && !ev.Success && ev.FinalError != "" {
			b.mu.Lock()
			b.session.lastErr = ev.FinalError
			b.mu.Unlock()
		}

	case "extension_error":
		var ev struct {
			Error string `json:"error"`
			Event string `json:"event"`
		}
		if json.Unmarshal(raw, &ev) == nil && ev.Error != "" {
			b.mu.Lock()
			b.publish([]nativeEvent{{"type": "error", "error": "Pi extension error: " + ev.Error}})
			b.mu.Unlock()
		}

	case "extension_ui_request":
		var req extensionUIRequest
		if json.Unmarshal(raw, &req) != nil {
			return
		}
		if req.Method == "notify" {
			if req.NotifyType == "error" && req.Message != "" {
				b.mu.Lock()
				if b.opts.Eval != nil {
					b.eval.failed = true
					b.session.lastErr = req.Message
				}
				b.publish([]nativeEvent{{"type": "error", "error": req.Message}})
				b.mu.Unlock()
			}
			return
		}
		raised, ok := newUIRequest(req)
		if !ok {
			return
		}
		b.mu.Lock()
		if b.session.pendingIndex(raised.requestID) < 0 {
			out := b.session.closeOpenBlocks()
			b.session.pending = append(b.session.pending, raised)
			out = append(out, raised.raisedEvent())
			b.publish(out)
			b.reportActivity()
		}
		b.mu.Unlock()
	}
}

// finishSettled runs off the read goroutine so StopGate and get_session_stats
// can call back into Pi without deadlocking stdout consumption.
func (b *Bridge) finishSettled(aborted bool) {
	b.mu.Lock()
	reason := "stop"
	failure := ""
	switch {
	case aborted:
		reason = "interrupted"
	case b.session.lastErr != "":
		reason = "error"
		failure = b.session.lastErr
	}
	b.session.lastErr = ""

	if reason == "stop" && b.opts.StopGate != nil {
		b.publish(b.session.closeOpenBlocks())
		b.stops++
		stop := Stop{
			SessionID:            b.session.id,
			CWD:                  b.session.cwd,
			Seq:                  b.stops,
			ContinuationActive:   b.continuing,
			LastAssistantMessage: b.session.lastReply(),
		}
		gateCtx, cancel := context.WithCancel(b.ctx)
		b.gateCancel = cancel
		b.mu.Unlock()
		decision := b.opts.StopGate(gateCtx, stop)
		b.mu.Lock()
		b.gateCancel = nil
		cancelled := gateCtx.Err() != nil
		cancel()
		switch {
		case cancelled:
			reason = "interrupted"
		case decision.Block && strings.TrimSpace(decision.Reason) != "":
			b.eval.settling = false
			b.continuing = true
			b.publish(b.session.userMessage(decision.Reason, true))
			held := b.session.held
			b.session.held = nil
			b.mu.Unlock()
			msg := decision.Reason
			if len(held) > 0 {
				msg += "\n\n" + strings.Join(held, "\n\n")
			}
			b.submitPrompt(msg, false)
			return
		}
	}

	b.continuing = false
	if b.opts.Eval != nil {
		if reason == "stop" {
			b.mu.Unlock()
			prompt, err := b.evalCheckpoint()
			b.mu.Lock()
			if err != nil {
				reason = "error"
				failure = err.Error()
			} else if prompt != "" {
				b.eval.settling = false
				b.publish(b.session.userMessage(prompt, true))
				b.mu.Unlock()
				b.submitPrompt(prompt, false)
				return
			}
		}
		if reason != "stop" {
			b.eval.failed = true
		}
	}
	b.session.running = false
	out := b.session.closeOpenBlocks()
	expEvs, expired := b.session.expirePending()
	out = append(out, expEvs...)
	if failure != "" {
		out = append(out, nativeEvent{"type": "error", "error": failure})
	}
	out = append(out, nativeEvent{"type": "run_finished", "reason": reason})
	b.settling = true
	b.mu.Unlock()
	// Fetch the final stats without publishing: they may catch up a
	// fill the stream's last usage events missed, and a usage_updated
	// after run_finished would arrive too late for a client that
	// settles on it. The fetch runs unlocked, but settling holds
	// deliveries and defers a new turn's start, so the publish below
	// is the single announcement of this turn's end.
	usageEvs := b.fetchStatsUsage()
	b.mu.Lock()
	out = append(usageEvs, out...)
	b.publish(toolclock.Follow(b.tools, out, b.now()))
	b.reportActivity()
	b.settling = false
	deferredStart := b.deferredStart
	b.deferredStart = false
	if deferredStart {
		b.publish([]nativeEvent{{"type": "session_started"}})
		b.reportActivity()
		if !b.continuing && b.opts.OnTurnStart != nil {
			go b.opts.OnTurnStart()
		}
	}
	held := b.session.held
	b.session.held = nil
	b.mu.Unlock()

	for _, p := range expired {
		_ = b.conn.writeJSON(p.cancelPayload())
	}

	if reason != "stop" && b.opts.OnTurnEnded != nil {
		ended := "failed"
		if reason == "interrupted" {
			ended = "interrupted"
		}
		b.opts.OnTurnEnded(ended)
	}
	if len(held) > 0 {
		b.submitPrompt(strings.Join(held, "\n\n"), false)
	}
}

// fetchStatsUsage reads Pi's session stats and returns the usage_updated
// events they imply, without publishing them: the caller publishes them
// with run_finished, so the final fill always precedes the turn's end.
func (b *Bridge) fetchStatsUsage() []nativeEvent {
	ctx, stop := context.WithTimeout(b.ctx, 5*time.Second)
	defer stop()
	var stats struct {
		ContextUsage *struct {
			Tokens        *int `json:"tokens"`
			ContextWindow int  `json:"contextWindow"`
		} `json:"contextUsage"`
	}
	if err := b.conn.call(ctx, "get_session_stats", nil, &stats); err != nil || stats.ContextUsage == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.session.applyUsage(stats.ContextUsage.Tokens, stats.ContextUsage.ContextWindow)
}

func (b *Bridge) reportActivity() {
	activity := ActivityIdle
	switch {
	case b.eval.failed && !b.session.running:
		activity = "error"
	case len(b.session.pending) > 0:
		activity = ActivityWaiting
	case b.session.busy():
		activity = ActivityWorking
	}
	if activity == b.activity || b.opts.OnActivity == nil {
		b.activity = activity
		return
	}
	b.activity = activity
	select {
	case b.activities <- activity:
	default:
		// codeeval-ignore silent-drop: host lagging; next transition reports current state
	}
}

func (b *Bridge) reportActivities() {
	defer b.activityWG.Done()
	for {
		select {
		case activity := <-b.activities:
			b.opts.OnActivity(activity)
		case <-b.closed:
			return
		}
	}
}

func (b *Bridge) deliver(text string, launch bool) {
	b.mu.Lock()
	if b.opts.Eval != nil && b.eval.settling {
		b.publish([]nativeEvent{{"type": "message_failed", "error": "trial checkpoint in progress"}})
		b.mu.Unlock()
		return
	}
	b.publish(b.session.userMessage(text, true))
	if !b.started || b.gateCancel != nil || b.settling || b.session.compacting {
		b.session.held = append(b.session.held, text)
		b.mu.Unlock()
		if !launch && b.opts.OnUserMessage != nil {
			go b.opts.OnUserMessage(text)
		}
		return
	}
	steer := b.session.running
	b.mu.Unlock()
	if !launch && b.opts.OnUserMessage != nil {
		go b.opts.OnUserMessage(text)
	}
	go b.submitPrompt(text, steer)
}

func (b *Bridge) submitPrompt(text string, steer bool) {
	b.mu.Lock()
	if len(b.session.appended) > 0 {
		text = strings.Join(b.session.appended, "\n\n") + "\n\n" + text
		b.session.appended = nil
	}
	fields := map[string]any{"message": text}
	if steer {
		fields["streamingBehavior"] = "steer"
	}
	b.mu.Unlock()

	ctx, stop := context.WithTimeout(b.ctx, callTimeout)
	defer stop()
	var resp struct {
		Disposition string `json:"disposition"`
	}
	err := b.conn.call(ctx, "prompt", fields, &resp)
	if err != nil && !steer {
		// Race: Pi may have just started streaming between our check and call.
		var rpcErr *RPCError
		if errors.As(err, &rpcErr) && strings.Contains(strings.ToLower(rpcErr.Message), "streaming") {
			fields["streamingBehavior"] = "steer"
			err = b.conn.call(ctx, "prompt", fields, &resp)
		}
	}
	if err != nil {
		b.mu.Lock()
		if b.opts.Eval != nil {
			b.eval.failed = true
			b.session.running = false
			b.reportActivity()
		}
		b.publish([]nativeEvent{
			{"type": "message_failed", "content": text, "error": err.Error()},
			{"type": "error", "error": err.Error()},
		})
		b.mu.Unlock()
	}
}

// Interrupt aborts any running Pi turn and cancels held extension UI prompts.
func (b *Bridge) Interrupt() error {
	b.mu.Lock()
	if b.opts.Eval != nil && (b.eval.inFlight != 0 || b.eval.settling) {
		b.mu.Unlock()
		return errors.New("trial is finishing a tool or checkpoint")
	}
	if b.gateCancel != nil {
		b.gateCancel()
		b.mu.Unlock()
		return nil
	}
	expEvs, expired := b.session.expirePending()
	if len(expEvs) > 0 {
		b.publish(expEvs)
		b.reportActivity()
	}
	running := b.session.running
	b.mu.Unlock()

	for _, p := range expired {
		_ = b.conn.writeJSON(p.cancelPayload())
	}
	if !running {
		return nil
	}
	ctx, stop := context.WithTimeout(b.ctx, 10*time.Second)
	defer stop()
	return b.conn.call(ctx, "abort", nil, nil)
}

// Shutdown aborts any running turn and closes Pi's stdin so it saves cleanly
// and exits.
func (b *Bridge) Shutdown(ctx context.Context) {
	_ = b.Interrupt()
	if b.opts.AgentInput != nil {
		_ = b.opts.AgentInput.Close()
	}
}

// Close ends open SSE streams and background goroutines.
func (b *Bridge) Close() {
	b.closeOnce.Do(func() {
		close(b.closed)
		b.cancel()
		b.activityWG.Wait()
	})
}

// Send delivers a line typed in Pi's tmux terminal as a user message.
func (b *Bridge) Send(text string) {
	if strings.TrimSpace(text) != "" {
		b.deliver(text, false)
	}
}

// Handler serves Legato's native agent protocol under /v1.
func (b *Bridge) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/sessions/{id}", b.handleSnapshot)
	mux.HandleFunc("GET /v1/sessions/{id}/events", b.handleEvents)
	mux.HandleFunc("POST /v1/sessions/{id}/messages", b.handleMessage)
	mux.HandleFunc("POST /v1/sessions/{id}/interrupt", b.handleInterrupt)
	mux.HandleFunc("POST /v1/sessions/{id}/compact", b.handleCompact)
	mux.HandleFunc("POST /v1/sessions/{id}/permissions/{requestId}", b.handlePermission)
	mux.HandleFunc("POST /v1/sessions/{id}/questions/{requestId}", b.handleQuestion)
	b.registerDescriptionRoutes(mux)
	if b.opts.Token == "" {
		return mux
	}
	prefix := "/" + b.opts.Token
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != prefix && !strings.HasPrefix(r.URL.Path, prefix+"/") {
			http.NotFound(w, r)
			return
		}
		http.StripPrefix(prefix, mux).ServeHTTP(w, r)
	})
}

func (b *Bridge) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	snap := b.session.snapshot(b.opts.TaskID)
	b.mu.Unlock()
	jsonreply.Write(w, http.StatusOK, snap)
}

func (b *Bridge) handleMessage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&body); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	if body.Content == "" {
		http.Error(w, "content required", http.StatusBadRequest)
		return
	}
	if r.URL.Query().Get("append") == "true" {
		b.mu.Lock()
		b.session.appended = append(b.session.appended, body.Content)
		b.mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
		return
	}
	select {
	case <-b.ended:
		http.Error(w, "Pi has exited", http.StatusConflict)
		return
	default:
	}
	b.deliver(body.Content, false)
	w.WriteHeader(http.StatusAccepted)
}

func (b *Bridge) handleInterrupt(w http.ResponseWriter, r *http.Request) {
	if err := b.Interrupt(); err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (b *Bridge) handleCompact(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Instructions string `json:"instructions"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	b.mu.Lock()
	started, busy := b.started, b.session.busy() || b.settling || b.opts.Eval != nil
	if !started {
		b.mu.Unlock()
		jsonreply.Write(w, http.StatusBadRequest, map[string]any{"error": "the session has no conversation to compact yet"})
		return
	}
	if busy {
		b.mu.Unlock()
		jsonreply.Write(w, http.StatusConflict, map[string]any{"error": "run already in progress"})
		return
	}
	b.session.compacting = true
	b.publish([]nativeEvent{{"type": "compaction_started", "reason": "manual"}})
	b.reportActivity()
	b.mu.Unlock()

	fields := map[string]any{}
	if focus := strings.TrimSpace(body.Instructions); focus != "" {
		fields["customInstructions"] = focus
	}
	go func() {
		ctx, stop := context.WithTimeout(b.ctx, 5*time.Minute)
		defer stop()
		if err := b.conn.call(ctx, "compact", fields, nil); err != nil {
			b.mu.Lock()
			if b.session.compacting {
				b.session.compacting = false
				b.publish([]nativeEvent{{"type": "compaction_failed", "error": err.Error()}})
				b.reportActivity()
			}
			b.mu.Unlock()
		}
	}()
	w.WriteHeader(http.StatusAccepted)
}

func randomHex(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "0"
	}
	return hex.EncodeToString(buf)
}

type piCommands struct {
	Commands []struct{ Name, Description, Source string }
}

// Check extension registration on initial open and every controlled reopen.
// A stock session with no controls still tolerates an older command catalog.
func (b *Bridge) extensionCommands(ctx context.Context) (piCommands, error) {
	var cmds piCommands
	err := b.conn.call(ctx, "get_commands", nil, &cmds)
	if err != nil && (b.opts.Quaver || b.opts.Eval != nil) {
		return cmds, fmt.Errorf("reading Pi extension commands: %w", err)
	}
	has := func(name string) bool {
		for _, c := range cmds.Commands {
			if c.Name == name && c.Source == "extension" {
				return true
			}
		}
		return false
	}
	if b.opts.Quaver && !has("quaver-status") {
		return cmds, errors.New("Quaver extension unavailable: Pi did not register quaver-status")
	}
	if b.opts.Eval != nil && !has("legato-eval") {
		return cmds, errors.New("Legato session controls unavailable")
	}
	return cmds, nil
}
