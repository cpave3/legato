---
title: CLI commands
description: Every legato subcommand, its flags, its JSON output and its exit codes.
sidebar:
  order: 20
---

The `legato` command starts the TUI and the web server, and gives you and your scripts a command line for tasks, agents, plans, reviews, workflows and credentials. Agents that Legato launches use the same commands to report what they do.

Commands take the form `legato <noun> <verb> [arguments] [flags]`. Every level answers `--help` (or `-h`) with its own usage and examples, without loading your configuration:

```bash
legato --help
legato task --help
legato workflow step complete --help
```

`legato help` prints a short Markdown primer written for AI agents.

## Output, JSON and exit codes

Results go to standard output. Errors and other messages go to standard error.

Most commands take `--json`. With it, a command writes one JSON value. On success it goes to standard output:

```json
{"ok": true, "command": "task.create", "data": { ... }}
```

On failure it goes to standard error:

```json
{"ok": false, "command": "task.create", "error": {"code": "missing_argument", "message": "...", "details": { ... }}}
```

`legato --json <command> ...` and `legato --format json <command> ...` are the same as adding `--json` at the end. The `workflow` and `learn` commands print plain JSON on success, without the envelope.

Every command exits with one of these codes:

| Code | Meaning |
| --- | --- |
| `0` | Success |
| `1` | Unexpected internal failure |
| `2` | Usage error or invalid input |
| `3` | Not found |
| `4` | Refused by a provider or by a policy, such as a credential grant |
| `5` | Configuration or a needed environment variable is missing |
| `6` | An external dependency failed |

Legato rejects an unknown or repeated flag before it reads your configuration or database.

### The task ID from the environment

Inside an agent session, Legato sets `LEGATO_TASK_ID`. Commands that act on one task use it when you leave the task ID out: `task show`, `notes`, `update`, `description`, `note`, `link`, `unlink`, `task github ...`, `task worktree ...`, `agent state` and `agent status`. A task ID you pass always wins. `task create` never reads it.

## Running Legato

- `legato`: start the TUI. It also starts the web server when your configuration turns it on. See [On your workstation](/legato/running/workstation/).
- `legato serve [--port <port>]`: run the web server alone, without the TUI. It listens on `web.port` (3080 by default); `--port` overrides it. See [Web server](/legato/running/web-server/).
- `legato --hot-reload` and `legato --hot-reload serve [--port <port>]`: run the TUI or the web server under a supervisor that restarts it when the `legato` binary is rebuilt. `--hot-reload` must come first, and works with these two commands only. See [Build from source](/legato/contributing/build/).
- `legato config show [--sources] [--json]`: print the settings Legato runs with, one `key: value` per line, then each entry of the settings lists as `list/name: <value>`, secrets hidden. `--sources` says where each comes from: `default`, `config.yaml, pinned` (change it in the file), or `set here` (kept in the database). See [Configuration](/legato/reference/configuration/#settings-in-the-file-and-in-the-database).
- `legato config search <query> [--limit N] [--json]`: find settings, lists of entries (usage profiles, rules, credentials), entries and the fields inside them by name or description, best first, each with its value, where it comes from (with its line of `config.yaml`), its class and its page of the [configuration reference](/legato/reference/configuration/).
- `legato config get <ref> [--json]`: one in full: a key (`review_passes.reviewer.agent`), a list (`usage.profiles`) with every entry, an entry (`usage.profiles/Economy`) or a field inside one (`usage.profiles/Economy.reviewer`).
- `legato config set <ref> <value> [--reason <text>] [--json]`: check a new value (JSON, or a plain string), then propose it as a change set to approve in the approval tray, at the setting's own class, showing it before and after. A setting or entry `config.yaml` pins becomes an edit to `config.yaml`. A field inside an entry is saved by saving its whole entry.
- `legato config reset <ref> [--reason <text>] [--json]`: propose putting a setting back to its default, or removing an entry or a field, the same way.
- `legato config explain <key> [--repo <owner/name>] [--loop <id>] [--json]`: say which value wins where settings combine, and the order the candidates are taken in. `review_passes.reviewer`: a pass's own snapshot (a retry keeps it), a loop opened before overrides (which keeps the reviewer it froze), the loop's override (a workflow step's `reviewer`, a main's Hand off), the usage profile's reviewer for the repository, `review_passes.reviewer`, then none. `agents.default_tool`: the usage profile's agent, `agents.default_tool`, `swarm.worker.agent`, then Claude Code. The command reads the settings as they are now; a running Legato keeps the values it started with until it restarts, which `GET /api/config/explain` answers with.
- `legato config export [--pinned]`: print the settings kept in Legato's database as YAML shaped like `config.yaml`, secrets as their names. `--pinned` adds the settings `config.yaml` sets. **Export settings** in Settings › System downloads the same file.
- `legato config import <file> [--json]`: turn a file written by `legato config export` into one change set to approve in the approval tray. Settings that live only in `config.yaml` are left out and named. **Import settings…** in Settings › System does the same.
- `legato restart [--json]`: restart every Legato process of this instance (the TUI and `legato serve`) in place. Agents keep running. See [Updates](/legato/running/updates/#restarting-legato-yourself).
- `legato setup`: the guided setup that the first run gives: the checks, the default agent tool (with the hooks Codex and Chimera need), the git repositories to offer when starting agents, the web UI with a phone paired to it, and a ticket tracker (Jira here, Burnlite in the web UI). Every step can be skipped, and `Enter` keeps what is set. Settings your `config.yaml` sets are shown as pinned and skipped. Exits `6` when you stop it at a failed required check. See [Install and first use](/legato/start/install/#2-run-the-setup).
- `legato usage pin <profile> [--until <RFC3339>|--until-reset <meter>] [--json]`: pin a usage profile for new work. Without an expiry it stays pinned until you unpin it. `--until` needs a future time with a time zone; `--until-reset` needs a qualified meter with a fresh reading and a known future reset. The two flags cannot be combined.
- `legato usage unpin [--json]`: remove the pin and evaluate the rules again. Pin changes wait for the usage owner to confirm; a refused change or missing acknowledgement is an error. See [Subscription usage](/legato/using/usage/#pinning-a-profile).
- `legato doctor [--online] [--json]`: check what Legato needs from this machine and say how to fix what is missing: tmux, git, your agent tools and whether you are signed in to them, the GitHub CLI, `st`, `yg`, bubblewrap, whether your login shell's `PATH` matches Legato's, and whether your own copies of the `github` and `github-reviewer` profiles name their App (`lookup.actor`), which review passes need to post, whether Claude Code has been skipping Legato's hooks lately, and, while Legato runs Obsidian Sync, whether `ob` is installed and runs (`ob --help` within 10 seconds; skipped otherwise). Each check is required (part of Legato cannot work without it) or optional. Signed in means the credentials are there, not that they work: no check spends tokens or opens a browser. `--online` also asks GitHub whether the GitHub CLI's token works. Exits `6` when a required check fails. Inside an agent's sandbox it reports the machine Legato runs on.
- `legato tools list [--json]`: check the tools Legato keeps current (`st`, `chimera`, Legato's own Claude Code, `claude`, and `ob`, Obsidian Sync's command) and list each one's version and state, with Claude Code's last known good and held-back version. See [Claude Code](/legato/running/updates/#claude-code).
- `legato tools update <name> [--json]`: install a tool's newest release, as **Update** in Settings does. For `claude`, it also downloads a version gone missing from Legato's folder. For `ob`, it moves an npm-installed `ob` to the version Legato was tested with, up or down (see [Obsidian Headless](/legato/running/updates/#obsidian-headless-ob)).
- `legato codeeval status|install [--version <v>]|update|manage|rollback|pin <path>|unpin [--json]`: install and update [CodeEval](/legato/agent-tools/codeeval/) with its managed hook, plugin and skill. `status` checks for a release and says where the installed one stands; `install` installs the latest release, or `--version`; `update` installs the latest when it is newer; `manage` lets Legato manage a CodeEval installed by hand; `rollback` goes back to the version before; `pin` points CodeEval at your own build, which updates leave alone, until `unpin`. Runs on the machine Legato runs on only, never in an agent's sandbox.
- `legato tools rollback claude [--json]`: switch Legato's Claude Code back to its last known good version, downloading it again if needed. New agents start on it; running agents keep theirs. `legato tools` runs on the machine Legato runs on only, never in an agent's sandbox, and tells running Legatos to check their tools again.
- `legato voice setup [--model <model>] [--accelerator <name>] [--quant <quant>] [--json]`: download and check the runtime and model for [local transcription](/legato/using/reeve/#local-transcription), showing progress. Flags you leave out take the `voice.local.*` settings. `legato voice status [--json]` says what is set up and how its runtime stands; `legato voice remove [--json]` deletes the runtime and models. `legato voice` runs on the machine Legato runs on only, never in an agent's sandbox.
- `legato usage report [--from <day>] [--to <day>] [--group-by <group>] [--nested rollup|own] [--<group> <value>] [--api-equivalent] [--json]`: print your agents' token usage and its share of each subscription's windows. See [Time and usage](/legato/using/token-usage/).
- `legato usage [--refresh] [--json]`: print how much of your Claude and Codex subscriptions' usage limits you have used, and when each resets, as Legato last read it. `--refresh` reads it now (at most once a minute for each subscription): here when no Legato is running, else by asking the one that reads it. Inside an agent's sandbox it reports the machine Legato runs on. See [Subscription usage](/legato/using/usage/).
- `legato version [--json]`: print this binary's version, `vX.Y.Z` for a release or `dev` for a build from source. See [Updates](/legato/running/updates/).
- `legato pair [--host <host|ip>] [--port <port>] [--json]`: pair a phone with the web UI. When Legato's web server runs on this machine, it shows a QR code and a phrase to type in the Legato app, and waits until a phone pairs (exit `0`) or the phrase expires (exit `4`). With `--json` it prints the phrase and does not wait. See [Phones and other devices](/legato/running/devices/).
- `legato pair --main [--host <host|ip>] [--port <port>] [--json]`: on a worker, pair a main instance. It prints this Legato's address and a phrase to enter in the main's Settings › Connections › Workers › **Add a worker**, and waits until the main pairs. It needs the web server to be running. See [Main and worker instances](/legato/running/instances/).
- `legato auth token [--json]`: print the web UI's access token.
- `legato auth regenerate [--json]`: replace the access token. Every paired device must pair again. See [Web UI access](/legato/security/web-auth/).
- `legato device list [--json]`: list the phones that sign approval decisions.
- `legato device reset [--json]`: remove every device, for when you lose the only one. Run it on the machine that runs Legato.
- `legato device attestation <device-id> [--json]`: print the attestation chain a phone enrolled with, as PEM.

```bash
legato serve --port 3080
legato pair --host 192.168.1.20
```

## Tasks

- `legato task list [--status <column>] [--workspace <name|unassigned>] [--limit <count>] [--json]`: list active tasks in board order.
- `legato task create <title> [--description <text> | --description-file <path|->] [--status <column>] [--priority <priority>] [--workspace <name|unassigned>] [--json]`: create a local task. `--description-file -` reads Markdown from standard input. `--workspace none` or `unassigned` overrides a configured default workspace.
- `legato task show [<task-id>] [--format description|full|json] [--json]`: print a task. `full` and `json` include the task's notes and its pull requests in stack order; `json` also lists the branches it tracks (`tracked_branches`).
- `legato task update [<task-id>] [--status <column>] [--title <title>] [--description <text> | --description-file <path|->] [--workspace <name>] [--json]`: change a task. `--status` moves it to another column; `--workspace none` clears its workspace. You cannot change the title of a task that comes from Jira. A description you set is Legato's own text, kept beside the ticket's description; Jira does not change.
- `legato task description [<task-id>] (--description <text> | --description-file <path|->) [--json]`: replace a task's Legato-owned description. The same as `task update --description`.
- `legato task note [<task-id>] <message> [--json]`: add a timestamped line to the end of a local task's description. Tasks from Jira are refused. It writes: a task ID or message that is only a word asking to read (`list`, `ls`, `show`, `get`, `read`, `view`, `notes`) is refused, and the error points to `legato task notes`.
- `legato task notes [<task-id>] [--json]`: list a task's notes, such as the reports a workflow wrote.
- `legato task archive list [--json]`: list archived tasks.
- `legato task archive restore <task-id> [--json]`: bring back an archived task, into the first column.

Status names must match a column of your board. Task IDs are opaque; copy them exactly.

```bash
legato task create "Implement login" --workspace Personal
legato task list --workspace Personal --status Backlog --json
legato task update --status Doing
```

### Code context and pull requests

These commands tell Legato which repository and branch a task works on, so it can find the task's pull request. See [GitHub](/legato/integrations/github/).

- `legato task link [<task-id>] [--branch <branch>] [--repo <owner/repo>] [--sha <commit>] [--json]`: record a task's branch, repository or commit. Hooks and scripts use it.
- `legato task unlink [<task-id>] [--json]`: forget a task's repository context and pull request.
- `legato task github context [<task-id>] --repo <owner/repo> [--branch <branch>] [--sha <commit>] [--base-branch <branch>] [--json]`: set the repository context by hand. It takes precedence over what Legato finds itself.
- `legato task github refresh [<task-id>] [--json]`: fetch the linked pull request again.
- `legato task github rediscover [<task-id>] [--json]`: forget the linked pull request and look for it again, keeping the repository context.
- `legato task worktree set [<task-id>] [--path <path>] [--primary-dir <path>] [--branch <branch>] [--base-branch <branch>] [--json]`: record the worktree a task works in.
- `legato task worktree clear [<task-id>] [--json]`: forget it.

### Workspaces and columns

- `legato workspace list [--format text|json] [--json]`: list your workspaces, with the exact names `--workspace` takes.
- `legato columns sync [--json]`: update the board's columns from `config.yaml`.

## Agents

- `legato agent peers [--task <task-id>] [--execution-id <id>] [--directory <path>] [--json]`: list the other Legato agents working in the same Git worktree.
- `legato agent message <task-or-execution-id> <text> [--json]`: send a message to a running agent.
- `legato agent broadcast <text> [--task <task-id>] [--execution-id <id>] [--directory <path>] [--json]`: send a message to every other agent in the same Git worktree.
- `legato agent stage <stage> [--note <text>] [--json]`: report where the calling agent's work stands: `exploring`, `planning`, `implementing`, `reviewing` or `finished`. Agents without Legato's MCP tools use it in place of `report_stage`.
- `legato agent state [<task-id>] --activity working|waiting|background|error|"" [--execution-id <id>] [--json]`: report what an agent is doing. The Codex and Chimera hooks Legato installs call it; an empty activity clears it.
- `legato agent hook claude-code [<task-id>] [--execution-id <id>] [--working-dir <path>] [--json]`: report one Claude Code hook, its payload on stdin. Legato's `legato-state` plugin calls it; see [Claude Code](/legato/agent-tools/claude-code/).
- `legato agent start <task-id> --agent-kind <tool> [--model <model>] [--session-policy new|resume] [--json]` starts a task agent through the running host's task API. The operator can select `pi` or `quaver` independently. Omit the policy to use the picker's saved conversation behavior. Acceptance can precede launch. Check the task for startup errors.
- `legato agent resume <task-id> --account <name|default> [--json]`: move a task's Claude Code conversation to another Claude account and resume it there, for when the account it is on has run out of usage. A running agent is restarted on that account; an interrupted or stopped one is resumed on it. It asks the running Legato, and you run it yourself: an agent cannot run it. See [Moving a conversation to another account](/legato/agent-tools/claude-code/#moving-a-conversation-to-another-account).
- `legato agent summary [--exclude <task-id>] [--json]`: count the agents that are working, waiting, in error and idle, formatted for a tmux status line.
- `legato agent status [<task-id>] --format tmux [--json]`: a tmux status line for one task. A swarm task shows its progress; any other task shows the summary. See [tmux status line](/legato/integrations/tmux-status/).
- `legato macro run <name> <task-id> [--pr <number>] [--account <name>] [--json]`: put the task's agent to work with a [macro](/legato/using/agents/#macros). With no agent running, Legato starts one with the macro's agent tool and tier and the macro as its first message; with one running, the macro becomes its next message. `--pr` starts it on one of the task's pull requests. `--account` selects a local Claude account for new work; it cannot change a resumed conversation's account (use `legato agent resume --account` for that). Agents in the sandbox can run it too.
- `legato attention list [--producer <name>] [--category <category>] [--urgency <urgency>] [--json]`: list what waits for you in Attention. See [Attention](/legato/using/attention/).

```bash
legato agent peers --json
legato agent broadcast "Working on internal/service/agent.go"
```

Peer messages are hints between agents. They do not lock files. See [Agents](/legato/using/agents/).

## Hooks

- `legato hooks install --tool <tool>[,<tool>...] [--json]`: install the hooks that tell Legato what an agent tool is doing. `--tool` is required. For `claude-code` and `chimera` it removes Legato's old scripts instead: the plugin or mod reports state. To install legacy Chimera scripts, first set `adapters.chimera.native_bridge: false`. Your own hooks are left alone. Other tools are `codex`, `staccato` and `yggdrasil`.
- `legato hooks uninstall --tool <tool>[,<tool>...] [--json]`: remove them.

```bash
legato hooks install --tool codex,chimera
```

See [Claude Code](/legato/agent-tools/claude-code/), [Codex](/legato/agent-tools/codex/), [Chimera](/legato/agent-tools/chimera/), [Staccato](/legato/integrations/staccato/) and [Yggdrasil](/legato/integrations/yggdrasil/).

## Plans

An agent uses these commands to propose a plan and act on your feedback. `--task` and `--name` choose the plan; inside a session they default to `LEGATO_TASK_ID` and `LEGATO_PLAN_NAME`. See [Plans](/legato/using/plans/).

- `legato plan validate <markdown-file>`: check a plan's Markdown, its diagrams and the image files it names, without a task or a database. Exit `2` means the plan has errors.
- `legato plan submit <bundle-dir|markdown-file> [--task <id>] [--name <name>] [--kind plan|spec|triage|design] [--no-approval] [--json]`: submit the `plan.md` (and `plan.json`, when there is one) in a folder, or a Markdown file, as a new revision. Without `plan.json` the title is the first `#` heading. `--kind` sets the plan's kind and `--no-approval` publishes it, so it never waits for approval; a plan submitted again keeps its own unless told.
- `legato plan show [--task <id>] [--name <name>] [--json]`: print the current revision with its comments and questions. Without a name, it shows the task's unnamed plan, else its latest one.
- `legato plan feedback [--task <id>] [--name <name>] [--json]`: print the same, for reading your feedback.
- `legato plan status [--task <id>] [--name <name>] [--json]`: print the plan's state and revision. Without a name, as `plan show`. The commands that change a plan still need its name, unless it is the unnamed one.
- `legato plan answer <thread-id> (<markdown> | --file <path|->) [--task <id>] [--name <name>] [--json]`: answer a question on the plan.
- `legato plan claim --task <plan-task-id> [--name <name>] [--json]`: take over a plan from another agent session.
- `legato plan inbox [--json]`: print and acknowledge the plan and review feedback waiting for this agent.
- `legato plan complete [--task <id>] [--name <name>] [--json]`: mark the plan done after the work is built.
- `legato plan withdraw [--task <id>] [--name <name>] [--json]`: withdraw a plan that is not approved.

```bash
legato plan validate .legato/plans/search/plan.md
legato plan submit .legato/plans/search --name search
```

## Designs

An agent uses these commands to submit a design, a canvas of live HTML frames, and to act on your pins and comments. `--task` chooses the task; inside a session it defaults to `LEGATO_TASK_ID`. `--name` chooses the design: a read without it takes the task's latest design, and a change without it takes the task's only design. See [Designs](/legato/using/designs/).

- `legato design submit <bundle-dir> [--task <id>] [--name <name>] [--json]`: submit the `design.json` and the files in a folder as the design's next revision. Without `--name`, the folder's name is the design's name. Exit `2` means the bundle was refused, with the reason.
- `legato design show [--task <id>] [--name <name>] [--revision <n>] [--json]`: print a revision (the latest by default) with its sections, frames and notes, and how many comments are open.
- `legato design feedback [--task <id>] [--name <name>] [--json]`: print the open pins and comments: each with its frame, position, element hint, text and the revision it was made on. With `--json` it also gives the sections and the frames with their notes.
- `legato design status [--task <id>] [--name <name>]`: print the design's state and revision as JSON.
- `legato design list [--task <id>] [--json]`: list the task's designs.
- `legato design complete [--task <id>] [--name <name>]`: mark an approved design done.
- `legato design withdraw [--task <id>] [--name <name>]`: remove a design that is not approved.

```bash
legato design submit .legato/designs/sidebar
legato design feedback --json --name sidebar
```

## Reviews

An agent uses these commands to build a review tour of its changes and answer your questions. `--task` and `--name` choose the review; inside a session they default to `LEGATO_TASK_ID` and `LEGATO_REVIEW_NAME`. See [Reviews](/legato/using/reviews/).

- `legato review chapter <title> [<narration> | --narration-file <path|->] --include <path>:<hunk>... [--risk low|medium|high|unsure] [--order <n>]`: add a chapter that groups hunks of the diff.
- `legato review chapter show <chapter-id>`: print a chapter and its diff.
- `legato review chapter edit <chapter-id> [--title <text>] [--narration <text> | --narration-file <path|->] [--risk <risk>] [--order <n>] [--include <path>:<hunk>...] [--clear-narration] [--clear-risk] [--clear-order]`: change a chapter. `--include` replaces all its hunks.
- `legato review chapter remove <chapter-id>`: remove a chapter.
- `legato review chapters [--json]`: list the chapters in order.
- `legato review annotate [<sha>] <text> [--file <path>] [--hunk <n>] [--lines <start-end>] [--risk <risk>] [--order <n>]`: add a note to a commit or to a place in a file.
- `legato review annotation edit <annotation-id> [--text <text>] [--risk <risk>] [--order <n>] [--file <path>] [--hunk <n>] [--lines <start-end>] [--clear-risk] [--clear-order] [--clear-lines]`: change a note.
- `legato review annotation remove <annotation-id>`: remove a note.
- `legato review answer <step-id> --file <path|->`: answer a reviewer's question. The answer is Markdown and must come from a file or standard input.
- `legato review ready [<summary>]`: mark the review ready for you.
- `legato review show [--json]`: print the review.
- `legato review sync`: look at the repository again for new commits.
- `legato review restart [--feedback <text>]`: start a new review pass, with guidance for it.
- `legato review discard`: discard the review.
- `legato review claim --task <review-task-id> [--name <name>]`: take over a review from another agent session.
- `legato review inbox [--json]`: the same queue as `legato plan inbox`.

Each of these also takes `--task`, `--name` and `--json`.

Pass an answer through a quoted heredoc, so your shell leaves backticks and `$` alone:

```bash
legato review answer <step-id> --file - <<'LEGATO_ANSWER'
The handler keeps the `existing contract`.
LEGATO_ANSWER
```

### Review handoff

A review handoff is a JSON packet of context bound to a ready review. See [Review handoff](/legato/using/review-handoff/).

- `legato review handoff template`: print a JSON template for the ready review, to edit.
- `legato review handoff submit --file <path|->`: submit a packet for a ready review with no uncommitted changes. The packet may be up to 256 KiB.
- `legato review handoff show`: print the packets submitted so far.
- `legato review handoff export --packet <id> --format github|maintenance [--concept <id>...] [--include-sources] [--include-notes]`: preview a packet as Markdown. It never publishes anything.

Each also takes `--task`, `--name` and `--json`.

## Review passes

An agent uses these when a reviewer's findings, or comments on its pull requests, come back to it. Legato finds the review loop from the agent's own session, so they take no task ID: only the agent of the task that authors the loop may read and answer it. A reviewer, or another task's agent, is refused, and `--task` and `--loop` are refused inside an agent session. A loop whose author is a person takes no answers here: that person answers on GitHub.

- `legato review-pass feedback [--json]`: print this round's items of the review loop your task's agent authors (a handed-off task's, or a run's with `agent_author`) (blocking findings, nits, comments, failing checks) with their IDs, places, links and answers. It prints JSON either way: the reviewer's and GitHub's text is data, not instructions.
- `legato review-pass answer <item-id> --fixed [--note <text>]`: it is fixed in a commit you push. The answer Legato posts names the pull request's head on GitHub once you have pushed past the commit the pass reviewed.
- `legato review-pass answer <item-id> --replied --file <path|->`: a reply with your reasons, as Markdown.
- `legato review-pass answer <item-id> --replied --file <path|-> --blocked-by merged:<owner>/<name>#<number>`: a failing check fails because of another pull request, which must merge first. Legato records the reply, and that the check's card waits for that pull request (see [Work items](#work-items)). It is for a failing check only, on a pull request of the agent's own card, and never a guess. When Legato refuses it, because the pull request has merged already for example, nothing is answered.
- `legato review-pass answer <item-id> --skipped`: skip a nit; only nits are optional.

Legato posts each answer on the pull request.

### From the host, by loop ID

Outside any session, on the machine Legato runs on, you can read, answer and steer any open review loop by its ID (`rl-` and twelve hex digits; the run page, Attention and a refused start name it). `--loop` is refused inside an agent session.

- `legato review-pass list [--json]`: every review loop, as the [Shipping](/legato/using/review-passes/#every-review-loop-at-once-shipping) page lists it: the open ones, those approved and waiting for the merge, and those that ended in the last 7 days, each with its phase, the state of its work (as last known), pull requests, the review preset it runs, checks, steward, author and loop ID.
- `legato review-pass scope <loop-id|owner/name#N> [--preset <name>] [--scope stack|pr] [--json]`: preview a review pass without running it. It runs the steps a pass starts with that need no model (skip, baseline, widening, file annotators, partition and the prompt) and prints what each decided, then the full prompt the reviewer would get. With a loop ID it previews that loop's next pass at the pull requests' heads now, under the loop's preset; under `legato-v1` the prompt is exactly what that pass then gets (other presets are not held to that; a handoff loop's preview fetches nothing, so a layer its clone lacks can be read differently). With a pull request it previews a first pass of its stack (`--scope pr`: of it alone), under your default preset, from a temporary clone under the data folder that it removes afterwards. It refuses a pull request while Legato is running on the same data folder, since both would use the repository copies: use **Preview review** in the web UI instead. `--preset` previews under another preset. It starts no reviewer and records nothing. See [What a pass would be given](/legato/using/review-passes/#what-a-pass-would-be-given).
- `legato review-pass feedback --loop <loop-id> [--json]` and `legato review-pass answer <item-id> … --loop <loop-id>`: as above, for that loop. `--task <task-id>` (the loop of that task) still works in place of `--loop`.
- `legato review-pass another-pass --loop <loop-id>`: **Another pass**. A stuck loop runs one more pass, past its limit or after a failed one; a workflow run's loop that waits for its author starts its next pass now. Anything else is refused (`loop_not_stuck`). The Legato that runs the review engine starts the pass on its next tick, within 15 seconds.
- `legato review-pass message --loop <loop-id> --text <text>` (or `--file <path|->`): **Message the author**. Your words reach the author's agent as its next message, opening with `[legato review pass] From the operator:`. A person author reads GitHub instead, and an author agent that is not running is refused: start it first.

- `legato review-pass stop-watching --loop <loop-id>`: **Stop watching**. The loop's [steward](/legato/using/review-passes/#after-approval-the-steward) holds: it sends nothing and starts no pass, but a merge, a close or seven quiet days still end it. Only while it watches an approved pull request (`steward_not_watching` otherwise).
- `legato review-pass watch-again --loop <loop-id>`: **Watch again**. A held steward watches again (a push made while it was held goes back to review once); a steward stuck at its re-entry limit gets one more re-entry. Anything else is refused (`steward_not_held`).
- `legato review-pass end --loop <loop-id>`: **End**. A steward ends with the outcome `ended`; a stuck review loop that a `review-loop` run started ends as `stuck`. The run goes on to its next step once the Legato that runs the review engine picks it up. A handed-off task's loop ends with its handoff, and a loop whose run no longer runs is refused (`loop_not_waiting`).

An ID that names no loop is `loop_not_found` (exit 3), a closed loop `loop_closed` (exit 3).

Moving the task to Done is refused while a blocking finding or a comment is unanswered. A failing check does not refuse the move, but the task is not done until the check passes on a commit you push or you reply to it; `--fixed` alone does not handle it.

## Work items

A work item is a card and everything tied to it: its agents, runs, reviews and pull requests. These commands say where work stands, and what it waits for.

- `legato work list [--lane <lane>] [--json]`: the work items by lane, each with its state and reason, and as of when. The lanes are `needs`, `stalled`, `blocked`, `moving` and `done`.
- `legato work show [task] [--json]`: one work item: its state and the rule for it, what it waits for, your decision on it, and its changes of state.

On the machine Legato runs on they read everything, from the running Legato; when none runs, what was last kept, marked as behind. Inside an agent's session they go through the running Legato, and an agent reads its own work in full and other work only by key, title and state. With `--json`, the data is what [`GET /api/work-items`](/legato/reference/api/) answers.

The others say what a card waits for. Legato also works out much of this itself, from a ticket's blockers and from stacked pull requests; declare only what it cannot know, such as two pull requests that must merge in order.

- `legato work block [task] --on <condition> --reason <text> [--json]`: the card waits for something.
- `legato work unblock [task] --on <condition> [--json]`, or `--id <number>`: it no longer does.
- `legato work conditions [task] [--json]`: what was declared of it and stands, with each one's number.

The task is a card's ID or its ticket's key. When two cards have the key, Legato asks for a card's ID. The condition is one of:

| Condition | The card waits until |
| --- | --- |
| `merged:<owner>/<name>#<number>` | the pull request merges |
| `closed:<key>` | the ticket closes, or the card of no ticket is in Done |
| `running:<key>@<instance>` | the instance runs a version with the card's merged work. The instance is a [worker's](/legato/running/instances/) name or ID; `here`, or none, is this Legato. Only for cards whose pull requests are in Legato's own repository |

```bash
legato work block LEG-731 --on merged:acme/widget#12 --reason "needs its schema first"
legato work unblock LEG-731 --on merged:acme/widget#12
```

While a card waits, and nothing of it can move without what it waits for, it is blocked. [Mission Control](/legato/using/mission-control/) shows that. A condition ends by itself once it comes true. Legato refuses one that is met already, that names a ticket it does not have or a pull request GitHub does not have, or that would close a loop in which each thing needs the next; it then says the loop. Declaring one that stands already changes nothing, except that yours takes over an agent's: the reason becomes yours, and the agent can no longer clear it.

On the machine Legato runs on, the commands are yours and take any card. Inside an agent's session they are the agent's: it may leave the task out, and acts on its own card alone. It may clear what an agent or its review loop's steward declared, and not what you declared. It names pull requests only of repositories Legato works in (yours may be of any). A reviewer, and an agent that may only look, declares nothing.

With `--json`, a refusal's code is `forbidden` (exit 4), `condition_invalid` or `lane_invalid` (exit 2), `condition_met`, `condition_cycle` or `task_away` (exit 1), or `not_found` (exit 3).

## Swarms

A conductor agent plans a swarm and dispatches worker agents; the workers report back. These commands are how they talk to Legato. Every one takes `--json`. See [Swarms](/legato/using/swarms/).

The conductor runs:

- `legato swarm create <goal> [--working-dir <path>]`: start a swarm from inside an agent session.
- `legato swarm validate-plan <plan-file>`: check a swarm plan without saving anything.
- `legato swarm propose-plan <plan-file> [--auto-approve] [--timeout <duration>]`: submit a plan and wait for your approval.
- `legato swarm extend-plan <plan-file> [--auto-approve] [--timeout <duration>]`: add sub-tasks to a running swarm.
- `legato swarm dispatch <subtask-id>`: start the worker for a queued sub-task.
- `legato swarm next-step <parent-id>`: move the swarm on to its next step.
- `legato swarm message <subtask-id> <text> [--urgent]`: send a message to one worker.
- `legato swarm broadcast <parent-id> <text> [--urgent]`: send a message to every worker.
- `legato swarm close <subtask-id>`: accept a worker's sub-task as done.
- `legato swarm finish <parent-id> <summary>`: end every worker and add the summary to the task.
- `legato swarm cancel <parent-id>`: stop the whole swarm and remove its sub-tasks.

Workers run:

- `legato swarm progress <subtask-id> <text>`: report progress to the conductor.
- `legato swarm question <subtask-id> <text>`: ask the conductor a question.
- `legato swarm built <subtask-id>`: say the sub-task is built.

Anyone can run:

- `legato swarm status <parent-id>`: print the swarm's state as JSON.
- `legato swarm inbox <parent-id>`: print and acknowledge the swarm's unread events.

## Workflows

See [Workflows](/legato/using/workflows/).

- `legato workflow list [--search <words>] [--json]`: list the workflows you can run, each with its description and runs (in all, in the last 30 days, running now, the newest); `--search` keeps those whose name, title, description or tags hold every word.
- `legato workflow add [<name>] [--project] [--force] [--json]`: add one of Legato's templates (`triage`, `review-pr`, `discuss-pr`, `address-feedback`, `ticket-to-merged-pr`, `learn`, `handoff`) to your workflows folder, or the project's with `--project`. A file that is there is kept unless `--force`. With no name, list the examples.
- `legato workflow upgrade <file> [--stdout] [--json]`: upgrade a `schema_version: 1` workflow file to version 2 in place, keeping its comments (see [Upgrading a file to version 2](/legato/using/workflows/#upgrading-a-file-to-version-2)), and rewrite the deprecated `github.pr.review_passes` step, in a file of either version, to call `review-loop` (see [Moving off the inline review step](/legato/using/workflows/#moving-off-the-inline-review-step)). `--stdout` prints the upgraded file and changes nothing. What it could not do is printed as `file:line:col: warning: message` (or `error:` for a read of an output that has no equal), and it then exits with status 2: change those lines by hand. A version 2 file with nothing to rewrite is left as it is; a file that does not load is refused, its problems printed as `validate` prints them. With `--json` it prints `{path, changed, notes}`.
- `legato workflow validate <name-or-file> [--json]`: check a workflow definition, and print it when it is valid. A file's problems are printed one a line as `file:line:col: message`, every one it can find (one for each step), and the command exits with status 2. A file with warnings only, such as a `with` key its step's type doesn't read, is valid: each warning is printed as `file:line:col: warning: message` before the definition; with `--json` they come as `error.details.diagnostics`, each with its `severity`, `message`, `path` (such as `steps[2].with.prompt`), `line`, `column`, `end_line` and `end_column`.
- `legato workflow run <name> [--input <key>=<value>...] [--json]`: start a run.
- `legato workflow runs [--status <status>] [--limit <count>] [--json]`: list runs.
- `legato workflow show <run-id> [--json]`: print a run and its steps.
- `legato workflow trigger <run-id> <step-id> [--force] [--json]`: start a manual step.
- `legato workflow retry <run-id> <step-id> [--force] [--json]`: run a step again.
- `legato workflow cancel <run-id> [--json]`: cancel a run.

An agent working on a workflow step ends it with one of these. The run, step and attempt come from the environment Legato gives the agent:

- `legato workflow step complete [--output <key>=<value>...] [--artifact <key>=<path>...] [--json]`
- `legato workflow step fail <reason> [--json]`

```bash
legato workflow run deploy --input environment=staging --json
legato workflow step complete --output result=value --artifact review=review.md --json
```

## Evals

See [Evals](/legato/using/evals/). Each takes `--json`.

- `legato eval list [--tag <tag>] [--json]`: list every eval, valid or not, with its kind, subject, variants, tags and how many errors and warnings it has; `--tag` keeps those with the tag.
- `legato eval show <name> [--json]`: print an eval: its file, kind, subject, variants, scorers, references, budget, cases, stages (with their gates), schedule, digest and problems.
- `legato eval validate [<name-or-file>] [--json]`: check every eval, or one by name or file. Each problem is printed as `file:line:col: severity: message`, and each eval as `name: valid` or `name: invalid`. When one does not load it exits with status 2; with `--json` the evals are in `error.details.evals`.
- `legato eval import-tool-calls [--json]`: import the tool calls of past agents from their transcripts, so runs from before tool calls were recorded can be scored. Only agent tools whose transcripts keep their tool calls are read (today Claude Code, whose transcripts last about 30 days), only for agents that have ended, and never for one whose calls were recorded as it ran. It prints what it read, what it filled and what it skipped, with why. Running it again changes nothing. It runs on the host only.
- `legato eval run <eval> [--over-budget] [--json]` or `legato eval run --tag <tag> [--over-budget] [--json]`: run a pure eval on its cases, or every pure eval with the tag. It makes each case × variant × repeat a pending trial, in the order of their repeats, and lists them; Legato starts them one per eval and `evals.max_concurrent` in all, within half a minute. `--over-budget` makes trials the eval's own trial and token caps do not hold (never `evals.budgets`, the global caps or `meter_ceiling`). A staged eval makes only its first stage's trials; each later stage starts when the one before it has ended and its gate has decided ([Staged evals](/legato/using/evals/#staged-evals)). A live eval, or one that does not load, is refused. It runs on the host only. See [Running a pure eval](/legato/using/evals/#running-a-pure-eval).
- `legato eval cancel <eval> [--trial <id>]... [--json]`: cancel an eval's trials, or only those named. A pending trial is skipped with the reason `cancelled` and never starts; a running trial's run is cancelled and the trial ends unscored, `cancelled`. Trials that already ended are left as they are. It runs on the host only. See [Cancelling an eval's trials](/legato/using/evals/#cancelling-an-evals-trials).
- `legato eval release <eval> [--trial <id>]... [--json]`: release an eval's trials its budget holds, or only those named: each is marked over budget and queued again, so it starts whatever the eval's own trial and token caps say. `evals.budgets`, the global caps and `meter_ceiling` still apply. It runs on the host only. See [Your own budget settings](/legato/using/evals/#your-own-budget-settings).
- `legato eval score <eval> [--since <time>] [--until <time>] [--scorer <name>] [--retry-errors] [--over-budget] [--json]`: score a live eval's runs that ended in a window again, with its scorers as they are now, including runs from before the eval existed. Times are your local time: a date (`2026-11-01`; as `--until` the whole day is included), a date and time (`2026-11-01 09:00`) or an RFC 3339 time. It prints how many runs, scores and model judgements it will make, then scores. A score already made by the same version of a scorer is never replaced, so running it again changes nothing; `--retry-errors` scores `unknown` and `error` rows again, and rows skipped because the sandbox was off. `--over-budget` lifts the eval's own token and trial caps, never `meter_ceiling` or a latched usage rule. It runs on the host only. See [Re-scoring](/legato/using/evals/#re-scoring-past-runs).
- `legato eval trace <run> [--json]`: print a workflow run's trace: for each step attempt its time, tokens and cost by model, tool calls, stalls, heals, nudges, hook blocks, permission prompts, broker refusals, plans, agent tool, version, tier and models, each with its coverage. A signal Legato does not know says so, never 0.

## Learning

Legato Learn keeps what agents learn, for you to accept and give to later agents. Commands that change a learning take `--revision`, the revision you last read, so two edits cannot overwrite each other. See [Legato Learn](/legato/using/learn/).

- `legato learn record [<claim>] [--claim <text>] [--kind <kind>] [--category <category>] [--tags <tag,...>] [--scope user|project] [--project <key>] [--rationale <text>] [--task <task-id>] ...`: record a candidate learning. `--help` lists the evidence flags.
- `legato learn show <learning-id>`: print a learning and its evidence.
- `legato learn list [--scope user|project] [--status <status>] [--project <key>] [--category <category>] [--tags <tag,...>] [--limit <count>]`: list learnings.
- `legato learn search <query> [--scope ...] [--status <status>|all] [--project <key>] [--all-projects] [--category ...] [--tags ...] [--min-score 0..1] [--limit <count>]`: search learnings by words and by meaning. It searches the current repository and your own learnings unless you say otherwise.
- `legato learn context [--task <task-id>] [--limit <count>]`: print the learnings that fit a task.
- `legato learn curate --task <task-id>`: start the workflow that reflects on a task and proposes learnings.
- `legato learn consolidate --scope user|project [--project <key>]`: start the workflow that merges and tidies learnings.
- `legato learn accept <learning-id> --revision <n> [--claim <text>] [--scope ...] [--project <key>]`: accept a candidate, changing its wording or scope if you like.
- `legato learn edit <learning-id> --revision <n> [--claim ...] [--rationale ...] [--scope ...] [--project ...] [--category ...] [--tags ...]`: change a learning.
- `legato learn reject <learning-id> --revision <n>`: reject a candidate.
- `legato learn enable <learning-id> --revision <n>` and `legato learn disable <learning-id> --revision <n>`: give an accepted learning to future agents, or stop.
- `legato learn incorporate <learning-id> --revision <n> --destination <destination> [--target <path>] [--action <action>]`: propose a place for a learning to live, such as a document in the repository.
- `legato learn incorporation submit <incorporation-id> --revision <n> [--file <path|->]`: submit where it was put.
- `legato learn verify <incorporation-id> --revision <n> [--repo-root <path>] [--confirm]`: check that it is there.
- `legato learn drift [--repo-root <path>]`: check that incorporated learnings are still where they were put.

Every `learn` command takes `--json`.

## Resources

Resources are named files and folders you can give to agents. See [Resources](/legato/agent-tools/resources/).

- `legato resource list [--json]`: list resources, from your configuration and saved ones.
- `legato resource add <name> <path>... [--write] [--json]`: save a resource, or add paths to a saved one. Paths are absolute or start with `~/`. `--write` lets agents change them.
- `legato resource remove <name> [--json]`: remove a saved resource. A resource from `config.yaml` stays.

```bash
legato resource add "Obsidian vault" ~/Documents/Vault --write
```

## Secrets and credentials

See [Set up credentials](/legato/security/credentials-setup/) and [Credential broker](/legato/security/credential-broker/).

- `legato secret add <name> [--type <type>] [--from <path>] [--json]`: store a secret in Legato's own encrypted store, or replace one of the same name. It reads the value from standard input unless you pass `--from`. The types are `value` (the default), `userpass`, `keypair`, `oauth-client` and `oauth-refresh`. A credential names it as `legato://<name>`.
- `legato secret list [--json]`: list stored secrets. It never prints their values.
- `legato secret remove <name> [--json]`: remove a secret.
- `legato credential list [--json]`: list the configured credentials and their rules.
- `legato credential request <name> --operation <operation>... [--resource <resource>...] [--reason <text>] [--blocking] [--json]`: from an agent session, ask you for the use of a credential. It waits up to a minute for your answer, then reports that the request is pending.
- `legato credential get <name> [--operation <operation>] [--resource <resource>...] [--json]`: print a credential's value, when this session may use it. Exit `4` means it may not.
- `legato credential exec <name> --env <VARIABLE> [--operation <operation>] [--resource <resource>...] -- <command>`: run one command with the credential's value in one environment variable, kept out of the agent's output.
- `legato audit [--credential <name>] [--task <task-id>] [--execution <execution-id>] [--limit <count>] [--json]`: read the credential audit log, newest first. It shows 50 rows unless you pass `--limit`.
- `legato audit verify [--json]`: check that no row of the audit log was changed or removed.

```bash
legato secret add elevenlabs-key < key.txt
legato credential exec elevenlabs --env ELEVENLABS_API_KEY -- libretto render story.yaml
```

## Integrations

These commands connect Legato to Argus and Burnlite. They run only on the machine that runs Legato. See [Argus](/legato/integrations/argus/) and [Burnlite](/legato/integrations/burnlite/).

- `legato integration token create <name> --scope <scopes> [--json]`: make a token for an integration and print it once. The scopes are `owner:read`, `delegate` and `attention`, separated by commas.
- `legato integration token list [--json]`: list integration tokens, never the tokens themselves.
- `legato integration token revoke <name> [--json]`: stop a token working at once.
- `legato integration connect argus [<url>] [--no-browser] [--json]`: connect Legato to Argus, so agents' replies reach it. It asks for your consent in the browser. The address defaults to `integrations.argus.url`.
- `legato integration status argus [--json]`: say whether Legato is connected and how many replies wait to be sent.
- `legato integration disconnect argus [--json]`: forget the connection.
- `legato integration connect burnlite [<url>] [--no-browser] [--json]`: connect Legato to Burnlite once, for the board (import its tasks, keep them up to date, close them from workflows) and for agents' MCP connection to Burnlite, which shares the connection. It asks for your consent in the browser. It makes the MCP connection `burnlite`, with no rules, when there is none. The address defaults to `burnlite.url`. You can also connect from Settings › Board and tickets, or from Settings › Integrations › MCP servers.
- `legato integration status burnlite [--json]`: whether Legato is connected, since when, and which MCP connection shares the connection. `legato integration disconnect burnlite [--json]`: disconnect the board and agents both. Their tasks stop syncing, agents lose Burnlite's tools, and Burnlite is asked to revoke Legato's tokens.

```bash
legato integration token create argus --scope owner:read,delegate,attention
legato integration connect argus https://argus.lan
legato integration connect burnlite https://burnlite.example.com
```

## Clones

- `legato clone hook --clone <id>|--task <task-id> [--show|--log]`: run a job clone's [clone hook](/legato/integrations/yggdrasil/#clone-hooks) again, on this machine and outside the sandbox, and put its files into the clone. The agents working there are told which files changed. `--show` says how it last ran; `--log` prints what it printed, which may hold secrets. An agent cannot run it.
- `legato clone setup [--base <ref>] [--primary <path>]`: run the setup commands of the clone in the current folder, from its `.legato.toml`, else from the `post_create` hooks of its `.yggdrasil.toml`. Output goes to the terminal and to `.git/legato-setup.log`. Legato runs it for you in a clone it has just made for an agent; run it yourself to set up again. See [Configuration](/legato/reference/configuration/).

## Commands Legato runs for you

Legato, its hooks and the agent tools it launches run these. You do not need to run them.

- `legato agent link chimera`: connects the Chimera mod to Legato. It reads ordered session and state events from stdin; the mod starts it automatically.
- `legato agent bridge`: serves a Claude Code session to Legato's native panel. The Legato mod inside Claude Code starts it.
- `legato agent codex -- <codex arguments>`: starts Codex with its bridge. Legato types it into the agent's terminal in place of `codex`.
- `legato agent codex-bridge`: serves a Codex session to Legato's native panel. `legato agent codex` starts it.
- `legato agent pi [--mcp] [--extension <path>] [--system-prompt-file <path>] -- <pi arguments>`: starts Pi in RPC mode with Legato's native bridge, serving the session to the native panel. Legato types it into the agent's terminal in place of `pi`.
- `legato agent stopped`: turns Claude Code's stop hook into an agent activity.
- `legato agent permission-resolved`: turns Chimera's permission answers into an agent activity.
- `legato agent managed-hooks run`: runs your [managed hooks](/legato/agent-tools/managed-hooks/) in a Claude Code session and gives Claude Code their answer. The session's `legato-hooks` plugin runs it.
- `legato agent allow-read`: lets Claude Code read an image you pasted for the session.
- `legato agent bridge-hook claude-code`: puts Claude Code's permission requests and questions to Legato's native panel, and reports a failed request there.
- `legato agent session-created <task-id> <session-id>`: records a session an integration created.
- `legato mcp serve`: gives an agent Legato's tools over the Model Context Protocol. See [Legato's MCP tools](/legato/agent-tools/mcp-tools/).
- `legato credential git <credential> get|store|erase`: git's credential helper in an agent session with a GitHub credential.
- `legato credential gh-token -- <gh arguments>`: gives Legato's `gh` wrapper a token for the repository a `gh` command acts on.
- `legato credential gh-opened -- <gh arguments>`: run by the `gh` wrapper after a `gh` command that succeeded; when it opened a pull request, tells Legato its branch, so the task links it at once.
