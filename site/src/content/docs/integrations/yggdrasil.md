---
title: Yggdrasil, worktrees and fresh clones
description: Give each task a Git worktree of its own with Yggdrasil, and say how a fresh checkout is made ready for an agent.
sidebar:
  order: 40
---

When several agents work in one repository at once, each needs a checkout of its own. Legato can make a Git worktree for a task with Yggdrasil (`yg`), remember it, and start the task's agents there. It can also clone a repository afresh for an agent. Either way, a repository can say how a new checkout is made ready: which dependencies to install and which local files to copy in.

## Task worktrees

### Turn them on

1. Install Yggdrasil and make sure `yg` is on your `PATH`.
2. Turn worktrees on in `config.yaml`:

   ```yaml
   worktrees:
     yggdrasil:
       enabled: true
   ```

3. Restart Legato.

### Make a worktree for a task

1. On the board, select the task and press `b`.
2. Check the three fields: **Primary directory** (your main checkout of the repository), **Branch** and **Base branch**. Press `tab` to move between them.
3. Press `enter`.

Legato runs `yg new` in the primary directory and records the worktree's path, branch and base branch on the task. When you start an agent for the task, Legato offers that path first. The worktree also tells Legato the task's repository and branch, which it uses to [find the pull request](/legato/integrations/github/).

In the web UI, the task detail has **Create worktree**, which does the same, with your repository presets to pick the primary directory from.

A task has one worktree at a time.

### Worktrees you make yourself

If you make worktrees with `yg` outside Legato, install Legato's Yggdrasil hook so that Legato still records them. Run this in the repository that holds `.yggdrasil.toml`:

```bash
legato hooks install --tool yggdrasil
```

This adds one command to `post_create` under `[hooks]` in `.yggdrasil.toml` and keeps the hooks you already have. The command runs `legato task worktree set` with Yggdrasil's details of the new worktree. It does nothing when `legato` is not on `PATH`, or when `LEGATO_TASK_ID` is not set, so a worktree you make outside an agent's session is not recorded.

To remove only Legato's command:

```bash
legato hooks uninstall --tool yggdrasil
```

You can also record or clear a worktree by hand:

```bash
legato task worktree set <task-id> --path /work/task --primary-dir ~/Projects/app --branch task-123 --base-branch main
legato task worktree clear <task-id>
```

## Setting up a fresh checkout

A new clone has no installed dependencies and none of your untracked local files, such as `.env.local`. Legato makes it ready in two stages before the agent starts: your **clone hook** gives it your files, then the repository's **setup commands** install its dependencies.

### Clone hooks

A clone hook is a shell script you set for one repository, in Settings › Repositories › Fresh clones (or `agents.clone_hooks` in `config.yaml`). **It runs on this machine, as you, outside the sandbox**, after Legato makes a clone of the repository and before the agent starts. It writes files to the empty folder `$LEGATO_HOOK_OUT`, and Legato puts them into the clone at the same paths:

```yaml
agents:
  clone_hooks:
    - repo: acme/widget
      run: |
        op inject -i ~/.config/widget/env.tpl -o "$LEGATO_HOOK_OUT/.env.local"
        mkdir -p "$LEGATO_HOOK_OUT/api"
        cp ~/secrets/widget/local.settings.json "$LEGATO_HOOK_OUT/api/"
      on_failure: refuse
```

- Where the secrets come from is the hook's business: 1Password (`op inject`), Azure Key Vault (`az keyvault secret show`), a file of your own. Legato stores none of them.
- The hook runs in its own folder, never in the clone. It gets `LEGATO_REPO`, `LEGATO_REF`, `LEGATO_BRANCH`, `LEGATO_TASK_ID`, `LEGATO_CLONE_ID` and `LEGATO_HOOK_EVENT` (`create`, or `again` when you run it again). `LEGATO_CLONE_DIR` names the clone for information only: do not run, read or write anything there, since a branch can change it.
- It gets Legato's environment, not a login shell's. If it needs your shell's, start it with `. ~/.profile`.
- Legato puts only regular files into the clone, mode `0600`, and only where the clone's git ignores them, so they are never committed. A file the clone already ignores is replaced. Anything else is refused, and Legato says which and why.
- It may take 10 minutes. What it prints is kept for you in Agent info and on the Remote page (`legato clone hook --log`), never shown to the agent: it may hold a secret.
- `on_failure: warn` (the default) notes the failure on the task and starts the agent anyway, telling it files may be missing. `refuse` notes it and does not start the agent; the next start runs the hook again.
- Run it again on a clone from Agent info (**Run hook again**), the Remote page, or `legato clone hook --task <task-id>`. The agents working there are told which files changed.
- A worker runs the hooks of its own settings. A main never sends one.

See [The sandbox](/legato/security/sandbox/#clone-hooks-run-outside-the-sandbox) for why it runs outside, and what keeps it narrow.

### Setup commands

A repository says how to install its dependencies in a `.legato.toml` file at its root:

```toml
[setup]
run = ["cd apps && bun install", "task generate"] # run in order with sh -c
```

The commands run in the new clone, in order, and stop at the first one that fails. Legato reads `.legato.toml` strictly, and an unknown key is an error.

Without a `.legato.toml`, Legato reads the repository's `.yggdrasil.toml` instead: its `[hooks] post_create` commands are the commands to run. Legato leaves Yggdrasil's other settings alone.

Legato no longer copies or links files from your main checkout (`copy` and `link` in `.legato.toml`, `[provision]` in `.yggdrasil.toml`): those lists came from the clone, so a branch could choose which of your files an agent got. When a repository still names them, Legato adds a note to the task. Give such files with a clone hook instead.

### When it runs

Legato makes a checkout ready only when it has just cloned the repository for an agent. Joining a clone that exists, reloading an agent and resuming one run nothing, except a `refuse` hook that has not worked yet.

1. Legato runs your clone hook, on the host, and puts its files into the clone.
2. Legato runs the setup commands in the agent's terminal, in the agent's [sandbox](/legato/security/sandbox/) when it has one, before the agent tool starts.
3. The agent tool starts, whether the setup commands worked or not. When they failed, Legato adds a note to the task and tells the agent where the log is.

The commands' output goes to the terminal and to `.git/legato-setup.log` in the clone. They get Yggdrasil's `YG_*` variables, so a `.yggdrasil.toml`'s hooks work unchanged. They also get `LEGATO_CLONE=1`; a hook that makes sense only in a Yggdrasil worktree can test it and skip itself.

To run the setup commands again by hand in a clone, run this in its folder:

```bash
legato clone setup
```

`--base <ref>` names the ref the clone was made from (the default branch when you leave it out).

## Fresh clones from the repository cache

Instead of a worktree of your own checkout, an agent can start in a fresh clone that Legato makes. Legato keeps a bare copy of each GitHub repository under its data directory and makes each clone from it, on a branch of the agent's own. It needs a `github` credential that lists the repository; see [Setting up credentials](/legato/security/credentials-setup/).

```yaml
repository_cache:
  enabled: true   # offer "Clone" in the web UI's spawn dialogs
  max_age: 5m     # fetch first when the last fetch is older than this
  keep_idle: 7d   # how long to keep a clone no agent works in; 0 keeps them
```

With `repository_cache.enabled`, the web UI's spawn dialogs have a **Folder | Clone** switch under **Where**. **Clone** offers a new clone of each repository in your list that names a `repo`, and the clones agents already worked in. The web UI's **Remote** page lists the clones and removes them. When no agent has worked in a clone for `repository_cache.keep_idle`, Legato removes it. A clone with commits that the cache does not have is kept seven days more, with a note on its task.

:::caution
Legato does not check a clone for uncommitted changes before it removes it.
:::

This is how agents work on a server with no checkouts of yours. See [Agent server](/legato/running/agent-server/).
