# Plugins

A plugin is a folder the operator puts in Legato's plugins folder, or one Legato ships. It adds entries to the **Plugins** menu of an agent's view in the web UI, each opening one of the plugin's pages in a large modal, and tools that agents can call through Legato's MCP server. The page reads the agent's context, asks Legato to run the actions its manifest declares, keeps values for the task and reads the records its tools kept (LEG-759, milestone LEG-757; v2, LEG-1042). The first was CodeEval's (LEG-760, built in cpave3/code-analyzer). Site page: `agent-tools/plugins`, which is the reference for plugin authors.

**Proof** (LEG-1043, `plugins/proof/`) is the first built-in, and the test of this surface: one store tool, `submit_proof`, with a `oneOf` of evidence kinds (a note, a command whose output is cut at 20,000 characters with `x-legato-truncate`, a screenshot as `x-legato-file` with `accept: [image/*]`, a video (LEG-1045: mp4 or webm up to 512 MiB, with an optional poster image and libretto `.manifest.json`, `accept: [text/plain]` at 4 MiB since JSON sniffs as text), a link), a case refused without evidence (`minItems: 1`), and a page (`index.html`) that lists the task's submissions newest first, marks one stale when its `head` is not the context's, draws images through `legato.files.url` and videos through `legato.files.stream` (a `<video>` with `preload="metadata"`, never autoplay, its duration and size, the manifest's chapters (else its scenes) as a list that seeks, its cues as a `<track>` built as a `blob:` WebVTT unless `captionsBurned`, a **Full window** that moves the same element over the page and back, Escape closing it; no `<video>` is made where `canPlayType` says no, as `canPlayVideo` does for the desktop app), says a task away on a worker keeps its proof there (`changes.unavailable.reason` `away`), opens links through `legato.openLink`, and reloads on `legato.on("records")`. Its badge is `records.submit_proof`: every submission, since a badge cannot compare with the head. Its tests are `plugins/proof_test.go` (the manifest, a stored submission, a video with its poster and manifest, refusals) and `web/src/lib/__tests__/proofPlugin.test.ts` (the page). No Legato code knows of it. Site page: `agent-tools/proof`.

## The folder and the manifest

- **Where**: `plugins.dir` (`config.PluginsConfig`), else `<legato home>/plugins` (`~/.legato/plugins`); `ResolvePluginsDir`, `pluginsDir` in `cmd/legato/plugins_runtime.go`. Checked as `skills.dir` is (`normalizeFolders`); a `risky` setting, taken at restart, under Agents › Plugins.
- **A plugin** is a subfolder, or a link to one, holding `PLUGIN.yaml` (`plugins.FileName`). Names follow the skills rule. `plugins.Scan` (`internal/engine/plugins`) lists every subfolder at every ask, a folder that is not a usable plugin with its error (`Plugin.Err`). Legato writes into the folder only the `codeeval` link of a CodeEval it manages (→ `~/.local/share/codeeval/current/legato-plugin`; [Releases and updates](updates.md) § CodeEval); a sandboxed spawn makes it, empty, so that the sandbox covers it (it is `forbidden`: no agent sees or changes it).
- **Built-in plugins** (LEG-1042) are the folders of the repository's `plugins/` (package `builtinplugins`, `//go:embed *`; its top-level files are not plugins). They are embedded, not installed beside the binary: a release is one file that the self-updater replaces whole. An action needs a real folder (its sandbox mounts it), so `service.InstallBuiltinPlugins` writes them out at start to `<data_dir>/builtin-plugins/<hash>/` (the hash of their files; a file starting `#!` is made executable, since embedding keeps no modes; another build's folder is removed after 7 days), and `PluginService.SetBuiltin` scans it beside the plugins folder (`pluginServiceFor`, `cmd/legato/plugins_runtime.go`). The data folder is hidden from agents. A built-in follows every rule below, with no other privilege; with no `plugin_states` row it is **off** (`pluginListing`). A folder of the plugins folder with the same name hides it (`PluginListing.OverridesBuiltin`, which Settings shows); the state row is by name, so it is shared.
- Unknown fields are errors. Checked in full at the scan:

```yaml
name: codeeval                       # must equal the folder's name
description: CodeEval's report on an agent's changes
adds:
  agent_button: {label: CodeEval, page: index.html}   # one menu entry, kept for v1 manifests
  menu:                              # entries of the Plugins menu, after agent_button's
    - {label: Latest report, page: index.html, view: latest, badge: records.submit}
  tools:                             # tools for agents
    - name: submit                   # agents see plugin_codeeval__submit
      description: Submit a report.  # shown to agents on every listing
      store: true                    # or action: <name>; exactly one
      input_schema:                  # a JSON Schema subset, checked at load
        type: object
        properties:
          title: {type: string, maxLength: 200}
          shot: {type: string, x-legato-file: true}
        required: [title]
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

- A plugin adds at least one menu entry or tool. `agent_button` is the first entry when given (`MenuEntry`; errors name it `adds.agent_button`, the rest `adds.menu[i]`); at most 8 entries. An entry's `label` is at most 24 characters; `page` an `.html` file inside the folder that exists; `view` (optional) letters, digits, `.`, `-`, `_`, at most 64, which the page reads as `legato.view`.
- **Badge** (a manifest field, not a reserved value key, so it updates while no page is open): `records` (the plugin's records for the task), `records.<tool>` (one store tool's; it must be one) or `value.<key>` (a value the page keeps: a number, or a string of at most 12 characters; anything else shows none). `PluginService.entries` reads it for the agent's task; a zero shows none.
- **Tools** (`plugins.Tool`), at most 16: `name` `^[a-z][a-z0-9_]{0,31}$`, unique; agents see `plugins.ToolName`: `plugin_<plugin>__<tool>`, at most 64 characters (`SplitToolName` reads it back). An MCP connection's name has no underscore, so this never shadows an upstream `<connection>__<tool>`, and Legato's own tools have no `__`. `description` is required, at most 2048 bytes. Exactly one of `store: true` and `action: <name>`, an action the manifest declares.
- **`input_schema`** (`plugins.Schema`, `schema.go`): JSON Schema, a subset Legato checks itself, so what an agent is shown is what is checked. The top is `type: object`. Keywords: `type` (`object`, `array`, `string`, `integer`, `number`, `boolean`; one), `title`, `description`, `properties` (names `^[A-Za-z_][A-Za-z0-9_]{0,63}$`), `required`, `additionalProperties` (only `false`: every object is closed, and is written so), `items` (an array needs it), `minItems`/`maxItems`, `minLength`/`maxLength` (characters), `minimum`/`maximum`, `enum` and `const` (scalars of the type; with no type, any scalar), `oneOf` (2 to 16 forms, alone: no type or other keyword beside it; exactly one form must fit, and when none does, the error is that of the form whose `const` properties the input matches, such as `/cases/0/evidence/1 (kind image): file is required`). Legato's own: `x-legato-file` on a string (a file in the work tree; store tools only): `true`, or a `FileRule` mapping (`file_rule.go`, LEG-1045) of `accept` (at most 16 media types, lower case without parameters, `type/*` allowed, never `*/*`) and `max_bytes` (at most `plugins.MaxFileBytes`, 512 MiB), either optional, no other key; `true` is the zero rule, any type and `DefaultFileBytes` (10 MiB), and `false` does not load. Agents see `"x-legato-file": true` with the rule in the description (`Takes video/mp4, video/webm, at most 512 MiB.`). The `FileFunc` given to `Check` gets each property's rule; `KeepFileNames` checks with nothing copied and `x-legato-truncate: true` on a string with `maxLength` (a longer string is cut and the record lists its JSON pointer in `truncated`, rather than refused). At most 8 levels deep and 256 schemas. Any other keyword does not load (`KnownFields`). A null is a property left out.
- `command`'s program is a path in the folder starting with `./`, or a command's name found on the action's `PATH`.
- `requires.paths` as a managed hook's (`LEGATO_PLUGIN_PATH_<NAME>`), none inside the plugins folder. A `requires.commands` entry counts only in the system's folders (`pluginPath`), which are what an action's sandbox holds.
- Argument types (`internal/engine/plugins/args.go`): `commit` (a full hexadecimal name, so never a flag or a ref), `string` (4096 bytes), `bool`, `choice`. `Action.Check` refuses anything else (`ErrBadArgs`); a null or left-out argument is not passed.

## On and off

`plugin_states` (one migration with `plugin_values`): a plugin of the plugins folder with no row is on, a built-in with no row is off. `PluginService.SetEnabled`. A plugin that is off, or has an error, answers `404` on every agent route, and its tools are not listed and refused.

## Actions

`PluginService.Run` (`internal/service/plugin_actions.go`). An action runs when the page asks and not otherwise; one at a time for a plugin and agent, two in all (`ErrPluginBusy`, `409`). It answers when it ends, and is stopped when the request ends, so closing the modal stops it.

**The sandbox** is the action's own, never the agent's: `actionPlan` builds on `BuildSandboxPlan` with `SandboxPlanInput.Action`. Without bubblewrap the action is refused (`ErrPluginSandbox`, `503`), whether or not agents run in the sandbox; it is never run outside it.

- Read-only: the system, the work tree and its git folder, the plugin's folder at `/legato/plugin`, the required paths, and for a job clone the one cached repository it borrows objects from. A linked worktree's git folder counts only when it names the worktree back and its main git folder is a git folder that holds it as `worktrees/<name>` (`gitrepo.PlaceOf`), since whoever works in a worktree can write its `.git` file, and a git folder it makes could name any folder as its `commondir`.
- Writable: an empty home and `/tmp`, of the run alone, removed when it ends (`plugin-<id>` in the sandbox scratch folder; what a crash left is removed after an hour).
- No network (`sandbox.Plan.NoNetwork`, `--unshare-net`): nothing but a loopback of its own.
- No broker, SSH agent, Docker socket, credential channel, agent tool state or toolchain mount, and none of Legato's environment: `PATH`, `LANG`, then `HOME`, `TMPDIR`, `GIT_OPTIONAL_LOCKS=0`, `LEGATO_SANDBOXED=1`, `LEGATO_PLUGIN_DIR`, `LEGATO_PLUGIN_WORK_TREE` and `LEGATO_PLUGIN_PATH_<NAME>`.
- Everything `forbidden` for an agent is refused or hidden, and so is every agent tool's state, with its logins (`PluginSandbox.agentState`: `agentState` of every tool, the configured Claude accounts, `CLAUDE_CONFIG_DIR` and `CODEX_HOME`, each where its links lead): a required path inside one refuses the run, one above it is shown with it covered. A work tree, main git folder, plugin folder or required path that is, or holds, the home folder is refused (`ErrPluginPaths`, `409`). It is a list of known places: a credential kept elsewhere in a path a plugin requires can be read, so Settings shows what each plugin requires.
- A secret file inside the work tree itself can be read. With no network its only way out is the action's output, to a page with no network.

**What it gets**: the working folder is the work tree; stdin is `{"version": 2, "plugin", "action", "tool"?, "args", "context"}` (`tool` and the input as `args` when an agent's tool call runs it), `context` being what the page gets. **What comes back** (`PluginRun`): `{action, exit_code, stdout, stderr, truncated, timed_out, duration_ms}`, stdout cut at 4 MiB and stderr at 64 KiB (the rest is read and dropped, `truncated`), `exit_code` -1 with `timed_out`. A failing exit is an answer, not an error.

CodeEval's quick analysis (`codeeval analyze --checks quick`) runs under this sandbox (checked for LEG-759).

## Tools

`PluginService.Tools` lists the tools of every plugin that is on and usable; `CallTool` runs one (`internal/service/plugin_tools.go`). `cli.MCPOptions.Plugins` (`internal/cli/mcp_plugins.go`) offers them as relay tools after Legato's own, to every session but the Reeve's, a blind one's and a trial's (shadow or pure), with `pluginGuidance` added to the instructions. The host broker's `mcp.list`/`mcp.call` and the unsandboxed `legato mcp serve` both get them (`pluginServiceFor`); `mcp.call` routes a `plugin_…__…` name to them, never upstream. Each call checks the session is the running one, decodes the input with numbers as written (at most 1 MiB), and checks it against the schema with nothing copied, before it does anything.

- **Store**: the input, checked again with each file copied (`fileCopier`), is kept as a record (`plugin_records`) for the task the execution works on, with `agent_id` (the session's task ID), `execution_id`, the work tree's `branch` and `head` (`gitrepo.HeadOf`, read as files) and `truncated`. The answer is `Kept as record rec_…`, and names what was cut. `OnRecords` is told; the runtime broadcasts IPC `plugin_records_changed` (task = agent, content = plugin), which each web server publishes as `EventPluginRecordsChanged` and sends as the WebSocket message `plugin_records_changed` (`StartPluginEvents`). At most 500 records and 100 MiB of files a plugin and task, 2 GiB (`PluginMaxFilesBytesLarge`) for a plugin whose largest file property (`Plugin.LargestFile`) is over 10 MiB (`pluginFilesLimit`); a call's files are bounded the same (`AddPluginRecord` takes the write lock with the record's insert, then checks the files); refused with `ErrPluginStoreFull`.
- **Files**: a `x-legato-file` string names a file in the work tree (the execution's working folder's checkout, else the folder itself): relative to its top, or absolute inside it (or inside its resolved path). It is opened through `os.Root` on the work tree, so a link that leads out is refused, then must be a regular file (opened `O_NONBLOCK`, so a FIFO cannot hang it) of at most its rule's `Limit()`, at most 50 in a call. Its first 512 bytes are read and sniffed (`http.DetectContentType`) before anything is written, and a type the rule does not `Accepts` is refused naming the type found; then it is copied to `<data_dir>/plugin-files/<id>` (`.part`, then renamed) in one streamed pass with its SHA-256 (`copyOut`), and refused if it grew past the limit while read. A 512 MiB copy on a local disk takes seconds, well inside the broker call's 2 minutes (`callBroker`), so the wait is not raised. and the input keeps the file's ID in its place, never the path. A record refused after copying removes its copies. `plugin_files` rows go with the record and the task; `RemoveOrphanFiles` (at web server start) removes a file whose row is gone once it is an hour old. The copy is the plugin's alone: no other plugin's page can read it.
- **Action**: the named action runs as a page's would (one at a time for a plugin and agent, two in all; requirements; never outside the sandbox), over the calling session's work tree, with the input as `args` and `tool` on stdin. Exit 0 answers its stdout (cut at 256 KiB); another exit, or the time limit, is an error with the end of stderr. The action's own `args` declaration is for the page; a tool's input is checked against its `input_schema` instead. An action tool takes no files: the action already reads the work tree.
- **Turning one off** refuses its tools at the next call. The list a session holds is read once, at its start (`MCPRelay`, `MCPServerOptions`), and Legato sends no `tools/list_changed`, so a plugin turned on reaches an agent at its next session or reload, and one turned off stays listed (and refused) until then, as an upstream connection's tools do ([Agent tools](agent-mcp.md)).
- **Approval**: Claude Code's hook allows every tool of the `legato` server, plugin tools included; Codex runs them (annotated closed-world, not destructive); Chimera's `trustedTools` is the static `MCPToolNames()`, so a plugin tool asks there.
- **Away tasks**: records live where the agent runs. A task away on a worker has its agent, and so its MCP server and its records, on the worker; the main's page reads the main's store and shows none. The handoff proxy does not carry plugin routes, nor `/plugin-media/`; open the agent on the worker's Legato (as for its changes). The proof page says so when it has no records and the context's changes are `away`.

## The page

`GET …/page` gives the page inside JSON, with each file of the folder it names by a relative `src` or `href` put in as a `data:` URL (`internal/leaf/inlinehtml`; 8 MiB a file, 24 MiB in all; a link out of the folder is not followed, other pages are not put in, and a module cannot import another file). `buildPluginDocument` (`web/src/lib/plugins.ts`) draws it in **two frames**, each `sandbox="allow-scripts"` with a policy of `default-src 'none'` that allows inline and `data:` scripts and styles and `data:`/`blob:` images. The outer one is Legato's, and passes messages on; its `frame-src 'none'` keeps the page from navigating its own frame to another address, which the page's own policy cannot (checked in Chromium: with one frame the request went out, with two it did not). No part loads from the network.

`window.legato` (the bootstrap, first in the page's head) is the API; `PluginFrame` (`web/src/components/PluginModal.tsx`) answers messages from its own frame's window only:

| Call | Answer |
| --- | --- |
| `legato.version` | `2` (1 before LEG-1042) |
| `legato.view` | the menu entry's `view`, or `null` |
| `legato.context({from})` | the context; `from` is `base` (default) or `start` |
| `legato.run(action, args)` | a `PluginRun`; rejected unless the person has just pressed something in the page |
| `legato.values.list()` | `[{key, updated_at}]` |
| `legato.values.get(key)` | `{value, updated_at}`, or `null` |
| `legato.values.set(key, value)` | `{updated_at}`; any JSON |
| `legato.values.remove(key)` | `null` |
| `legato.records.list({since, limit})` | the plugin's records for the task, newest first (at most 500); with `since` (a record ID), only those kept after it |
| `legato.records.get(id)` | `{id, tool, input, created_at, agent: {id, execution_id}, branch, head, truncated, files: [{id, name, size, media_type}]}`, or `null` |
| `legato.files.blob(id)` | a record's file as a `Blob` of its media type |
| `legato.files.url(id)` | the same as an address made in the page (`URL.createObjectURL`), which `img-src blob:` allows |
| `legato.files.stream(id)` | `{url, media_type, size, expires_at}`: an absolute address at the server's `/plugin-media/<token>`, for a `<video>` or `<audio>` (LEG-1045; see below) |
| `legato.on(name, callback)` | calls back on Legato's events; `records` when the plugin keeps a record for this agent. Returns a function that stops it |
| `legato.openLink(url)` | asks through `useConfirm` over the plugin modal, showing the plugin and full URL; Open link opens it, Cancel keeps the plugin open |
| `legato.close()` | closes the modal; Escape in the page does too |

A call that fails rejects with the server's words. Events are messages from Legato with `method: "event"` and no `id` (`usePageEvents`, which follows the WebSocket's `plugin_records_changed` for its plugin and agent). Files come as a `Blob` through `postMessage` because an address the app makes is its own origin's, which the page's cannot load;

**Streamed files** (LEG-1045, `internal/server/plugin_media.go`): a `Blob` must be read whole before a video plays, and cannot seek, so `files.stream` asks `POST …/files/{id}/stream`, which checks the file as `…/files/{id}` does and answers `{url: "/plugin-media/<token>", media_type, size, expires_at}`. The token (32 random bytes, hex) is held in memory by the server that made it (`pluginMediaTokens`, at most 1024, oldest dropped) and names one file of one plugin for one agent for an hour (`pluginMediaTTL`). `GET /plugin-media/<token>` is outside `/api/`, so it takes no Authorization header (a video element sends none); it asks `PluginService.File` again on every request, so a plugin turned off or a record gone ends it, and answers with `http.ServeContent` (ranges, `ETag` the file ID, `Cache-Control: private, no-store`, a `sandbox` CSP, `nosniff`). The web UI makes the address absolute and refuses one that is not on the stream route of its own server (`mediaSource`), and `buildPluginDocument(html, view, media)` adds that route alone to both frames' `media-src` (a srcdoc frame keeps its parent's policy too): a path, so nothing else of the server is reachable, and `connect-src` stays `'none'`, so the page cannot read the bytes, only play them. Neither a service worker (the frame's origin is opaque, where none registers) nor a MediaSource bridge over `postMessage` (the page would have to demux the file) could do it. Checked in Chromium on a scratch Legato: metadata in under 50 ms, `Range: bytes=327680-` on a seek. `buildPluginDocument(html, view)` puts the view in the bootstrap as a literal. The press rule is the page's own frame's (`navigator.userActivation`), so it stops a plugin from running by mistake at opening; it is not a guard against a hostile plugin, whose reach is what the sandbox and the frame leave it.

**The context** (`service.PluginContext`): `{version, plugin, task: {id, title}, agent: {id, execution_id, tool, role}, repository, work_tree, branch, head, base, start, pull_request, changes}`. `agent.id` is the agent ID (a named slot's is `<task>_<slot>`), `task` the card the agent's work concerns, `repository` the job clone's `owner/name` (else the card's), `changes` what `GET /api/agents/{task_id}/changes` answers (see [Web UI](web-ui.md), **An agent's changes**), `unavailable` included. `work_tree` is empty where there is none, and then no action runs (`ErrPluginNoWorkTree`, `409`).

## Values

`plugin_values`: JSON by plugin, card and key, dropped with the card. At most 20 keys, 2 MiB a value and 8 MiB in all for a plugin and card; `PutPluginValue` checks and writes in one statement. A key is letters, digits, dots, dashes and underscores, at most 64. Values are per card, so an author's and a later agent's page share them.

## API

- `GET /api/settings/plugins` → `{dir, plugins: [{name, description, label, actions: [{name, timeout}], path, error?, enabled, requirements}]}`; `PUT /api/settings/plugins/{name}` `{enabled}` → the plugin (`internal/server/plugins.go`).
- `GET /api/agents/{task_id}/plugins` → `{plugins: [{name, label, description, missing, entries: [{label, page, view?, badge?}]}]}`, those on and usable that add a menu entry.
- `GET …/plugins/{name}/page[?page=]` → `{html}` (`page` one of its entries', else the first's; another is `404`); `GET …/context?from=`; `POST …/actions/{action}` `{args}`; `GET …/values`; `GET`, `PUT`, `DELETE …/values/{key}`.
- `GET …/records[?since=&limit=]` → `{records}`; `GET …/records/{id}`; `GET …/files/{id}` → the bytes, with the file's media type, `Content-Disposition: attachment` and a `sandbox` CSP, so Legato's address never draws one as a page; `POST …/files/{id}/stream` → `{url, media_type, size, expires_at}` (a `read` route); `GET /plugin-media/{token}` → the bytes with ranges, no Authorization header.
- `GET /api/settings/plugins` also gives each plugin's `entries`, `tools: [{name, handler}]` (`store` or `action <name>`), `builtin` and `overrides_builtin`.
- Running an action and writing a value are `change` routes, so the Reeve's go through a change set.

## In the web UI

The header of an agent's view has the **Plugins** menu while any plugin adds an entry (`PluginsButton`): always a menu, even for one plugin; the entries under each plugin's name when there is more than one; a badge (in Geist Mono) beside an entry when its count is not zero. `plugin_records_changed` refreshes the badges (`querySync`). On a phone the entries are in **More actions**, with the badge in brackets. Not for the Reeve. `PluginModal` covers most of the window, titled with the entry, says what the plugin lacks, and opens the page fresh each time. Settings › Agents › Plugins is `PluginsSettings`: each plugin's entries and tools, **Built in** for a built-in, and a note on one that hides a built-in; its description warns that a tool's description reaches every agent.

## Not built

Written down, not built: plugins that bring managed hooks or skills; actions that change tasks or agents; a tool list that changes in a running session; other surfaces (cards, the PR view, the rail, the TUI); plugins on workers (an away card's page opens, and its context says the files are on the worker); a plugin registry; loading anything from the network; an action that outlives its modal.
