package cli

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/cpave3/legato/internal/engine/mcpserver"
	"github.com/cpave3/legato/internal/engine/plugins"
	"github.com/cpave3/legato/internal/service"
)

// MCPPlugins is the plugins' tools (LEG-1042): service.PluginService.
type MCPPlugins interface {
	Tools(ctx context.Context) ([]service.PluginTool, error)
	CallTool(ctx context.Context, caller service.PluginCaller, name string, args json.RawMessage) (string, error)
}

// pluginGuidance tells an agent what plugin tools are.
const pluginGuidance = `

Tools named plugin_<plugin>__<tool> come from plugins the operator added to Legato. Use them as their descriptions say. Some keep what you give them for the operator to read in Legato, with the time, your session and your branch's head commit; a property that takes a file takes a path in your work tree, and Legato keeps a copy of the file. Others run one of the plugin's commands in a sandbox over your work tree and answer with what it wrote. A plugin the operator turns on reaches you in a new session, or when the operator reloads this one; one turned off refuses its tools at once.`

// isPluginToolName is a plugin tool's name: plugin_<plugin>__<tool>, which
// an upstream tool's <connection>__<tool> never is.
func isPluginToolName(name string) bool {
	_, _, ok := plugins.SplitToolName(name)
	return ok
}

// pluginTools are the tools of the plugins that are on. A listing that
// fails offers none of them, and says why in the instructions.
func (m *mcpTools) pluginTools() ([]mcpserver.Tool, string) {
	if m.opts.Plugins == nil {
		return nil, ""
	}
	listed, err := m.opts.Plugins.Tools(context.Background())
	if err != nil {
		return nil, "\n\nThe tools of Legato's plugins could not be listed: " + err.Error()
	}
	if len(listed) == 0 {
		return nil, ""
	}
	tools := make([]mcpserver.Tool, 0, len(listed))
	for _, t := range listed {
		name := t.Name
		spec := mcpserver.Spec{Definition: mcpserver.Definition{Name: name, Title: fmt.Sprintf("%s (plugin %s)", name, t.Plugin), Description: t.Description}, InputSchema: t.InputSchema}
		tools = append(tools, mcpserver.NewRelayTool(spec, func(ctx context.Context, args json.RawMessage) (mcpserver.Result, error) {
			if _, err := m.session(ctx); err != nil {
				return mcpserver.Result{}, err
			}
			text, err := m.opts.Plugins.CallTool(ctx, service.PluginCaller{TaskID: m.opts.TaskID, ExecutionID: m.opts.ExecutionID}, name, args)
			if err != nil {
				return mcpserver.Result{}, err
			}
			return mcpserver.Result{Text: text}, nil
		}))
	}
	return tools, pluginGuidance
}
