package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/cpave3/legato/internal/engine/broker"
)

// ClaudeBridgeHookOptions says how `legato agent bridge-hook claude-code`
// reaches the session's bridge.
type ClaudeBridgeHookOptions struct {
	// URL is the bridge's endpoint with its secret path, which the Legato
	// mod puts in LEGATO_CLAUDE_BRIDGE_URL once the bridge is ready. Empty
	// means there is no bridge, and the hook does nothing.
	URL string
	// Client makes the calls; nil uses one that never goes through a proxy.
	Client *http.Client
	// Resolve finds the session's bridge again when the one at URL went
	// away (Legato restarted, LEG-875): the hook then asks the new bridge
	// with the same request. Nil means a lost bridge ends the hook with no
	// decision. BrokerBridgeEndpoint asks the host broker.
	Resolve func(ctx context.Context) (string, error)
	// RecoveryBudget bounds how long the hook looks for a new bridge after
	// the last answer it had; zero means bridgeHookRecoveryBudget.
	RecoveryBudget time.Duration
	// RetryDelay is the pause between attempts to reach a new bridge; zero
	// means bridgeHookRetryDelay.
	RetryDelay time.Duration
}

// bridgeHookRecoveryBudget is how long a hook whose bridge went away looks
// for the next one: a Legato restart takes seconds, an upgrade a little
// more. The terminal's dialog stays open meanwhile, so waiting costs nothing.
const bridgeHookRecoveryBudget = 3 * time.Minute

// bridgeHookRetryDelay is the pause between attempts to reach a new bridge.
const bridgeHookRetryDelay = time.Second

// bridgeResolveTimeout bounds one ask of the broker: its socket is waited
// for up to broker.Wait, then the host waits for a bridge to be ready.
const bridgeResolveTimeout = 60 * time.Second

// BrokerBridgeEndpoint asks the host broker at socket, as the session its
// token names, for the public endpoint of the session's live bridge.
func BrokerBridgeEndpoint(socket, token string) func(context.Context) (string, error) {
	return func(ctx context.Context) (string, error) {
		ctx, cancel := context.WithTimeout(ctx, bridgeResolveTimeout)
		defer cancel()
		var out struct {
			URL string `json:"url"`
		}
		if err := broker.Call(ctx, socket, token, "claude.bridge.endpoint", nil, &out); err != nil {
			return "", err
		}
		if out.URL == "" {
			return "", fmt.Errorf("the broker named no bridge")
		}
		return out.URL, nil
	}
}

// What a text or argument reaches the bridge with at most, as the mod cut
// them: the panel only has to show enough to follow along.
const (
	bridgeHookArgumentLimit = 20_000
	bridgeHookTextLimit     = 20_000
)

// bridgeHookCallTimeout bounds one call to the bridge. The bridge answers a
// held permission with "wait" after 25 seconds, so a call never needs more.
const bridgeHookCallTimeout = 60 * time.Second

var bridgeHookRequests atomic.Int64

// providerEndpoint is any address in a failed request's explanation: the
// panel shows that the request failed, not where it went.
var providerEndpoint = regexp.MustCompile(`https?://[^\s<>"']+`)

// ClaudeBridgeHook answers one of Claude Code's command hooks for the
// session's bridge and returns what the hook prints.
//
// Claude Code's bundled security mod passes the `classic.*` events over every
// mod a person installs, the Legato mod included (LEG-684), so the mod can no
// longer answer a permission dialog. A command hook runs in the engine's
// core, which nothing passes over; this is that hook.
//
//   - PermissionRequest (an AskUserQuestion or a plan as well as a tool's
//     permission): the request is put to the bridge, which shows it in the
//     panel while someone watches, and Legato's decision is printed. The
//     terminal's dialog stays up throughout; when it is answered first,
//     Claude Code ends this process and the bridge lets the request go.
//   - StopFailure: the failed request is reported to the panel.
//
// Without a decision, and on any failure, it prints nothing, so the dialog
// alone decides and the hook never fails the tool call.
func ClaudeBridgeHook(ctx context.Context, payload io.Reader, opts ClaudeBridgeHookOptions) string {
	if opts.URL == "" {
		return ""
	}
	var hook bridgeHookPayload
	if err := json.NewDecoder(payload).Decode(&hook); err != nil {
		return ""
	}
	client := opts.Client
	if client == nil {
		client = &http.Client{
			Timeout: bridgeHookCallTimeout,
			// The bridge listens on loopback; an agent's proxy must not
			// stand between them.
			Transport: &http.Transport{Proxy: nil},
		}
	}
	url := strings.TrimRight(opts.URL, "/")
	switch hook.Event {
	case "PermissionRequest":
		opts.Client, opts.URL = client, url
		return askBridgePermission(ctx, opts, hook)
	case "StopFailure":
		explanation := hook.LastMessage
		if explanation == "" {
			explanation = hook.Error
		}
		explanation = capText(providerEndpoint.ReplaceAllString(explanation, "[provider endpoint]"), bridgeHookTextLimit)
		body := map[string]any{"events": []any{map[string]any{"type": "request_error", "error": explanation}}}
		if response, err := postBridge(ctx, client, url+"/mod/events", body); err == nil {
			response.Body.Close()
		}
	}
	return ""
}

// bridgePermissionAnswer is the bridge's answer to /mod/permissions.
type bridgePermissionAnswer struct {
	// wait: still open; the request is asked again under the same ID.
	// closed: the bridge is going away; the next one is asked.
	Decision           string            `json:"decision"`
	Feedback           string            `json:"feedback"`
	Message            string            `json:"message"`
	Answers            map[string]string `json:"answers"`
	ReturnInput        bool              `json:"returnInput"`
	UpdatedPermissions []json.RawMessage `json:"updatedPermissions"`
}

// bridgeHookPayload is what Claude Code gives the hook on its stdin.
type bridgeHookPayload struct {
	Event       string            `json:"hook_event_name"`
	Tool        string            `json:"tool_name"`
	Input       json.RawMessage   `json:"tool_input"`
	Suggestions []json.RawMessage `json:"permission_suggestions"`
	Error       string            `json:"error"`
	LastMessage string            `json:"last_assistant_message"`
}

// askBridgePermission puts the request to the bridge at opts.URL (with
// opts.Client) and returns what the hook prints: Legato's decision, or
// nothing.
func askBridgePermission(ctx context.Context, opts ClaudeBridgeHookOptions, hook bridgeHookPayload) string {
	var fields map[string]any
	if err := json.Unmarshal(hook.Input, &fields); err != nil {
		return ""
	}
	requestID := fmt.Sprintf("hook-%d-%d-%d", os.Getpid(), time.Now().UnixNano(), bridgeHookRequests.Add(1))
	body := map[string]any{
		"requestId":   requestID,
		"tool":        hook.Tool,
		"input":       capArguments(fields),
		"suggestions": hook.Suggestions,
	}
	answer, ok := holdBridgeRequest(ctx, opts, body)
	if !ok {
		return ""
	}
	return printedDecision(answer, fields, hook.Input)
}

// errBridgeRefused is a bridge's answer the hook cannot use.
var errBridgeRefused = errors.New("the bridge refused the request")

// holdBridgeRequest asks the bridge until it decides, under one request ID.
// When the bridge goes away (it answers "closed", or a call fails) it asks
// the next bridge, which Legato's restart starts, through opts.Resolve.
func holdBridgeRequest(ctx context.Context, opts ClaudeBridgeHookOptions, body map[string]any) (bridgePermissionAnswer, bool) {
	budget, delay := opts.RecoveryBudget, opts.RetryDelay
	if budget <= 0 {
		budget = bridgeHookRecoveryBudget
	}
	if delay <= 0 {
		delay = bridgeHookRetryDelay
	}
	url := opts.URL
	var lostAt time.Time
	for {
		answer, err := postPermission(ctx, opts.Client, url, body)
		switch {
		case errors.Is(err, errBridgeRefused) || ctx.Err() != nil:
			return answer, false
		case err == nil && answer.Decision == "wait":
			lostAt = time.Time{}
			continue
		case err == nil && answer.Decision != "closed":
			return answer, true
		case err == nil:
			lostAt = time.Time{}
		}
		// The bridge went away with the request open in the terminal:
		// Claude Code never raises it again, so ask the next bridge.
		if lostAt.IsZero() {
			lostAt = time.Now()
		}
		next, ok := findBridgeAgain(ctx, opts.Resolve, lostAt.Add(budget), delay)
		if !ok {
			return answer, false
		}
		url = strings.TrimRight(next, "/")
		body["resumed"] = true
	}
}

// postPermission makes one call to the bridge's /mod/permissions.
func postPermission(ctx context.Context, client *http.Client, url string, body map[string]any) (bridgePermissionAnswer, error) {
	var answer bridgePermissionAnswer
	response, err := postBridge(ctx, client, url+"/mod/permissions", body)
	if err != nil {
		return answer, err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(response.Body).Decode(&answer); err != nil || response.StatusCode != http.StatusOK {
		return bridgePermissionAnswer{}, errBridgeRefused
	}
	return answer, nil
}

// printedDecision is the hook's output for Legato's decision, or "" when
// Legato made none. fields is the tool's input, input as Claude Code gave it.
func printedDecision(answer bridgePermissionAnswer, fields map[string]any, input json.RawMessage) string {
	decision := map[string]any{}
	switch answer.Decision {
	case "allow":
		decision["behavior"] = "allow"
		if answer.Answers != nil {
			// The engine reads a question's answers from the tool's own
			// input, where its dialog would have put them.
			fields["answers"] = answer.Answers
			decision["updatedInput"] = fields
		} else if answer.ReturnInput {
			decision["updatedInput"] = json.RawMessage(input)
		}
		if answer.UpdatedPermissions != nil {
			decision["updatedPermissions"] = answer.UpdatedPermissions
		}
	case "deny":
		message := answer.Message
		if message == "" {
			message = answer.Feedback
		}
		if message == "" {
			message = "Denied in Legato."
		}
		decision["behavior"] = "deny"
		decision["message"] = message
	default:
		return ""
	}
	printed, err := json.Marshal(map[string]any{
		"hookSpecificOutput": map[string]any{"hookEventName": "PermissionRequest", "decision": decision},
	})
	if err != nil {
		return ""
	}
	return string(printed)
}

func postBridge(ctx context.Context, client *http.Client, url string, body any) (*http.Response, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	return client.Do(request)
}

// capArguments cuts each string argument short for the panel.
func capArguments(fields map[string]any) map[string]any {
	capped := make(map[string]any, len(fields))
	for key, value := range fields {
		if text, ok := value.(string); ok {
			value = capText(text, bridgeHookArgumentLimit)
		}
		capped[key] = value
	}
	return capped
}

func capText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	// Cut at the start of a character, never inside one.
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit] + "\n… (truncated)"
}

// findBridgeAgain asks resolve for the session's bridge until it names one
// or deadline passes. A refusal other than the host being away (an older
// Legato without the operation, a session that is not Claude's) ends it.
func findBridgeAgain(ctx context.Context, resolve func(context.Context) (string, error), deadline time.Time, delay time.Duration) (string, bool) {
	if resolve == nil {
		return "", false
	}
	for {
		if !time.Now().Before(deadline) {
			return "", false
		}
		select {
		case <-ctx.Done():
			return "", false
		case <-time.After(delay):
		}
		resolveCtx, cancel := context.WithDeadline(ctx, deadline)
		next, err := resolve(resolveCtx)
		cancel()
		if err == nil {
			return next, true
		}
		var refused *broker.Error
		if errors.As(err, &refused) && refused.Code != "host_unavailable" {
			return "", false
		}
	}
}
