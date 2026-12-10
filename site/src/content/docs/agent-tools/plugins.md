---
title: Plugins
description: Add entries to every agent's Plugins menu that open pages of your own, and tools agents can call, with the agent's changes and commands that run on demand.
sidebar:
  order: 67
---

A plugin adds entries to the **Plugins** menu of an agent's view in the web UI, and tools that agents can call. An entry opens one of the plugin's own pages in a large window, where you can look at what the agent changed, read what agents gave the plugin's tools, and run the plugin's commands when you want to. A plugin's command runs only when you press something in its page, or when an agent calls one of its tools.

## Add a plugin

Put a folder in `~/.legato/plugins` with a `PLUGIN.yaml`, the page, and the programs its actions run:

```text
~/.legato/plugins/
  report/
    PLUGIN.yaml
    index.html
    run.sh
```

A link to a folder elsewhere works too. Legato reads the folder each time it lists plugins, so no restart is needed. CodeEval's plugin is linked in as `codeeval` by Legato, which keeps it current with CodeEval: see [CodeEval](/legato/agent-tools/codeeval/). **Settings › Agents › Plugins** lists each one, with a switch to turn it off, or the mistake in its `PLUGIN.yaml`.

Legato also ships plugins of its own, such as [Proof](/legato/agent-tools/proof/). Settings marks them **Built in**, and they start off: turn one on with its switch. A folder in `~/.legato/plugins` with the same name hides the built-in one, and Settings says so.

To keep plugins somewhere else, set `plugins.dir` (it takes effect at the next restart).

## Write PLUGIN.yaml

```yaml
name: report
description: A report on an agent's changes
adds:
  menu:
    - label: Report
      page: index.html
    - label: Notes
      page: index.html
      view: notes
      badge: records.note
  tools:
    - name: note
      description: Keep a note for the operator about what you checked.
      store: true
      input_schema:
        type: object
        properties:
          text: {type: string, maxLength: 2000}
          screenshot: {type: string, x-legato-file: true}
        required: [text]
requires:
  paths:
    - name: tool
      path: ~/.local/share/tool
  commands: [git]
actions:
  run:
    command: [./run.sh, --json]
    timeout: 300
    args:
      from: {type: commit, required: true}
      depth: {type: choice, choices: [quick, full]}
```

- `name` is the folder's name: lowercase letters, digits and hyphens.
- `adds.menu` are the plugin's entries in the Plugins menu, at most 8. Each has a `label` of at most 24 characters and the `page` it opens. `view` is a word the page reads as `legato.view`, to choose what to show. `badge` is a count shown beside the entry: `records` (the plugin's records for the task), `records.<tool>` (one tool's records), or `value.<key>` (a value the page keeps, a number or a word of at most 12 characters). A zero shows nothing.
- `adds.agent_button` (`{label, page}`) is one more entry, first in the menu. Plugins written before the menu use it.
- `adds.tools` are tools for agents, at most 16 (see [Add tools for agents](#add-tools-for-agents)).
- A plugin adds at least one entry or tool.
- `requires` names files, folders and commands the actions need. Settings says which are missing, and the actions don't run until they are there. A command must be in the system's folders, such as `/usr/bin`.
- `actions` are the commands the page may ask for. `command` is a list: a program in the folder, starting with `./`, or a command's name, then its first arguments. `timeout` is in seconds: 120 by default, 600 at most.
- `args` are the arguments the page may pass: `commit` (a commit's full name), `string`, `bool` or `choice`. Legato refuses any other.

## Add tools for agents

Each tool in `adds.tools` reaches every agent Legato starts, through Legato's own tools, named `plugin_<plugin>__<tool>` (`plugin_report__note` above). `name` is lowercase letters, digits and underscores, at most 32. `description` tells agents what the tool is for and when to use it; keep it short, since agents read it on every listing. A tool does one of two things:

- `store: true` keeps what the agent gives as a **record** for the task, with the time, the agent's session and its branch's head commit. The agent is told the record's ID. Your page reads the records with `legato.records`. A plugin keeps at most 500 records for a task.
- `action: <name>` runs one of the plugin's actions, in its sandbox, with what the agent gives as the action's `args`, and the agent reads what the action writes to standard output. An exit other than 0 is an error, with the end of what it wrote to standard error.

`input_schema` says what a call takes, in JSON Schema. Legato checks every call against it itself and refuses one that does not fit, saying why, so it accepts only what it can check: `type` (`object`, `array`, `string`, `integer`, `number`, `boolean`), `title`, `description`, `properties`, `required`, `items`, `minItems`, `maxItems`, `minLength`, `maxLength`, `minimum`, `maximum`, `enum`, `const` and `oneOf`. The top is an object. An object takes only its own properties (`additionalProperties` can only be `false`). `oneOf` stands alone, with 2 to 16 forms; give each form a `const` property, such as `kind`, and a call that fits none is told what its form lacks. Two keywords are Legato's own:

- `x-legato-file` on a string: a path to a file in the agent's work tree, absolute or relative to its top. Legato copies the file when the agent calls, so it outlasts the work tree, and the record holds the copy's ID, not the path. Only a `store` tool takes files. A path outside the work tree, a link that leads out of it, and anything but a regular file are refused.
  - `x-legato-file: true` takes a file of any type, up to 10 MiB.
  - `x-legato-file: {accept: [video/mp4, video/webm], max_bytes: 536870912}` names what the property takes: `accept` lists media types (`image/*` takes any image), and `max_bytes` its size, up to 512 MiB. Either may be left out. Legato reads the type from the file's first bytes, not its name, and refuses a file of another type with the type it found, such as `it is image/png, and this takes video/mp4, video/webm`. A text file, JSON included, reads as `text/plain`.
  - A plugin keeps at most 100 MiB of files for a task, or 2 GiB when one of its file properties takes more than 10 MiB.
- `x-legato-truncate: true` on a string with `maxLength`: a longer string is cut to it rather than refused, and the record's `truncated` lists where.

Records and their files go when the task is deleted. An agent learns a plugin's tools when its session starts, or when you reload it; turning a plugin off refuses its tools at once. A task handed to a worker keeps its records on the worker, where its agent runs: open the agent there to read them.

## Write the page

The page is an ordinary HTML file. Its own scripts, styles, images and fonts, named by relative addresses, are put into it; a script can't import another file, so bundle it. The page can load nothing from the network, and has no storage of its own.

Legato's theme is there as CSS variables, such as `--color-background-primary` and `--color-text-primary`. `window.legato` is the way to Legato. Every call but `version` returns a promise:

| Call | What it does |
| --- | --- |
| `legato.version` | The version of this API, `2`. |
| `legato.view` | The menu entry's `view`, or `null`. |
| `legato.context({ from })` | The agent's context. `from` is `"base"`, where the branch left its base, or `"start"`, the commit the agent started on. |
| `legato.run(action, args)` | Runs an action and answers when it ends. It works only just after you press something in the page. |
| `legato.values.get(key)` | What the plugin kept for this task, as `{ value, updated_at }`, or `null`. |
| `legato.values.set(key, value)` | Keeps a value for this task: any JSON. |
| `legato.values.list()` | The keys kept, as `[{ key, updated_at }]`. |
| `legato.values.remove(key)` | Drops a value. |
| `legato.records.list({ since, limit })` | The plugin's records for this task, newest first. `since` is a record's ID: only those kept after it. |
| `legato.records.get(id)` | One record, or `null`: `{ id, tool, input, created_at, agent, branch, head, truncated, files }`. A file in `input` is its ID; `files` lists each with its `name`, `size` and `media_type`. |
| `legato.files.url(id)` | An address for a record's file that the page can show, such as an image's `src`. Legato reads the whole file first. |
| `legato.files.blob(id)` | The file itself, as a `Blob`. |
| `legato.files.stream(id)` | `{ url, media_type, size, expires_at }`: an address a `<video>` or `<audio>` can play the file from as it arrives, and seek in. It works for one hour, for that one file. Use it for video, where `files.url` would read the whole file before it plays. |
| `legato.on("records", callback)` | Calls back when an agent keeps a new record, so an open page can show it. Returns a function that stops it. |
| `legato.openLink(url)` | Shows the plugin’s name and full address in Legato’s confirmation dialog; **Open link** opens it, and **Cancel** keeps the plugin open. |
| `legato.close()` | Closes the window. |

```js
const context = await legato.context()
const last = await legato.values.get("last")
button.onclick = async () => {
  const run = await legato.run("run", { from: context.base })
  if (run.exit_code === 0) await legato.values.set("last", JSON.parse(run.stdout))
}
```

The context holds `task` (`id`, `title`), `agent` (`id`, `execution_id`, `tool`, `role`), `repository`, `work_tree`, `branch`, `head`, `base`, `start`, `pull_request` (`repo`, `number`, `url`, `branch`) and `changes`: the files changed, committed and not, with their lines, the totals, and the commits since the base, newest first. Where the changes can't be read, such as for a task away on a worker, `changes.unavailable` says why.

A page has no network, with one exception: media (`<video>`, `<audio>`, a `<track>`) may load from the addresses `files.stream` gives. Such an address reaches only the one file it was made for, of this plugin and this task, and stops working after an hour, when the plugin is turned off, or when the record is gone. For a task away on a worker, the records and files are on the worker: open the agent on that Legato.

A run answers `exit_code`, `stdout`, `stderr`, `timed_out`, `truncated` and `duration_ms`. Legato keeps 4 MiB of what it writes out, and 64 KiB of its errors. A plugin may keep 20 values for a task, 2 MiB each and 8 MiB in all; they go when the task is deleted.

## What an action can reach

An action runs in a sandbox of its own, in the agent's work tree. It reads its arguments and the context as JSON on standard input: `{ "version", "plugin", "action", "args", "context" }`, with `"tool"` when an agent's call runs it (then `args` is what the agent gave). `LEGATO_PLUGIN_DIR` is the plugin's folder, `LEGATO_PLUGIN_WORK_TREE` the work tree, and `LEGATO_PLUGIN_PATH_<NAME>` each path it requires.

- It can read the work tree, the plugin's folder and what the plugin requires. It can't change them.
- It can write only to an empty home folder and `/tmp`, which go when it ends.
- It has no network, and none of your environment. Your keys, Legato's own state and your agent tools' logins (such as `~/.claude`) are never shown, even when a plugin requires them.
- It can read every file in the paths its plugin requires. Check them in Settings before you add a plugin.
- A secret file inside the work tree itself can be read, but the action has no way to send it anywhere except to its own page, which has no network either.

Actions need [bubblewrap](https://github.com/containers/bubblewrap) (`bwrap`). Without it they are refused, never run outside the sandbox. Closing the window stops an action that still runs.

:::caution
Only add plugins you trust. A plugin's page is drawn in your browser, and can show you anything. A tool's description is shown to every agent, so a plugin can steer what your agents do.
:::
