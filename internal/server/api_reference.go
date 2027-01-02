package server

import (
	"fmt"
	"strings"

	"github.com/cpave3/legato/config"
)

// The manual's API page (site/src/content/docs/reference/api.md) is written
// from routeClassTable by apiReference: every route with its method, its
// class and what it does, and the body of the routes most called. Run
// go test ./internal/server -run TestTheAPIReferencePageIsCurrent -update
// after changing a route.

// everydayCall is a common job and the call that does it, at the top of the
// API page in everyday words, so the Reeve's docs search finds it.
type everydayCall struct {
	To      string
	Method  string
	Pattern string
	Query   string
	Body    string
}

var everydayCalls = []everydayCall{
	{"Read the board: its columns and cards", "GET", "/api/board", "", ""},
	{"Read a task in brief: its column, pull requests and latest note", "GET", "/api/tasks/{id}", "?view=summary", ""},
	{"Read a task in full, with its description and notes", "GET", "/api/tasks/{id}", "", ""},
	{"Read a task's notes, each in full, with its source and time", "GET", "/api/tasks/{id}/notes", "", ""},
	{"List a task's plans, newest first", "GET", "/api/tasks/{id}/plans", "", ""},
	{"Read a plan: its text, revision and status", "GET", "/api/plans/{plan_id}", "", ""},
	{"Read a plan as an earlier revision has it", "GET", "/api/plans/{plan_id}", "?revision=1", ""},
	{"List a task's designs, newest first", "GET", "/api/tasks/{id}/designs", "", ""},
	{"Create a task (a card)", "POST", "/api/tasks", "", `{"title": "…", "column": "Backlog"}`},
	{"Move a card to another column", "PATCH", "/api/tasks/{id}", "", `{"column": "Done"}`},
	{"Put a card just above another in its column (`null` for last)", "PATCH", "/api/tasks/{id}", "", `{"before": "LEG-12"}`},
	{"Rename a task or change its description", "PATCH", "/api/tasks/{id}", "", `{"title": "…", "description": "…"}`},
	{"Archive a done task", "POST", "/api/tasks/{id}/archive", "", ""},
	{"Link a pull request to a task", "POST", "/api/tasks/{id}/link-pr", "", `{"owner": "…", "repo": "…", "pr_number": 12}`},
	{"List the agents", "GET", "/api/agents", "", ""},
	{"Check on some agents in brief", "GET", "/api/agents", "?view=compact&status=running&task=<id>,<id>&workspace=<name>", ""},
	{"List the agents at some stages", "GET", "/api/agents", "?stage=reviewing,finished", ""},
	{"Set an agent's stage", "PUT", "/api/agents/{task_id}/stage", "", `{"stage": "finished", "reason": "…"}`},
	{"Start an agent on a task", "POST", "/api/tasks/{id}/agent", "", `{"agent_kind": "claude-code", "prompt": "…"}`},
	{"Message an agent that is running", "POST", "/api/tasks/{id}/agent", "", `{"prompt": "…"}`},
	{"Start a macro on a task (and one of its pull requests)", "POST", "/api/tasks/{id}/macro", "", `{"name": "Review", "pr": {"repo": "owner/name", "pr_number": 12}}`},
	{"Read what an agent said and did last", "GET", "/api/agents/{task_id}/conversation", "", ""},
	{"Stop an agent", "POST", "/api/agents/kill", "", `{"task_id": "<id>"}`},
	{"Restart an agent, keeping its conversation", "POST", "/api/agents/{task_id}/restart", "", ""},
	{"Move a Claude Code agent's conversation to another Claude account", "POST", "/api/agents/{task_id}/restart", "", `{"account": "spare"}`},
	{"List what needs attention", "GET", "/api/attention", "", ""},
	{"List what the Attention rail shows, by its settings", "GET", "/api/attention", "?view=rail", ""},
	{"Dismiss an attention item, as you saw it (`source_revision` from the list)", "POST", "/api/attention/{id}/dismiss", "", `{"expected_revision": "<source_revision>"}`},
	{"Find a setting, list or entry by name, with its value and where it comes from", "GET", "/api/config/search", "?q=reviewer", ""},
	{"Change a setting", "PUT", "/api/config/settings/{key}", "", `{"value": …}`},
	{"Change an entry of a settings list, such as a usage profile", "PUT", "/api/config/lists/{list}/{name}", "", `{"value": {…}}`},
	{"See which reviewer or agent wins for a repository, and why", "GET", "/api/config/explain", "?key=review_passes.reviewer&repo=owner/name", ""},
	{"List the workers this Legato hands tasks to", "GET", "/api/settings/workers", "", ""},
	{"Read what a worker's review passes can do", "GET", "/api/settings/workers/{instance_id}/review-passes", "", ""},
	{"Hand a task to a worker, with its review passes", "POST", "/api/tasks/{id}/handoff", "", handOffBody},
}

// handOffBody is the Hand off form's request: see "Handing a task to a
// worker" on the page.
const handOffBody = `{"worker": "<instance_id>", "purpose": "make-change", "kind": "new-branch", "branch": "…", "repo": "owner/name", "agent_kind": "claude-code", "model": "…", "review": {"enabled": true, "agent": "codex", "model": "…", "tier": "…", "skill": "…", "max_passes": 3, "preset": "…"}, "workflow": "…", "hooks_off": ["…"]}`

// routeBodies is the request body of the routes most called, by
// "METHOD pattern"; … stands for a value of your own.
var routeBodies = map[string]string{
	"POST /api/tasks":                              `{"title": "…", "description": "…", "column": "Backlog", "priority": "", "workspace_id": 1}`,
	"PATCH /api/tasks/{id}":                        `{"title": "…", "description": "…", "column": "Done", "before": "LEG-12", "workspace_id": 1}`,
	"POST /api/tasks/{id}/agent":                   `{"agent_kind": "claude-code", "model": "…", "tier": "…", "prompt": "…", "working_dir": "…", "repo": "owner/name", "resources": ["…"], "hooks_off": ["…"]}`,
	"POST /api/tasks/{id}/macro":                   `{"name": "Review", "pr": {"repo": "owner/name", "pr_number": 12, "url": "…"}}`,
	"POST /api/tasks/{id}/link-pr":                 `{"owner": "…", "repo": "…", "pr_number": 12}`,
	"POST /api/agents/spawn":                       `{"title": "…", "agent_kind": "claude-code", "model": "…", "tier": "…", "working_dir": "…", "prompt": "…", "hooks_off": ["…"]}`,
	"PUT /api/workflows/{name}/triggers/{trigger}": `{"enabled": false}`,
	"PUT /api/page-favorites/{kind}":               `{"workflows": ["review-loop", "discuss-pr"]}`,
	"POST /api/workflow-templates/{template}":      `{"name": "…", "folder": "global"}`,
	"POST /api/workflow-drafts":                    `{"yaml": "schema_version: 2\nname: …"}`,
	"PUT /api/workflows/{name}/file":               `{"yaml": "schema_version: 2\nname: …", "digest": "sha256:…", "confirm_triggers": false}`,
	"DELETE /api/workflows/{name}/file":            `{"digest": "sha256:…"}`,
	"POST /api/workflows/{name}/copy":              `{"folder": "global"}`,
	"POST /api/workflow-files":                     `{"yaml": "schema_version: 2\nname: …", "folder": "global", "confirm_triggers": false}`,
	"POST /api/workflow-files/check":               `{"yaml": "schema_version: 2\nname: …"}`,
	"POST /api/workflow-files/upgrade":             `{"yaml": "schema_version: 1\nname: …"}`,
	"POST /api/agents/kill":                        `{"task_id": "<id>"}`,
	"POST /api/agents/{task_id}/restart":           `{"switch_sandbox": false, "account": "…"}`,
	"POST /api/agents/{task_id}/compact":           `{"instructions": "…"}`,
	"PATCH /api/agents/{task_id}/notify":           `{"enabled": true}`,
	"PUT /api/agents/{task_id}/group":              `{"group": "…"}`,
	"PUT /api/agents/{task_id}/stage":              `{"stage": "finished", "reason": "…"}`,
	"PUT /api/agent-groups/{name}":                 `{"name": "…"}`,
	"POST /api/agents/{task_id}/chimera/send":      `{"content": "…"}`,
	"POST /api/agents/{task_id}/message-exact":     `{"task_id":"...","slot":"main","execution_id":"ex-...","attempt_id":"wa-...","content":"..."}`,
	"POST /api/reeve/tickets/read":                 `{"provider":"burnlite","project":"DEM","key":"DEM-1","action":"read"}`,
	"POST /api/reeve/tickets/write":                `{"provider":"burnlite","project":"DEM","key":"DEM-1","action":"update","expected_revision":0,"holder":"review","description":"…","request_id":"edit-1","reason":"Refine scope"}`,
	"PUT /api/config/settings/{key}":               `{"value": …}`,
	"POST /api/attention/{id}/actions/{action_id}": `{"expected_revision": "<source_revision>", "text": "…", "confirmed": false}`,
	"POST /api/attention/{id}/dismiss":             `{"expected_revision": "<source_revision>"}`,
	"PUT /api/settings/theme":                      `{"id": "ocular-dark-vivid", "expected_revision": 0}`,
	"PUT /api/settings/skills/{name}":              `{"enabled": false}`,
	"PUT /api/settings/managed-hooks/{name}":       `{"enabled": false}`,
	"PUT /api/settings/review-presets/{name}":      `{"yaml": "extends: legato-v1\nstages:\n  rules: [shape, placement]\n"}`,
	"PUT /api/config/lists/{list}/{name}":          `{"value": {…}}`,
	"POST /api/config/check":                       `{"ref": "usage.profiles/Economy.reviewer", "value": {…}, "action": "set"}`,
	"POST /api/reeve/message":                      `{"text": "…"}`,
	"POST /api/tasks/{id}/handoff":                 handOffBody,
	"POST /api/scope/batches":                      `{"origin": "http://localhost:5173", "pins": [{"comment": "…", "page": {"url": "http://localhost:5173/…"}, "target": {"selectors": ["…"]}, "screenshot": "data:image/jpeg;base64,…"}]}`,
	"POST /api/scope/pins/{id}/reopen":             `{"comment": "…"}`,
}

// apiGroups are the page's sections, each the routes whose pattern starts
// with one of its prefixes; the first group that matches takes a route.
var apiGroups = []struct {
	Title    string
	Prefixes []string
}{
	{"Tasks and cards", []string{"/api/tasks"}},
	{"Agents", []string{"/api/agents", "/api/preparing-agents", "/api/ui-items", "/agent-ui-"}},
	{"Board", []string{"/api/board", "/api/workspaces", "/api/remote", "/api/repo/", "/api/ticket-providers"}},
	{"Attention and reports", []string{"/api/attention", "/api/report", "/api/report/usage", "/api/navigation-summary", "/api/usage", "/api/usage/defaults"}},
	{"The Reeve", []string{"/api/reeve", "/api/integrations/reeve"}},
	{"Approvals and devices", []string{"/api/approvals", "/api/devices"}},
	{"Credentials", []string{"/api/credentials"}},
	{"Plans, designs, reviews and learnings", []string{"/api/plans", "/api/designs", "/api/review", "/api/learning", "/plan-images", "/review-images"}},
	{"Legato Scope", []string{"/api/scope"}},
	{"Knowledge", []string{"/api/knowledge"}},
	{"Workflows and swarms", []string{"/api/workflow", "/api/swarm"}},
	{"Settings, updates and the machine", []string{"/api/settings", "/api/config", "/api/doctor", "/api/setup", "/api/updates", "/api/codeeval", "/api/restart", "/api/hot-reload", "/api/engram", "/api/adapters", "/api/macros", "/api/directories", "/api/repositories", "/api/resources", "/api/job-clones", "/api/voice"}},
	{"Instances and integrations", []string{"/api/integrations", "/api/workers", "/api/pair", "/oauth"}},
	{"Other", []string{""}},
}

func apiGroupOf(pattern string) int {
	for i, g := range apiGroups {
		for _, p := range g.Prefixes {
			if strings.HasPrefix(pattern, p) {
				return i
			}
		}
	}
	return len(apiGroups) - 1
}

// apiReference is the API page.
func apiReference() string {
	var b strings.Builder
	b.WriteString(`---
title: API
description: Every route of Legato's web API, with its method, its body and what the Reeve needs to call it. How to move a card, stop or kill an agent, or message an agent.
sidebar:
  order: 25
---

<!-- Written by go test ./internal/server -run TestTheAPIReferencePageIsCurrent -update from the route table. Do not edit. -->

The web UI, the phone and the Reeve all use this API. Each call carries the web token as ` + "`Authorization: Bearer <token>`" + ` (see [Web authentication](/legato/security/web-auth/)). Bodies are JSON.

The **class** says what a call needs when the Reeve makes it with its ` + "`legato_api`" + ` tool:

- **read** runs at once. Every ` + "`GET`" + ` is a read, except the few marked otherwise below. A route Legato does not serve answers 404.
- **change** and **risky** become a change set for you to approve. A risky one can need a signed approval. See [The Reeve](/legato/using/reeve/).
- **never** is refused, whatever you approve.

A card on the board is a task: its ID is the task's. An agent is addressed by its task's ID.

## Everyday calls

| To | Call | Body |
| --- | --- | --- |
`)
	for _, c := range everydayCalls {
		fmt.Fprintf(&b, "| %s | `%s %s%s` | %s |\n", c.To, c.Method, displayPath(c.Pattern), c.Query, code(c.Body))
	}
	b.WriteString(`
## Handing a task to a worker

` + "`POST /api/tasks/<id>/handoff`" + ` sends a task to a worker, as the board's **Hand off** form does, and answers ` + "`201`" + ` with ` + "`{\"away\": …}`" + `. Its body:

- ` + "`worker`" + `: the worker's instance ID, from ` + "`GET /api/settings/workers`" + `.
- ` + "`purpose`" + `: ` + "`make-change`" + ` or ` + "`find-out`" + `.
- ` + "`kind`" + `: ` + "`new-branch`" + `, or ` + "`pushed-branch`" + ` with the branch on GitHub in ` + "`branch`" + `.
- ` + "`repo`" + `: the repository, ` + "`owner/name`" + `.
- ` + "`agent_kind`" + `: the author's agent tool; empty for the worker's default.
- ` + "`review`" + ` (make-change only, optional): what changes of the worker's review passes for this handoff. Leave it out to keep the worker's settings. ` + "`enabled`" + ` turns them on or off; ` + "`agent`" + ` is the reviewer's tool, with ` + "`model`" + ` or one of its ` + "`tier`" + `s; ` + "`skill`" + ` and ` + "`max_passes`" + ` (at least 1); ` + "`preset`" + `, one of the worker's review presets by name (the worker freezes its own definition of it). A field left out keeps the worker's. ` + "`GET /api/settings/workers/<instance_id>/review-passes`" + ` says the worker's settings and the tools, tiers, skills and review presets it has, with its default preset; anything else is refused with ` + "`422`" + ` in the worker's words.
- ` + "`workflow`" + ` (optional): the worker's handoff workflow to run the task through, by name, in place of its built-in process; leave it out for the worker's default (its handoff workflow with ` + "`default: true`" + `, else the built-in process). A worker lists its handoff workflows in its advert, ` + "`advert.workflows`" + ` of ` + "`GET /api/settings/workers`" + `: each with its ` + "`name`" + `, ` + "`title`" + `, ` + "`description`" + `, the ` + "`purposes`" + ` it takes (empty for any), the ` + "`inputs`" + ` it fills and whether it is the ` + "`default`" + `. A name it does not list, or one whose purposes leave out the handoff's, is refused with ` + "`422`" + `; a worker too old for workflows with ` + "`409`" + `, saying to update it.
`)
	groups := make([][]routeClassEntry, len(apiGroups))
	for _, e := range routeClassTable {
		if e.Pattern == notServedPattern {
			continue
		}
		i := apiGroupOf(e.Pattern)
		groups[i] = append(groups[i], e)
	}
	for i, g := range apiGroups {
		if len(groups[i]) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n## %s\n\n| Method | Route | Class | What it does | Body |\n| --- | --- | --- | --- | --- |\n", g.Title)
		for _, e := range groups[i] {
			fmt.Fprintf(&b, "| `%s` | `%s` | %s | %s | %s |\n", e.Method, e.Pattern, e.Class, cell(e.Description), code(routeBodies[e.Method+" "+e.Pattern]))
		}
	}
	b.WriteString("\nThe settings routes (`/api/config/settings/{key}`, `/api/config/lists/{list}/{name}`) take each setting's class from the [configuration reference](/legato/reference/configuration/): the class above is the least a change needs.\n")
	b.WriteString(`
## Settings lists

Each list of named entries kept beside config.yaml, and the route that saves one of its entries (` + "`DELETE`" + ` on the same route removes it). The Reeve's ` + "`settings`" + ` tool finds and changes them by name.

| List | Key | Class | Save an entry |
| --- | --- | --- | --- |
`)
	for _, l := range config.EntryListDefs() {
		fmt.Fprintf(&b, "| %s | `%s` | %s | `PUT /api/config/lists/%s/<name>` |\n", cell(l.Title), l.Key, l.Class, l.Key)
	}
	return b.String()
}

// displayPath writes a pattern's wildcards as <id>.
func displayPath(pattern string) string {
	r := strings.NewReplacer("{task_id}", "<id>", "{id}", "<id>", "{", "<", "}", ">")
	return r.Replace(pattern)
}

func code(s string) string {
	if s == "" {
		return ""
	}
	return "`" + cell(s) + "`"
}

func cell(s string) string { return strings.ReplaceAll(s, "|", `\|`) }
