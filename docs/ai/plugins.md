# Plugins

A plugin is a folder the operator puts in Legato's plugins folder. It adds a button to an agent's view in the web UI, which opens the plugin's own page in a large modal. The page reads the agent's context, asks Legato to run the actions its manifest declares, and keeps results for the task (LEG-759, milestone LEG-757). The first is CodeEval's (LEG-760, built in cpave3/code-analyzer). Site page: `agent-tools/plugins`, which is the reference for plugin authors.

## The folder and the manifest

- **Where**: `plugins.dir` (`config.PluginsConfig`), else `<legato home>/plugins` (`~/.legato/plugins`); `ResolvePluginsDir`, `pluginsDir` in `cmd/legato/plugins_runtime.go`. Checked as `skills.dir` is (`normalizeFolders`); a `risky` setting, taken at restart, under Agents › Plugins.
- **A plugin** is a subfolder, or a link to one, holding `PLUGIN.yaml` (`plugins.FileName`). Names follow the skills rule. `plugins.Scan` (`internal/engine/plugins`) lists every subfolder at every ask, a folder that is not a usable plugin with its error (`Plugin.Err`). Legato never writes into the folder; a sandboxed spawn makes it, empty, so that the sandbox covers it (it is `forbidden`: no agent sees or changes it).
- Unknown fields are errors. Checked in full at the scan:

```yaml
name: codeeval                       # must equal the folder's name
description: CodeEval's report on an agent's changes
adds:
  agent_button: {label: CodeEval, page: index.html}   # the one thing a plugin can add
requires:                            # as a managed hook's (internal/leaf/hostrequires)
  paths: [{name: codeeval, path: ~/.local/share/codeeval/current}]
  commands: [git]
actions:
  run:
    command: [./run.sh, --json]      # a list; no shell
    timeout: 600                     # seconds: 120 by default, 600 at most
    args:
      from: {type: commit, required: true}
      tree: {type: bool}
      depth: {type: choice, choices: [quick, full]}
      note: {type: string}
```

- `label` is at most 24 characters; `page` an `.html` file inside the folder that exists.
- `command`'s program is a path in the folder starting with `./`, or a command's name found on the action's `PATH`.
- `requires.paths` as a managed hook's (`LEGATO_PLUGIN_PATH_<NAME>`), none inside the plugins folder. A `requires.commands` entry counts only in the system's folders (`pluginPath`), which are what an action's sandbox holds.
- Argument types (`internal/engine/plugins/args.go`): `commit` (a full hexadecimal name, so never a flag or a ref), `string` (4096 bytes), `bool`, `choice`. `Action.Check` refuses anything else (`ErrBadArgs`); a null or left-out argument is not passed.

## On and off

`plugin_states` (one migration with `plugin_values`): a plugin with no row is on. `PluginService.SetEnabled`. A plugin that is off, or has an error, answers `404` on every agent route.

## Actions

`PluginService.Run` (`internal/service/plugin_actions.go`). An action runs when the page asks and not otherwise; one at a time for a plugin and agent, two in all (`ErrPluginBusy`, `409`). It answers when it ends, and is stopped when the request ends, so closing the modal stops it.

**The sandbox** is the action's own, never the agent's: `actionPlan` builds on `BuildSandboxPlan` with `SandboxPlanInput.Action`. Without bubblewrap the action is refused (`ErrPluginSandbox`, `503`), whether or not agents run in the sandbox; it is never run outside it.

- Read-only: the system, the work tree and its git folder, the plugin's folder at `/legato/plugin`, the required paths, and for a job clone the one cached repository it borrows objects from. A linked worktree's git folder counts only when it names the worktree back and its main git folder is a git folder that holds it as `worktrees/<name>` (`gitrepo.PlaceOf`), since whoever works in a worktree can write its `.git` file, and a git folder it makes could name any folder as its `commondir`.
- Writable: an empty home and `/tmp`, of the run alone, removed when it ends (`plugin-<id>` in the sandbox scratch folder; what a crash left is removed after an hour).
- No network (`sandbox.Plan.NoNetwork`, `--unshare-net`): nothing but a loopback of its own.
- No broker, SSH agent, Docker socket, credential channel, agent tool state or toolchain mount, and none of Legato's environment: `PATH`, `LANG`, then `HOME`, `TMPDIR`, `GIT_OPTIONAL_LOCKS=0`, `LEGATO_SANDBOXED=1`, `LEGATO_PLUGIN_DIR`, `LEGATO_PLUGIN_WORK_TREE` and `LEGATO_PLUGIN_PATH_<NAME>`.
- Everything `forbidden` for an agent is refused or hidden, and so is every agent tool's state, with its logins (`PluginSandbox.agentState`: `agentState` of every tool, the configured Claude accounts, `CLAUDE_CONFIG_DIR` and `CODEX_HOME`, each where its links lead): a required path inside one refuses the run, one above it is shown with it covered. A work tree, main git folder, plugin folder or required path that is, or holds, the home folder is refused (`ErrPluginPaths`, `409`). It is a list of known places: a credential kept elsewhere in a path a plugin requires can be read, so Settings shows what each plugin requires.
- A secret file inside the work tree itself can be read. With no network its only way out is the action's output, to a page with no network.

**What it gets**: the working folder is the work tree; stdin is `{"version": 1, "plugin", "action", "args", "context"}`, `context` being what the page gets. **What comes back** (`PluginRun`): `{action, exit_code, stdout, stderr, truncated, timed_out, duration_ms}`, stdout cut at 4 MiB and stderr at 64 KiB (the rest is read and dropped, `truncated`), `exit_code` -1 with `timed_out`. A failing exit is an answer, not an error.

CodeEval's quick analysis (`codeeval analyze --checks quick`) runs under this sandbox (checked for LEG-759).

## The page

`GET …/page` gives the page inside JSON, with each file of the folder it names by a relative `src` or `href` put in as a `data:` URL (`internal/leaf/inlinehtml`; 8 MiB a file, 24 MiB in all; a link out of the folder is not followed, other pages are not put in, and a module cannot import another file). `buildPluginDocument` (`web/src/lib/plugins.ts`) draws it in **two frames**, each `sandbox="allow-scripts"` with a policy of `default-src 'none'` that allows inline and `data:` scripts and styles and `data:`/`blob:` images. The outer one is Legato's, and passes messages on; its `frame-src 'none'` keeps the page from navigating its own frame to another address, which the page's own policy cannot (checked in Chromium: with one frame the request went out, with two it did not). No part loads from the network.

`window.legato` (the bootstrap, first in the page's head) is the API; `PluginFrame` (`web/src/components/PluginModal.tsx`) answers messages from its own frame's window only:

| Call | Answer |
| --- | --- |
| `legato.version` | `1` |
| `legato.context({from})` | the context; `from` is `base` (default) or `start` |
| `legato.run(action, args)` | a `PluginRun`; rejected unless the person has just pressed something in the page |
| `legato.values.list()` | `[{key, updated_at}]` |
| `legato.values.get(key)` | `{value, updated_at}`, or `null` |
| `legato.values.set(key, value)` | `{updated_at}`; any JSON |
| `legato.values.remove(key)` | `null` |
| `legato.openLink(url)` | asks through `useConfirm` over the plugin modal, showing the plugin and full URL; Open link opens it, Cancel keeps the plugin open |
| `legato.close()` | closes the modal; Escape in the page does too |

A call that fails rejects with the server's words. The press rule is the page's own frame's (`navigator.userActivation`), so it stops a plugin from running by mistake at opening; it is not a guard against a hostile plugin, whose reach is what the sandbox and the frame leave it.

**The context** (`service.PluginContext`): `{version, plugin, task: {id, title}, agent: {id, execution_id, tool, role}, repository, work_tree, branch, head, base, start, pull_request, changes}`. `agent.id` is the agent ID (a named slot's is `<task>_<slot>`), `task` the card the agent's work concerns, `repository` the job clone's `owner/name` (else the card's), `changes` what `GET /api/agents/{task_id}/changes` answers (see [Web UI](web-ui.md), **An agent's changes**), `unavailable` included. `work_tree` is empty where there is none, and then no action runs (`ErrPluginNoWorkTree`, `409`).

## Values

`plugin_values`: JSON by plugin, card and key, dropped with the card. At most 20 keys, 2 MiB a value and 8 MiB in all for a plugin and card; `PutPluginValue` checks and writes in one statement. A key is letters, digits, dots, dashes and underscores, at most 64. Values are per card, so an author's and a later agent's page share them.

## API

- `GET /api/settings/plugins` → `{dir, plugins: [{name, description, label, actions: [{name, timeout}], path, error?, enabled, requirements}]}`; `PUT /api/settings/plugins/{name}` `{enabled}` → the plugin (`internal/server/plugins.go`).
- `GET /api/agents/{task_id}/plugins` → `{plugins: [{name, label, description, missing}]}`, those on and usable.
- `GET …/plugins/{name}/page` → `{html}`; `GET …/context?from=`; `POST …/actions/{action}` `{args}`; `GET …/values`; `GET`, `PUT`, `DELETE …/values/{key}`.
- Running an action and writing a value are `change` routes, so the Reeve's go through a change set.

## In the web UI

The header of an agent's view has the plugin's button, or one button with a menu for several (`PluginsButton`); on a phone they are in **More actions**. Not for the Reeve. `PluginModal` covers most of the window, says what the plugin lacks, and opens the page fresh each time. Settings › Agents › Plugins is `PluginsSettings`.

## Not in v1

Written down, not built: plugins that bring managed hooks, skills or MCP tools; actions that change tasks or agents; other surfaces (cards, the PR view, the rail, the TUI); plugins on workers (an away card's page opens, and its context says the files are on the worker); a plugin registry; loading anything from the network; an action that outlives its modal.
