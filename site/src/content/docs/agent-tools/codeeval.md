---
title: CodeEval
description: Legato installs CodeEval from its GitHub releases and keeps it current, with its managed hook, plugin and skill, which always move together.
sidebar:
  order: 69
---

[CodeEval](https://github.com/cpave3/code-analyzer) measures the structure of a change. Agents meet it as a [managed hook](/legato/agent-tools/managed-hooks/) that checks their changes when they end a turn, as a [plugin](/legato/agent-tools/plugins/) that shows the report on demand, and as a [skill](/legato/agent-tools/skills/) that tells them how to fix what it finds. Legato installs all of it from CodeEval's GitHub releases and keeps it current, on every machine on its own: a worker applies its own setting and updates itself.

## Where it goes

```text
~/.local/share/codeeval/
  0.11.0/                  a release: codeeval, legato-hook/, legato-plugin/, SKILL.md
  0.10.0/                  the one before it, for a rollback
  current -> 0.11.0        what the hook, the plugin and sandboxes use
~/.legato/managed-hooks/codeeval    -> ~/.local/share/codeeval/current/legato-hook
~/.legato/plugins/codeeval          -> ~/.local/share/codeeval/current/legato-plugin
~/.legato/skills/codeeval-complexity -> ~/.local/share/codeeval/current/legato-skill
```

The hook, the plugin and the skill are links through `current`, so an update moves all of them at once, with the binary: they never disagree. They keep their names, so switching the hook or the plugin off in Settings still holds after an update.

An agent keeps the version it started with: its hook is given the folder `current` led to when it started, and Legato never removes a version an agent still uses. A hook that starts while `current` is switched reads either the old version or the new one, in full.

Legato keeps the version in use and the one before it, and removes older ones it installed. It never removes a folder it did not install.

## Updates

Set **Install CodeEval releases** in **Settings › Agents › CodeEval** (`codeeval.updates`):

- **ask** (the default): Legato looks for a release at start and every hour, and once it manages CodeEval, Attention says "CodeEval 0.12.0 is available", with **Update CodeEval**. Where CodeEval is not installed, the card in Settings offers it.
- **auto**: Legato installs a new release within the hour, and the first one where there is none.
- **off**: Legato never looks.

Before switching, Legato checks the new version: `codeeval version` must name it, `codeeval analyze` must pass on a one-file repository, and its hook and plugin must be ones Legato can use. If any of that fails, Legato stays on the version it has, removes the new one, and Attention says "Installing CodeEval 0.12.0 failed" with **Try again**. In auto mode it does not try that release again for a day.

The card in **Settings › Agents › CodeEval** shows the installed version, the latest release, the update setting, the last check and the last error, with **Check now**, **Update**, and **Roll back to** the version before. A rollback holds back the version it leaves: it is not installed again until a newer one is out.

From a terminal:

```bash
legato codeeval status                 # check, and say where it stands
legato codeeval install                # the latest release
legato codeeval install --version 0.10.0
legato codeeval update                 # the latest, when it is newer
legato codeeval rollback
```

## A CodeEval you installed by hand

If `current`, the hook, the plugin or the skill is something Legato did not put there (a link into a checkout, say), Legato changes none of it. Settings says "CodeEval is installed by hand, so Legato leaves it alone" and where each part leads. Press **Let Legato manage it**, or run `legato codeeval manage`, to install the latest release in its place: links are replaced, and a folder in the way is moved aside beside itself (as `.<name>.replaced-<time>-<random>`, such as `.codeeval.replaced-20261211T004100Z-a1b2c3`), never deleted.

## Your own build

To try a CodeEval that is not released, pin it:

```bash
legato codeeval pin ~/Projects/code-evaluator/dist
legato codeeval unpin
```

The folder needs a `codeeval` binary, and `legato-hook/` and `legato-plugin/` for the hook and plugin to follow it. While pinned, updates and **Let Legato manage it** leave CodeEval alone. `unpin` points `current` back where it led before (a folder the pin moved aside is put back). The Reeve never pins a build: it asks you to.

## Security

Legato installs only releases of `cpave3/code-analyzer`, never from an address in your configuration, and downloads over HTTPS only. It checks the tarball against the release's `checksums.txt` before it unpacks anything, and refuses one that does not match, or that holds anything but plain files and folders. It runs nothing from a release before that check.

The checksum proves the tarball is the one the release lists. It does not prove who made the release: anyone who can publish a release of the repository can publish a matching checksum.

## Platforms

CodeEval publishes builds for Linux (x86-64 and ARM) and macOS on Apple silicon. On another platform, such as an Intel Mac, Settings says there is no build, and you install CodeEval by hand.
