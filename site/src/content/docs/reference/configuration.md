---
title: Configuration
description: Every setting of config.yaml, with its type, its default and what it does.
sidebar:
  order: 10
---

Legato reads its settings from one YAML file, `config.yaml`. This page lists every setting in it. Each feature page explains its own settings in more detail and links here.

## The file

Legato looks for the file in this order and uses the first that is set:

1. `$LEGATO_CONFIG`
2. `$XDG_CONFIG_HOME/legato/config.yaml`
3. `~/.config/legato/config.yaml`

You do not need to write a file. When there is none, the TUI or `legato serve` writes one that sets nothing: comments that point to Settings and show the file-only settings you might want. On the first start, when the database has no columns yet, a setup wizard adds the columns of `board.columns` and offers to set up Jira, whose settings it saves in the database. A `config.yaml` written by provisioning (an Ansible playbook, say) still pins everything it holds.

Legato expands environment variables in the file before it reads the YAML, so you can keep secrets out of it:

```yaml
jira:
  api_token: ${LEGATO_JIRA_TOKEN}
```

Both `${NAME}` and `$NAME` are expanded, and a variable that is not set becomes an empty string. The one exception is `macros`: Legato sends macro text exactly as you wrote it, `$` and all.

:::caution
Because of the expansion, a `$` in any other value starts a variable name, and there is no way to escape it: `pa$word` becomes `pa` followed by the value of `word`, which is usually empty. Put such a value in an environment variable and write `${NAME}`; Legato does not expand the variable's value again.
:::

Legato checks the file when it starts. A value it cannot use (an unknown option, a malformed address, a duration it cannot read) stops it with an error that names the setting.

### Settings in the file and in the database

Most settings can also be kept in Legato's database, and changed from the web UI without touching this file. The two layer:

- **A value in `config.yaml` wins.** The setting is *pinned*: the web UI shows it locked, and only an edit to the file changes it. Remove it from the file and the database's value (or the default) applies again, as [When a change takes effect](#when-a-change-takes-effect) says.
- **Otherwise the database's value applies,** or the default when there is none.
- **Lists are pinned entry by entry.** Workspaces, macros, agent tools (`adapters`), credentials, credential sources, tmux options, sandbox mounts and swarm prompts are each the file's entries plus those added in their Settings category, matched by name. An entry whose name the file has is locked, and the web UI will not add another of that name. Repositories, resources and repository guidance work the same way, in their own sections.
- **Secrets are kept by name.** A setting that holds a secret (`jira.api_token`, `github.token`, `notifications.ntfy.token`, `manticore.api_key`) takes, in the database, only the name of a secret: `legato://<name>` in Legato's own store (`legato secret add`), or `op://<vault>/<item>/<field>` in 1Password. Legato reads the secret when it starts. In the file, `${ENV}` references work as before.
- **A change is checked before it is kept**: the value by its own rule, then the whole configuration with the rules Legato uses for this file. A change that would leave it invalid is refused with that error, so a value in the database never stops Legato from starting.

tmux option values are strings. For example, an option named `history-limit` takes the value `50000`; its JSON form is `"50000"`, not an object.

Some settings are **file-only**: they live only in this file, and nothing else changes them. They are what Legato needs before its database opens (`db.*`, `data_dir`), what unseals its secrets (`secrets.master_key`, `secrets.onepassword`), how it is reached (`web.enabled`, `web.port`, `web.tls`, `web.public_url`, `designs.content_addr`), and the signing trust root (`approval_devices.android_app_digests`). They are marked *file-only* below.

**Moving settings out of the file.** After the upgrade that brought settings into the database, Attention offers once to move every setting `config.yaml` pins into the database, listed in Settings › System with a tick each; untick any to keep it in the file. Each pinned setting in Settings also has **Move to the database**. A move copies the values into the database, rewrites `config.yaml` without them (its comments and order kept, the old file kept beside it as `config.yaml.<time>.bak`), and restarts Legato; if Legato does not start on the result, it puts the old file and values back. A setting that holds a secret, or whose value reads an environment variable, stays in the file, and so do the Reeve's rules, whose order decides which applies. So does a setting the file needs beside a secret it keeps, such as `manticore.url` beside `manticore.api_key`: Legato reads `config.yaml` before the database when it starts, so a move never leaves a file that does not load by itself.

**Export and import.** `legato config export` writes the settings kept in the database as a file shaped like `config.yaml`; `legato config import` turns such a file into one change set to approve, so one instance can set up another.

You can see what Legato runs with, and where each value comes from, with `legato config show --sources`.

### When a change takes effect

A running Legato (the TUI or `legato serve`) applies a change without a restart where it can, whether you make it in Settings, through the API, or by editing this file. Each setting says how it applies, and so does each save in Settings, in its notice:

- **Now**: what runs uses the new value at its next use, running agents included.
- **New agents**: agents started after the change get it. Running agents keep what they started with until they are resumed or reloaded.
- **At restart**: Legato reads it once, when it starts. Settings shows it as waiting, and Attention offers **Restart Legato**.

Legato looks at `config.yaml` every two seconds. A valid edit applies as a save in Settings does. If the edited file does not load, Legato uses none of the edit: the settings in use stay as they were, and Attention says what is wrong with the file until you fix it. An entry the file has stays locked whichever way it changes: a save in Settings never overrides it.

| What you change | How it applies | Why it waits, when it does |
| --- | --- | --- |
| `credentials` | Now, for a rule, a secret, a setting or a removal. A new credential reaches new agents, and a running agent once it is resumed or reloaded. | A changed `profile`, and the first credential that needs the API-key proxy or the SSH agent when Legato serves neither yet. See [Changing a credential](/legato/security/credential-broker/#changing-a-credential). |
| `workspaces` | Now: the board shows the change. A workspace you remove stays on the board with its cards. | |
| `macros`, `reeve.rules`, `pull_requests.rules`, `usage.profiles`, `usage.rules`, `usage.repositories`, `agents.clone_hooks`, `review_passes.presets` | Now. | |
| `swarm.prompts`, `agents.tmux_options` | New agents. | |
| `adapters`, `claude_accounts`, `credential_sources`, `agents.sandbox.mounts` | At restart. | Each agent tool's launch line, accounts and the sandbox are built once when Legato starts. |
| `web.tint`, `web.rail.*`, `updates.mode`, `updates.claude.channel`, `usage.fallback_profile`, `notifications.usage`, `agents.compact.auto_percent`, `review_passes.preset`, `burnlite.projects`, `work.stall_multiplier`, and the `reeve.*`, `knowledge.*`, `engram.*` and `evals.*` settings | Now. | |
| Every other setting | At restart. Settings marks each one. | Legato builds what reads it (the Jira and GitHub clients, the chat bots, the sandbox, voice, Learn, the review engine's defaults) when it starts. |
| File-only settings (`db.*`, `data_dir`, `web.port`, `secrets.*`, ...) | At restart. | Legato needs them before its database opens. |

Commands such as `legato task create` read the file each time they run.

Some things change without a restart, because they are not in this file:

- The items of a 1Password vault listed in `credential_sources`. Legato lists the vault again every two minutes.
- The 1Password token in `secrets.onepassword.token_file`. Legato reads the file each time it uses the token.
- Repositories, directories and resources you add in the web UI. Legato keeps those in its database.

Board columns live in the database too. After you change `board.columns`, run this to make the board match the file:

```bash
legato columns sync
```

### A small example

```yaml
board:
  columns:
    - name: Backlog
    - name: Doing
    - name: Review
    - name: Done

workspaces:
  - name: Work
    color: "#4A9EEF"
default_workspace: Work

web:
  enabled: true

repositories:
  - name: Legato
    repo: cpave3/legato
    primary_dir: ~/Projects/legato
    base_branch: main

notifications:
  ntfy:
    topic: legato-change-me-7f3a9c
```

## General

Settings at the top level of the file.

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `icons` | string | `unicode` | The glyphs on cards: `unicode`, or `nerdfonts` if your terminal font is a Nerd Font. |
| `editor` | string | `$VISUAL`, then `$EDITOR`, then `vi` | The command that opens when you edit a task's description (`e` in the detail view). |
| `db.driver` | string | `sqlite` | *File-only.* The database. `sqlite` is the only one; any other value stops Legato at start. |
| `db.path` | path | `$XDG_DATA_HOME/legato/legato.db`, else `~/.local/share/legato/legato.db` | *File-only.* Where the database file is. |
| `data_dir` | path | the folder that holds `db.path` | *File-only.* Where Legato keeps its other files: the web token, TLS certificates, Jira attachments, workflow artifacts, repository clones and its own secret store. |
| `ssh_agent_socket` | path | none | Sets `SSH_AUTH_SOCK` for Legato and everything it starts. Without it, Legato keeps the `SSH_AUTH_SOCK` it was started with; when that is empty, it uses 1Password's agent at `~/.1password/agent.sock` if that exists. With an `ssh` credential configured, agent sessions get their own socket instead (see [the credential broker](/legato/security/credential-broker/)). |
| `theme` | string | `default` | Not used. |
| `keybindings.vim_mode` | bool | `true` | Not used. The board always takes vim keys. |

## Jira

Connects the board to Jira, so that tickets you import stay up to date and moving a card moves its issue. Legato talks to Jira only when `jira.base_url`, `jira.email` and `jira.api_token` are all set. See [Jira](/legato/integrations/jira/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `jira.base_url` | URL | none | Your Jira site, such as `https://example.atlassian.net`. |
| `jira.email` | string | none | The email address of your Atlassian account. |
| `jira.api_token` | string | none | An Atlassian API token. Use `${VAR}` to keep it out of the file. |
| `jira.project_keys` | list of strings | none | The projects that the import search (`i` on the board) looks in. Empty searches every project. |
| `jira.jql_filter` | string | none | JQL that every sync adds to its query. A tracked ticket that does not match is not refreshed. |
| `jira.sync_interval_seconds` | integer | `60` | How often Legato pulls the tickets it tracks. |
| `jira.status_sync_enabled` | bool | `true` | Moves cards when their Jira status changes, and transitions the issue when you move a card. `false` keeps pulling ticket details but changes no status in either direction. |
| `jira.attachment_max_size_bytes` | integer | `26214400` (25 MiB) | The largest image attachment Legato downloads from a ticket. It downloads only images. |

## Burnlite

Connects the board to Burnlite, so that you can import its tasks and they stay up to date. Legato reads Burnlite only after you connect it: run `legato integration connect burnlite`, or use Settings › Board and tickets › Burnlite in the web UI. Moving a card never changes the task in Burnlite. See [Burnlite](/legato/integrations/burnlite/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `burnlite.url` | URL | none | Your Burnlite, such as `https://burnlite.example.com`. `legato integration connect burnlite` and the web UI's connect form use it when you give no address. |
| `burnlite.projects` | list of strings | none | The project keys (`EST` in `EST-42`) that the import search looks in. Empty uses the projects saved in the web UI, and with none of those, every project. |
| `burnlite.sync_interval_seconds` | integer | `60` | How often Legato pulls the tasks it tracks. |
| `burnlite.status_sync_enabled` | bool | `true` | Moves a card when its task changes state in Burnlite. `false` keeps pulling task details but never moves a card. |
| `burnlite.columns.ready` | string | `Ready` | The column of an open task that is not claimed and has no open blocker. |
| `burnlite.columns.blocked` | string | `Backlog` | The column of an open task with an open blocker. |
| `burnlite.columns.claimed` | string | `Doing` | The column of an open task that someone has claimed. |
| `burnlite.columns.closed` | string | `Done` | The column of a closed task, completed or not planned. |

## Board

The columns of the board, in order. Each column can map Jira statuses to it. Run `legato columns sync` after a change. See [The board](/legato/using/board/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `board.columns[].name` | string | Backlog, Ready, Doing, Review, Done | The column's name. |
| `board.columns[].remote_statuses` | list of strings | see below | Jira statuses whose tickets belong in this column. A column with none is local only: sync never moves a card out of it. |
| `board.columns[].remote_transition_id` | string | none | The Jira transition to run when you move a card into this column. Without it, the move stays local. |

The default columns map these statuses: Backlog takes `To Do`, `Open` and `Backlog`; Ready takes `Ready for Dev` and `Selected for Development`; Doing takes `In Progress` and `In Development`; Review takes `In Review`; Done takes `Done` and `Closed`.

When `legato columns sync` removes a column, its tasks move to a column named `Unmapped` if you have one, or else to the first column.

```yaml
board:
  columns:
    - name: Backlog
      remote_statuses: [To Do, Open]
    - name: Doing
      remote_statuses: [In Progress]
      remote_transition_id: "21"
    - name: Done
      remote_statuses: [Done]
      remote_transition_id: "31"
```

## Workspaces

Workspaces group tasks, such as work and personal. Legato adds the ones listed here to its database when it starts, and when you change them while it runs. See [The board](/legato/using/board/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `workspaces[].name` | string | none | The workspace's name. It must not be blank, and names must differ, ignoring case. |
| `workspaces[].color` | string | none | A hex colour for the workspace, such as `"#4A9EEF"`. Quote it: YAML reads `#` as a comment. |
| `workspaces[].path` | path | none | Not used. |
| `default_workspace` | string | none | The workspace a new task goes in when you do not pick one: in the TUI, in the web UI, and for `legato task create` without `--workspace`. It must name a workspace above. |
| `default_import_workspace` | string | `default_workspace` | The workspace an imported ticket goes in when you do not pick one. It must name a workspace above. |

A choice you make yourself always wins over these defaults, including **No workspace**. The defaults apply to new tasks only.

## Agents

How Legato runs the agents it starts. See [Agents](/legato/using/agents/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `agents.default_tool` | string | `swarm.worker.agent`, then `claude-code` | The agent tool Legato starts when you name none: `claude-code`, `codex`, `chimera`, `antigravity`, `pi` or `quaver`. Quaver shares Pi’s runtime and configuration. `legato doctor` requires it to be installed and signed in. Takes effect at restart. |
| `agents.escape_key` | string | `ctrl+]` | The key that detaches you from an agent's terminal after you attach to it from the TUI. `ctrl+<key>` is turned into tmux's `C-<key>`; other values go to tmux as written. |
| `agents.tmux_options` | map of strings | none | tmux options set on each agent's session, such as `mouse: "on"` or `history-limit: "50000"`. |
| `agents.sparkline_window` | duration | `10m` | The stretch of time each agent's activity sparkline covers, in the TUI and the web UI. A value Legato cannot read falls back to `10m`. |
| `agents.peer_awareness` | bool | `true` | Tells an agent when other agents work in the same folder, and tells them when it joins. `false` stops these notices; agents can still message each other. |
| `agents.history.keep` | duration or days | `180d` | How long a past conversation stays in Session history after it was last used. Write a duration (`36h`) or days (`180d`). `0` keeps conversations until you forget them. A conversation whose agent is running or interrupted is always kept. Legato checks once a day, and at start. |
| `agents.compact.auto_percent` | integer | `0` (off) | Compacts an idle agent once its context window is at least this full, in percent, with its tool's own compaction (see [Compacting an agent](/legato/using/agents/#compacting-an-agent)). It acts only on agents shown in Legato's panel, between turns, and tries again only after the context has grown. `0` never does; each tool still compacts itself near its own limit. |
| `agents.reviews` | bool | `true` | Tells agents to make a [review tour](/legato/using/reviews/) and a handoff packet at the end of their work. `false` leaves those instructions out and tells agents to skip both unless you ask for a review. The review pages and `legato review` commands still work. |
| `agents.guidance[].repo` | string | none | The repository an entry of guidance is for: `owner/name` on GitHub, `host/owner/name`, or a Git remote address. Legato matches it against the origin remote of the folder an agent works in, so it applies in every checkout and worktree. One entry per repository. See [Guidance for a repository](/legato/using/agents/#guidance-for-a-repository). |
| `agents.guidance[].text` | string | none | The guidance itself, added to the launch prompt of every agent that works in that repository. Must not be empty. |
| `agents.repository_resources[].repo` | string | none | A repository whose agents all get some [resources](/legato/agent-tools/resources/), written as for `agents.guidance[].repo`. Legato matches it against the task's repository, else the origin remote of the folder an agent works in, so it applies in every checkout, worktree and fresh clone. One entry per repository. Only in this file. See [Resources for a repository](/legato/agent-tools/resources/#resources-for-a-repository). |
| `agents.repository_resources[].resources` | list of strings | none | Names of resources in this file's `resources` block. Every agent working in the repository gets them as if they were ticked when it started: listed in its launch prompt, granted to Chimera, and mounted in its sandbox. A name that is not in `resources` stops Legato loading the file. |
| `agents.mcp.enabled` | bool | `true` | Gives every agent session Legato's own tools, such as cards, artifacts and task notes. Nothing is written to the agent tool's own settings. See [Legato's tools for agents](/legato/agent-tools/mcp-tools/). |
| `agents.mcp.resource_domains` | list of strings | `cdnjs.cloudflare.com`, `cdn.jsdelivr.net`, `unpkg.com`, `fonts.googleapis.com`, `fonts.gstatic.com` | The hosts that HTML an agent shows may load scripts, styles, fonts and images from. Write plain host names only. An empty list allows none. |
| `agents.sandbox.enabled` | bool | `false` | Starts every agent tool inside a sandbox, unless you start it with **Run without sandbox**. Swarm and workflow agents cannot opt out. Needs `bwrap` on Linux; on macOS it uses the system's `sandbox-exec`. See [The sandbox](/legato/security/sandbox/). |
| `agents.sandbox.backend` | string | `auto` | What builds the sandbox: `auto` (`bwrap` on Linux, `seatbelt` on macOS), `bwrap` or `seatbelt`. |
| `agents.sandbox.claude_token` | string | none | macOS only. The name of a secret holding a token from `claude setup-token`, such as `legato://claude-token` (store it with `legato secret add claude-token`). The macOS sandbox keeps the Keychain, where Claude Code keeps its login, from agents, so sandboxed Claude Code agents sign in with this token instead; without it they are refused. See [The sandbox on macOS](/legato/security/sandbox/#on-macos). |
| `agents.sandbox.default_mounts` | bool | `true` | Shows your toolchains inside the sandbox read-only, and your package and build caches read-write. |
| `agents.clone_hooks[].repo` | string | none | A repository whose job clones get a clone hook: `owner/name` on GitHub, or an address of it. Exact names only, no patterns; one entry per repository. See [Clone hooks](/legato/integrations/yggdrasil/#clone-hooks). |
| `agents.clone_hooks[].run` | string | none | The hook: a shell script that Legato runs with `sh -c` **on this machine, as you, outside the sandbox**, after it makes a job clone of the repository and before the agent starts. It writes files to the empty folder `$LEGATO_HOOK_OUT`, and Legato puts them into the clone. Legato does not expand `$VARS` in it. Must not be empty. |
| `agents.clone_hooks[].on_failure` | string | `warn` | `warn`: note the failure on the task and start the agent anyway. `refuse`: note it and do not start the agent. |
| `agents.sandbox.mounts[].path` | path | none | Another file or folder every sandbox sees. Absolute, or starting with `~/`. |
| `agents.sandbox.mounts[].access` | string | `read` | `read` or `write`. |
| `agents.sandbox.workloads[].repo` | string | none | File-only [Linux workload](/legato/security/sandbox/#linux-workloads) for this repository's recorded job clones. Use one entry per repository. |
| `agents.sandbox.workloads[].checkout` | path | none | Also authorize manual agents in this exact existing absolute directory. Legato resolves links at load. |
| `agents.sandbox.workloads[].flatpaks` | list of strings | none | Individual x86_64 deployments including runtimes and extensions, e.g. `user/app/org.example.Editor/x86_64/stable`. |
| `agents.sandbox.workloads[].amd_pci` | string | none | AMD PCI address in lower case, e.g. `0000:03:00.0`. Gives one render node and selected read-only attributes. |
| `agents.sandbox.workloads[].gate` | string | none | Name of the operator's local workload gate. Use 1–48 lowercase letters, digits, hyphens or underscores starting with a letter or digit. |
| `agents.sandbox.scratch_dir` | path | `<data_dir>/sandbox` | Where each sandbox's `/tmp`, home folder and throwaway layer are kept on disk until its agent ends. Absolute, or starting with `~/`, and not your home folder, a folder that holds it, or a folder that overlaps Legato's `repos`, `claude-mod` or `jobs` folders, such as the data folder itself. A folder the sandbox would otherwise show, such as a cache, is then not shown. See [Scratch space](/legato/security/sandbox/#scratch-space). |
| `agents.sandbox.docker.enabled` | bool | `false` | Gives every sandboxed agent a Docker socket of its own that passes its requests to your Docker daemon only when they keep within its sandbox: its own containers, networks and volumes, and bind mounts only of what its sandbox sees, read-only where it sees them read-only. Agents run without the sandbox are unchanged. See [Docker in the sandbox](/legato/security/sandbox/#docker-in-the-sandbox). |
| `agents.sandbox.docker.host` | string | your `DOCKER_HOST`, else your Docker context, else `unix:///var/run/docker.sock` | The daemon the socket passes requests to: `unix:///path` or `tcp://host:port` without TLS. A rootless Docker's or Podman's socket works too. |
| `agents.sandbox.docker.cap_add` | list of strings | none | Capabilities a container may add with `--cap-add`, such as `SYS_PTRACE`. Capabilities that reach the host, such as `SYS_ADMIN` and `ALL`, stop Legato loading the file. |
| `agents.sandbox.docker.publish` | string | `loopback` | Where published ports bind: `loopback` puts every published port on `127.0.0.1`, which agents reach since they share your network; `any` binds what the agent asks for. |
| `agents.sandbox.docker.host_network_repos` | list of strings | none | Repositories (`owner/name`, `host/owner/name` or a Git remote address) whose agents' containers may use the host's network, workflow agents included, as if each were started with the host network. Never the Reeve, swarm agents, blind or read-only agents. See [The host network for a repository's agents](/legato/security/sandbox/#the-host-network-for-a-repositorys-agents). |

```yaml
agents:
  tmux_options:
    mouse: "on"
    history-limit: "50000"
  sandbox:
    enabled: true
    mounts:
      - path: ~/notes
      - path: ~/scratch
        access: write
```

## Adapters

Settings for each agent tool, keyed by its name: `claude-code`, `codex`, `chimera`, `antigravity` or `pi`. See [Model settings](/legato/agent-tools/model-settings/) and the pages for [Claude Code](/legato/agent-tools/claude-code/), [Codex](/legato/agent-tools/codex/) and [Chimera](/legato/agent-tools/chimera/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `adapters.<tool>.launch_args` | list of strings | none | Flags added to the command that starts the tool. Legato quotes them for the shell. |
| `adapters.<tool>.tiers.<tier>.description` | string | none | What the tier is for. A swarm's conductor reads it to pick a tier for each sub-task. |
| `adapters.<tool>.tiers.<tier>.launch_args` | list of strings | none | Flags added after the tool's own `launch_args` for a sub-task of this tier, so a tier's `--model` wins. |
| `adapters.<tool>.modes` | map of strings | none | Chimera only. Maps a swarm role (`conductor`, `worker`, or a role of your own) to a Chimera mode, passed as `--mode`. A role with no entry of its own takes the `worker` entry. Legato ships no modes. |
| `adapters.<tool>.native_bridge` | bool | `true` | Claude Code, Codex and Chimera. Connects each session to Legato beyond its terminal, so Legato can message it, interrupt it and answer its permission requests directly, and the web UI can show its conversation. `false` keeps Claude Code and Codex in tmux; Chimera uses legacy hooks and endpoint discovery instead of its mod. |
| `adapters.<tool>.command` | string | the tool on `PATH`, else `~/.local/bin/<tool>` | Antigravity and Pi only. The `agy` or `pi` executable to start, when it is elsewhere. See [Antigravity](/legato/agent-tools/antigravity/#set-up) and [Pi](/legato/agent-tools/pi/#set-up). |
| `adapters.<tool>.models` | list of strings | none | Model IDs offered ahead of launch for `<tool>` (and in the web UI's in-session selector for Claude Code). For Claude Code's in-session selector, write full IDs such as `claude-sonnet-5-5`, not aliases. |

Tier names are yours to choose. A swarm plan that names a tier its tool does not have is refused.

```yaml
adapters:
  claude-code:
    launch_args: ["--permission-mode", "acceptEdits"]
    models: [claude-sonnet-5-5, claude-opus-5-5]
    tiers:
      small:
        description: Quick, well-defined edits
        launch_args: ["--model", "haiku"]
      large:
        description: Design work and hard bugs
        launch_args: ["--model", "opus"]
  chimera:
    modes:
      conductor: my-orchestrator
      worker: my-worker
```

## Swarms

How a swarm's conductor and workers start, and how large a plan may be. See [Swarms](/legato/using/swarms/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `swarm.enabled` | bool | `false` | Turns swarms on: the `legato swarm` commands, the swarm endpoints, the swarm controls in the terminal UI and the **Start swarm** buttons in the web UI. Off by default. Restart Legato after changing it. |
| `swarm.conductor.agent` | string | `swarm.worker.agent`, then `claude-code` | The tool a new conductor runs: `claude-code`, `codex`, `chimera`, `antigravity` or `pi`. |
| `swarm.conductor.account` | string | none | Local Claude account for a new conductor. Promotion keeps the running account. |
| `swarm.conductor.model` | string | none | A model for new conductors, added to the tool's launch flags. |
| `swarm.worker.agent` | string | `claude-code` | The tool a worker runs when its sub-task names none. While `agents.default_tool` is unset, it is also Legato's default agent tool. |
| `swarm.worker.account` | string | none | Local Claude account for workers using the configured worker tool; a different plan tool does not inherit it. |
| `swarm.worker.model` | string | none | A model for workers that run `swarm.worker.agent` and name no tier. |
| `swarm.max_concurrent_agents` | integer | `4` | How many workers of one swarm may run at once. Further sub-tasks wait. |
| `swarm.max_subtasks_per_plan` | integer | `10` | The most sub-tasks a plan may have, in total and in any one step. |
| `swarm.max_steps_per_plan` | integer | `10` | The most steps a plan may have. |
| `swarm.strict_scope` | bool | `false` | Refuses to dispatch a sub-task whose files overlap another's. When `false`, the conductor gets a warning instead. |
| `swarm.brief_kickoff_delay_ms` | integer | `250` | How long Legato waits after starting a tool before it types "read your brief". Raise it if your tool starts slowly. |
| `swarm.prompts` | map of maps | none | Your own system prompt for a role and tool, in place of Legato's. The outer key is the role, the inner key the tool, and the value is the prompt's text. |

```yaml
swarm:
  worker:
    agent: claude-code
  conductor:
    agent: claude-code
    model: claude-opus-5-5
  prompts:
    backend:
      claude-code: |
        You are a backend worker. ...
```

The older settings `swarm.default_agent`, `swarm.conductor_agent` and `swarm.conductor_tier` are gone. Legato stops at start when it finds them and names the setting to use instead.

## Macros

Saved messages for agents. Manage them on the web UI's **Macros** page, where the fields have plainer names (in brackets below). Four ship built in (Plan, Implement, Review, Address feedback); an entry with a built-in's name replaces it. A change applies at once, with no restart. See [Agents](/legato/using/agents/#macros).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `macros[].name` | string | none | The macro's name (**Name**). Required. |
| `macros[].message` | string | none | The text sent to the agent, exactly as written (**Message**). Required: this or `keys`. |
| `macros[].keys` | string | none | The older name of `message`, still read. Give one of the two. |
| `macros[].applies_to` | `task`, `pr` | both | Which menus list it (**Offer it on**): a task's, or a pull request's. |
| `macros[].agent` | string | the default agent tool | The agent tool to start when the task has no agent running (**Agent to start**), such as `codex`. |
| `macros[].account` | string | none | Local Claude account for a fresh macro start; with no agent, selects Claude Code. Resumed conversations keep their original account. |
| `macros[].tier` | string | none | One of that tool's `adapters.<tool>.tiers` to start with (**Model tier**). |
| `macros[].favorite` | bool | `false` | Stars the macro (the star on the Macros page). Every macro picker lists the starred macros first and keeps the rest behind **Show all**. While no macro is starred, every macro is listed. To star a built-in and keep its text, give only its name and `favorite: true`. |

```yaml
macros:
  - name: run tests
    message: Run the tests and fix what fails.
    favorite: true
  - name: Plan        # the built-in Plan, starred, its text unchanged
    favorite: true
```

## Groups

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `groups.defaults` | list of strings | none | Group names always offered when you set an agent's group (`g` in the TUI's agents view), beside the groups agents already have. The web UI's agent list shows these groups first, even when empty. |

## Voice

Dictate to an agent: press `v` in the TUI's agents view to start recording and again to stop. Legato sends the audio to a wyoming-faster-whisper server and gives the text to the selected agent. Recording uses `arecord`, so it works on Linux only.

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `voice.enabled` | bool | `false` | Turns dictation on. It stays off without `voice.whisper_url`, unless `voice.backend` is `local`. |
| `voice.backend` | `wyoming`, `local` | `wyoming` | What turns speech into text. `wyoming` sends it to the server at `voice.whisper_url`. `local` runs Cohere Transcribe 2 on this machine, after you set it up. See [Local transcription](/legato/using/reeve/#local-transcription). |
| `voice.whisper_url` | string | none | The Wyoming address of the whisper server, such as `tcp://192.168.1.220:10300`. A bare `host:port` works too. It can be the Whisper that Home Assistant Assist already uses; Legato's requests and Assist's then wait for each other. |
| `voice.language` | string | `en` | The language you speak, as a code such as `en` or `de`, or `auto` to detect it. Cohere Transcribe 2 knows 14 languages. |
| `voice.local.model` | `transcribe-2`, `transcribe-2-nano` | by accelerator | The local model. `transcribe-2` (2B) needs a GPU for dictation; `transcribe-2-nano` (450M) runs about 5 times faster than real time on a CPU. Unset, the 2B model on a GPU and Nano on a CPU. |
| `voice.local.quant` | `q4_k`, `q5_k`, `q6_k`, `q8_0`, `f16` | `q8_0` | The local model's quantisation. Smaller files are faster and a little less accurate. |
| `voice.local.accelerator` | `auto`, `cpu`, `vulkan`, `cuda`, `hip`, `metal` | `auto` | What the local model runs on. `auto` takes CUDA with an NVIDIA driver, Vulkan with another GPU, Metal on Apple silicon, else the CPU. |
| `voice.autosend` | bool | `false` | Sends the text as a message. When `false`, Legato types the text into the agent's terminal without pressing Enter, so you can finish it there. |
| `voice.mic_device` | string | `default` | The ALSA device to record from, such as `hw:1,0`. |

## Web server

The web UI and its API. The TUI starts it beside itself when `web.enabled` is on; `legato serve` runs it without a TUI. See [The web server](/legato/running/web-server/) and [Web authentication](/legato/security/web-auth/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `web.enabled` | bool | `false` | *File-only.* Starts the web server with the TUI. If the port is in use, the TUI starts without it. |
| `web.port` | string | `"3080"` | *File-only.* The port of the web server, for the TUI's (`web.enabled`) and for `legato serve`. `legato serve --port` overrides it for one run. |
| `designs.content_addr` | string | the web port + 1 | *File-only.* Where the design content origin listens, as `host:port` or `:port`: the second listener that serves the files of [designs](/legato/using/designs/), so a design's code never shares an origin with Legato. It uses the web server's TLS. Open this port as you open the web port. |
| `web.tls.enabled` | bool | `false` | *File-only.* Serves HTTPS with a certificate Legato makes and signs itself, kept in `<data_dir>/certs/`. |
| `web.tls.cert` | path | none | *File-only.* A certificate file of your own. With `web.tls.key`, it turns HTTPS on. |
| `web.tls.key` | path | none | *File-only.* The private key of `web.tls.cert`. |
| `web.tls.hostname` | string | none | *File-only.* Another host name for the certificate Legato makes, such as `mybox.local`. It already covers `localhost` and this machine's addresses. |
| `web.tint` | string | none | A colour that tells this Legato from others in the web UI: `red`, `orange`, `yellow`, `green`, `teal`, `blue`, `purple` or `pink`. Usually set in Settings › Appearance › Tint. |
| `web.rail.actions`, `web.rail.questions` | bool | `true` | Whether the Attention rail shows what agents [ask of you](/legato/using/attention/#operator-items): actions only you can do, and questions. Usually set in Settings › Attention rail. Mission Control and the list of every item have them all the same. |
| `web.rail.approvals`, `web.rail.agents`, `web.rail.workflows`, `web.rail.plans`, `web.rail.legato` | bool | `true` | Whether the rail shows approvals (and paired instances' change sets), what agents ask at their own prompt, workflow gates and manual steps, briefs, reviews that stopped, stalls, triggers and work tied to no card, plans to decide, and Legato's own alerts (security incidents, a restart rolled back, workers that cannot be reached or refuse this Legato). |
| `web.rail.review`, `web.rail.merge` | bool | `true` | Whether the rail shows cards a worker is done with, and pull requests to merge or to review with Argus's cases that need you. |
| `web.rail.snooze` | duration | `30m` | On a phone, how long the Attention sheet stays closed after you close it, before it opens by itself again. A new approval, question, plan, gate or review that stopped opens it sooner. It must be longer than `0s`. Usually set in Settings › Attention rail › On a phone. |
| `work.stall_multiplier` | number from 0.1 to 100, as text | `1` | Multiplies every time after which work that makes no progress counts as stalled: `2` waits twice as long, `0.5` half as long. Applies at once. The times it multiplies: a working agent with no tool call for 20 minutes (45 while one call runs, and for Chimera), a workflow step's idle agent for 2, a review's author who was told and isn't at work for 10, a free reviewer slot for 5, a check that runs twice as long as usual and at least 20, failing checks with no push for 30, and a review pass past `review_passes.pass_timeout`. |
| `web.discovery` | bool | `true` | Announces the server on the local network (mDNS), so the Legato phone app finds it. See [Devices](/legato/running/devices/). |
| `web.public_url` | URL | the first local address Legato announces | *File-only.* The address a phone uses to reach this server, put in the links of approval notifications. It must be an `http` or `https` address. |

## Reeve

The Reeve's defaults, read when a session starts. Usually set in Settings › Reeve. See [The Reeve](/legato/using/reeve/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `reeve.name` | string | empty: "the Reeve" | What Legato calls the Reeve on this instance, in the web UI, the desktop app, the TUI, notifications and the Reeve's own prompt. One line of plain text, at most 40 characters. See [Give it a name](/legato/using/reeve/#give-it-a-name). |
| `reeve.agent` | string | the usage profile's tool | The agent tool a new session runs: `claude-code`, `codex`, `chimera`, `antigravity` or `pi`. Empty follows the usage profile for new work. |
| `reeve.account` | string | the usage profile's | Local Claude account for new sessions. Empty takes the usage profile's account when the session runs the profile's tool. Resumed sessions keep the original account. |
| `reeve.model` | string | the usage profile's tier, else the tool's default | The model or tier a session runs. |
| `reeve.idle_timeout` | duration | `2h` | How long a session may be idle before its agent is stopped. The next message to it resumes it. |
| `reeve.levels.change` | string | `approve` | What a change the Reeve proposes needs: `auto` (it runs at once, with no approval asked), `approve` (a tap), `signed` (an enrolled device) or `verified` (signed, with a fingerprint or a PIN). Making it stricter needs nothing; anything else needs a signed approval. See [What a change needs](/legato/using/reeve/#what-a-change-needs). |
| `reeve.levels.risky` | string | `default` | The same for a risky change (restarts, stopping agents, settings that choose what runs on this machine). `default` is `signed` once a device is enrolled, else `approve`. `auto` runs risky changes with no approval asked; set it in Settings, where it carries a warning. In `config.yaml`, `auto` here is read as `default`, which is what it meant before `auto` was a level. |
| `reeve.rules[].pattern` | string | none | A call a rule matches: `METHOD /path`, a `legato` subcommand, or a host operation (`host_shell:<command>`, `edit_file:<path>`, `manage_service:<action> <unit>`; `~` is your home folder), `*` for any run of characters. |
| `reeve.rules[].level` | string | none | The level the rule gives the calls it matches, higher or lower than their class's: `auto`, `approve`, `signed` or `verified`. A rule never lowers a call below its floor (see [What a change needs](/legato/using/reeve/#what-a-change-needs)), and never makes a shell command with `;`, `|`, `&`, `$(`, a backquote or a redirect `auto`. |
| `reeve.host_operations` | bool | `true` | Offers the Reeve a shell, file edits and systemd services on this machine, each as a change you approve. Turning it on needs a signed approval. |
| `reeve.host_operations_auto` | bool | `false` | Runs the Reeve's host operations that are not as root at once, with no approval asked: **the Reeve can then run any command as your user on this machine.** Each is still audited. A command as root still needs a verified approval. Turning it on needs a signed approval; turning it off never does. See [Commands on the machine](/legato/using/reeve/#commands-on-the-machine). |
| `reeve.host_timeout` | duration | `10m` | How long one host command may run. |
| `reeve.host_output_cap` | int | `65536` | The most bytes of a host command's output the Reeve is given. Output longer than this, or than 40 lines, is cut to its first and last 20 lines; the whole of it is kept in a file the Reeve can read. |
| `reeve.peer` | string | `start` | What a message from another instance's Reeve does when no session runs here: `start` a session, `ask` you first in Attention, or `refuse` it. Changed only with a signed approval. |
| `reeve.launch_args` | list of strings | none | Arguments added to the agent tool's launch command. |
| `reeve.voice.enabled` | bool | `false` | Lets the Reeve speak out loud on this machine's speakers with its `speak` tool. Sessions started after you turn it on get the tool; turning it off mutes the Reeve at once. See [The Reeve's voice](/legato/using/reeve/#the-reeves-voice). |
| `reeve.voice.command` | string | none | Makes a line's audio. Legato runs it as `<command> "<text>" <out-file>`, and it writes an audio file to `<out-file>`. |
| `reeve.voice.credential` | string | none | A credential Legato gives the command in an environment variable, as `elevenlabs`. Leave it empty for a local voice. |
| `reeve.voice.credential_env` | string | `<NAME>_API_KEY` | The variable the command finds the credential in. When empty, the credential's name in capitals with `_API_KEY`, as `ELEVENLABS_API_KEY`. |
| `reeve.voice.player` | string | `pw-play`, else `ffplay` | Plays a line's audio file, named after the command and its arguments. |
| `reeve.voice.pause` | duration | `1s` | When you talk to the Reeve, how long you stay quiet before what you said is sent, from `0.3s` to `2s`. See [Talking to the Reeve](/legato/using/reeve/#talking-to-the-reeve). |
| `reeve.voice.follow_up` | duration | `6s` | How long the voice listens for your reply after the Reeve has spoken. `0s` for a single turn. |
| `reeve.voice.quiet_hours` | string | none | Hours when no line plays on this machine's speakers, as `22:00-07:00` in its local time; the Reeve replies in writing instead. A reply to something you said to it still plays on your device. |
| `reeve.voice.partials` | bool | `true` | Shows the words so far while you speak, by transcribing about once a second. Turn it off when Whisper runs on a CPU or is shared with Home Assistant. |
| `reeve.watch.settle` | duration | `30s` | How long an agent must stay idle before a Reeve that asked to hear of it is told, so brief pauses do not wake it. See [Watching agents](/legato/using/reeve/#watching-agents). |
| `reeve.watch.started` | bool | `true` | Watches every agent the Reeve starts or messages. |
| `reeve.watch.wake` | bool | `false` | When a watched agent needs the Reeve and no session is running, starts or resumes one to tell it. Off, the news waits for the next session. On costs tokens while you are away. |

## Updates

How this Legato takes new releases. Usually set in Settings › System › Updates. See [Updates](/legato/running/updates/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `updates.mode` | string | `ask` | `auto` installs a new release once no agent is in the middle of a turn, and restarts; `ask` offers it; `off` never looks. |
| `updates.claude.channel` | string | `stable` | The release channel Legato's own Claude Code follows: `stable`, or `latest` for every release as soon as it is out. See [Claude Code](/legato/running/updates/#claude-code). |
| `updates.claude.command` | string | none | Starts agents with your own `claude` instead of Legato's copy: a full path, or a command on Legato's `PATH` such as `claude`. Legato then never updates or rolls it back, and shows it as unmanaged. Applies at restart. |

## Subscription usage

Read your Claude, Codex and OpenCode Go subscriptions' usage limits and select defaults for new work. Set these in Settings › Usage. See [Subscription usage](/legato/using/usage/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `usage.claude.enabled` | bool | `true` | Reads your Claude subscription's 5-hour and weekly limits with Claude Code's login, on the machine Legato runs on. Off, Legato never asks. |
| `usage.codex.enabled` | bool | `true` | Reads your ChatGPT account's Codex limits through the `codex` command, else from Codex's session logs. Off, Legato never asks. |
| `usage.antigravity.enabled` | bool | `false` | Reads the 5-hour and weekly quota of the Google account agy is signed in with, by running `agy usage --json` on the machine Legato runs on. agy's answer suggests it runs a model turn to answer, so each poll may use a little quota. A changed value applies at restart. See [Antigravity](/legato/agent-tools/antigravity/). |
| `usage.opencode.enabled` | bool | `false` | Reads your OpenCode Go subscription's 5-hour, weekly and monthly limits with the API key named by `usage.opencode.api_key`. On, it asks OpenCode from the machine Legato runs on; a changed value applies at restart. |
| `usage.opencode.api_key` | secret name | none | The name of a secret holding your OpenCode Go API key, such as `legato://opencode-go`; store it with `legato secret add`. Replacing the key's value in the secret store applies when Legato restarts, not before. |
| `usage.poll_interval` | duration | `5m` | How often each subscription's usage is read. At least `2m`. |
| `usage.retention.event_days` | number | `90` | How many days each model request of your agents is kept (token usage). After that, only each day's sums are. |
| `usage.retention.rollup_days` | number | `365` | How many days those daily sums are kept, never fewer than `usage.retention.event_days`. |
| `usage.prices` | list | the Claude API's list prices | What models' tokens cost, for the API-equivalent cost of token usage: see the price fields below. An entry adds a model, or replaces the default for it. `config.yaml` only. |
| `usage.fallback_profile` | string | none | A usage profile to use when no rule matches. Empty keeps your usual defaults. Applies without a restart. |

Prices are in US dollars per million tokens. Legato knows the list prices of the current Claude models; a model with no price counts its tokens and has no cost. See [Time and usage](/legato/using/token-usage/).

| Price field | What it does |
| --- | --- |
| `usage.prices[].model` | The model's ID, such as `gpt-5`. A provider before it (`manticore/gpt-5`) and a date after it are ignored. |
| `usage.prices[].input` | Input that was neither read from the prompt cache nor written to it. |
| `usage.prices[].output` | Output. |
| `usage.prices[].cache_read` | Input read from the prompt cache. Left out, 0.1 of `input`. |
| `usage.prices[].cache_write` | Input written to the five-minute cache. Left out, 1.25 times `input`. |
| `usage.prices[].cache_write_1h` | Input written to the hour-long cache. Left out, twice `input`. |
| `usage.prices[].long_over` | For a model priced by prompt length: the prompt length in tokens past which a request costs more. |
| `usage.prices[].long_factor` | How many times as much such a request costs. |

`usage.profiles`, `usage.rules` and `usage.repositories` are named entry lists. File entries are pinned; entries saved in Settings apply without a restart. Names must be nonempty and unique within each list, ignoring case.

| Profile field | What it does |
| --- | --- |
| `usage.profiles[].name` | The profile's name. |
| `usage.profiles[].agent` | The agent for new work: `claude-code`, `codex`, `chimera`, `antigravity` or `pi`. |
| `usage.profiles[].tier` | Optional tier from `adapters.<agent>.tiers`. Raw `model` fields are not allowed. |
| `usage.profiles[].reviewer.agent` | Optional reviewer override: `claude-code`, `codex`, `chimera`, `antigravity` or `pi`. Required when a reviewer override is present. |
| `usage.profiles[].reviewer.tier` | Optional tier configured for the reviewer agent. Raw `model` fields are not allowed. |

| Rule field | What it does |
| --- | --- |
| `usage.rules[].name` | The rule's name. |
| `usage.rules[].order` | Required integer, including zero. Lower values run first; names break ties. List position does not set priority. |
| `usage.rules[].meter` | One of `claude.five_hour`, `claude.weekly`, `claude.weekly_opus`, `claude.weekly_sonnet`, `codex.five_hour`, `codex.weekly`, `opencode.five_hour`, `opencode.weekly` or `opencode.monthly`. |
| `usage.rules[].at_least` | Usage percentage from 1 to 100, inclusive. Fractions are allowed. |
| `usage.rules[].profile` | A configured usage profile, matched by name ignoring case. |
| `usage.rules[].when_default` | Optional list of usage profiles. The rule applies only to new work whose default (its repository default, else the fallback) is one of them. Empty applies to all new work. |

| Repository default field | What it does |
| --- | --- |
| `usage.repositories[].repository` | `owner/name` or `owner/*` on GitHub, ignoring case; a leading `github.com/` is dropped. Each may be listed once. An exact name wins over its owner's `owner/*`. |
| `usage.repositories[].profile` | The usage profile new work in that repository starts from, in place of `usage.fallback_profile`. Rules whose `when_default` allows it, and a pin, can still switch away; an explicit agent or account on a launch always wins. |

The fallback must also name a configured profile, ignoring case. A profile changes defaults for new work, not agents already running. For example, with the `careful` tier configured for Chimera:

```yaml
usage:
  profiles:
    - name: Claude
      agent: claude-code
    - name: Economy
      agent: chimera
      tier: careful
      reviewer:
        agent: codex
  rules:
    - name: Claude almost full
      order: 10
      meter: claude.weekly
      at_least: 90
      profile: Economy
  fallback_profile: Claude
```

## GitHub

How Legato reads pull requests for your tasks. Legato only reads from GitHub here; it never writes. See [GitHub](/legato/integrations/github/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `github.auth` | string | `auto` | Where the token comes from: `auto` (`github.token` if set, else `gh auth token`), `gh` (only `gh auth token`) or `token` (only `github.token`). |
| `github.token` | string | none | A GitHub token. Use `${VAR}` to keep it out of the file. |
| `github.app_logins` | list of strings | none | The bot logins of your Legato's own GitHub Apps, such as `my-legato-reviewer[bot]`. Their reviews never start a workflow, and review passes never take their comments for feedback; Legato also learns them as its Apps post. A pull request is reviewed as an agent's only when one of these opened it. A name without the `[bot]` suffix is given it. |
| `github.poll_interval_seconds` | integer | `600` | How often Legato looks for a pull request on a task's branch that has none yet. |
| `github.resolved_poll_interval_seconds` | integer | `600` | How often Legato refreshes pull requests it already knows. |

Press `r` on the TUI's board to sync at once.

## Notifications

Push notifications through ntfy, and desktop notifications. See [Notifications](/legato/integrations/notifications/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `notifications.ntfy.url` | URL | `https://ntfy.sh` | The ntfy server. |
| `notifications.ntfy.topic` | string | none | The topic to publish to. Without it, Legato sends no push notifications. Pick a name nobody could guess. |
| `notifications.ntfy.token` | string | none | An access token for a protected topic. |
| `notifications.approvals` | bool | `true` | Sends a notification for each new approval request. Tapping it opens the request in the Legato app. |
| `notifications.usage` | bool | `true` | Sends a notification when the active usage profile changes. Applies without a restart. |
| `notifications.handoff` | bool | `true` | On a main instance, sends a notification when an away task fails or is lost on its worker, when an away task's review stopped, and when a worker no longer accepts this main or has been unreachable for 15 minutes. See [Hand off tasks](/legato/using/handoff/#attention-and-notifications). |
| `notifications.os.enabled` | bool | `false` | Shows desktop notifications too, through `notify-send` on Linux and `osascript` on macOS. |

With a topic set, Legato notifies you when an agent finishes, when it needs you, and when every worker of a swarm is idle. Turn notifications on or off for one agent with `n` in the TUI or the bell in the web UI; with them on, you also hear of that card's decisions and alerts. See [Notifications](/legato/integrations/notifications/).

## Repositories

The repositories Legato offers when you start an agent or a workflow. You can add more in the web UI (Settings › Repositories); those are kept in the database. See [Agents](/legato/using/agents/) and [An agent server](/legato/running/agent-server/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `repositories[].name` | string | none | The name shown in lists. |
| `repositories[].repo` | string | none | The GitHub repository, as `owner/name`. |
| `repositories[].primary_dir` | path | none | Your own checkout of it. With it, the repository is offered as a folder to start agents in. Without it, each job gets a fresh clone from the repository cache. |
| `repositories[].base_branch` | string | none | The branch work starts from, such as `main`. |
| `repositories[].jira_projects` | list of strings | none | Jira project keys whose tasks belong to this repository. Legato uses this to find a task's pull requests. |
| `repositories[].workspaces` | list of strings | none | Workspaces whose tasks belong to this repository, used the same way. The first one is also where tasks that [Argus](/legato/integrations/argus/) sends land. |

A task gets a repository from these lists only when exactly one repository matches it.

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `workflows.repositories[].name` | string | none | Older place for `repositories[].name`. |
| `workflows.repositories[].repo` | string | none | Older place for `repositories[].repo`. |
| `workflows.repositories[].primary_dir` | path | none | Older place for `repositories[].primary_dir`. |
| `workflows.repositories[].base_branch` | string | none | Older place for `repositories[].base_branch`. |
| `workflows.repositories[].jira_projects` | list of strings | none | Older place for `repositories[].jira_projects`. |
| `workflows.repositories[].workspaces` | list of strings | none | Older place for `repositories[].workspaces`. |

Legato reads `workflows.repositories` only when there is no top-level `repositories` list. Move it there.

## Pull requests

Whether agents open pull requests as drafts or ready for review, by repository. You can add rules in the web UI (Settings › Repositories › Pull requests); those are kept in the database, and a change applies to the next agent and the next pull request, with no restart.

```yaml
pull_requests:
  rules:
    - match: acme/*          # every repository of acme
      mode: draft
    - match: acme/web-app    # an exact name beats a pattern
      mode: ready
    - match: acme/infra
      mode: draft
      ready_after_review: true  # handed-off drafts marked ready once approved
```

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `pull_requests.rules[].match` | string | none | A GitHub repository, `owner/name`, or a pattern with `*`: `owner/*`, `*/name`, or `*` for every repository. A leading `github.com/` is dropped. Case is ignored. When several rules match, an exact name wins, then the pattern with more of the name written out. One rule per match. |
| `pull_requests.rules[].mode` | `draft`, `ready` or `agent` | none | `draft`: agents are told to open drafts, and Legato's credential broker refuses a pull request that is not a draft. `ready`: agents are told to open pull requests ready for review, and a [handoff](/legato/using/handoff/) may open them from its own branches without asking. `agent`: the agent chooses, and a handoff may open either. |
| `pull_requests.rules[].ready_after_review` | bool | `false` | On a `draft` rule only (on any other rule it is an error). Once [review passes](/legato/using/review-passes/#drafts-marked-ready-after-review) approve a handed-off task's stack in a matching repository, the worker marks each of its draft pull requests ready for review, bottom first, as your GitHub App. A pull request GitHub will not mark ready pauses the task's review run. Legato never merges and never turns on auto-merge. In Settings, **Mark ready once reviewed**. |

A repository no rule matches keeps the behaviour from before there were rules: a handoff opens drafts, and other agents choose. A handoff follows the rules of the worker it runs on. See [Pull requests that are not drafts](/legato/security/credential-broker/#pull-requests-drafts-or-ready).

## Repository cache

Legato's own copy of each GitHub repository, which fresh clones for jobs are made from. Cloning needs a `github` credential that lists the repository. See [An agent server](/legato/running/agent-server/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `repository_cache.enabled` | bool | `false` | Offers **Clone** beside **Folder** in the web UI's spawn dialogs: a fresh clone of a repository, on a branch of its own. Jobs and the API can clone without it. |
| `repository_cache.max_age` | duration | `5m` | How long Legato trusts its copy before a job fetches it again. `0s` fetches for every job. |
| `repository_cache.keep_idle` | duration or days | `7d` | How long a clone that no agent works in is kept, so the next agent can carry on in it. Write a duration (`36h`) or days (`7d`). `0` keeps clones until you remove them. A clone with commits the cache does not have is kept 7 days more. An undismissed interrupted agent protects its own clone and contents from automatic cleanup, even past those deadlines. Dismissal releases its hold without resetting retention; a shared clone stays protected by its other holders. A clone an open review loop uses is kept too, however long the loop waits, until the loop ends. Explicit removal is unchanged. |

## Worktrees

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `worktrees.yggdrasil.enabled` | bool | `false` | Lets Legato make and remove a Git worktree for a task with the `yg` command. It also enables the workflow steps that prepare a pull request's worktree and remove a worktree. See [Yggdrasil](/legato/integrations/yggdrasil/). |

## Resources

Named sets of files and folders you can give an agent when it starts or while it runs, such as a notes vault. You can also save resources in Legato; the ones here are changed only here. See [Resources](/legato/agent-tools/resources/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `resources[].name` | string | none | The resource's name. Names must differ, ignoring case. |
| `resources[].paths[].path` | path | none | A file or folder. Absolute, or starting with `~/`. Each resource needs at least one. |
| `resources[].paths[].access` | string | `read` | `read` or `write`. |

```yaml
resources:
  - name: notes
    paths:
      - path: ~/Documents/notes
        access: write
      - path: ~/Documents/specs
```

## Credentials

Credentials that Legato holds for agents, so that no agent needs a secret in its prompt or environment. An agent asks for a use, your rules decide, and Legato records each request and use. See [The credential broker](/legato/security/credential-broker/) and [Setting up credentials](/legato/security/credentials-setup/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `credentials[].name` | string | none | The credential's name: letters, digits, `.`, `_` and `-`, up to 64 characters. Names must differ, ignoring case. |
| `credentials[].secret` | string | none | Where the secret is, as `<store>://<path>`. The stores are `legato` (Legato's own), `op` (1Password), `systemd-creds`, `keychain` (macOS), `env` and `file`. |
| `credentials[].profile` | string | `secret` | What kind of credential it is: `secret`, `api-key`, `elevenlabs`, `ssh`, `github`, `azure`, `jira` or `confluence`. A profile of your own in `<config folder>/profiles/` works too. |
| `credentials[].type` | string | the profile's | The secret's type, when the profile takes several: `value`, `userpass`, `keypair`, `oauth-client` or `oauth-refresh`. |
| `credentials[].settings.upstream` | URL | none | `api-key`: the `https` address of the API. Required. `jira`: your Jira Cloud site, such as `https://example.atlassian.net`; defaults to `jira.base_url`. |
| `credentials[].settings.key.header` | string | none | `api-key`: the header that carries the key. Give this or `credentials[].settings.key.query`. |
| `credentials[].settings.key.format` | string | `{secret}` | How the header's value is written, such as `Bearer {secret}`. It must contain `{secret}`. |
| `credentials[].settings.key.query` | string | none | `api-key`: the query parameter that carries the key, for an API that takes it there. |
| `credentials[].settings.key.scheme` | string | none | `basic` sends the key in `credentials[].settings.key.header` as the password of HTTP Basic, with `credentials[].settings.username`. Takes no `format`. |
| `credentials[].settings.username` | string | none | Who a `basic` key signs in as. `jira`: the Atlassian account's email; defaults to `jira.email`. |
| `credentials[].settings.client_id` | string | none | `github`: your GitHub App's client ID. `azure`: the app (client) ID that `az` signs in as, a GUID. Required for both. |
| `credentials[].settings.repositories` | list of strings | none | `github`: the repositories agents may use, as `owner/name`, or `owner/*` for all of an owner's. Required. |
| `credentials[].settings.tenant_id` | string | none | `azure`: the Microsoft Entra tenant (directory) ID, or its domain, that `az` signs in to. Required. See [Azure](/legato/security/credential-broker/#azure). |

### Rules

`policy` replaces the profile's own rules. Leave it out to use them. For each use, the most specific matching rule decides. A rule scores one point for naming operations and one for each literal character of its resource pattern; on a tie, the earlier rule wins. A use no rule matches is refused.

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `credentials[].policy[].operation` | string or list | any operation | The operations the rule covers, such as `read`, `ssh.login` or `git.push`. |
| `credentials[].policy[].resource` | string | any resource | A pattern of the resources the rule covers. `*` matches within a `/`-separated part and `**` across them. |
| `credentials[].policy[].approve` | string | none (required) | How you are asked: `auto` (never), `session` (once for the agent's session), `window` (once for `window`), `request` (each use) or `deny` (refused). |
| `credentials[].policy[].window` | duration | none | How long a `window` grant lasts, such as `30m`. Required with `approve: window`. |
| `credentials[].policy[].limit` | map | none | A count per period for a meter (`requests`, `characters` or `bytes`), such as `requests: 200/day`. The period is `minute`, `hour`, `day` or `week`. Past the limit, the next rule decides. |
| `credentials[].policy[].signed` | bool | `true` for `request` rules once you enroll a device | Allows a use only by a decision signed on an enrolled device. See [Devices](/legato/running/devices/). |

```yaml
credentials:
  - name: elevenlabs
    secret: legato://elevenlabs-key
    profile: elevenlabs
    policy:
      - { operation: tts.speak, approve: auto, limit: { characters: 20000/day } }
      - { operation: tts.speak, approve: window, window: 30m }
  - name: openai
    secret: op://Legato/OpenAI/credential
    profile: api-key
    settings:
      upstream: https://api.openai.com/v1
      key: { header: Authorization, format: "Bearer {secret}" }
  - name: github
    secret: legato://github-app
    profile: github
    settings:
      client_id: Iv23liAbCdEf
      repositories: [cpave3/*]
```

## Credential sources

1Password vaults whose items are credentials: each SSH Key item a credential of the `ssh` profile, and each API Credential, Password and Login item one of the `secret` profile. A credential of the same name in `credentials` wins. See [Setting up credentials](/legato/security/credentials-setup/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `credential_sources[].vault` | string | none | The vault, as `op://<vault>`. List each vault once. |
| `credential_sources[].profile` | string | both | `ssh` or `secret` takes only those items. Leave it out for both. |
| `credential_sources[].policy[].operation` | string or list | any operation | As `credentials[].policy[].operation`. |
| `credential_sources[].policy[].resource` | string | any resource | As `credentials[].policy[].resource`. |
| `credential_sources[].policy[].approve` | string | none (required) | As `credentials[].policy[].approve`. |
| `credential_sources[].policy[].window` | duration | none | As `credentials[].policy[].window`. |
| `credential_sources[].policy[].limit` | map | none | As `credentials[].policy[].limit`. |
| `credential_sources[].policy[].signed` | bool | as for credentials | As `credentials[].policy[].signed`. |

One policy covers every item of the vault. Each item takes the rules that name an operation of its own profile, or no operation; when none fit, it takes its profile's own rules.

```yaml
credential_sources:
  - vault: op://Legato
    policy:
      - { operation: ssh.login, approve: window, window: 1h }
```

## Secrets

Where Legato keeps the key of its own secret store, and how it reads 1Password.

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `secrets.master_key` | string | `auto` | *File-only.* Where the key of Legato's own store lives: `auto`, `systemd-creds`, `secret-service`, `keychain`, `passphrase` or `file`. `auto` takes the first of them that works. |
| `secrets.onepassword.token_file` | path | none | *File-only.* A file (mode `0600`) that holds a 1Password service account token, for `op://` secrets. Absolute, or starting with `~/`. Prefer this to `secrets.onepassword.token`. |
| `secrets.onepassword.token` | string | none | *File-only.* The service account token itself. Set this or the file, not both. |
| `secrets.onepassword.backend` | string | `sdk` | *File-only.* How Legato reads 1Password: `sdk` (built in, no `op` command needed) or `op` (the `op` command). |

## Credential channels

How agents reach credentials without holding them. See [The credential broker](/legato/security/credential-broker/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `credential_channels.http_proxy.listen` | string | `127.0.0.1:0` | The loopback address and port of Legato's proxy for API keys. Port `0` picks a free one, and Legato keeps the same port across restarts, so running agents keep reaching it. Any address that is not loopback stops Legato at start. |
| `credential_channels.ssh_agent.known_hosts` | path | `~/.ssh/known_hosts` | The file that names SSH hosts by their keys, so rules can name hosts. |
| `credential_channels.gh.isolate_login` | bool | `true` | With a `github` credential, keeps each agent's `gh` from your own GitHub login: it gets Legato's tokens or none. `false` lets an agent's `gh` fall back to your login when Legato gives no token. |

## Approval devices

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `approval_devices.android_app_digests` | list of strings | the digest of the public debug key the app is built with | *File-only.* SHA-256 digests (hex, colons allowed) of the certificates the Legato Android app may be signed with. Only that app's keys may sign approvals. Set the digest of your own release key. See [Devices](/legato/running/devices/). |

## Learning

Legato Learn: lessons from finished work, curated by an agent and checked by you. Settings start nothing: automatic Learn is the `learn` workflow, switched on and off on the Workflows tab. The curator settings and packet limits are for `legato learn curate` and `legato learn consolidate`; the `learn` workflow names its own in its file. See [Learn](/legato/using/learn/#setting-it-up).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `learning.enabled` | bool | `false` | *Deprecated: does nothing.* A Legato that had it on installed the `learn` workflow for each of `learning.transition_columns` and switched it on, once, at its first start with the template ([Learn](/legato/using/learn/#from-learningenabled)). While it is still set, the log says it does nothing. |
| `learning.prompt_enabled` | bool | `false` | Adds accepted lessons to the prompt of agents Legato starts. |
| `learning.transition_columns` | list of strings | none | *Deprecated: does nothing.* The columns the one-time install used. The `learn` workflow's trigger names its column now. |
| `learning.curator_adapter` | string | `agents.default_tool`, then `swarm.worker.agent` | The tool the curator and the critic of `legato learn curate` and `consolidate` run. It must have an entry under `adapters`. |
| `learning.curator_tier` | string | none | A tier of that tool for those agents, one of `adapters.<tool>.tiers`. |
| `learning.curator_working_dir` | path | the task's checkout | An absolute folder the curator always works in. |
| `learning.packet_max_items` | integer | `100` | The most items in what the curator is given. |
| `learning.packet_max_bytes` | integer | `262144` (256 KiB) | The most bytes in what the curator is given. |
| `learning.prompt_max_items` | integer | `20` | The most lessons added to an agent's prompt. |
| `learning.prompt_max_bytes` | integer | `16384` (16 KiB) | The most bytes of lessons added to an agent's prompt. |
| `learning.reflection_timeout` | duration | `5m` | Not used yet. It must still be a positive duration. |
| `learning.reflection_retries` | integer | `3` | Not used yet. It must still be positive. |
| `learning.consolidation_automatic` | bool | `false` | Not used yet. Run consolidation by hand. |
| `learning.consolidation_threshold` | integer | `50` | Not used yet. It must still be positive. |

All limits must be positive.

### Semantic search

With embeddings on, `legato learn search` finds lessons by meaning as well as by words.

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `learning.embedding.enabled` | bool | `false` | Turns semantic search on. |
| `learning.embedding.provider` | string | `openai-compatible` | The kind of API. `openai-compatible` is the only one. |
| `learning.embedding.model` | string | none | The embedding model. Required when enabled. |
| `learning.embedding.base_url` | URL | `https://api.openai.com/v1` | The API's address. |
| `learning.embedding.api_key_env` | string | `OPENAI_API_KEY` | The environment variable that holds the API key. A local server may need none. |
| `learning.embedding.timeout` | duration | `30s` | How long one request may take. |
| `learning.embedding.dimensions` | integer | `0` | The vector size to ask for. `0` takes what the model gives. |
| `learning.embedding.batch_size` | integer | `32` | Not used yet. It must still be positive. |

## Knowledge

The knowledge base: Markdown pages in a folder of an Obsidian vault that Legato writes and reads for agents and workflows. Usually set in Settings › Knowledge. Each takes effect at the next use. See [Knowledge](/legato/using/knowledge/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `knowledge.driver` | string | none | `obsidian` keeps pages in an Obsidian vault; empty means no knowledge base. |
| `knowledge.obsidian.vault` | path | none | The vault's folder on this machine: an absolute path, or one that starts with `~/`. Legato never creates it, and refuses a vault that is, holds or lies inside its data folder. |
| `knowledge.obsidian.folder` | string | none | A folder inside the vault that holds the pages, relative, with no `..` and no leading `/`. Empty uses the whole vault. |
| `knowledge.obsidian.run_sync` | true or false | `false` | Legato runs Obsidian Sync (`ob sync --continuous`) for the vault on this machine, and stops it within seconds when turned off. Only for a machine where neither the Obsidian app nor another sync already syncs the vault, such as a headless server. You run `ob login` and `ob sync-setup` yourself, once; Legato never asks for your Obsidian password. See [Legato runs Obsidian Sync](/legato/using/knowledge/#legato-runs-obsidian-sync). |
| `knowledge.obsidian.desktop_confirmed` | path | none | The vault, written as in `knowledge.obsidian.vault`, for which you confirmed that the Obsidian app on this machine knows it but will not sync it too. Legato sets it when you press **Confirm** in Settings › Knowledge, and asks again when the vault setting changes. See [Another sync of the vault](/legato/using/knowledge/#another-sync-of-the-vault). |

## Engram

Whether agents can be started as engrams. Usually set in Settings. See [Engrams](/legato/agent-tools/engrams/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `engram.enabled` | string | `auto` | `auto` offers engrams when the engram command answers; `on` does too, and logs an error when it does not; `off` hides everything about engrams. |
| `engram.command` | string | none | The engram binary. Without it, `engram` is looked up on the `PATH` of the Legato server. |

## Skills

Where Legato finds the skills it gives agents. See [Skills](/legato/agent-tools/skills/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `skills.dir` | string | `~/.legato/skills` | The skills folder: one folder per skill, each with a `SKILL.md`. An absolute path or one that starts with `~/`. Takes effect at the next restart. |

## Managed hooks

Where Legato finds the managed hooks it gives agents. See [Managed hooks](/legato/agent-tools/managed-hooks/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `managed_hooks.dir` | string | `~/.legato/managed-hooks` | The managed-hooks folder: one folder per hook, each with a `HOOK.yaml`. An absolute path or one that starts with `~/`. Takes effect at the next restart. |

## Plugins

Where Legato finds its plugins. See [Plugins](/legato/agent-tools/plugins/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `plugins.dir` | string | `~/.legato/plugins` | The plugins folder: one folder per plugin, each with a `PLUGIN.yaml`. An absolute path or one that starts with `~/`. Takes effect at the next restart. |

## CodeEval

How Legato keeps [CodeEval](https://github.com/cpave3/code-analyzer), its managed hook, its plugin and its skill. Usually set in Settings › Agents › CodeEval. See [CodeEval](/legato/agent-tools/codeeval/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `codeeval.updates` | string | `ask` | `auto` installs a new CodeEval release within the hour (and the first one, where there is none); `ask` offers it in Attention; `off` never looks. A CodeEval installed by hand, or pinned to your own build, is never changed. |

## Manticore

Reports the tokens each Claude Code session uses to a Manticore instance, and shows today's total in the TUI. Set both settings or neither. See [Manticore](/legato/integrations/manticore/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `manticore.url` | URL | none | The instance's `http` or `https` address. |
| `manticore.api_key` | string | none | The key of the Manticore client the usage counts against. Each Claude Code session gets it in its environment, so make a client for this purpose. |

## Integrations

### Argus

Argus sends cases to Legato's agents and receives their replies. Without `integrations.argus`, the integration is off. See [Argus](/legato/integrations/argus/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `integrations.argus.url` | URL | none | Argus's address. Required. It must be `https`, or `http` to this machine. |
| `integrations.argus.delivery` | string | `auto` | `auto` hands each case to an agent at once; `ask` waits for your approval. |
| `integrations.argus.agent` | string | `claude-code` | The tool an agent started for a case runs: `claude-code`, `codex`, `chimera`, `antigravity` or `pi`. |

```yaml
integrations:
  argus:
    url: https://argus.example.net
    delivery: ask
```

### Slack and Discord

Chat bots that [workflows](/legato/using/workflows/) start on, post as and react as. Each holds one outbound connection (Slack's Socket Mode, Discord's Gateway), so Legato needs no public address. The tokens are names of secrets, never the tokens themselves. All of these apply at restart. See [Slack](/legato/integrations/slack/) and [Discord](/legato/integrations/discord/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `integrations.slack.enabled` | bool | `false` | Keeps the Slack bot connected. |
| `integrations.slack.app_token` | secret | none | The name of a secret holding the app-level token (`xapp-…`), with `connections:write`. |
| `integrations.slack.bot_token` | secret | none | The name of a secret holding the bot token (`xoxb-…`). |
| `integrations.slack.default_channel` | string | none | The channel ID a `chat.message.send` step posts to, and a `chat.reaction.add` or `chat.reaction.remove` step reacts in, when it names none. |
| `integrations.discord.enabled` | bool | `false` | Keeps the Discord bot connected. |
| `integrations.discord.token` | secret | none | The name of a secret holding the bot's token. |
| `integrations.discord.intents` | list of strings | all four | The gateway intents: `guilds`, `guild_messages`, `direct_messages`, `message_content`. Without `message_content`, a server message's text arrives only when it mentions the bot. |
| `integrations.discord.default_channel` | string | none | The channel ID a `chat.message.send` step posts to, and a `chat.reaction.add` or `chat.reaction.remove` step reacts in, when it names none. |

```yaml
integrations:
  slack:
    enabled: true
    app_token: legato://slack-app-token
    bot_token: legato://slack-bot-token
    default_channel: C0123456789
```

### Home Assistant MQTT

The publisher exposes ten aggregate entities. Independent theme control adds a discovered select for the server’s preferred theme. All nine settings apply at restart. See [Home Assistant](/legato/integrations/home-assistant/) for broker credentials, retention, and automations.

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `integrations.mqtt.enabled` | bool | `false` | Enables the read-only aggregate publisher. Both this and `theme_control` must be false to stop MQTT network and credential access. |
| `integrations.mqtt.theme_control` | bool | `false` | Allows broker-authorized publishers to change the server’s preferred theme. Independent of `enabled`; applies at restart. |
| `integrations.mqtt.broker` | URL | none | Required when either switch is enabled: `mqtt://` or `mqtts://` TCP address, without credentials, paths, query, or fragment. |
| `integrations.mqtt.credential` | string | none | Name of a `mqtt` profile credential with type `userpass`; empty selects anonymous access. |
| `integrations.mqtt.discovery_prefix` | string | `homeassistant` | Discovery root and root for the HA birth status subscription. |
| `integrations.mqtt.base_topic` | string | `legato/<persistent-instance-id>` | Retained state root. Each independent instance needs its own root. |
| `integrations.mqtt.device_name` | string | `Legato <hostname>` | Device display name; identity stays stable when renamed. |
| `integrations.mqtt.include_reeve` | bool | `false` | Includes the Reeve in agent counts. Attention and approvals are always instance-wide. |
| `integrations.mqtt.attention_details` | bool | `false` | Exports at most 20 generated safe signal labels, never source titles or details. |

Topic roots must have nonempty segments, without MQTT wildcards, NUL, or a trailing slash. Discovery roots can be at most 65,456 bytes and state roots 65,508 bytes, to leave room for topic suffixes. TLS verifies certificates and hostnames. Retained data and HA history can outlive Legato.

## Evals

[Evals](/legato/using/evals/) score workflow runs. A shadow eval starts an extra run of a variant beside each real run of its workflow, and a pure eval runs its cases; these settings limit them. See [Your own budget settings](/legato/using/evals/#your-own-budget-settings).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `evals.max_concurrent` | number | `2` | Eval trials that may run, or wait to start, at once. A shadow run that would go past it is skipped, with the reason `max_concurrent` on the eval. Applies at once. |
| `evals.budgets` | `enforce` or `off` | `enforce` | Off lifts every eval's own budget caps and the two caps below; `meter_ceiling` and latched usage rules still hold. Applies at once. |
| `evals.trials_per_day` | number | `0` | Trials of every eval together in a local day, on top of each eval's own `trials_per_day`. 0 is no cap. `--over-budget` does not lift it. Applies at once. |
| `evals.tokens_per_day` | number | `0` | Tokens of every eval's trials together in a local day, on top of each eval's own caps. 0 is no cap. Applies at once. |

## Review passes

A reviewer on another model reviews pull requests in passes until a pass is clean: on a worker instance, those of each make-a-change handoff when its author finishes; on any instance, any pull request a `review-loop` workflow run names (or an old `review-pr-passes` copy's). Settings alone start nothing; `review_passes.enabled` turns it on. The main instance can change the reviewer, the skill and the number of passes for one handoff in the Hand off dialog. See [Handing off a task](/legato/using/handoff/) and [Review passes](/legato/using/review-passes/).

| Setting | Type | Default | What it does |
| --- | --- | --- | --- |
| `review_passes.enabled` | bool | `false` | Runs review passes on this worker's make-a-change handoffs, and tells main instances it does, and lets review loops run on any pull request here. Needs `agents.mcp.enabled`: the reviewer reports through Legato's `submit_review` tool. |
| `review_passes.reviewer.agent` | string | none | The reviewer's tool: `claude-code`, `codex`, `chimera`, `antigravity` or `pi`. Required when enabled. Choose a different model from the author's; Legato does not check. |
| `review_passes.reviewer.account` | string | implicit default | A local Claude account name, or `default`. Requires `claude-code`; the account must be configured on this instance. Each pass keeps its selected account for retries. |
| `review_passes.reviewer.model` | string | the tool's | The reviewer's model. Set this or `review_passes.reviewer.tier`, not both. |
| `review_passes.reviewer.tier` | string | none | A tier of `adapters.<name>.tiers` for the reviewer. |
| `review_passes.reviewer.skill` | string | none | The review skill the reviewer is told to use, such as `3-tier-review`. |
| `review_passes.github_credential` | string | none | The credential of the reviewer's GitHub App, on the `github-reviewer` profile, which no agent is given; like a `github` credential it needs `settings.client_id` and `settings.repositories`. Legato posts reviews and polls pull requests with it. Required when enabled. |
| `review_passes.max_passes` | number | `3` | Passes per approval window before the review is stuck. The count resets at each confirmed approval; Run another pass extends only the current window. |
| `review_passes.pass_timeout` | duration | `45m` | How long a reviewer has for one pass. |
| `review_passes.max_concurrent` | number | `2` | Reviewers that run at once on this worker; others wait. |
| `review_passes.max_reentries` | number | `5` | How many times a stewarded pull request may go back to review after its approval, when a watched head moves. A workflow may set fewer for its own review loops (`max_reentries` of `github.pr.review.open` or `review-loop`), never more. |
| `review_passes.review_column` | string | `Review` | The column a card is in while it is reviewed. It must be a column of `board.columns`. |
| `review_passes.poll_interval` | duration | `60s` | How often the pull requests are checked for new comments. |
| `review_passes.quiet_time` | duration | `2m` | How long new feedback waits for more before the author is told. |
| `review_passes.counted_bots` | list of strings | none | Bot logins whose comments count as feedback, as the repository's owners, members and collaborators do. A name without the `[bot]` suffix is given it, so `cubic-dev-ai` counts the bot `cubic-dev-ai[bot]` and never a person called `cubic-dev-ai`. |
| `review_passes.required_checks` | list of strings | none | Checks that must pass even when the base branch fails them too. Every check on a pull request counts without this; a failing one the base fails too is only noted. Empty means the branch protection's required checks. |
| `review_passes.brief` | true or false | `false` | After a review loop approves, have a fresh briefer list only what needs you ([the review brief](/legato/using/review-passes/#the-review-brief)), and hold the loop until you acknowledge or flag each item. A workflow may turn it on or off for its own loop (`brief` and `human_gate` of `review-loop` and `github.pr.review.open`). |
| `review_passes.brief_post` | true or false | `false` | Post each [review brief](/legato/using/review-passes/#the-review-brief) to its pull requests as the reviewer App as soon as it is written: one comment per pull request, which a later brief of the same loop updates. **Post to PR** on the review page does the same by hand. |

```yaml
review_passes:
  enabled: true
  reviewer: {agent: codex, model: gpt-5.5, skill: 3-tier-review}
  github_credential: reviewer-app
  counted_bots: ["cubic-dev-ai[bot]"]
```

#### Review presets

A review preset names the review modules a review pass runs, stage by stage. Legato has five built-in presets: `legato-v1`, the default, `scoped`, and `scoped+fingerprints`, `scoped+groups` and `scoped+nits` (below). You can add your own in `config.yaml` or in Settings › Review passes › Presets.

Settings › Review passes › Presets lists every preset: where it comes from (Built in, config.yaml or Set here), its digest, and, for one that cannot be used, Invalid with the reason. The default is marked. A preset you add there is written as YAML, as one entry of `review_passes.presets` without its name: `description`, `extends` and `stages`. It is checked when you save it, and a refusal shows the reason and keeps your text. Built-in presets and those in `config.yaml` are read-only: **Show YAML** shows their stages, and for a built-in preset that extends another, such as `scoped`, its `extends` and the stages it replaces, so a copy of it still follows the preset it extends. There is no form for the stages.

| Key | Type | Default | Meaning |
| --- | --- | --- | --- |
| `review_passes.preset` | string | `legato-v1` | The preset a review loop opens with when it names none (`review-loop`'s `preset` input). Empty means `legato-v1`. Applies to loops that open after the change; an open loop keeps the preset it opened with. Settings refuse a value that names a preset that is not there or cannot be used, and refuse to delete or break the saved preset it names or extends. When `config.yaml` gives such a value, Legato does not start; when the database holds one (saved by an older Legato), Legato logs it and starts. |
| `review_passes.presets[].name` | string | required | The preset's name. It may not be the name of a built-in preset: `legato-v1`, `scoped`, `scoped+fingerprints`, `scoped+groups` or `scoped+nits`. Names ignore case, and each is given once. |
| `review_passes.presets[].description` | string | none | One line that says what the preset is for. |
| `review_passes.presets[].extends` | string | none | Another preset, built in or your own. The preset starts from that one; a stage it gives replaces that whole stage. A preset may not extend itself, directly or through others. A preset that extends one there is not cannot be used. |
| `review_passes.presets[].stages` | map | none | The modules of each stage it gives. The keys are `skip`, `baseline`, `widening`, `annotators`, `partition`, `prompt`, `runner`, `rules`, `post_processors` and `publisher`; any other key is refused. A stage is one module or a list of them. |
| `review_passes.presets[].stages.<stage>[].module` | string | required | A module, written as its name alone or as `{module, options}`. |
| `review_passes.presets[].stages.<stage>[].options` | map | none | The module's options. |

```yaml
review_passes:
  preset: strict
  presets:
    - name: strict
      extends: legato-v1
      description: legato-v1, reviewed by a stronger rule set
      stages:
        rules: [shape, placement, since-last-pass, rulings]
```

The `annotators` stage classifies each file of the pull requests a pass reviews as **review** or **skim**, with tags and the reason for each. `legato-v1` has none. A preset can name any of these, in any order; what they say is combined, and review beats skim:

| Module | What it does |
| --- | --- |
| `skim-builtin` | Skims lockfiles (`go.sum`, `pnpm-lock.yaml`, `package-lock.json` and the like), generated files (`*.pb.go`, `*.min.js`, `*.snap`, ...), files under `vendor/`, `node_modules/`, `dist/` or `build/`, and binary files. |
| `gitattributes` | Skims a file `.gitattributes` marks `linguist-generated` or `-diff`. It reads `.gitattributes` from the branch checked out, so every pull request of a stack is classified by that branch's file. The pull request's author controls the file: `* -diff` skims every file except tests, migrations and those `path-risk` keeps. |
| `path-risk` | Tags a file the review brief counts as risky (a migration, a config default, credentials, docs claims) and keeps it for review. |
| `size` | Tags a file `large` when its changed lines (added and deleted) are more than `max_lines` (a whole number, default 400). |

A test or a migration is never skimmed. The modules only classify: the reviewer still has every file. The pass's manifest lists each file with its class, tags and reasons, and whether it changed since the pass it is compared with.

Besides the modules of `legato-v1`, Legato has two `widening` modules a preset can name. Each makes a later pass review the whole change again, instead of what changed since the pass before, and the reviewer is told why:

- `config-fingerprint`: the reviewer's tool, model, tier or account, its skill or the skill's files, or the preset changed since that pass.
- `base-moved`: a pull request was retargeted onto another base branch since that pass. A rebase onto a base that moved on does not count.

Legato also has two `prompt` sections a preset can add to `legato-v1`'s, in the place it wants them. A preset's `prompt` stage replaces `legato-v1`'s, so list its sections too:

| Module | What it does |
| --- | --- |
| `scope-manifest` | Lists each pull request's files for the reviewer: those to review, then those to skim, each with its status, lines, tags and reasons, and whether it changed since the pass it is compared with. It says the reviewer may open any file, and that a file to skim is one it may choose not to read closely. Past `max_files` (a whole number, default 200), the rest are summed by directory. |
| `size-tier` | Counts the changed lines and files to review, leaving out the files to skim, and calls the change normal (under `large_lines` lines, default 800, and under `large_files` files, default 40), huge (over `huge_lines`, default 3000, or `huge_files`, default 150) or large. The reviewer of a large change is asked to work through its directories in turn; of a huge one, also to report that it is unable rather than skim. The run page shows each pass's tier. |

With either, a pass lists its files even when the preset has no `annotators`; every file is then to review.

Legato also has a `baseline` module a preset can name in place of `last-posted-pass`: `fingerprints`. It compares the pass with the same earlier pass, but file by file: a file counts as changed since then when its patch against its base is new, differs, or is gone. A file whose patch is the same did not change, even when main moved under it after a rebase. The reviewer is given these files by name for each pull request, and may still read anything. A blocking finding anywhere in one of them counts as on what changed; in other files it must be on lines that changed, as with `legato-v1`. The pass's manifest lists the files with their reasons. A widened pass reviews everything, so it has no such list.

Legato also has a `partition` module a preset can name in place of `one-reviewer`: `directory-groups`. It splits a pass among several reviewers by the top-level directories its files are in, at most `max_groups` of them (a whole number, default 4); past it, neighbouring directories in alphabetical order share a reviewer. A directory of only skimmed files shares the reviewer of the one before it. With one directory the pass has one reviewer, as before. Each reviewer is briefed on its own files and may still read any file; on a later pass, a reviewer whose directories are the same carries on its conversation. See [Review parts](/legato/using/review-passes/#review-parts).

A preset can also name a `post_processors` module, `coverage-line`, which `legato-v1` does not have. It changes no finding: it adds one line to each pull request's review, above the footer, saying how many files it has, how many changed since the earlier pass and were read, and how many were skimmed, with their tags (see [The coverage line on a review](/legato/using/review-passes/#the-coverage-line-on-a-review)). It counts the files the pass lists: those the `annotators` stage classifies, or, with no annotator, those `scope-manifest` or `size-tier` make the pass list, every one then counted as read. With neither it adds no line.

Another `post_processors` module, `repeat-nit`, leaves out a nit that an earlier finding of the loop covers: one on the same pull request and file whose lines overlap an earlier nit, or a resolved blocking finding, by at least `min_iou` (a number above 0 and at most 1, default 0.5). It never leaves out a blocking finding. The pass keeps the nit as a repeated nit and the run page lists it, but it is not posted (see [Repeated nits](/legato/using/review-passes/#repeated-nits)). Put `coverage-line` after it to count them.

```yaml
review_passes:
  presets:
    - name: annotated
      extends: legato-v1
      stages:
        annotators: [skim-builtin, gitattributes, path-risk, {module: size, options: {max_lines: 800}}]
    - name: widening
      extends: legato-v1
      stages:
        widening: [config-fingerprint, base-moved]
    - name: fingerprints
      extends: legato-v1
      stages:
        baseline: fingerprints
    - name: sized
      extends: annotated
      stages:
        prompt: [header, role, checkout, pull-requests, task, scope-manifest, size-tier, since-last-pass, rebase, blocking-bar, what-to-do, unable]
    - name: covered
      extends: legato-v1
      stages:
        annotators: [skim-builtin, gitattributes, path-risk]
        post_processors: [coverage-line]
    - name: grouped
      extends: annotated
      stages:
        partition: {module: directory-groups, options: {max_groups: 3}}
    - name: quiet
      extends: covered
      stages:
        post_processors: [{module: repeat-nit, options: {min_iou: 0.7}}, coverage-line]
```

`scoped` is built in: `legato-v1` with every module above but `fingerprints`, `directory-groups` and `repeat-nit`. It classifies the files with `skim-builtin`, `gitattributes`, `path-risk` and `size`, widens with `config-fingerprint` and `base-moved`, puts `scope-manifest` and `size-tier` after `pull-requests` in `legato-v1`'s prompt, and adds `coverage-line`. It hides nothing from the reviewer. To use it for every loop, set `review_passes.preset: scoped`; to try it on one loop, choose it in the loop's **preset** list. Its stages in full:

```yaml
extends: legato-v1
stages:
  widening: [config-fingerprint, base-moved]
  annotators: [skim-builtin, gitattributes, path-risk, size]
  prompt: [header, role, checkout, pull-requests, scope-manifest, size-tier, task, since-last-pass, rebase, blocking-bar, what-to-do, unable]
  post_processors: coverage-line
```

`scoped+fingerprints`, `scoped+groups` and `scoped+nits` are built in too, each `scoped` with one stage replaced, so an eval can measure that one change against `scoped`:

```yaml
# scoped+fingerprints
extends: scoped
stages:
  baseline: fingerprints
---
# scoped+groups
extends: scoped
stages:
  partition: directory-groups
---
# scoped+nits
extends: scoped
stages:
  post_processors: [repeat-nit, coverage-line]
```

A preset saved in Settings may not take the name of one in `config.yaml`. When `config.yaml` loads, Legato checks a preset's shape: its name, its stage keys and its `extends`. Legato then checks each preset against the review modules it has. A preset is invalid when a stage that takes one module has none or several, when it names a module or an option that is not there or gives an option a value it does not take, when a module it holds needs another it does not hold, when two of its modules conflict, or when it extends a preset that is not there. An invalid preset in `config.yaml` stays in the list with the reason, and a loop cannot use it. A preset you save in Settings is refused with the reason.

### Named Claude usage accounts

`claude_accounts` is a named entry list in Settings › Usage › Accounts. It applies at restart and leaves the existing default login unchanged.

| Field | Meaning |
| --- | --- |
| `claude_accounts[].name` | Stable lowercase slug, using letters, digits and hyphens; `default` is reserved. |
| `claude_accounts[].label` | Optional display label. |
| `claude_accounts[].config_dir` | Absolute, normalized local Claude configuration directory. Account directories cannot overlap. |
| `usage.profiles[].account` | Claude account reference, stored with a profile. |
| `usage.profiles[].reviewer.account` | Independent reviewer account reference. |

Named usage meters use `claude.<name>.<window>`, such as `claude.work.weekly`. Existing default Claude, Codex and OpenCode Go meter names stay unchanged. Authenticate each extra directory yourself with the official CLI; Legato does not create or copy logins. On macOS, named usage polling supports file-backed logins only; named Keychain polling is unavailable.
