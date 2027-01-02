package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"strings"

	"github.com/cpave3/legato/internal/engine/mcpserver"
	"github.com/cpave3/legato/internal/engine/workflow"
	"github.com/cpave3/legato/internal/service"
)

type manageQuery struct {
	Action string         `json:"action" jsonschema:"search, read, validate, save or start"`
	Name   string         `json:"name,omitempty"`
	Query  string         `json:"query,omitempty"`
	YAML   string         `json:"yaml,omitempty"`
	Digest string         `json:"digest,omitempty"`
	Inputs map[string]any `json:"inputs,omitempty" jsonschema:"workflow input names and typed JSON values"`
	Reason string         `json:"reason,omitempty"`
	Offset int            `json:"offset,omitempty"`
}

func (m *mcpTools) readJSON(ctx context.Context, method, path string, body, out any) error {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	status, b, err := m.apiBytes(ctx, method, path, raw, 16<<20)
	if err != nil {
		return err
	}
	if status != 200 {
		return fmt.Errorf("%s returned %d: %s", path, status, clipLine(safeText(string(b)), 400))
	}
	if json.Unmarshal(b, out) != nil {
		return fmt.Errorf("invalid or oversized response from %s", path)
	}
	return nil
}

func (m *mcpTools) change(ctx context.Context, reason, method, path string, body any) (any, error) {
	if m.opts.Reeve.ChangeSets == nil || strings.TrimSpace(reason) == "" {
		return nil, fmt.Errorf("changes require a reason and the change-set service")
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	return m.propose(ctx, reason, []service.ChangeCall{{Kind: service.CallAPI, Path: path, Method: method, Body: raw}})
}

func (m *mcpTools) workflowManage() mcpserver.Tool {
	return supervisionTool(m, "workflow_manage", "Search by query, read by name, validate yaml without writing, save with name, yaml, digest and reason, or start by name with inputs and reason. Use draft_workflow for new definitions. No trigger changes.", false, m.manageWorkflow)
}

func (m *mcpTools) manageWorkflow(ctx context.Context, q manageQuery) (any, error) {
	if q.Offset < 0 || q.Offset != 0 && q.Action != "search" && q.Action != "read" || q.Query != "" && q.Action != "search" || q.Inputs != nil && q.Action != "start" || q.Digest != "" && q.Action != "save" || q.YAML != "" && q.Action != "save" && q.Action != "validate" || q.Reason != "" && q.Action != "save" && q.Action != "start" {
		return nil, fmt.Errorf("unexpected field for %s", q.Action)
	}
	out := map[string]any{}
	switch q.Action {
	case "search":
		if q.Name != "" {
			return nil, fmt.Errorf("use query to search")
		}
		var list struct {
			Definitions []struct {
				Name, Title, Description string
				Editable                 bool
			}
		}
		if err := m.readJSON(ctx, "GET", "/api/workflows?q="+url.QueryEscape(q.Query), nil, &list); err != nil {
			return nil, err
		}
		var rows []any
		for _, d := range list.Definitions {
			rows = append(rows, map[string]any{"name": d.Name, "title": clipLine(safeText(d.Title), 150), "description": clipLine(safeText(d.Description), 350), "editable": d.Editable})
		}
		return resultPage(out, "definitions", rows, q.Offset, 30)
	case "validate":
		if q.Name != "" || q.YAML == "" {
			return nil, fmt.Errorf("validate takes yaml alone")
		}
		var check struct {
			Definition  *struct{ Name string }
			Diagnostics []workflow.Diagnostic
		}
		if err := m.readJSON(ctx, "POST", "/api/workflow-files/check", map[string]string{"yaml": q.YAML}, &check); err != nil {
			return nil, err
		}
		out["valid"] = check.Definition != nil
		for i := range check.Diagnostics {
			check.Diagnostics[i].Message = safeText(check.Diagnostics[i].Message)
		}
		out["diagnostics"] = check.Diagnostics
		return out, nil
	case "read", "save", "start":
		if q.Name == "" || strings.ContainsAny(q.Name, "/\\?#%") || q.Name == "." || q.Name == ".." {
			return nil, fmt.Errorf("give a workflow name")
		}
	default:
		return nil, fmt.Errorf("unknown workflow action")
	}
	path := "/api/workflows/" + url.PathEscape(q.Name)
	var file struct {
		YAML, Digest, Reason string
		Editable             bool
	}
	if err := m.readJSON(ctx, "GET", path+"/file", nil, &file); err != nil {
		return nil, err
	}
	d, err := workflow.Parse(q.Name, []byte(file.YAML))
	if err != nil {
		return nil, err
	}
	switch q.Action {
	case "read":
		out["name"], out["inputs"], out["digest"], out["editable"], out["reason"] = d.Name, d.Inputs, file.Digest, file.Editable, file.Reason
		text := safeText(file.YAML)
		for key, input := range d.Inputs {
			raw, _ := json.Marshal(input)
			if input.Secret || safeText(key+"=value") != key+"=value" || safeText(string(raw)) != string(raw) {
				d.Inputs[key] = workflow.Input{Type: input.Type, Required: input.Required, Secret: true}
				text = "[redacted] workflow contains sensitive inputs"
			}
		}
		out["redacted"] = text != file.YAML
		return textPage(out, "yaml", text, q.Offset)
	case "save":
		if !file.Editable || file.Digest == "" || q.Digest != file.Digest {
			return nil, fmt.Errorf("not editable or stale digest, read again")
		}
		next, err := workflow.Parse(q.Name, []byte(q.YAML))
		if err != nil {
			return nil, err
		}
		if next.Name != d.Name || !reflect.DeepEqual(next.On, d.On) || strings.Contains(q.YAML, "[redacted]") || safeText(q.YAML) != q.YAML || safeText(file.YAML) != file.YAML {
			return nil, fmt.Errorf("keep the name and triggers unchanged and never save redacted text")
		}
		return m.change(ctx, q.Reason, "PUT", path+"/file", map[string]string{"yaml": q.YAML, "digest": q.Digest})
	}
	inputs := map[string]string{}
	for k, v := range q.Inputs {
		spec, ok := d.Inputs[k]
		if !ok {
			return nil, fmt.Errorf("unknown input %q", k)
		}
		if spec.Secret || safeText(k+"=value") != k+"=value" {
			return nil, fmt.Errorf("use the operator workflow form for sensitive inputs")
		}
		switch spec.Type {
		case "json":
			b, _ := json.Marshal(v)
			inputs[k] = string(b)
		case "integer", "boolean":
			_, boolean := v.(bool)
			_, number := v.(float64)
			if spec.Type == "boolean" && !boolean || spec.Type == "integer" && !number {
				return nil, fmt.Errorf("%s requires a JSON %s", k, spec.Type)
			}
			inputs[k] = fmt.Sprint(v)
		default:
			value, ok := v.(string)
			if !ok {
				return nil, fmt.Errorf("%s requires a string", k)
			}
			inputs[k] = value
		}
	}
	if _, err := d.NormalizeInputs(inputs); err != nil {
		return nil, err
	}
	return m.change(ctx, q.Reason, "POST", path+"/runs", map[string]any{"inputs": inputs})
}

func (m *mcpTools) ticketManage() mcpserver.Tool {
	return supervisionTool(m, "ticket_manage", "Use the configured Burnlite project. Search by query or read a key. For create, claim, update or link supply holder, reason and a unique request_id. Read first for expected_revision. Reuse the same ID for the same request. Check uncertain writes before proceeding.", false, func(ctx context.Context, q service.TicketRequest) (any, error) {
		if err := q.Validate(); err != nil {
			return nil, err
		}
		if !q.ReadOnly() {
			return m.change(ctx, q.Reason, "POST", "/api/reeve/tickets/write", q)
		}
		var out map[string]any
		if err := m.readJSON(ctx, "POST", "/api/reeve/tickets/read", q, &out); err != nil {
			return nil, err
		}
		return out, nil
	})
}
