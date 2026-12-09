package cli

import (
	"context"
	"encoding/json"

	"github.com/cpave3/legato/internal/engine/mcpserver"
	"github.com/cpave3/legato/internal/engine/store"
)

// MCPBrokerOps serve Legato's MCP tools over the broker: `legato mcp serve`
// in Legato's sandbox lists them with mcp.list and relays each call with
// mcp.call, and the host runs the tool for the caller's own session. build
// makes the server's options for a caller, with the host's store, agent
// service and credential broker.
func MCPBrokerOps(build func(BrokerCaller) MCPOptions) map[string]BrokerOp {
	server := func(caller BrokerCaller) mcpserver.Options {
		opts := build(caller)
		opts.TaskID, opts.ExecutionID = caller.TaskID, caller.ExecutionID
		return MCPServerOptions(opts)
	}
	return map[string]BrokerOp{
		"mcp.list": func(ctx context.Context, caller BrokerCaller, _ json.RawMessage) (any, error) {
			built := build(caller)
			opts := server(caller)
			specs := make([]mcpserver.Spec, 0, len(opts.Tools))
			for _, tool := range opts.Tools {
				specs = append(specs, tool.Spec())
			}
			instructions := opts.Instructions
			if built.Upstream != nil && caller.TaskID != "" && !MCPSessionBlind(ctx, built.Store, caller.ExecutionID) && mcpTrialMark(ctx, built.Store, caller.ExecutionID) == "" {
				upstream, guidance := upstreamSpecs(ctx, built.Upstream, caller, opts.Tools)
				specs = append(specs, upstream...)
				instructions += guidance
			}
			return map[string]any{"instructions": instructions, "version": opts.Version, "tools": specs}, nil
		},
		"mcp.call": func(ctx context.Context, caller BrokerCaller, raw json.RawMessage) (any, error) {
			var args struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			}
			if err := json.Unmarshal(raw, &args); err != nil || args.Name == "" {
				return nil, refuse("bad_request", "name is required")
			}
			// An upstream tool is authorized by the host on every call,
			// whatever list the session holds.
			if isUpstreamName(args.Name) && !isPluginToolName(args.Name) {
				built := build(caller)
				if up := built.Upstream; up != nil && caller.TaskID != "" && !MCPSessionBlind(ctx, built.Store, caller.ExecutionID) && mcpTrialMark(ctx, built.Store, caller.ExecutionID) == "" {
					return callUpstream(ctx, up, caller, args.Name, args.Arguments), nil
				}
				return nil, refuseUnknownTool(ctx, build(caller).Store, caller, args.Name)
			}
			for _, tool := range server(caller).Tools {
				if tool.Name != args.Name {
					continue
				}
				result, err := tool.Call(ctx, args.Arguments)
				// codeeval-ignore lost-errors/error-to-success: the MCP protocol's way: a tool's own error is the call's result with is_error, which the model reads
				if err != nil {
					// The tool's own error is the call's result, for the model.
					return map[string]any{"text": err.Error(), "is_error": true}, nil
				}
				return map[string]any{"text": result.Text, "data": result.Data, "images": result.Images}, nil
			}
			return nil, refuseUnknownTool(ctx, build(caller).Store, caller, args.Name)
		},
	}
}

// refuseUnknownTool refuses a call of a tool the session was not offered.
// A trial's agent (a shadow's or a pure trial's) is refused it as its
// policy layer refuses, audited so the trace counts it (LEG-928); any
// other session's is simply unknown.
func refuseUnknownTool(ctx context.Context, db *store.Store, caller BrokerCaller, name string) error {
	if mark := mcpTrialMark(ctx, db, caller.ExecutionID); mark != "" {
		return refuseForTrial(ctx, db, caller, mark, "mcp "+name)
	}
	return refuse("unknown_tool", "this session has no tool named "+name)
}

// MCPRelay is a server whose tools are the host's, relayed through the
// broker at socket for the session token names. It is what `legato mcp
// serve` offers in Legato's sandbox.
func MCPRelay(ctx context.Context, socket, token, version string) (mcpserver.Options, error) {
	var listed struct {
		Instructions string           `json:"instructions"`
		Tools        []mcpserver.Spec `json:"tools"`
	}
	if err := callBroker(ctx, socket, token, "mcp.list", nil, &listed); err != nil {
		return mcpserver.Options{}, err
	}
	opts := mcpserver.Options{Name: "legato", Title: "Legato", Version: version, Instructions: listed.Instructions}
	for _, spec := range listed.Tools {
		name := spec.Name
		opts.Tools = append(opts.Tools, mcpserver.NewRelayTool(spec, func(ctx context.Context, raw json.RawMessage) (mcpserver.Result, error) {
			var out struct {
				Text    string            `json:"text"`
				Data    any               `json:"data"`
				Images  []mcpserver.Image `json:"images"`
				IsError bool              `json:"is_error"`
			}
			if err := callBroker(ctx, socket, token, "mcp.call", map[string]any{"name": name, "arguments": raw}, &out); err != nil {
				return mcpserver.Result{}, err
			}
			if out.IsError {
				return mcpserver.Result{}, toolError(out.Text)
			}
			return mcpserver.Result{Text: out.Text, Data: out.Data, Images: out.Images}, nil
		}))
	}
	return opts, nil
}

type toolError string

func (e toolError) Error() string { return string(e) }
