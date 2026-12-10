---
title: Updates
description: How a release of Legato keeps itself up to date, and how to choose when it does.
sidebar:
  order: 60
---

A Legato you installed from a GitHub release updates itself to the newest stable release. You choose whether it asks first, updates on its own, or never looks. A Legato built from source never updates itself.

## Which version you run

```bash
legato version
```

```
legato v0.4.2
```

A build from source says `legato dev`. `legato version --json` also says whether this is a release build.

## Choose how it updates

Open Settings › System › Updates in the web UI. It shows this server's version and the latest release, and the mode:

| Mode | What happens |
| --- | --- |
| **Ask** (the default) | When a release is out, a bar along the top of the web UI says so, with **Update and restart** and **Later**. Attention lists it too. Nothing installs until you choose. |
| **Automatic** | Legato installs a new release once no agent is in the middle of a turn and no review pass is being posted to GitHub. An agent that waits for you does not hold it back. After three hours it installs whatever the agents are doing. |
| **Off** | Legato never looks for a release. |

The mode is saved in Legato's database, not in `config.yaml`, so you set it in the web UI only. **Check now** looks at once. **Later** hides the bar in that browser until the next release.

Legato looks for a release a minute after it starts, then every six hours, and at once when you change the mode. It asks GitHub for the latest release of `cpave3/legato`, which is never a draft or a prerelease.

:::note
The updater runs in the process that runs the web server: `legato serve`, or a TUI with `web.enabled: true`. A TUI without a web server does not look for updates.
:::

## What an update does

1. Legato downloads the binary for your system and processor into the folder the running binary is in. When `legato` is a link, it follows the link.
2. It checks the download against the release's checksums.
3. It runs the new binary and checks that it reports the release's version.
4. It keeps the running binary as `legato.prev` and puts the new one in its place.

If any step fails, the running binary stays as it was. The web UI says why, and Attention offers **Try again**. Legato must be able to write to the folder its binary is in.

## Restarting

A new binary takes effect when Legato starts again. How that happens depends on how Legato runs:

- **As a systemd service**: Legato stops by itself a second later and exits with status 75. A unit with `Restart=on-failure` and `RestartForceExitStatus=75` starts it again on the new binary. With `KillMode=process`, tmux and your agents keep running and Legato finds them again. See [Web server only](/legato/running/web-server/) for the unit.
- **As a launchd agent on macOS**: Legato does not stop by itself, since it exits with 75 only as a systemd service. The bar says the new version is installed and asks you to restart Legato. **Restart Legato** or `legato restart` (see below) starts it again on the new binary in the same process. See [Web server only](/legato/running/web-server/#macos-a-launchd-user-agent).
- **In a terminal**, the TUI or `legato serve` you started by hand: Legato does not quit from under you. The bar says the new version is installed and asks you to restart Legato.
- **Under `--hot-reload`**, the development mode: the supervisor sees the new binary and restarts Legato.

Agents keep running across the restart in every case, since they live in tmux. An agent that uses a Legato tool or command while Legato is away waits for it, for up to 30 seconds, instead of failing.

### When a release changes the database

Some releases change Legato's database. The first Legato process to start on such a release asks every other Legato on the same data folder to exit before it changes anything: a TUI you started by hand says "Legato updated: restart" and quits, and `legato serve` stops and is started again by systemd on the new binary. A Legato from a release before this mechanism restarts in place on the new binary instead. It waits up to 30 seconds for them, keeps a copy of the database beside it, then changes the database. Start the TUI again when you are ready. A Legato on another data folder, such as a scratch instance, is left alone.

The copy is named for the change, such as `legato.db.before-20261129T134200_review_loop_draft`, and is readable only by you.

### Restarting Legato yourself

Legato restarts itself on request: **Restart Legato** in Settings › System › Restart (or the bar at the top of Settings while a change waits), or `legato restart` on the machine. Every Legato process of the instance, the TUI and `legato serve` alike, shuts down and starts again in place, with the same command line: the TUI clears its screen and draws again in the same terminal, and a systemd service or launchd agent keeps its process. Under `--hot-reload`, the supervisor starts it again. Agents keep running, and an agent that was still starting gets its first message once it is ready.

If you edited `config.yaml` since Legato started, the restart keeps the file Legato was running on as `config.yaml.<time>.bak`. When the edited file does not load, or Legato is not answering within 30 seconds of starting on it, Legato puts the old file back, starts again on it, and says so in Attention ("A restart of Legato failed and was rolled back", with the error).

## Upgrading to this release

Review passes now post a review or a reply only when Legato can tell its own App's posts from a copy of one, so a profile must name its App. The shipped `github` and `github-reviewer` profiles do. If you keep your own copy of either in `<config folder>/profiles/` (such as `~/.config/legato/profiles/github.yaml`), add this line under `jwt_exchange.lookup` in it:

```yaml
jwt_exchange:
  lookup:
    actor: "$.app_slug"
```

Until you do, review passes and their answers cannot post with that profile's credentials, and the error names the file. `legato doctor` names each copy that lacks the line, and Legato logs a line for each when it starts. A copy that you no longer need can go: the shipped profile then applies.

## Going back

If a new release does not start, put the old binary back:

```bash
mv ~/.local/bin/legato.prev ~/.local/bin/legato
```

Use the path your `legato` is at. This brings back the binary only. A new release may have changed the database, and an older binary cannot use the changed one. To go back fully, stop every Legato and put the copy taken before the change in place of the database as well, then start the old binary:

```bash
rm -f ~/.local/share/legato/legato.db-wal ~/.local/share/legato/legato.db-shm
mv ~/.local/share/legato/legato.db.before-20261129T134200_review_loop_draft ~/.local/share/legato/legato.db
```

Use your database's path and the copy's name. Anything done on the new release since is lost.

## Builds from source

A binary you built yourself (`task build`) says it is `dev` and never updates itself. Settings › System › Updates says so. This lets a checkout you develop in run beside a machine that runs releases. See [Building Legato](/legato/contributing/build/).

## Staccato's `st`

Legato also keeps [Staccato](/legato/integrations/staccato/)'s `st` up to date, when the `st` on Legato's `PATH` is a release (`st version` says a `vX.Y.Z`). It checks `st` whenever it checks for itself, in the same mode:

- **Automatic** runs `st update` as soon as a newer `st` is out. It doesn't wait for agents: `st` is replaced in place, and nothing restarts.
- **Ask** shows the release in Settings › System › Updates, with **Update st to …**, and in Attention.
- **Off** never looks.

`st` downloads and checks its own release; Legato only runs `st update`. An `st` built from source is left alone, and Legato never installs `st` where there is none. A Legato built from source still keeps a release of `st` up to date.

## Chimera

Legato keeps a release of [Chimera](/legato/agent-tools/chimera/) current in the same way as `st`. It finds `chimera` on Legato's `PATH` and shows its version and state beside `st` in Settings › System › Updates:

- **Automatic** runs `chimera update` when a newer release is found, without waiting for agents.
- **Ask** offers **Update chimera to …** in Settings and an update action in Attention. Checks alone never install anything.
- **Off** disables Legato's background checks.

Chimera downloads and verifies its own release. Running agents keep the binary they started with; the next start uses the new version. A checkout build is **unmanaged** (“Not a release build, so Legato leaves it alone”): rebuild it from its checkout instead. A missing Chimera is shown as **Not installed on this server**; Legato does not install it for you.

### Chimera's own background updates

Chimera's TUI and `chimera serve` also check for updates themselves, controlled by Chimera's own `updates.mode`. Legato does not change that setting. To let Legato manage updates alone, set `updates.mode: off` in Chimera's configuration; Legato can still run `chimera update`. Turning updates off in Legato does not turn them off in Chimera.

If both background updaters stay enabled, they may both check or install; they do not share an install lock. Installs replace the binary in place without restarting agents, and an install that finds the current version already up to date does nothing. Legato sees a version installed by Chimera at its next check.

## Claude Code

Legato keeps its own copy of Claude Code, which every Claude Code agent starts, whatever its Claude account. Your own `claude` (`~/.local/bin/claude`, and how it updates itself) is never touched: Legato's copy changes version only when Legato says so.

- **Where it lives.** In `claude` under `tools/claude` in Legato's data folder, a link to the version in use, which is kept in `versions` beside it. Agents in the sandbox see that folder read-only. Agents start with Claude Code's own background updates turned off.
- **The first time.** Legato's first check after you upgrade takes a copy of the version your own native install of Claude Code runs (from `~/.local/share/claude/versions`), without downloading anything. With no native install, Claude Code shows **Not installed on this server** and agents start the `claude` on Legato's `PATH`, as before.
- **Updating.** Legato follows a release channel: `stable` by default, or `latest` (Settings › System › Updates, `updates.claude.channel`). In the same mode as Legato: **Automatic** installs a newer version at once, **Ask** offers **Update claude to …** in Settings and in Attention, **Off** never looks. Legato downloads the version from Anthropic's release server, the one the official installer uses, and checks it against the release's checksum before using it. Running agents keep the version they started with; new agents start on the new one.
- **Last known good.** The version an update replaces becomes the last known good, shown beside the version.
- **Rolling back.** When a new version misbehaves, **Roll claude back to …** switches to the last known good (`legato tools rollback claude`, or `POST /api/updates/tools/claude/rollback`). If that version is no longer on disk, Legato downloads it again. The version you rolled back from is **held back**: it isn't offered again, only a newer one is. Running agents are not restarted.
- **A version gone missing.** If the version in use disappears from Legato's folder, Claude Code shows the update as failed, and **Fetch claude … again** downloads it again.
- **Your own claude instead.** Set `updates.claude.command` to a full path, or to a command on Legato's `PATH` such as `claude`, and restart Legato. Agents then start that `claude`, shown as unmanaged; Legato never updates or rolls it back.

## Obsidian Headless (`ob`)

When Legato runs Obsidian Sync for your knowledge base (see [Knowledge base](/legato/using/knowledge/)), it runs `ob`, from the npm package `obsidian-headless`. Legato is tested with one version of it, 0.0.14, and keeps `ob` there, but only when you ask. It never bundles `ob`, and never installs or changes it on its own, even in **Automatic** mode.

- **What Settings shows.** `ob` is listed in Settings › System › Updates beside the other tools: **Not installed on this server**, **Up to date**, or off the tested version, older or newer, with **Move ob to 0.0.14**. An `ob` that npm did not install, or another `ob` before npm's on Legato's `PATH`, is shown as left alone, and Legato never changes it.
- **Moving it.** **Move ob to 0.0.14** runs `npm install -g obsidian-headless@0.0.14`, which also moves a newer `ob` back down. It needs Node 22 or newer. `legato tools update ob` does the same.
- **Attention.** While Legato runs Obsidian Sync, an `ob` off the tested version shows in Attention with the same action, in **Automatic** mode too. While Legato doesn't run Obsidian Sync, `ob` raises nothing.
- **A missing `ob`** is installed from Settings › Knowledge (**Install ob**), not from here.

`legato tools list` shows the tools Legato keeps current, and `legato tools update <name>` updates one, as Settings does. They run on the machine Legato runs on, never in an agent's sandbox.

## CodeEval

Legato also keeps [CodeEval](/legato/agent-tools/codeeval/), with its managed hook, plugin and skill, on its newest release. It has a setting of its own, `codeeval.updates` (**Settings › Agents › CodeEval**), with the same `auto`, `ask` and `off`, and looks every hour. A CodeEval installed by hand is left alone until you let Legato manage it.

## The desktop app

The desktop app updates itself from the same releases, when a release carries a new desktop build. See [The desktop app](/legato/running/desktop-app/#updates).

## The Android app

The Android app has no in-app updater; server update settings do not update the phone. Official APK publication is implemented but not yet available in production. After first publication, use Obtainium or download from an APK-bearing release. See [Android updates with Obtainium](/legato/running/devices/#android-updates-with-obtainium) for the exact settings, its 100-release discovery limit and signing/data-loss precautions.

## Limits

- Agents also run the `legato` binary, for their hooks and Legato's tools. After an update, new calls use the new binary while processes already running keep the old one, until the agent is reloaded.
- The TUI's own Attention queue does not list an update. The web UI's does.
