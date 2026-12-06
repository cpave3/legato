---
title: Plugins
description: Add a button to every agent's view that opens a page of your own, with the agent's changes and commands it can run on demand.
sidebar:
  order: 67
---

A plugin adds a button to an agent's view in the web UI. The button opens the plugin's own page in a large window, where you can look at what the agent changed and run the plugin's commands when you want to. Nothing runs on its own.

## Add a plugin

Put a folder in `~/.legato/plugins` with a `PLUGIN.yaml`, the page, and the programs its actions run:

```text
~/.legato/plugins/
  report/
    PLUGIN.yaml
    index.html
    run.sh
```

A link to a folder elsewhere works too. Legato reads the folder each time it lists plugins, so no restart is needed. **Settings › Agents › Plugins** lists each one, with a switch to turn it off, or the mistake in its `PLUGIN.yaml`.

To keep plugins somewhere else, set `plugins.dir` (it takes effect at the next restart).

## Write PLUGIN.yaml

```yaml
name: report
description: A report on an agent's changes
adds:
  agent_button:
    label: Report
    page: index.html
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
- `adds.agent_button` is the button's label, at most 24 characters, and the page it opens.
- `requires` names files, folders and commands the actions need. Settings says which are missing, and the actions don't run until they are there. A command must be in the system's folders, such as `/usr/bin`.
- `actions` are the commands the page may ask for. `command` is a list: a program in the folder, starting with `./`, or a command's name, then its first arguments. `timeout` is in seconds: 120 by default, 600 at most.
- `args` are the arguments the page may pass: `commit` (a commit's full name), `string`, `bool` or `choice`. Legato refuses any other.

## Write the page

The page is an ordinary HTML file. Its own scripts, styles, images and fonts, named by relative addresses, are put into it; a script can't import another file, so bundle it. The page can load nothing from the network, and has no storage of its own.

Legato's theme is there as CSS variables, such as `--color-background-primary` and `--color-text-primary`. `window.legato` is the way to Legato. Every call but `version` returns a promise:

| Call | What it does |
| --- | --- |
| `legato.version` | The version of this API, `1`. |
| `legato.context({ from })` | The agent's context. `from` is `"base"`, where the branch left its base, or `"start"`, the commit the agent started on. |
| `legato.run(action, args)` | Runs an action and answers when it ends. It works only just after you press something in the page. |
| `legato.values.get(key)` | What the plugin kept for this task, as `{ value, updated_at }`, or `null`. |
| `legato.values.set(key, value)` | Keeps a value for this task: any JSON. |
| `legato.values.list()` | The keys kept, as `[{ key, updated_at }]`. |
| `legato.values.remove(key)` | Drops a value. |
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

A run answers `exit_code`, `stdout`, `stderr`, `timed_out`, `truncated` and `duration_ms`. Legato keeps 4 MiB of what it writes out, and 64 KiB of its errors. A plugin may keep 20 values for a task, 2 MiB each and 8 MiB in all; they go when the task is deleted.

## What an action can reach

An action runs in a sandbox of its own, in the agent's work tree. It reads its arguments and the context as JSON on standard input: `{ "version", "plugin", "action", "args", "context" }`. `LEGATO_PLUGIN_DIR` is the plugin's folder, `LEGATO_PLUGIN_WORK_TREE` the work tree, and `LEGATO_PLUGIN_PATH_<NAME>` each path it requires.

- It can read the work tree, the plugin's folder and what the plugin requires. It can't change them.
- It can write only to an empty home folder and `/tmp`, which go when it ends.
- It has no network, and none of your environment. Your keys, Legato's own state and your agent tools' logins (such as `~/.claude`) are never shown, even when a plugin requires them.
- It can read every file in the paths its plugin requires. Check them in Settings before you add a plugin.
- A secret file inside the work tree itself can be read, but the action has no way to send it anywhere except to its own page, which has no network either.

Actions need [bubblewrap](https://github.com/containers/bubblewrap) (`bwrap`). Without it they are refused, never run outside the sandbox. Closing the window stops an action that still runs.

:::caution
Only add plugins you trust. A plugin's page is drawn in your browser, and can show you anything.
:::
