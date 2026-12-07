---
title: Knowledge base
description: Give your agents a shared set of Markdown pages, kept in an Obsidian vault you can read and edit yourself.
sidebar:
  order: 105
---

:::caution
Only part of the knowledge base is built. Agents can create pages and read them; searching, editing and appending, and workflow steps, come in a later release.
:::

The knowledge base is a set of Markdown pages that your agents and workflows write and read: how a system works, how you deploy, what a past investigation found. Legato keeps the pages in an Obsidian vault on your machine, or in a folder of one, so you can read, link and edit them in Obsidian like any other note.

It is not [Learn](/legato/using/learn/), which keeps short lessons you approve, and it is not a task's notes, which belong to one card. A page belongs to no task and stays until you delete it in Obsidian.

## Setting it up

1. Open **Settings › Knowledge** in the web UI.
2. Set **Knowledge base** to `obsidian`.
3. Set **Obsidian vault** to the vault's folder on this machine, such as `~/Notes`. Legato never creates the vault: make it in Obsidian first.
4. If you want the pages in one folder of the vault, set **Folder in the vault**, such as `Legato`. The folder must exist. Empty uses the whole vault.

Each change applies at the next use, with no restart. You can also set them in `config.yaml`, which pins them:

```yaml
knowledge:
  driver: obsidian
  obsidian:
    vault: ~/Notes
    folder: Legato
```

The vault cannot be Legato's data folder, hold it, or lie inside it. Legato refuses such a vault when it is used.

## Agents and the knowledge base

While a knowledge base is set, every agent Legato starts has two [tools](/legato/agent-tools/mcp-tools/): `knowledge_create`, which creates a page, and `knowledge_read`, which reads one. An agent gets its tools when it starts, so an agent that was running when you set the knowledge base gets them when you restart it. When the vault cannot be reached, the tools are still offered and a call says why.

## What a page looks like

A page is a Markdown file. Legato puts it in a folder of the knowledge root, `general/` unless the writer names another, under the name the writer gives it, as typed. A page of the same name already there, in any case, is never overwritten: the writer is told to edit it, append to it or choose another name.

Each page Legato writes starts with properties that Obsidian shows:

```yaml
---
created: 2026-12-05T14:03:00
updated: 2026-12-05T14:03:00
tags:
  - deploy
legato:
  created_by:
    instance: 6f1c…
    task: k3j9x2ab
    execution: ex-…
    agent_tool: claude-code
    repo: owner/name
  updated_by:
    instance: 6f1c…
---

How we deploy the API.
```

- `created` and `updated` are local time, in Obsidian's date-and-time form.
- `tags` are the page's tags, without `#`.
- `legato` says which Legato, task, agent and repository wrote the page first, and which wrote it last. A workflow writes its run and step instead of an agent.

Legato also keeps an index of the pages it writes in its database, and a record of each write and who made it.

## Limits

- One vault, or one folder in it, per Legato.
- A page is at most 1 MiB.
- Legato reads and writes only `.md` files under the knowledge root, and never follows a link out of it.
- Nothing in Legato deletes a page.

See the [configuration reference](/legato/reference/configuration/#knowledge) for each setting.
