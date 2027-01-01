package cli

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/cpave3/legato/internal/engine/mcpserver"
	"github.com/cpave3/legato/internal/service"
)

type createWorkspaceInput struct {
	Name  string `json:"name" jsonschema:"the workspace's name, spaces allowed"`
	Color string `json:"color,omitempty" jsonschema:"optional: a hex colour like #4A9EEF; left out, the default colour is used"`
}

// createWorkspace is the Reeve's way to make a workspace from the board's
// flat model: it validates the name and colour, returns an existing
// workspace of the same name (ignoring case) without proposing anything,
// and otherwise proposes the creation as a change set through
// POST /api/workspaces. Only a change set that ran and was re-read from
// the store is reported as created; a pending, approved or still-running
// set is reported as pending, with its references, and never as success.
func (m *mcpTools) createWorkspace() mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Definition{
		Name: "create_workspace", Title: "Create a workspace",
		Description: "Creates a workspace (a project grouping for tasks on the board) by name, with an optional hex colour. The name is trimmed; a blank name or a colour that is not #RGB or #RRGGBB is refused. A name that already exists, ignoring case, returns that workspace with already_exists and changes nothing. Otherwise the creation is proposed as a change set through POST /api/workspaces and the operator's approval rules apply: while it waits, or is running, this answers pending with the change set and approval references and the workspace is not yet created; when the change set has run, it answers with the persisted id, canonical name and colour, which ordinary task assignment takes by id. Ordinary task agents are not offered this tool.",
	}, func(ctx context.Context, in createWorkspaceInput) (mcpserver.Result, error) {
		if err := m.mustBeReeve(ctx); err != nil {
			return mcpserver.Result{}, err
		}
		if m.opts.Reeve.ChangeSets == nil {
			return mcpserver.Result{}, fmt.Errorf("this Legato takes no change sets here")
		}
		name, err := service.ValidateWorkspaceName(in.Name)
		if err != nil {
			return mcpserver.Result{}, err
		}
		color, err := service.NormalizeWorkspaceColor(in.Color)
		if err != nil {
			return mcpserver.Result{}, err
		}
		if existing, ok, err := m.findWorkspace(ctx, name); err != nil {
			return mcpserver.Result{}, err
		} else if ok {
			return workspaceResult(existing, "already_exists", fmt.Sprintf("A workspace named %q already exists (id %d, colour %s); nothing was created.", existing.Name, existing.ID, existing.Color)), nil
		}

		body, _ := json.Marshal(map[string]any{"name": name, "color": color})
		out, err := m.opts.Reeve.ChangeSets.Propose(ctx, m.opts.TaskID, "create the workspace "+name, []service.ChangeCall{
			{Kind: service.CallAPI, Method: "POST", Path: "/api/workspaces", Body: body},
		})
		if err != nil {
			return mcpserver.Result{}, err
		}
		_ = m.opts.Store.TouchReeveSession(ctx, m.opts.TaskID)

		switch out.State {
		case "done":
			// The set ran: re-read the store so the answer is the
			// persisted workspace, not the request.
			if found, ok, err := m.findWorkspace(ctx, name); err != nil {
				return mcpserver.Result{}, err
			} else if ok {
				return workspaceResult(found, "created", fmt.Sprintf("Created workspace %q (id %d, colour %s).", found.Name, found.ID, found.Color)), nil
			}
			return mcpserver.Result{}, fmt.Errorf("change set %s reported done, but no workspace named %q is persisted", out.ID, name)
		case "failed":
			// A name taken while the set ran is an existing workspace,
			// not a failure to report as one.
			if found, ok, err := m.findWorkspace(ctx, name); err == nil && ok {
				return workspaceResult(found, "already_exists", fmt.Sprintf("A workspace named %q already exists (id %d, colour %s); the change set did not create a second one.", found.Name, found.ID, found.Color)), nil
			}
			return mcpserver.Result{}, fmt.Errorf("change set %s failed: %s", out.ID, out.Report)
		case "denied":
			return mcpserver.Result{}, fmt.Errorf("change set %s was denied. The operator's note: %s", out.ID, noteOrNone(out.Note))
		default:
			// pending, approved or running: not confirmed yet.
			text := fmt.Sprintf("Change set %s is pending (state %s, approval %s): the workspace %q is not created yet. A [legato change set] message will tell you the result; do not claim it exists before then.", out.ID, out.State, out.ApprovalID, name)
			return mcpserver.Result{
				Text: text,
				Data: map[string]any{"outcome": "pending", "state": out.State, "change_set_id": out.ID, "approval_id": out.ApprovalID, "name": name},
			}, nil
		}
	})
}

// findWorkspace looks a workspace up by name, ignoring case, in the store
// this session writes through.
func (m *mcpTools) findWorkspace(ctx context.Context, name string) (service.Workspace, bool, error) {
	stored, err := m.opts.Store.ListWorkspaces(ctx)
	if err != nil {
		return service.Workspace{}, false, err
	}
	converted := make([]service.Workspace, len(stored))
	for i, w := range stored {
		converted[i] = service.Workspace{ID: w.ID, Name: w.Name}
		if w.Color != nil {
			converted[i].Color = *w.Color
		}
	}
	found, ok := service.FindWorkspaceByName(converted, name)
	return found, ok, nil
}

// workspaceResult is a created or already-existing workspace's answer.
func workspaceResult(workspace service.Workspace, outcome, text string) mcpserver.Result {
	return mcpserver.Result{
		Text: text,
		Data: map[string]any{
			"outcome": outcome,
			"id":      workspace.ID,
			"name":    workspace.Name,
			"color":   workspace.Color,
		},
	}
}
