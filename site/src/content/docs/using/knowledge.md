---
title: Knowledge base
description: Give your agents a shared set of Markdown pages, kept in an Obsidian vault you can read and edit yourself.
sidebar:
  order: 105
---

:::caution
Only part of the knowledge base is built. Agents can create, read, search, edit and append to pages, a task lists the pages it wrote, workflows can read, search and write them, and you can edit a page live in a room in the web UI.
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

### Is it working?

The top of **Settings › Knowledge** says whether the knowledge base works, read again every 30 seconds while the section is open:

| It says | What to do |
| --- | --- |
| No knowledge base. Choose a driver to give agents one. | Set **Knowledge base** to `obsidian`. |
| Set the vault's folder. | Set **Obsidian vault**. |
| The vault folder … is missing. Is its disk mounted? | Mount the disk, or correct the path. |
| The folder … is not in the vault. Check its name, or wait for Obsidian Sync to bring it. | Correct **Folder in the vault**, or create the folder in Obsidian. |
| Legato cannot write to … | Give the user Legato runs as write access to the folder. |
| 120 pages · scanned 3m ago | Nothing: it works. Before the first read of the folder it says **Not scanned yet**. |

It also says since when the folder has been unavailable, and how many [conflicted copies](#pages-written-outside-legato) Obsidian Sync has left there. Every Legato on the same data folder shows the same.

## Legato runs Obsidian Sync

On a machine with no Obsidian app, such as a headless server, Legato can keep the vault synced with Obsidian Sync itself. It runs `ob sync --continuous` from [Obsidian Headless](https://www.npmjs.com/package/obsidian-headless) (version 0.0.14) for the vault, and stops it when you turn this off. Turn it on only where neither the Obsidian app nor another sync already syncs the vault.

Set it up once, on that machine:

1. Install Obsidian Headless so that `ob` is on the `PATH` of the user Legato runs as: `npm install -g obsidian-headless@0.0.14`. It needs Node 22 or newer. You can also do this from the Knowledge card once step 4 is done (see [Installing ob](#installing-ob)).
2. Run `ob login`.
3. Run `ob sync-setup --path <vault>`, with the vault's folder written exactly as in **Obsidian vault**.
4. In **Settings › Knowledge**, turn on **Legato runs Obsidian Sync**.

Legato never runs `ob login` or `ob sync-setup`, and never stores your Obsidian password. Only one Legato on a data folder runs `ob`; when it ends, it stops `ob`, and another Legato on the same data folder takes over within a minute.

The Knowledge card says how the sync stands:

| It says | What to do |
| --- | --- |
| Obsidian Sync is running, or synced … ago | Nothing. |
| ob stopped; Legato starts it again shortly. | Nothing, unless it goes on: the line under it says how `ob` ended. Legato waits 5 seconds, then 10, and up to 5 minutes between tries. |
| Not logged in to Obsidian. | Run `ob login` on that machine, then press **Try again**. |
| Obsidian Sync is not set up for this vault. | Run `ob sync-setup --path <vault>` on that machine, then **Try again**. |
| Another sync of this vault was found: … at … | Stop the other sync (another `ob`, or the Obsidian app with the vault open), then **Try again**. See [Another sync of the vault](#another-sync-of-the-vault). |
| The other sync is gone. Press Try again to start. | Press **Try again**. |
| Obsidian Sync waits for you to confirm the Obsidian app on this machine. | Answer the question under it. See [Another sync of the vault](#another-sync-of-the-vault). |
| ob cannot sign in to Obsidian. | Legato stops `ob` after 5 minutes of this. Then run `ob login` and press **Try again**. |
| ob is not installed. | Press **Install ob**, or install it yourself (step 1), then **Try again**. |
| Obsidian Sync is stopped: … | The reason follows: the switch is off, no vault is set, or the vault folder does not exist. |

### Installing ob

While **Legato runs Obsidian Sync** is on and `ob` is not on Legato's `PATH`, the Knowledge card offers **Install ob** and shows the command it runs, `npm install -g obsidian-headless@0.0.14`. Legato installs `ob` only when you press it, and waits for npm to finish.

- Without `npm`, or with Node older than 22, the card shows only the command and that it needs Node 22 or newer: install Node, then run the command yourself.
- If npm puts `ob` in a folder that is not on Legato's `PATH`, the card names the folder: add it to the `PATH` Legato starts with, and restart Legato.
- If npm fails (often a permissions error on a system-wide npm), the card shows npm's error and the command to run by hand.

Once `ob` is installed, press **Try again**. Legato keeps `ob` on the version it was tested with only when you ask: see [Obsidian Headless](/legato/running/updates/#obsidian-headless-ob). `legato doctor` checks `ob` while the switch is on.

When the sync needs you (not logged in, not set up, another sync, not installed, stopped for failed sign-in, or waiting for you to confirm the Obsidian app), [Attention](/legato/using/attention/) shows an alert that opens **Settings › Knowledge**. It goes once the sync runs again. Turning the switch off and on also tries again.

### Another sync of the vault

Two syncs of one folder can lose or duplicate your notes, so Legato never runs `ob` on a vault that something else on this machine syncs. Before it starts `ob`, and every 30 seconds after, it looks for:

- **another `ob`** syncing the vault, or a vault that holds it;
- **the Obsidian app running** (installed natively, as a Flatpak or as a Snap) with the vault, a vault that holds it, or a vault inside it open. Legato cannot read the app's own Sync settings, so an open vault counts whether or not the app syncs it.

When it finds one, Legato does not start `ob`, or stops the one it runs, and the card says what it found and where. It does not start `ob` again by itself, even once the other sync has gone, so an app you open and close cannot make the sync stop and start: press **Try again**, or turn the switch off and on. On a system where Legato cannot check for the Obsidian app, it does not start `ob` at all.

When the Obsidian app on this machine merely knows the vault (it has opened it before, but does not have it open now), Legato asks you once before it starts `ob`. The card names each install of the app and the vault it knows, and asks you to confirm that the app will not sync the vault too. **Confirm** saves the vault as **App confirmed for this vault**, and Legato starts `ob` within seconds. It asks again if you change the vault. Confirming does not let Legato run beside the app: while the app has the vault open, Legato still does not sync it.

## Agents and the knowledge base

While a knowledge base is set, every agent Legato starts has five [tools](/legato/agent-tools/mcp-tools/) for pages: `knowledge_create`, which creates a page, `knowledge_read`, which reads one, `knowledge_search`, which finds pages, `knowledge_edit`, which rewrites the text of a page it read, and `knowledge_append`, which adds a dated section to the end of one. It also has `show_knowledge_page` and the `room_*` tools, for working on a page with you in a room (see Editing a page in a room). Each agent is also told to search the knowledge base before it starts its work, and to write up what it works out that is worth keeping. Legato never puts a page into an agent's prompt: the agent reads what it needs. An agent gets its tools and this guidance when it starts, so an agent that was running when you set the knowledge base gets them when you restart it. When the vault cannot be reached, the tools are still offered and a call says why.

## Editing a page in a room

The **Knowledge** page of the web UI lists the newest pages of the knowledge base and finds pages by the words in them. Open a page to edit it in a **room**: a live editor for the page's Markdown, with headings and emphasis styled in place, and tables and Mermaid diagrams drawn, as in Obsidian's Live Preview.

- **Everyone sees every edit at once.** Open the same page in another tab or on another device and you join the same room: each edit shows in every editor as it is made. There is one room for each page.
- **Legato saves for you.** The room saves the page to the vault 3 seconds after the edits stop, and at least every 30 seconds while they go on. The header says "Saving…", then when it was saved. A save that fails says why, and the room keeps your edits and tries again.
- **Only the text is edited.** The page's properties show above the text, read only; edit them in Obsidian. A save keeps them, and sets `updated` as every write does.
- **A change made outside the room is merged, not overwritten.** While a room is open, Legato looks at its file every second. When Obsidian, Obsidian Sync or an agent's `knowledge_edit` changes the page, the change is merged into the room beside any edits not saved yet, marked for a few seconds, and the header says "Changed outside the room · merged". Hover the marked text to see who changed it: Obsidian, or the agent that wrote it. When both sides changed the same words, both are kept next to each other, so nothing is lost; tidy the text up in the room.
- **Tables and Mermaid diagrams are drawn in place.** While the cursor is outside a table or a ` ```mermaid ` block, the room shows it drawn: a table with its header row and the Markdown in its cells, scrolling sideways when it is wide; a diagram in the app's colours. Click it, or move the cursor into it with the arrow keys, to edit its Markdown; it is drawn again when the cursor leaves. A diagram that cannot be drawn says why, with **Edit source**. A change merged from outside redraws the block; a change to a block you are editing merges into its text as any other does. Tables and diagrams inside a list, a quote or a callout stay as text, and so does a ` ```mermaid ` block until its closing fence is typed. A table is edited as text: there is no cell editor.
- **Preview** shows the page as it reads, Markdown drawn, Mermaid diagrams included; **Edit** goes back to the text.
- **Open in Obsidian** opens the page in the Obsidian app. A task's **Knowledge** tab has **Open in room** beside each page its agents wrote, paired with the task's agent.
- **Close room** saves the page, closes the room and tells its agent. A page that cannot be saved as it is (a `---` block at the top of the text, say) stays open, so you can mend it. A room nobody has open, with nothing to save, closes by itself after a day.

### Working on a page with an agent

A room is paired with one of your running agents, which edits the page while you watch. The panel at the right of the room is that agent's own conversation, the same as on its page: type to it there. On a narrow screen, **Agent** in the header opens it.

- **From an agent's card.** Ask an agent to write a page for the two of you to refine: it shows the page as a card in its conversation, and **Open in room** opens the room paired with that agent. If the room is already paired with another agent that still runs, the room asks before it moves to the new one; the agent it leaves is told it is no longer paired.
- **From the room.** **Pair with…** lists your running agents. **Start an agent** starts a new one with your default agent tool and tier, named "Refine <page>", and pairs it. When the paired agent has ended, the room offers **Resume**.
- **Point at what you mean.** Select text before you ask; the agent sees what you selected, so "rewrite this" works.
- **How the agent edits.** The paired agent changes the page one sentence, paragraph or section at a time (the `room_*` [tools](/legato/agent-tools/mcp-tools/)). Each change shows at once, marked in green for a few seconds, with the agent's cursor at its end, and **Undo** takes back the agent's last change, wherever the text has moved since. It finds the place by the text or heading, as the page is at that moment, so typing at the same time never moves its edit to the wrong place. Any other agent that writes the page with `knowledge_edit` is merged in like a change made in Obsidian.

### Talking to the agent

**Talk** in the room's header opens your microphone (it needs [dictation](/legato/reference/configuration/) on, as in Settings › Input and terminal). Speak to the paired agent as you look at the page: each time you pause, what you said goes to it, even while it is still working on your last words, and it edits the page as you watch. You never press a key to send, and you can keep talking while it edits.

- The line under the header shows the words as you speak them, then what was sent. After the agent's first edit it says how long that took from the moment you stopped speaking.
- The agent answers by changing the page, with a short written reply in its conversation. It does not speak.
- **Stop talking** closes the microphone. The desktop app's voice widget stays the Reeve's: it does not talk to the room.
- The room takes the microphone the same way dictation does: in the desktop and Android apps the app records for the page; in a browser the page needs HTTPS. When the microphone cannot start, the line says where to allow it: the site's settings in a browser, the app's settings on Android, or, in the desktop app, which recorder to install.

## Links between pages

When an agent reads a page, it also gets the page's links, each with the page it leads to, and the pages that link to it (at most 200), so it can follow related pages. Legato counts the links Obsidian draws: `[[Note]]`, `![[Note]]`, `[text](Note.md)` and `[[Note]]` in a property. A heading or block after `#` is kept apart; the link leads to the page.

Legato finds the page a link names in this order:

- `[[Note]]`, a name alone: the page of that name anywhere in the knowledge base. With several, the one in the linking page's own folder, else the one with the shortest path; two of the same length leave the link unresolved.
- `[[sub/Note]]`: from the top of the vault, then from the linking page's folder, then any page whose path ends in `sub/Note.md`.
- `[[/sub/Note]]` only from the top of the vault; `[[./Note]]` and `[[../Note]]` only from the linking page's folder.

A link to a page in the vault but outside the knowledge base's folder is unresolved: Legato does not serve that page. When you create a page that a link was waiting for, the link leads to it at once, and a page you delete in Obsidian leaves the links to it unresolved after Legato next reads the vault.

Obsidian does not say how it chooses between pages of the same name, so for such a link Legato may pick a different page from the one Obsidian opens. On macOS, where file names ignore case, a link to a file outside the knowledge base's folder may be counted differently.

## Workflows and the knowledge base

A workflow reads a page with the `knowledge.read` step and finds pages with `knowledge.search`. See [Reading the knowledge base](/legato/using/workflows/#reading-the-knowledge-base). It writes pages without an agent with `knowledge.write`: it creates a page, adds a dated section to one, or replaces one's text. A step that is retried never writes twice. See [Writing to the knowledge base](/legato/using/workflows/#writing-to-the-knowledge-base).

## Searching

`knowledge_search` finds pages by words, a folder and tags:

- Each word matches the start of a word, in any form of it and without accents: "roll" finds "rolled" and "rollback", "cafe" finds "café". A page must match every word.
- A page whose title matches comes first, then one whose aliases match, then its tags, headings, path or text.
- A folder takes the pages in it and in the folders under it: `projects` finds `projects/a/b.md` but not `projects2/x.md`.
- A tag also finds the tags nested under it: `inbox` finds a page tagged `inbox/to-read` but not one tagged `inboxes`. With several tags, a page must have them all.
- With no words, the folder and tags list their pages, newest first.

Search finds the pages Legato has written and the pages you write in Obsidian, or that Obsidian Sync brings from another machine, once Legato has read the vault again (see [Pages written outside Legato](#pages-written-outside-legato)).

## Evals and the knowledge base

An [eval](/legato/using/evals/) that runs its subject on its own cases gives each trial a knowledge base of its own: a folder in Legato's data folder, holding only the pages the case seeds. The trial's agent reads, searches and writes that folder, never your vault. Your vault's pages and the trial's are indexed apart, so reading your vault again never drops a trial's pages, and a trial's never drops yours. The folder and its index go when the trial ends.

## Pages written outside Legato

Legato reads the knowledge root again every 30 seconds and indexes the pages that are new, changed or gone. A search also reads it first when the last read is more than 10 seconds old, for at most 2 seconds, so a page you saved a moment ago is usually found at once. Reading a page by its path always gives the file as it is on disk.

- Only one Legato process on a data folder reads the vault on a timer. When it stops, another takes over within a minute.
- If the vault or the folder cannot be reached (an unmounted disk, a renamed folder), Legato keeps every page in its index, searches refuse with the reason, and the index catches up when the folder is back.
- When you change the vault or the folder, searches find only the new folder's pages, from the next read of it. A record of each write Legato made is kept.
- Obsidian Sync's conflicted copies, named `Plan (Conflicted copy laptop 202612051403).md`, are indexed as pages of their own, and a search marks them as conflicted so an agent can tell you. Merge the copy into the original in Obsidian and delete it.
- Folders whose names start with a dot (`.obsidian`, `.trash`), links and pages over 1 MiB are never indexed.

## What a page looks like

A page is a Markdown file. A page of the same name already there, in any case, is never overwritten: the writer is told to edit it, append to it or choose another name.

### Folders

The writer can name a folder of the knowledge root. When it names none, the page goes into a folder for the repository the agent works in, `<owner>/<name>/`, such as `cpave3/legato/`. Legato finds the repository from the agent's job clone, else its card's repository, else the `origin` remote of the folder the agent works in (`git@github.com:o/r.git` gives `o/r/`). It reads `origin` from git's own files, and does not apply `insteadOf` or `include` settings. With no repository, or one whose name cannot be a folder (such as `owner/.github`), the page goes into `general/`.

The repository's name is kept as written. If a folder of that name exists in another case, such as `Owner/Repo/`, Legato uses it rather than make a second one.

### Names and aliases

The page's file name is the name the writer gives it, or else its title, as typed. A name is one part, with none of `/ \ : * ? " < > |`, no control characters, not starting with a dot, not starting or ending with a space and not ending with a dot, and at most 120 characters. These keep the vault syncable to every system Obsidian runs on.

A title such as "Why: rollback?" cannot be a file name, so the writer must give a name too, such as "Why rollback". The title then goes into the page's `aliases`, so Obsidian shows and links the page by it, and search finds it there. Legato never renames a page or changes its aliases after it is created.

Each page Legato writes starts with properties that Obsidian shows. The writer gives the text below them only: a text that opens with a `---` … `---` block of its own is refused, and tags go in the tags argument. A `---` line alone at the top, with no second one, is a horizontal rule and is accepted.

```yaml
---
created: 2026-12-05T14:03:00
updated: 2026-12-05T14:03:00
tags:
  - deploy
aliases:
  - 'Why: rollback?'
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
- `aliases` holds the title, when the page has a name of its own.
- `legato` says which Legato, task, agent and repository wrote the page first, and which wrote it last. A workflow writes its run and step instead of an agent.

Legato also keeps an index of the pages it writes in its database, and a record of each write and who made it.

## Edits and appends

An agent that edits a page sends the page's new text with the version it read. If the page changed since, because you edited it in Obsidian (even a property alone) or another agent wrote it, the edit is refused and the agent is given the page as it is now, to make its change again. Nothing you wrote is overwritten.

An edit replaces the text below the properties and keeps every property, including those you added, with their order and comments. Legato changes only `updated` and `legato.updated_by`, and `tags` when the agent gives new ones.

An append adds a section to the end of a page that exists, under a heading with the date, the time and the agent's task:

```markdown
## 2026-12-06 09:30 · k3j9x2ab

Deployed v2 to production.
```

An append never creates a page. A page whose line endings are Windows-style (CRLF) keeps them.

Legato will not edit or append to a page whose properties it cannot read (YAML that does not parse): fix them in Obsidian first. A page made in Obsidian, with no properties, gets `updated` and `legato.updated_by` on its first edit, and no `created`.

## A task's pages

A task's detail on the board has a **Knowledge** tab once its agents or workflow runs have written a page. It lists each page they wrote, the most recent first, with each write under it: create, edit, append or replace, when, and who (the agent tool, or the workflow run and its step, which links to the run). **Open in Obsidian** opens the page in your vault. The tab updates as the task's agents write.

A page that is no longer where it was written, because you moved, renamed or deleted it in Obsidian, or because you have since pointed the knowledge base at another vault or folder, is marked **Moved or deleted**, with no link: Legato does not look for where it went. When the vault cannot be reached, the tab is not shown.

## Limits

- One vault, or one folder in it, per Legato.
- A page written through Legato is at most 1 MiB (1,048,576 bytes), properties included. A create, edit or append that would make it larger is refused, and the page is left as it was. Legato does not limit the pages you write in Obsidian, but it does not index or read one over 1 MiB.
- Legato reads and writes only `.md` files under the knowledge root, and never follows a link out of it.
- Nothing in Legato deletes a page.
- Legato indexes an Obsidian Sync conflicted copy as a page of its own, marks it as a conflicted copy in `knowledge_search` results, and counts the conflicted copies in **Settings › Knowledge**.
- Each Legato, such as a [worker instance](/legato/running/instances/), has its own knowledge base setting and indexes its own copy of the vault. Nothing about the knowledge base goes with a [handoff](/legato/using/handoff/), and an agent on a worker with no knowledge base has no knowledge tools.
- Detecting a Snap Obsidian rests on Obsidian's shipped code and has not been confirmed on a real install.
- When Legato runs Obsidian Sync, it looks for another `ob` on the vault and on the folders that hold it, not on vaults inside it, and passes over a folder above the vault that it cannot look into.

### Obsidian Sync

These limits are Obsidian Sync's, the service that syncs your vault between machines, not Legato's. See [Obsidian Sync](https://obsidian.md/help/sync) in Obsidian's help, and its [troubleshooting page](https://obsidian.md/help/sync/troubleshoot) for conflicts.

- **The same new page on two machines.** When a page is created at the same path on two machines and Sync downloads the other machine's page within a couple of minutes, Sync keeps the remote page and drops the local one, with no merge. You can get the local text back with Obsidian's File recovery.
- **Edits on two machines at once.** Sync merges them, which can duplicate text. With Sync's conflict resolution set to create a conflict file, Sync keeps the remote version and writes the local changes to a file named `<page> (Conflicted copy <device> <YYYYMMDDHHMM>).md` instead.
- **Size.** On Sync Standard, files over 5 MB are not synced. Sync Plus allows files up to 200 MB.

See the [configuration reference](/legato/reference/configuration/#knowledge) for each setting.
