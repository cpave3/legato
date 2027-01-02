---
title: API
description: Every route of Legato's web API, with its method, its body and what the Reeve needs to call it. How to move a card, stop or kill an agent, or message an agent.
sidebar:
  order: 25
---

<!-- Written by go test ./internal/server -run TestTheAPIReferencePageIsCurrent -update from the route table. Do not edit. -->

The web UI, the phone and the Reeve all use this API. Each call carries the web token as `Authorization: Bearer <token>` (see [Web authentication](/legato/security/web-auth/)). Bodies are JSON.

The **class** says what a call needs when the Reeve makes it with its `legato_api` tool:

- **read** runs at once. Every `GET` is a read, except the few marked otherwise below. A route Legato does not serve answers 404.
- **change** and **risky** become a change set for you to approve. A risky one can need a signed approval. See [The Reeve](/legato/using/reeve/).
- **never** is refused, whatever you approve.

A card on the board is a task: its ID is the task's. An agent is addressed by its task's ID.

## Everyday calls

| To | Call | Body |
| --- | --- | --- |
| Read the board: its columns and cards | `GET /api/board` |  |
| Read a task in brief: its column, pull requests and latest note | `GET /api/tasks/<id>?view=summary` |  |
| Read a task in full, with its description and notes | `GET /api/tasks/<id>` |  |
| Read a task's notes, each in full, with its source and time | `GET /api/tasks/<id>/notes` |  |
| List a task's plans, newest first | `GET /api/tasks/<id>/plans` |  |
| Read a plan: its text, revision and status | `GET /api/plans/<plan_id>` |  |
| Read a plan as an earlier revision has it | `GET /api/plans/<plan_id>?revision=1` |  |
| List a task's designs, newest first | `GET /api/tasks/<id>/designs` |  |
| Create a task (a card) | `POST /api/tasks` | `{"title": "…", "column": "Backlog"}` |
| Move a card to another column | `PATCH /api/tasks/<id>` | `{"column": "Done"}` |
| Put a card just above another in its column (`null` for last) | `PATCH /api/tasks/<id>` | `{"before": "LEG-12"}` |
| Rename a task or change its description | `PATCH /api/tasks/<id>` | `{"title": "…", "description": "…"}` |
| Archive a done task | `POST /api/tasks/<id>/archive` |  |
| Link a pull request to a task | `POST /api/tasks/<id>/link-pr` | `{"owner": "…", "repo": "…", "pr_number": 12}` |
| List the agents | `GET /api/agents` |  |
| Check on some agents in brief | `GET /api/agents?view=compact&status=running&task=<id>,<id>&workspace=<name>` |  |
| List the agents at some stages | `GET /api/agents?stage=reviewing,finished` |  |
| Set an agent's stage | `PUT /api/agents/<id>/stage` | `{"stage": "finished", "reason": "…"}` |
| Start an agent on a task | `POST /api/tasks/<id>/agent` | `{"agent_kind": "claude-code", "prompt": "…"}` |
| Message an agent that is running | `POST /api/tasks/<id>/agent` | `{"prompt": "…"}` |
| Start a macro on a task (and one of its pull requests) | `POST /api/tasks/<id>/macro` | `{"name": "Review", "pr": {"repo": "owner/name", "pr_number": 12}}` |
| Read what an agent said and did last | `GET /api/agents/<id>/conversation` |  |
| Stop an agent | `POST /api/agents/kill` | `{"task_id": "<id>"}` |
| Restart an agent, keeping its conversation | `POST /api/agents/<id>/restart` |  |
| Move a Claude Code agent's conversation to another Claude account | `POST /api/agents/<id>/restart` | `{"account": "spare"}` |
| List what needs attention | `GET /api/attention` |  |
| List what the Attention rail shows, by its settings | `GET /api/attention?view=rail` |  |
| Dismiss an attention item, as you saw it (`source_revision` from the list) | `POST /api/attention/<id>/dismiss` | `{"expected_revision": "<source_revision>"}` |
| Find a setting, list or entry by name, with its value and where it comes from | `GET /api/config/search?q=reviewer` |  |
| Change a setting | `PUT /api/config/settings/<key>` | `{"value": …}` |
| Change an entry of a settings list, such as a usage profile | `PUT /api/config/lists/<list>/<name>` | `{"value": {…}}` |
| See which reviewer or agent wins for a repository, and why | `GET /api/config/explain?key=review_passes.reviewer&repo=owner/name` |  |
| List the workers this Legato hands tasks to | `GET /api/settings/workers` |  |
| Read what a worker's review passes can do | `GET /api/settings/workers/<instance_id>/review-passes` |  |
| Hand a task to a worker, with its review passes | `POST /api/tasks/<id>/handoff` | `{"worker": "<instance_id>", "purpose": "make-change", "kind": "new-branch", "branch": "…", "repo": "owner/name", "agent_kind": "claude-code", "model": "…", "review": {"enabled": true, "agent": "codex", "model": "…", "tier": "…", "skill": "…", "max_passes": 3, "preset": "…"}, "workflow": "…", "hooks_off": ["…"]}` |

## Handing a task to a worker

`POST /api/tasks/<id>/handoff` sends a task to a worker, as the board's **Hand off** form does, and answers `201` with `{"away": …}`. Its body:

- `worker`: the worker's instance ID, from `GET /api/settings/workers`.
- `purpose`: `make-change` or `find-out`.
- `kind`: `new-branch`, or `pushed-branch` with the branch on GitHub in `branch`.
- `repo`: the repository, `owner/name`.
- `agent_kind`: the author's agent tool; empty for the worker's default.
- `review` (make-change only, optional): what changes of the worker's review passes for this handoff. Leave it out to keep the worker's settings. `enabled` turns them on or off; `agent` is the reviewer's tool, with `model` or one of its `tier`s; `skill` and `max_passes` (at least 1); `preset`, one of the worker's review presets by name (the worker freezes its own definition of it). A field left out keeps the worker's. `GET /api/settings/workers/<instance_id>/review-passes` says the worker's settings and the tools, tiers, skills and review presets it has, with its default preset; anything else is refused with `422` in the worker's words.
- `workflow` (optional): the worker's handoff workflow to run the task through, by name, in place of its built-in process; leave it out for the worker's default (its handoff workflow with `default: true`, else the built-in process). A worker lists its handoff workflows in its advert, `advert.workflows` of `GET /api/settings/workers`: each with its `name`, `title`, `description`, the `purposes` it takes (empty for any), the `inputs` it fills and whether it is the `default`. A name it does not list, or one whose purposes leave out the handoff's, is refused with `422`; a worker too old for workflows with `409`, saying to update it.

## Tasks and cards

| Method | Route | Class | What it does | Body |
| --- | --- | --- | --- | --- |
| `GET` | `/api/tasks` | read | List the tasks |  |
| `POST` | `/api/tasks` | change | Create a task | `{"title": "…", "description": "…", "column": "Backlog", "priority": "", "workspace_id": 1}` |
| `GET` | `/api/tasks/search` | read | Search the tasks |  |
| `POST` | `/api/tasks/{id}/archive` | change | Archive a task |  |
| `POST` | `/api/tasks/{id}/restore` | change | Restore an archived task |  |
| `GET` | `/api/tasks/archived` | read | List the archived tasks |  |
| `GET` | `/api/tasks/{id}/activity` | read | Read a task's activity |  |
| `GET` | `/api/tasks/{id}/notes` | read | Read a task's notes in full |  |
| `GET` | `/api/tasks/{id}/plans` | read | List a task's plans |  |
| `GET` | `/api/tasks/{id}/designs` | read | List a task's designs |  |
| `GET` | `/api/tasks/{id}/stacks` | read | List a task's branch stacks |  |
| `GET` | `/api/tasks/{id}/stacks/{clone}/document` | read | Read a branch stack's import file |  |
| `POST` | `/api/tasks/{id}/agent` | change | Start, resume or message a task's agent | `{"agent_kind": "claude-code", "model": "…", "tier": "…", "prompt": "…", "working_dir": "…", "repo": "owner/name", "resources": ["…"], "hooks_off": ["…"]}` |
| `POST` | `/api/tasks/{id}/macro` | change | Start a macro on a task: its agent starts or is messaged | `{"name": "Review", "pr": {"repo": "owner/name", "pr_number": 12, "url": "…"}}` |
| `POST` | `/api/tasks/{id}/worktree` | change | Create a worktree for a task |  |
| `GET` | `/api/tasks/{id}/artifacts` | read | List a task's artifacts |  |
| `POST` | `/api/tasks/{id}/link-pr` | change | Link a pull request to a task | `{"owner": "…", "repo": "…", "pr_number": 12}` |
| `GET` | `/api/tasks/{id}/pr-preview` | read | Preview a pull request |  |
| `POST` | `/api/tasks/{id}/unlink-pr` | change | Unlink a task's pull request |  |
| `PUT` | `/api/tasks/{id}/code-context` | change | Set a task's repository and branch |  |
| `POST` | `/api/tasks/{id}/refresh-pr` | change | Refresh a task's pull request |  |
| `POST` | `/api/tasks/{id}/rediscover-pr` | change | Find a task's pull request again |  |
| `GET` | `/api/tasks/{id}` | read | Read a task |  |
| `PATCH` | `/api/tasks/{id}` | change | Edit or move a task | `{"title": "…", "description": "…", "column": "Done", "before": "LEG-12", "workspace_id": 1}` |
| `DELETE` | `/api/tasks/{id}` | risky | Delete a task |  |
| `POST` | `/api/tasks/{id}/handoff` | change | Hand a task to a worker | `{"worker": "<instance_id>", "purpose": "make-change", "kind": "new-branch", "branch": "…", "repo": "owner/name", "agent_kind": "claude-code", "model": "…", "review": {"enabled": true, "agent": "codex", "model": "…", "tier": "…", "skill": "…", "max_passes": 3, "preset": "…"}, "workflow": "…", "hooks_off": ["…"]}` |
| `POST` | `/api/tasks/{id}/return` | change | Return a finished task from its worker |  |
| `POST` | `/api/tasks/{id}/recall` | risky | Recall a task from its worker, stopping its agents |  |
| `POST` | `/api/tasks/{id}/take-back` | risky | Take a task back without its results |  |
| `POST` | `/api/tasks/{id}/away/review/{action}` | change | Act on an away task's review passes |  |

## Agents

| Method | Route | Class | What it does | Body |
| --- | --- | --- | --- | --- |
| `GET` | `/api/agents` | read | List the agents |  |
| `POST` | `/api/agents/spawn` | change | Start an agent | `{"title": "…", "agent_kind": "claude-code", "model": "…", "tier": "…", "working_dir": "…", "prompt": "…", "hooks_off": ["…"]}` |
| `POST` | `/api/agents/kill` | risky | Stop an agent | `{"task_id": "<id>"}` |
| `PATCH` | `/api/agents/{task_id}/notify` | change | Turn an agent's notifications on or off | `{"enabled": true}` |
| `PUT` | `/api/agents/{task_id}/group` | change | Put an agent's task in a group, or take it out | `{"group": "…"}` |
| `PUT` | `/api/agents/{task_id}/stage` | change | Set an agent's stage | `{"stage": "finished", "reason": "…"}` |
| `GET` | `/api/agents/{task_id}/stage-history` | read | Read an agent's stage history |  |
| `GET` | `/api/agents/{task_id}/terminal` | never | Type into an agent's terminal |  |
| `GET` | `/api/preparing-agents` | read | List the agents being prepared |  |
| `DELETE` | `/api/preparing-agents/{task_id}` | change | Dismiss an agent that failed to start |  |
| `GET` | `/api/agents/{task_id}/resources` | read | List an agent's resources |  |
| `POST` | `/api/agents/{task_id}/resources` | risky | Give an agent resources, restarting it if needed |  |
| `POST` | `/api/agents/{task_id}/restart` | risky | Restart an agent | `{"switch_sandbox": false, "account": "…"}` |
| `GET` | `/api/agents/{task_id}/plugins` | read | List the plugins an agent's view offers |  |
| `GET` | `/api/agents/{task_id}/plugins/{name}/page` | read | Read a plugin's page |  |
| `GET` | `/api/agents/{task_id}/plugins/{name}/context` | read | Read what a plugin is told of an agent |  |
| `POST` | `/api/agents/{task_id}/plugins/{name}/actions/{action}` | change | Run a plugin's action in its sandbox |  |
| `GET` | `/api/agents/{task_id}/plugins/{name}/values` | read | List what a plugin keeps for a task |  |
| `GET` | `/api/agents/{task_id}/plugins/{name}/values/{key}` | read | Read what a plugin keeps for a task |  |
| `PUT` | `/api/agents/{task_id}/plugins/{name}/values/{key}` | change | Keep a value for a plugin and a task |  |
| `DELETE` | `/api/agents/{task_id}/plugins/{name}/values/{key}` | change | Drop a value a plugin keeps for a task |  |
| `GET` | `/api/agents/{task_id}/plugins/{name}/records` | read | List the records a plugin's tools kept for a task |  |
| `GET` | `/api/agents/{task_id}/plugins/{name}/records/{id}` | read | Read a record a plugin's tool kept |  |
| `GET` | `/api/agents/{task_id}/plugins/{name}/files/{id}` | read | Read a file a plugin's tool kept |  |
| `POST` | `/api/agents/{task_id}/plugins/{name}/files/{id}/stream` | read | Get a short-lived address to stream a file a plugin's tool kept |  |
| `GET` | `/api/agents/{task_id}/managed-hooks` | read | Read an agent's managed hooks: those it has, and why each other is off |  |
| `POST` | `/api/agents/{task_id}/compact` | change | Compact an agent's context with its tool's own compaction, between turns; Claude Code also takes focus instructions | `{"instructions": "…"}` |
| `GET` | `/api/agents/interrupted` | read | List the agents a crash interrupted |  |
| `POST` | `/api/agents/interrupted/resume-all` | change | Resume every interrupted agent |  |
| `POST` | `/api/agents/{task_id}/resume` | change | Resume an interrupted agent, or start a new one in its place |  |
| `POST` | `/api/agents/{task_id}/dismiss` | change | Dismiss an interrupted agent |  |
| `GET` | `/api/agents/{task_id}/preview` | read | Preview an agent's terminal |  |
| `GET` | `/api/agents/{task_id}/conversation` | read | Read an agent's latest conversation |  |
| `GET` | `/api/agents/{task_id}/related` | read | List the agents on the other side of an agent's review loops |  |
| `GET` | `/api/agents/graph` | read | Read the agents' graph: each running agent's repository, worktree, badges and place in its active workflow runs, those runs, and the links between agents (recent peer messages, review runs, the Reeve's watches) |  |
| `GET` | `/api/agents/load` | read | Read the load: how many agents work or have background work (reviewers also apart), the machine's memory, load average and CPUs, and the agents started in the last hour and day by what started them |  |
| `GET` | `/api/agents/{task_id}/image` | read | Read an image an agent read |  |
| `POST` | `/api/agents/{task_id}/image` | change | Store a pasted image for an agent |  |
| `GET` | `/api/agents/{task_id}/ui-items` | read | List what an agent showed |  |
| `GET` | `/api/ui-items/{id}` | read | Read something an agent showed |  |
| `DELETE` | `/api/ui-items/{id}` | risky | Delete something an agent showed |  |
| `GET` | `/api/ui-items/{id}/studio/{rest...}` | read | Read from a studio |  |
| `POST` | `/api/ui-items/{id}/studio/{rest...}` | change | Change a studio's storyboard |  |
| `GET` | `/api/agents/{task_id}/changes` | read | Read what an agent's work has changed |  |
| `GET` | `/api/agents/{task_id}/review-briefing` | read | List an agent's review briefings |  |
| `GET` | `/api/agents/{task_id}/review-briefing/page` | read | Read a review briefing page |  |
| `GET` | `/agent-ui-images/` | read | Read an image an agent showed |  |
| `GET` | `/agent-ui-videos/` | read | Read a video an agent showed |  |
| `POST` | `/api/agents/{task_id}/chimera/discover` | change | Connect to an agent's native session |  |
| `POST` | `/api/agents/{task_id}/chimera/downgrade` | change | Switch an agent to its terminal |  |
| `GET` | `/api/agents/{task_id}/chimera/snapshot` | read | Read an agent's conversation |  |
| `GET` | `/api/agents/{task_id}/chimera/tool-calls/{call_id}` | read | Read one tool call of an agent's conversation in full |  |
| `POST` | `/api/agents/{task_id}/chimera/send` | change | Send a message to an agent | `{"content": "…"}` |
| `POST` | `/api/agents/{task_id}/message-exact` | change | Queue plain text only if this execution still owns the active native slot and attempt | `{"task_id":"...","slot":"main","execution_id":"ex-...","attempt_id":"wa-...","content":"..."}` |
| `POST` | `/api/agents/{task_id}/chimera/interrupt` | risky | Interrupt an agent |  |
| `POST` | `/api/agents/{task_id}/chimera/permission` | never | Answer an agent's permission request |  |
| `GET` | `/api/agents/{task_id}/chimera/modes` | read | List an agent's modes |  |
| `POST` | `/api/agents/{task_id}/chimera/modes` | risky | Change an agent's mode |  |
| `GET` | `/api/agents/{task_id}/chimera/commands` | read | List an agent's commands |  |
| `GET` | `/api/agents/{task_id}/chimera/skills` | read | List an agent's skills |  |
| `POST` | `/api/agents/{task_id}/chimera/bang` | never | Run a shell command in an agent's session |  |
| `GET` | `/api/agents/{task_id}/chimera/model` | read | Read an agent's model |  |
| `POST` | `/api/agents/{task_id}/chimera/model` | change | Change an agent's model |  |
| `GET` | `/api/agents/{task_id}/chimera/models` | read | List the models an agent can use |  |

## Board

| Method | Route | Class | What it does | Body |
| --- | --- | --- | --- | --- |
| `GET` | `/api/board` | read | Read the board |  |
| `POST` | `/api/board/sync` | change | Sync the board with its ticket providers |  |
| `POST` | `/api/board/archive-done` | risky | Archive every done task |  |
| `GET` | `/api/workspaces` | read | List the workspaces |  |
| `GET` | `/api/remote/search` | read | Search remote tickets |  |
| `POST` | `/api/remote/import` | change | Import a remote ticket |  |
| `GET` | `/api/repo/detect` | read | Detect the current repository |  |
| `GET` | `/api/ticket-providers` | read | List the ticket providers |  |

## Attention and reports

| Method | Route | Class | What it does | Body |
| --- | --- | --- | --- | --- |
| `GET` | `/api/usage` | read | Read how much of each subscription's usage limits is used, with the provider catalog |  |
| `GET` | `/api/usage/defaults` | read | Read the current usage defaults for new work in a repository, with where they come from |  |
| `PUT` | `/api/usage/pin` | change | Pin usage defaults to a profile |  |
| `DELETE` | `/api/usage/pin` | change | Remove the usage profile pin |  |
| `POST` | `/api/usage/refresh` | read | Read the subscriptions' usage again now |  |
| `GET` | `/api/navigation-summary` | read | Read the navigation counts |  |
| `GET` | `/api/reports/brief-outcomes` | read | Count review brief items by kind and outcome |  |
| `GET` | `/api/attention` | read | List what needs attention |  |
| `GET` | `/api/report` | read | Read the time report |  |
| `GET` | `/api/report/usage` | read | Read token usage by agent, task, workflow, step, role, model, repo, subscription, account or day |  |
| `POST` | `/api/attention/{id}/actions/{action_id}` | change | Take an attention item's action | `{"expected_revision": "<source_revision>", "text": "…", "confirmed": false}` |
| `POST` | `/api/attention/{id}/dismiss` | change | Dismiss an attention item | `{"expected_revision": "<source_revision>"}` |

## The Reeve

| Method | Route | Class | What it does | Body |
| --- | --- | --- | --- | --- |
| `GET` | `/api/reeve` | read | List the Reeve's sessions |  |
| `POST` | `/api/reeve/sessions` | change | Start a Reeve session |  |
| `POST` | `/api/reeve/sessions/{task_id}/end` | change | End a Reeve session |  |
| `POST` | `/api/reeve/sessions/{task_id}/resume` | change | Resume a Reeve session |  |
| `DELETE` | `/api/reeve/sessions/{task_id}` | risky | Delete a Reeve session |  |
| `POST` | `/api/reeve/message` | change | Send the Reeve a message | `{"text": "…"}` |
| `POST` | `/api/reeve/tickets/read` | read | Search or read a task in a configured Burnlite project | `{"provider":"burnlite","project":"DEM","key":"DEM-1","action":"read"}` |
| `POST` | `/api/reeve/tickets/write` | risky | Create, claim, refine or link a Burnlite task, with a unique request ID and revision for edits | `{"provider":"burnlite","project":"DEM","key":"DEM-1","action":"update","expected_revision":0,"holder":"review","description":"…","request_id":"edit-1","reason":"Refine scope"}` |
| `GET` | `/api/reeve/sessions/{task_id}/change-sets` | read | List a Reeve session's change sets |  |
| `GET` | `/api/reeve/auto` | read | Show what the Reeve runs without asking, and the sets that ran so |  |
| `POST` | `/api/reeve/auto/off` | change | Turn off everything the Reeve runs without asking (only makes it ask more) |  |
| `POST` | `/api/reeve/secrets/{approval_id}` | never | Store a secret the operator pasted |  |
| `GET` | `/api/reeve/voice` | read | Check whether a spoken conversation with the Reeve will work here |  |
| `GET` | `/api/reeve/voice/lines/{id}` | read | Fetch the audio of a line the Reeve said, for the device listening |  |
| `GET` | `/api/reeve/voice/session` | never | Talk to the Reeve: stream the microphone, hear its answers |  |
| `GET` | `/api/reeve/engram` | read | Show the Reeve's engram: its seed, memories and open threads |  |
| `PUT` | `/api/reeve/engram/seed` | risky | Change the Reeve's seed (one of its own rules: needs a signature) |  |
| `DELETE` | `/api/reeve/engram/memories/{id}` | risky | Delete one of the Reeve's memories for good |  |
| `DELETE` | `/api/reeve/engram/threads/{id}` | risky | Close one of the Reeve's open threads |  |
| `GET` | `/api/reeve/watches` | read | List the agents the Reeve watches |  |
| `POST` | `/api/reeve/watches` | read | Watch an agent: the Reeve is told when its work item enters or leaves Needs you or Stalled, and when it waits, errors, adds a note or exits; events may ask for idle and stage too |  |
| `DELETE` | `/api/reeve/watches/{task_id}` | read | Stop watching an agent |  |
| `POST` | `/api/integrations/reeve/messages` | change | Message this instance's Reeve, as another instance's |  |
| `GET` | `/api/integrations/reeve/approvals` | read | List this instance's Reeve change sets waiting for its person, for a paired instance |  |
| `GET` | `/api/reeve/peers/approvals` | read | List paired instances' Reeve change sets waiting for their person |  |
| `GET` | `/api/reeve/peers` | read | List the instances whose Reeves this one can message |  |
| `POST` | `/api/reeve/peers` | risky | Pair with another instance's Reeve |  |
| `DELETE` | `/api/reeve/peers/{instance_id}` | risky | Remove a Reeve pairing |  |

## Approvals and devices

| Method | Route | Class | What it does | Body |
| --- | --- | --- | --- | --- |
| `GET` | `/api/approvals` | read | List the approval requests |  |
| `GET` | `/api/approvals/{id}` | read | Read an approval request |  |
| `POST` | `/api/approvals/{id}/decision` | never | Decide an approval request |  |
| `POST` | `/api/approvals/{id}/dismiss` | never | Dismiss an approval request |  |
| `POST` | `/api/approvals/{id}/challenge` | never | Get a challenge to sign an approval |  |
| `GET` | `/api/devices` | read | List the approval devices |  |
| `POST` | `/api/devices` | never | Enroll an approval device |  |
| `POST` | `/api/devices/challenge` | never | Get a challenge to enroll a device |  |
| `POST` | `/api/devices/passkey/options` | never | Get the options to enroll a passkey |  |
| `DELETE` | `/api/devices/{id}` | never | Remove an approval device |  |

## Credentials

| Method | Route | Class | What it does | Body |
| --- | --- | --- | --- | --- |
| `GET` | `/api/credentials` | read | List the credentials |  |
| `GET` | `/api/credentials/grants` | read | List the credential grants |  |
| `DELETE` | `/api/credentials/grants/{id}` | risky | Revoke a credential grant |  |
| `GET` | `/api/credentials/audit` | read | Read the credential audit log |  |
| `GET` | `/api/credentials/audit/verify` | read | Verify the credential audit log |  |

## Plans, designs, reviews and learnings

| Method | Route | Class | What it does | Body |
| --- | --- | --- | --- | --- |
| `GET` | `/api/review-engine` | read | Say whether a Legato on this data folder runs the review engine, and why not |  |
| `GET` | `/api/review-loops` | read | Find the review loop that holds a pull request (?repo=owner/name&pr=N), whichever caller opened it: {loop: {...}}, or {loop: null, agent_author} (true only when Legato's author App opened it) |  |
| `GET` | `/api/review-loops/{loop}/passes/{n}` | read | Read what a review loop's pass was given: its review preset's digest, its manifest (what its review stages decided) and the full prompt its reviewer got |  |
| `GET` | `/api/review-loops/{loop}/scope` | change | Preview a review loop's next pass from the deterministic review stages only (?preset= another preset): its pull requests, manifest and full prompt; fetches the pull requests' heads into the repository cache, starts no reviewer and records nothing |  |
| `GET` | `/api/review-loops/{loop}/shadows` | read | Read a review loop's passes with its shadow reviews beside them: per pass, the real review and each shadow pass (state and why, verdict, findings, blocking findings, the reviewer's tokens, wall time and prompt size), and their findings in rows, matched by overlapping lines |  |
| `GET` | `/api/review-scope` | change | Preview a first review pass of a pull request (?repo=owner/name&pr=N, scope=stack\|pr, preset=): copies the repository into the cache when it has no copy, fetches the heads, and reviews from a throwaway clone removed before the answer; one at a time (409 while another runs); starts no reviewer and records nothing |  |
| `GET` | `/api/review/queue` | read | List the reviews |  |
| `POST` | `/api/review/tours/bulk-delete` | risky | Delete several reviews |  |
| `GET` | `/api/review/tours/{tour_id}` | read | Read a review |  |
| `DELETE` | `/api/review/tours/{tour_id}` | risky | Delete a review |  |
| `POST` | `/api/review/tours/{tour_id}/sync` | change | Sync a review with its branch |  |
| `POST` | `/api/review/briefs/bulk-remove` | risky | Remove several review briefs from the review queue |  |
| `POST` | `/api/review/briefs/bulk-restore` | change | Put review briefs taken out of the review queue back in it |  |
| `GET` | `/api/review/briefs/{loop_id}` | read | Read a review loop's brief entry |  |
| `GET` | `/api/review/briefs/{loop_id}/diff` | read | Read what a review loop's brief is about: its pull requests' changes |  |
| `POST` | `/api/review/briefs/{loop_id}/complete` | change | Complete a review loop's brief entry |  |
| `GET` | `/api/review-briefs/{brief_id}` | read | Read a review brief |  |
| `POST` | `/api/review-briefs/{brief_id}/items/{item_id}/outcome` | change | Record what you did with a review brief's item |  |
| `POST` | `/api/review-briefs/{brief_id}/post` | risky | Post a review brief to its pull requests |  |
| `GET` | `/api/review-briefs/{brief_id}/markdown` | read | Export a review brief as Markdown |  |
| `GET` | `/api/review/tours/{tour_id}/handoff` | read | Read a review's handoff packet |  |
| `POST` | `/api/review/tours/{tour_id}/handoff/export` | read | Export a review's handoff packet |  |
| `POST` | `/api/review/tours/{tour_id}/handoff/{packet_id}/note` | change | Save a note on a handoff packet |  |
| `GET` | `/api/review/tours/{tour_id}/steps/{step_id}/diff` | read | Read a review step's diff |  |
| `POST` | `/api/review/tours/{tour_id}/steps/{step_id}/reviewed` | change | Mark a review step reviewed |  |
| `PATCH` | `/api/review/tours/{tour_id}/steps/{step_id}/reviewed` | change | Mark a review step reviewed |  |
| `POST` | `/api/review/tours/{tour_id}/steps/{step_id}/question` | change | Ask a question on a review step |  |
| `POST` | `/api/review/tours/{tour_id}/findings` | change | Add a review finding |  |
| `POST` | `/api/review/tours/{tour_id}/request-plan` | change | Ask for a plan from a review |  |
| `POST` | `/api/review/tours/{tour_id}/regenerate` | change | Regenerate a review |  |
| `POST` | `/api/review/tours/{tour_id}/complete` | change | Complete a review |  |
| `GET` | `/api/plans` | read | List every plan, grouped for the Plans page |  |
| `GET` | `/api/plans/queue` | read | List the plans |  |
| `GET` | `/api/plans/{plan_id}` | read | Read a plan |  |
| `GET` | `/api/plans/{plan_id}/revisions` | read | List a plan's revisions |  |
| `POST` | `/api/plans/{plan_id}/responses/{question_key}` | change | Answer a plan's question |  |
| `PUT` | `/api/plans/{plan_id}/responses/{question_key}` | change | Answer a plan's question |  |
| `POST` | `/api/plans/{plan_id}/comments` | change | Comment on a plan |  |
| `PATCH` | `/api/plans/{plan_id}/comments/{comment_id}` | change | Edit a plan comment |  |
| `POST` | `/api/plans/{plan_id}/questions` | change | Ask a question on a plan |  |
| `POST` | `/api/plans/{plan_id}/request-changes` | change | Ask for changes to a plan |  |
| `POST` | `/api/plans/{plan_id}/approve` | change | Approve a plan |  |
| `POST` | `/api/plans/{plan_id}/reject` | change | Reject a plan |  |
| `POST` | `/api/plans/{plan_id}/reopen` | change | Reopen a plan |  |
| `GET` | `/api/designs` | read | List the designs that wait for a verdict; with ?all=true, every design, grouped for the Designs page |  |
| `GET` | `/api/designs/{design_id}` | read | Read a design at a revision, with its frames and comments |  |
| `POST` | `/api/designs/{design_id}/comments` | change | Pin a comment on a design, or comment on it |  |
| `PATCH` | `/api/designs/{design_id}/comments/{comment_id}` | change | Edit or resolve a design comment |  |
| `POST` | `/api/designs/{design_id}/request-changes` | change | Ask for changes to a design |  |
| `POST` | `/api/designs/{design_id}/approve` | change | Approve a design |  |
| `POST` | `/api/designs/{design_id}/reject` | change | Reject a design |  |
| `POST` | `/api/designs/{design_id}/reopen` | change | Reopen a design |  |
| `GET` | `/api/learnings` | read | List the learnings |  |
| `POST` | `/api/learnings` | change | Propose a learning |  |
| `GET` | `/api/learnings/search` | read | Search the learnings |  |
| `GET` | `/api/learnings/context` | read | Read the learnings for a context |  |
| `GET` | `/api/learnings/prompt-preview` | read | Preview the learnings prompt |  |
| `GET` | `/api/learnings/{id}` | read | Read a learning |  |
| `POST` | `/api/learnings/{id}/accept` | change | Accept a learning |  |
| `POST` | `/api/learnings/{id}/edit` | change | Edit a learning |  |
| `PATCH` | `/api/learnings/{id}/edit` | change | Edit a learning |  |
| `POST` | `/api/learnings/{id}/reject` | change | Reject a learning |  |
| `POST` | `/api/learnings/{id}/prompt` | change | Turn a learning on or off in prompts |  |
| `POST` | `/api/learnings/{id}/incorporations` | change | Propose incorporating a learning |  |
| `POST` | `/api/learning-incorporations/{id}/submit` | change | Submit a learning incorporation |  |
| `POST` | `/api/learning-incorporations/{id}/verify` | change | Verify a learning incorporation |  |
| `POST` | `/api/learning-incorporations/{id}/verify-target` | change | Verify a learning incorporation's target |  |
| `POST` | `/api/learning-incorporations/drift` | change | Check learning incorporations for drift |  |
| `POST` | `/api/learning-reflections/{id}/submit` | change | Submit a learning reflection |  |
| `GET` | `/api/learning-prompt-manifests/{id}` | read | Read a learnings prompt manifest |  |
| `GET` | `/plan-images/` | read | Read a plan's image |  |
| `GET` | `/review-images/` | read | Read a review's image |  |

## Legato Scope

| Method | Route | Class | What it does | Body |
| --- | --- | --- | --- | --- |
| `POST` | `/api/scope/batches` | change | Send a batch of pins from a page | `{"origin": "http://localhost:5173", "pins": [{"comment": "…", "page": {"url": "http://localhost:5173/…"}, "target": {"selectors": ["…"]}, "screenshot": "data:image/jpeg;base64,…"}]}` |
| `GET` | `/api/scope/pins` | read | List an origin's pins |  |
| `POST` | `/api/scope/pins/{id}/reopen` | change | Reopen a resolved pin with a new comment | `{"comment": "…"}` |
| `POST` | `/api/scope/pins/{id}/withdraw` | change | Withdraw a pin no agent has been told of |  |
| `GET` | `/api/scope/pins/{id}/screenshot` | read | Read a pin's screenshot |  |

## Knowledge

| Method | Route | Class | What it does | Body |
| --- | --- | --- | --- | --- |
| `GET` | `/api/knowledge/health` | read | Read the knowledge base's health |  |
| `GET` | `/api/knowledge/pages` | read | Search the knowledge base's pages, or list the newest with no words |  |
| `GET` | `/api/knowledge/rooms` | read | List the open knowledge rooms |  |
| `POST` | `/api/knowledge/rooms` | change | Open a knowledge page in a room, or join its open room |  |
| `GET` | `/api/knowledge/rooms/{id}` | read | Read a knowledge room: its text, version and how saving stands |  |
| `DELETE` | `/api/knowledge/rooms/{id}` | change | Save a knowledge room and close it |  |
| `GET` | `/api/knowledge/rooms/{id}/socket` | never | Edit a knowledge room live |  |
| `PUT` | `/api/knowledge/rooms/{id}/agent` | change | Pair a knowledge room with a task's running agent, which is told how to edit it |  |
| `DELETE` | `/api/knowledge/rooms/{id}/agent` | change | Leave a knowledge room with no agent |  |
| `POST` | `/api/knowledge/sync/retry` | change | Try Obsidian Sync again |  |
| `POST` | `/api/knowledge/ob/install` | never | Install ob for Obsidian Sync with npm |  |

## Workflows and swarms

| Method | Route | Class | What it does | Body |
| --- | --- | --- | --- | --- |
| `GET` | `/api/workflows` | read | List the workflows, each with its description, workflow graph and run counts; ?q= keeps those whose name, title, description or tags hold every word |  |
| `GET` | `/api/workflows/graph` | read | Map every workflow and which workflows each one calls |  |
| `GET` | `/api/workflow-schema` | read | Read the JSON Schema of a workflow file: version 2, or 1 with ?version=1 |  |
| `GET` | `/api/workflow-templates` | read | List the bundled workflow templates and where they can go |  |
| `POST` | `/api/workflow-templates/{template}` | change | Add a bundled workflow template to a workflows folder | `{"name": "…", "folder": "global"}` |
| `POST` | `/api/workflow-drafts` | change | Save a drafted workflow, its triggers paused, to the workflows folder | `{"yaml": "schema_version: 2\nname: …"}` |
| `POST` | `/api/workflows/{name}/runs` | change | Start a workflow |  |
| `GET` | `/api/workflows/{name}/file` | read | Read a workflow's file, as its bytes, with its digest and whether it can be edited |  |
| `PUT` | `/api/workflows/{name}/file` | change | Save a workflow's file over the version it was read at | `{"yaml": "schema_version: 2\nname: …", "digest": "sha256:…", "confirm_triggers": false}` |
| `DELETE` | `/api/workflows/{name}/file` | change | Delete a workflow's file | `{"digest": "sha256:…"}` |
| `POST` | `/api/workflows/{name}/copy` | change | Copy a built-in workflow to a workflows folder | `{"folder": "global"}` |
| `PUT` | `/api/workflows/{name}/tags` | change | Write a workflow's tags into its file |  |
| `GET` | `/api/workflow-stats` | read | Each workflow's newest run and its runs and failures on each of the last 7 days, by the dates of ?tz= |  |
| `POST` | `/api/workflow-files` | change | Create a workflow file in a workflows folder | `{"yaml": "schema_version: 2\nname: …", "folder": "global", "confirm_triggers": false}` |
| `POST` | `/api/workflow-files/check` | read | Check a workflow file's text, writing nothing | `{"yaml": "schema_version: 2\nname: …"}` |
| `POST` | `/api/workflow-files/upgrade` | read | Upgrade a schema_version 1 workflow file's text to version 2, writing nothing | `{"yaml": "schema_version: 1\nname: …"}` |
| `PUT` | `/api/workflows/{name}/triggers/{trigger}` | change | Switch a workflow's trigger on or off here | `{"enabled": false}` |
| `DELETE` | `/api/workflows/{name}/triggers/{trigger}` | change | Leave a workflow's trigger to its file |  |
| `GET` | `/api/workflow-triggers/{request_id}` | read | Read a workflow trigger request |  |
| `POST` | `/api/workflow-triggers/{request_id}` | change | Answer a workflow trigger request |  |
| `GET` | `/api/workflow-runs` | read | List the workflow runs: filtered by status, workflow_name, input.<name> and limit, and by trials (all, exclude or only the runs an eval started) |  |
| `GET` | `/api/workflow-runs/{run_id}` | read | Read a workflow run, with the workflow graph of its own copy |  |
| `PUT` | `/api/workflow-runs/{run_id}/scores/human` | never | Set the operator's human score of a workflow run or step: {eval, scorer, step_path?, label}; the earlier one is kept, superseded. Only the operator's web token sets one |  |
| `PUT` | `/api/workflow-runs/{run_id}/scores/findings` | never | Mark one captured review finding of a workflow run real or false: {step_path, effect, index, digest?, mark}; a precision scorer scores real ÷ marked once every finding in its scope is marked. The earlier mark is kept, superseded. Only the operator's web token marks one |  |
| `GET` | `/api/workflow-runs/{run_id}/scores` | read | Read a workflow run's eval scores: each with its status, value or label, pass, reason, evidence, coverage and observed variant |  |
| `GET` | `/api/workflow-runs/{run_id}/trace` | read | Read a workflow run's trace: each step attempt's time, tokens, tool calls and other signals, each with its coverage |  |
| `POST` | `/api/workflow-runs/{run_id}/cancel` | risky | Cancel a workflow run |  |
| `POST` | `/api/workflow-runs/{run_id}/resume-agent` | change | Start the run's card agent with a macro, or send the macro to the one running |  |
| `POST` | `/api/workflow-runs/{run_id}/steps/{step_id}/retry` | change | Retry a workflow step |  |
| `POST` | `/api/workflow-runs/{run_id}/steps/{step_id}/resume` | change | Resume a suspended workflow step's interrupted agent, on the same attempt |  |
| `POST` | `/api/workflow-runs/{run_id}/steps/{step_id}/trigger` | change | Trigger a manual workflow step |  |
| `POST` | `/api/workflow-runs/{run_id}/steps/{step_id}/prompt` | change | Remind a workflow step's agent |  |
| `POST` | `/api/workflow-runs/{run_id}/steps/{step_id}/another-pass` | change | Run another pass of a run's review loop |  |
| `POST` | `/api/workflow-runs/{run_id}/steps/{step_id}/action` | change | Take a step's action: a gate's choice, or retry, skip or stop on a step paused after a failure |  |
| `GET` | `/api/workflow-artifacts/{artifact_id}` | read | Read a workflow artifact |  |
| `POST` | `/api/swarm/start` | change | Start a swarm |  |
| `POST` | `/api/swarm/cancel` | risky | Cancel a swarm |  |
| `POST` | `/api/swarm/dispatch` | change | Dispatch a swarm worker |  |
| `POST` | `/api/swarm/message` | change | Message a swarm agent |  |
| `POST` | `/api/swarm/broadcast` | change | Message every swarm worker |  |
| `POST` | `/api/swarm/close` | change | Close a swarm worker |  |
| `POST` | `/api/swarm/finish` | change | Finish a swarm |  |
| `POST` | `/api/swarm/next-step` | change | Start a swarm's next step |  |
| `POST` | `/api/swarm/extend-plan` | change | Extend a swarm's plan |  |
| `GET` | `/api/swarm/status/` | read | Read a swarm's status |  |
| `GET` | `/api/swarm/inbox/` | read | Read a swarm's inbox |  |
| `GET` | `/api/swarm/pending-plan/` | read | Read a swarm's pending plan |  |
| `GET` | `/api/swarm/pending-plans` | read | List the pending swarm plans |  |

## Settings, updates and the machine

| Method | Route | Class | What it does | Body |
| --- | --- | --- | --- | --- |
| `GET` | `/api/settings` | read | Read the settings |  |
| `PUT` | `/api/settings/tint` | change | Set this Legato's tint |  |
| `GET` | `/api/settings/theme` | read | Read this server's preferred theme |  |
| `PUT` | `/api/settings/theme` | change | Set this server's preferred theme | `{"id": "ocular-dark-vivid", "expected_revision": 0}` |
| `GET` | `/api/settings/mcp/connections` | read | List the MCP connections |  |
| `GET` | `/api/settings/mcp/connections/{name}` | read | Read an MCP connection |  |
| `POST` | `/api/settings/mcp/connections` | risky | Add an MCP connection |  |
| `PATCH` | `/api/settings/mcp/connections/{name}` | risky | Change, turn on or turn off an MCP connection |  |
| `DELETE` | `/api/settings/mcp/connections/{name}` | risky | Remove an MCP connection |  |
| `POST` | `/api/settings/mcp/connections/{name}/test` | risky | Test an MCP connection: start a local server or reach a remote one, and list its tools |  |
| `GET` | `/api/engrams` | read | List the engrams agents can be started as |  |
| `GET` | `/api/engram-bindings` | read | List the engrams bound to repositories and folders |  |
| `DELETE` | `/api/engram-bindings` | change | Unbind an engram from a repository or folder |  |
| `PUT` | `/api/engram-bindings/default` | change | Set or clear a repository's default engram |  |
| `GET` | `/api/settings/repository-guidance` | read | Read the repository guidance for agents |  |
| `PUT` | `/api/settings/repository-guidance` | change | Save repository guidance for agents |  |
| `DELETE` | `/api/settings/repository-guidance` | risky | Delete saved repository guidance |  |
| `GET` | `/api/settings/skills` | read | List the skills Legato gives agents |  |
| `PUT` | `/api/settings/skills/{name}` | change | Turn a skill on or off for agents started from now on | `{"enabled": false}` |
| `GET` | `/api/settings/managed-hooks` | read | List the managed hooks Legato gives agents |  |
| `GET` | `/api/settings/plugins` | read | List Legato's plugins |  |
| `PUT` | `/api/settings/plugins/{name}` | change | Turn a plugin on or off |  |
| `PUT` | `/api/settings/managed-hooks/{name}` | change | Turn a managed hook on or off for agents started from now on | `{"enabled": false}` |
| `GET` | `/api/settings/review-presets` | read | List the review presets (built in, from config.yaml, saved) with the default, each with its source, digest, whether it can be used and its YAML |  |
| `PUT` | `/api/settings/review-presets/{name}` | change | Save a review preset written as YAML, refused with why when it could not be used; with If-None-Match: * only a new one, a saved preset of the name refused with 409 | `{"yaml": "extends: legato-v1\nstages:\n  rules: [shape, placement]\n"}` |
| `DELETE` | `/api/settings/review-presets/{name}` | change | Delete a saved review preset |  |
| `PUT` | `/api/settings/updates` | risky | Set how Legato updates itself |  |
| `GET` | `/api/doctor` | read | Read the checks of what Legato needs from this machine |  |
| `POST` | `/api/doctor/check` | read | Run the checks of what Legato needs from this machine again |  |
| `GET` | `/api/setup` | read | Read the setup checklist |  |
| `PUT` | `/api/setup/dismissed` | change | Hide the setup checklist, or bring it back |  |
| `GET` | `/api/updates` | read | Read the update status |  |
| `POST` | `/api/updates/check` | read | Check for a new release |  |
| `POST` | `/api/updates/apply` | risky | Install an update and restart Legato |  |
| `POST` | `/api/restart` | risky | Restart Legato |  |
| `GET` | `/api/config/settings` | read | List the settings |  |
| `PUT` | `/api/config/settings/{key}` | change | Change a setting | `{"value": …}` |
| `DELETE` | `/api/config/settings/{key}` | change | Reset a setting |  |
| `GET` | `/api/config/lists` | read | List the settings lists |  |
| `GET` | `/api/config/search` | read | Search the settings, lists, entries and their fields by name, with values and sources |  |
| `GET` | `/api/config/describe` | read | Read one setting, list, entry (list/name) or field in full |  |
| `POST` | `/api/config/check` | read | Check a change to a setting or entry and plan its calls, writing nothing | `{"ref": "usage.profiles/Economy.reviewer", "value": {…}, "action": "set"}` |
| `GET` | `/api/config/explain` | read | Explain which value a combined setting takes (the reviewer, new work's agent) and why |  |
| `GET` | `/api/config/move` | read | List the settings that can be moved |  |
| `POST` | `/api/config/move` | risky | Move settings out of config.yaml |  |
| `GET` | `/api/config/export` | read | Export the settings |  |
| `PUT` | `/api/config/lists/{list}/{name}` | change | Save an entry of a settings list | `{"value": {…}}` |
| `DELETE` | `/api/config/lists/{list}/{name}` | change | Delete an entry of a settings list |  |
| `POST` | `/api/updates/tools/{name}/apply` | risky | Update a tool Legato installs |  |
| `POST` | `/api/updates/tools/{name}/rollback` | risky | Roll a tool back to its last known good version |  |
| `GET` | `/api/codeeval` | read | Read where CodeEval, its managed hook, plugin and skill stand |  |
| `POST` | `/api/codeeval/check` | read | Check for a new CodeEval release |  |
| `POST` | `/api/codeeval/install` | risky | Install a CodeEval release, with its hook, plugin and skill |  |
| `POST` | `/api/codeeval/manage` | risky | Let Legato manage a CodeEval installed by hand |  |
| `POST` | `/api/codeeval/rollback` | risky | Switch CodeEval back to its previous version |  |
| `POST` | `/api/codeeval/unpin` | risky | Unpin CodeEval from your own build |  |
| `POST` | `/api/hot-reload/build` | risky | Rebuild and reload Legato |  |
| `GET` | `/api/adapters` | read | List the agent tools |  |
| `GET` | `/api/directories` | read | Suggest directories |  |
| `GET` | `/api/directories/presets` | read | List the directory presets |  |
| `POST` | `/api/directories/presets` | change | Save a directory preset |  |
| `GET` | `/api/repositories` | read | List the repositories |  |
| `POST` | `/api/repositories` | change | Add a repository |  |
| `DELETE` | `/api/repositories/{id}` | risky | Remove a repository |  |
| `GET` | `/api/job-clones` | read | List the job clones |  |
| `DELETE` | `/api/job-clones/{id}` | risky | Delete a job clone |  |
| `GET` | `/api/job-clones/{id}/hook` | read | Show how a job clone's hook last ran |  |
| `POST` | `/api/job-clones/{id}/hook` | risky | Run a job clone's hook again, on the host |  |
| `GET` | `/api/job-clones/{id}/hook/log` | risky | Read a job clone hook's output, which may hold secrets |  |
| `GET` | `/api/resources` | read | List the resources |  |
| `POST` | `/api/resources` | change | Save a resource |  |
| `PUT` | `/api/resources/{id}` | change | Edit a resource |  |
| `DELETE` | `/api/resources/{id}` | risky | Delete a resource |  |
| `GET` | `/api/macros` | read | List the macros |  |
| `PUT` | `/api/macros/{name}` | change | Save a macro: a new one, an edit, or an edit of a built-in; {"favorite": true} alone stars it |  |
| `DELETE` | `/api/macros/{name}` | change | Delete a macro added in Legato |  |
| `POST` | `/api/macros/{name}/reset` | change | Put a built-in macro back as shipped |  |
| `POST` | `/api/macros/{name}/rename` | change | Rename a macro added in Legato |  |
| `POST` | `/api/voice/transcribe` | read | Transcribe a voice recording |  |
| `GET` | `/api/voice/local` | read | Read local transcription: what is set up and how its runtime stands |  |
| `POST` | `/api/voice/local/setup` | never | Set up local transcription: download its runtime and model |  |
| `DELETE` | `/api/voice/local` | risky | Remove local transcription's runtime and models |  |
| `GET` | `/api/settings/integrations` | read | Read the integrations |  |
| `GET` | `/api/settings/mains` | read | List the main instances |  |
| `DELETE` | `/api/settings/mains/{instance_id}` | risky | Unpair a main instance |  |
| `GET` | `/api/settings/workers` | read | List the workers |  |
| `POST` | `/api/settings/workers` | risky | Pair a worker |  |
| `GET` | `/api/settings/workers/{instance_id}/review-passes` | read | Read a worker's review passes |  |
| `DELETE` | `/api/settings/workers/{instance_id}` | risky | Remove a worker |  |
| `POST` | `/api/settings/integrations/burnlite/connect` | risky | Connect Burnlite |  |
| `PUT` | `/api/settings/integrations/burnlite` | change | Choose the Burnlite projects |  |
| `DELETE` | `/api/settings/integrations/burnlite` | risky | Disconnect Burnlite |  |
| `GET` | `/api/settings/integrations/chat-bots` | read | Read the Slack and Discord bots' connection status |  |
| `POST` | `/api/settings/integrations/chat-bots/{name}/reconnect` | change | Have a Slack or Discord bot connect again |  |
| `POST` | `/api/config/import` | risky | Import settings from a file, as a change set |  |
| `PUT` | `/api/settings/mains/{instance_id}/reeve` | risky | Let a paired main's Reeve message this one's, or stop it |  |

## Instances and integrations

| Method | Route | Class | What it does | Body |
| --- | --- | --- | --- | --- |
| `GET` | `/api/pairing` | never | Show the open pairing request, with its phrase |  |
| `POST` | `/api/pairing` | never | Open a pairing request |  |
| `DELETE` | `/api/pairing` | risky | Cancel the pairing request |  |
| `POST` | `/api/pair/exchange` | never | Exchange keys to pair a device |  |
| `POST` | `/api/pair/confirm` | never | Confirm the pairing of a device |  |
| `GET` | `/api/integrations/owner` | read | Find which task owns a pull request |  |
| `POST` | `/api/integrations/delegations` | change | Delegate work to an agent |  |
| `GET` | `/api/integrations/delegations/{id}` | read | Read a delegation |  |
| `POST` | `/api/integrations/delegations/{id}/messages` | change | Message a delegation's agent |  |
| `PUT` | `/api/integrations/attention/{key}` | change | Record a case as an attention item |  |
| `POST` | `/api/integrations/attention/{key}/resolve` | change | Resolve a case |  |
| `POST` | `/api/integrations/attention/sync` | change | Sync the open cases |  |
| `GET` | `/api/integrations/handoff/pairing` | read | Read this worker's pairing |  |
| `GET` | `/api/integrations/handoff/capabilities` | read | Read what this worker can do for a handoff |  |
| `POST` | `/api/integrations/handoff/tasks` | change | Accept a handed-off task |  |
| `GET` | `/api/integrations/handoff/tasks/{handoff_id}` | read | Read a handoff |  |
| `POST` | `/api/integrations/handoff/tasks/{handoff_id}/return` | change | Return a handed-off task |  |
| `POST` | `/api/integrations/handoff/tasks/{handoff_id}/archive` | change | Archive a returned task |  |
| `GET` | `/api/integrations/handoff/pull` | read | Read the state of the handoffs |  |
| `GET` | `/api/integrations/handoff/events` | read | Follow the handoffs live |  |
| `POST` | `/api/workers/{instance_id}/return-done` | change | Return a worker's done tasks |  |
| `POST` | `/api/integrations/handoff/tasks/{handoff_id}/drop` | change | Drop a handoff |  |
| `POST` | `/api/integrations/handoff/leave` | risky | Unpair this main from the worker |  |
| `POST` | `/api/integrations/handoff/tasks/{handoff_id}/review/{action}` | change | Act on a handoff's review passes |  |
| `GET` | `/oauth/callback` | risky | Finish connecting an integration |  |

## Other

| Method | Route | Class | What it does | Body |
| --- | --- | --- | --- | --- |
| `GET` | `/health` | read | Check that Legato is running |  |
| `GET` | `/frontend-meta` | read | Read the web UI's build details |  |
| `GET` | `/api/meta` | read | Read this Legato's version and abilities |  |
| `GET` | `/api/agent-groups` | read | List the agent groups |  |
| `PUT` | `/api/agent-groups/{name}` | change | Rename an agent group | `{"name": "…"}` |
| `DELETE` | `/api/agent-groups/{name}` | change | Delete an agent group, leaving its agents ungrouped |  |
| `POST` | `/api/mcp/connections/{name}/oauth/begin` | never | Start authorizing an MCP connection |  |
| `POST` | `/api/mcp/connections/{name}/oauth/disconnect` | never | Disconnect an MCP connection's authorization |  |
| `GET` | `/api/mcp/oauth/attempts/{id}` | never | Read an MCP authorization attempt |  |
| `POST` | `/api/mcp/oauth/attempts/{id}/deliver` | never | Deliver an MCP authorization response from the Legato app |  |
| `POST` | `/api/mcp/oauth/attempts/{id}/confirm` | never | Confirm an MCP authorization |  |
| `POST` | `/api/mcp/oauth/attempts/{id}/cancel` | never | Cancel an MCP authorization attempt |  |
| `GET` | `/api/ca-cert` | read | Download the CA certificate |  |
| `GET` | `/api/sessions` | read | Search the session history: the conversations agents had here, with whether each can be restored |  |
| `GET` | `/api/sessions/{id}` | read | Show a conversation of the session history with its runs |  |
| `POST` | `/api/sessions/{id}/restore` | change | Restore a conversation of the session history (start it again as it last ran), or start a new one in its place with a hand-over |  |
| `DELETE` | `/api/sessions/{id}` | change | Forget a conversation: remove it from the session history (the tool's transcript stays) |  |
| `GET` | `/api/page` | read | Read what a page is for the browser extension's sidebar (?url=, and ?key= for a ticket key read from the page): its kind and values, its card and runs, and the workflows that fit it |  |
| `GET` | `/api/page-favorites` | read | List every kind of page with its favourite workflows, in order |  |
| `PUT` | `/api/page-favorites/{kind}` | change | Set a kind of page's favourite workflows, in order | `{"workflows": ["review-loop", "discuss-pr"]}` |
| `GET` | `/api/shipping` | read | List every review loop Ship looks after, whichever caller opened it: the open loops, those approved and waiting for the merge, and those ended in the last 7 days, each with its phase, the state of its work item (or that it is tied to none), pull requests, CI, steward, author and actions |  |
| `POST` | `/api/shipping/refresh` | read | Read GitHub again now for every pull request the Shipping page lists as active, then list the loops as GET /api/shipping does, with when GitHub was read and what refused the read; at most one read every 10 seconds |  |
| `GET` | `/api/work-items` | read | Read where every work item stands: the items of each lane (needs you, stalled, blocked, moving, done today) with state, reason, rule and decision, the rows of Needs you as they are ranked and those last known, the lanes' counts, the live threads tied to none, how many are parked, the load, and as of when and from which sources; with ?lane= (needs, stalled, blocked, moving or done) the items of that lane alone |  |
| `GET` | `/api/work-items/disagreements` | read | List where the board card, Attention, a run or Shipping says otherwise than a work item's state, newest first; only those that stand with ?open=true |  |
| `GET` | `/api/work-items/measures` | read | Measure how well Needs you did over the last ?days=7: the decisions that entered, and left by the operator's act, by parking, without, or unknown; the operator's acts that never were a decision; and the median from decidable to decided |  |
| `GET` | `/api/work-items/{task_id}` | read | Read one work item: its state, reason and rule, the facts they rest on, its sources and changes of state, and its stages and threads |  |
| `POST` | `/api/work-items/{task_id}/nudge` | change | Nudge a stalled work item: tell its agent, prompt its step, resume its agent, start its review pass or run its paused step again, whichever fits; the Reeve makes it itself, once for each stall |  |
| `POST` | `/api/work-items/{task_id}/act` | never | Act on a work item's decision: {decision, revision, verb?, choice?, check?} reads what it rests on again, answers 409 with the item as it is when it no longer holds, and shows it as waiting until the truth changes; with check it only reads |  |
| `DELETE` | `/api/work-items/{task_id}/act/{id}` | never | Take back an act on a work item's decision whose choice could not be made |  |
| `POST` | `/api/work-items/{task_id}/park` | risky | Park a work item: {reason} lists the runs, review loops, agents and requests that stops and the word that confirms it; {reason, confirm} stops them, and the card stays where it is |  |
| `POST` | `/api/work-items/{task_id}/threads` | change | Tie a live thread that is tied to no work to a card: {kind, thread_id}, kind run, loop or agent |  |
| `POST` | `/api/work-items/{task_id}/conditions` | change | Declare what a work item waits for: {on, reason}, on being merged:owner/name#12, closed:KEY or running:KEY@instance; the Reeve makes it itself, recorded as its own |  |
| `DELETE` | `/api/work-items/{task_id}/conditions` | change | Clear what a work item was declared to wait for, by what it waits for (?on=); the Reeve makes it itself |  |
| `DELETE` | `/api/work-items/{task_id}/conditions/{id}` | change | Clear a declared condition of a work item by its number; the Reeve makes it itself |  |
| `GET` | `/api/evals` | read | List the evals, valid or not, each with its kind, subject, variants, tags, errors and warnings |  |
| `GET` | `/api/evals/{name}` | read | Read an eval: its definition, errors, warnings and digests |  |
| `POST` | `/api/evals/{name}/rescore/preview` | read | Count what a re-score of a live eval's runs over a window would write: runs, scores, judgements and the rows it keeps |  |
| `POST` | `/api/evals/{name}/rescore` | change | Re-score a live eval's runs over a window of local time with its current scorers, never replacing a scored row |  |
| `POST` | `/api/evals/{name}/cancel` | risky | Cancel an eval's trials, every pending and running one or those named: a pending trial is skipped as cancelled and never starts; a running one's workflow run is cancelled and the trial ends unscored as cancelled |  |
| `POST` | `/api/evals/{name}/release` | risky | Release an eval's trials its budget holds, every one or those named: each is marked over budget and queued again, so it starts whatever the eval's own trial and token caps say; evals.budgets, the global caps and meter_ceiling still apply |  |
| `POST` | `/api/evals/{name}/run/over-budget` | risky | Run a pure eval as /run does, its trials marked over budget: they start whatever the eval's own trial and token caps say; evals.budgets, the global caps and meter_ceiling still apply |  |
| `POST` | `/api/evals/{name}/run` | change | Run a pure eval: every case × variant × repeat as a pending trial, interleaved by repeat, started one per eval and evals.max_concurrent in all |  |
| `GET` | `/api/evals/{name}/scorecard` | read | Read an eval's scorecard: its scores by observed variant and scorer at each scorer's current digest, with unknown and error apart, cost medians, a table by subject version and a staged eval's decided gates; filters variant, agent_tool, tool_version, subject_digest, mode, stage and since |  |
| `GET` | `/api/evals/{name}/meets` | read | Read whether a variant meets a bar on an eval's scorecard: min_n judged scores and a min_pass rate on every scorer at the newest subject version, for tool_version when given; unknown never counts as a pass. Nothing acts on it |  |
| `GET` | `/api/evals/{name}/trials` | read | List an eval's trials, the newest first, each with its mode, variant, status and the reason it was skipped or not scored |  |
| `GET` | `/api/eval-judges` | read | List the agent tools that can judge a model scorer, each with how blind its judge is |  |
| `GET` | `/plugin-media/` | read | Stream a file a plugin's tool kept, by a short-lived address |  |
| `GET` | `/ws` | never | Open the live connection that can type into agents |  |
| `GET` | `/` | read | Load the web UI |  |

The settings routes (`/api/config/settings/{key}`, `/api/config/lists/{list}/{name}`) take each setting's class from the [configuration reference](/legato/reference/configuration/): the class above is the least a change needs.

## Settings lists

Each list of named entries kept beside config.yaml, and the route that saves one of its entries (`DELETE` on the same route removes it). The Reeve's `settings` tool finds and changes them by name.

| List | Key | Class | Save an entry |
| --- | --- | --- | --- |
| Claude accounts | `claude_accounts` | risky | `PUT /api/config/lists/claude_accounts/<name>` |
| Usage profiles | `usage.profiles` | change | `PUT /api/config/lists/usage.profiles/<name>` |
| Usage rules | `usage.rules` | change | `PUT /api/config/lists/usage.rules/<name>` |
| Repository defaults | `usage.repositories` | change | `PUT /api/config/lists/usage.repositories/<name>` |
| Workspaces | `workspaces` | change | `PUT /api/config/lists/workspaces/<name>` |
| Macros | `macros` | change | `PUT /api/config/lists/macros/<name>` |
| Claude Code, Codex, Chimera, Antigravity and Pi | `adapters` | change | `PUT /api/config/lists/adapters/<name>` |
| Credentials | `credentials` | risky | `PUT /api/config/lists/credentials/<name>` |
| Credential sources | `credential_sources` | risky | `PUT /api/config/lists/credential_sources/<name>` |
| tmux options | `agents.tmux_options` | change | `PUT /api/config/lists/agents.tmux_options/<name>` |
| Clone hooks | `agents.clone_hooks` | risky | `PUT /api/config/lists/agents.clone_hooks/<name>` |
| Extra folders | `agents.sandbox.mounts` | risky | `PUT /api/config/lists/agents.sandbox.mounts/<name>` |
| Pull requests | `pull_requests.rules` | risky | `PUT /api/config/lists/pull_requests.rules/<name>` |
| Review presets | `review_passes.presets` | change | `PUT /api/config/lists/review_passes.presets/<name>` |
| Role prompts | `swarm.prompts` | change | `PUT /api/config/lists/swarm.prompts/<name>` |
| The Reeve's rules | `reeve.rules` | risky | `PUT /api/config/lists/reeve.rules/<name>` |
