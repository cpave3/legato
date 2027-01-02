---
title: Legato's tools for agents
description: The MCP tools Legato gives every agent it starts, what each one does, and where you see what agents show with them.
sidebar:
  order: 50
---

Every agent that Legato starts gets a set of Legato's own tools, through an MCP server that Legato adds to the session: `legato mcp serve`. With these tools an agent can show you something better than a wall of text, read the task it works on, leave a note on it, and talk to the other agents in its worktree.

The tools work the same for [Claude Code](/legato/agent-tools/claude-code/), [Codex](/legato/agent-tools/codex/), [Chimera](/legato/agent-tools/chimera/), [Antigravity](/legato/agent-tools/antigravity/) and [Pi](/legato/agent-tools/pi/). You install nothing, and Legato writes nothing to the agent tool's own configuration.

## Turn them on or off

The tools are on by default:

```yaml
agents:
  mcp:
    enabled: true
```

With `enabled: false`, no session gets the server or the guidance about it. An agent tool reads its MCP servers when it starts, so a change applies to sessions you start, or reload, afterwards.

Each agent tool runs Legato's tools without asking you first. Legato also tells each agent to use them without being asked: Claude Code and mod-capable Chimera read the server's own instructions. Codex and legacy Chimera get the same text in their launch prompt.

## The tools

| Tool | What it does |
| --- | --- |
| `show_components` | Shows a card in the conversation, built from Legato's own parts: headings, text, figures, tables, lists, badges, progress bars, bar charts, code, images and buttons. |
| `show_card` | Shows a card of the agent's own HTML in the conversation. |
| `show_artifact` | Opens a page in the side panel beside the conversation: HTML, Markdown, or Legato's parts. |
| `show_video` | Opens a narrated video the agent made with libretto in the side panel. |
| `show_studio` | Opens a libretto studio in the side panel, where you record a video in your own voice. |
| `session_info` | Tells the agent its task ID and title, its agent tool, its swarm role and its folder. |
| `task_context` | Gives the agent its task as Markdown: the description, the linked ticket, repository details and notes. |
| `add_task_note` | Records a note on the task. |
| `knowledge_create` | Creates a page in your [knowledge base](/legato/using/knowledge/): a title, the body in Markdown, and if it wants a folder (else one for its repository, or `general`), a file name (needed when the title has a character a file name cannot, such as `:` or `?`; the title then becomes an alias) and tags. It never overwrites a page: on a name that is there, in any case, it is told the page's path and version, and to add to that page or choose another name. It answers with the page's path, its version and a link that opens it in Obsidian. |
| `knowledge_read` | Reads a page of the knowledge base by its path, in any case, with or without `.md`: its path, version, title, tags, properties and text, the pages it links to and the pages that link to it. |
| `knowledge_search` | Finds pages of the knowledge base by words, a folder and tags. Each word matches the start of a word in any form ("roll" finds "rolled" and "rollback") and without accents. A page whose title matches comes first, then its aliases, tags, headings, path and text. A tag also finds the tags under it (`inbox` finds `inbox/to-read`), and a page must have every tag given. With no words, it lists the pages in the folder or with the tags, newest first. It returns 10 pages unless asked for more, at most 50, each with its path, title, tags, when it changed, its version and a snippet of its text. |
| `knowledge_edit` | Rewrites the text of a page of the knowledge base, at the version `knowledge_read` gave, and if it wants replaces its tags. The page's other properties are kept. If the page changed since it was read, the edit is refused with the page's version and text now, and the agent makes its change again on those. |
| `knowledge_append` | Adds a section to the end of a page of the knowledge base, under a heading with the date, time and the agent's task. It needs no version and never creates a page. |
| `show_knowledge_page` | Puts a card for a knowledge page in the agent's conversation. **Open in room** opens the page in a live room with that agent. |
| `room_read`, `room_replace`, `room_replace_section`, `room_insert`, `room_delete` | Read and edit the page of a room the agent is paired with, one small change at a time, each shown in the room as it is made. |
| `for_operator` | Puts something in front of you: an action only you can do (a command, a slash command, a test in a browser, a merge), a question it asked in plain words, finished work to look at, or anything else you must see. It shows in [Attention](/legato/using/attention/#operator-items). Agents are told never to post progress. |
| `clear_for_operator` | Takes back one of the agent's items, or all of them, when they no longer apply. |
| `report_stage` | Says where the agent's work stands (exploring, planning, implementing, reviewing or finished), with a short note you see beside the stage in the agent list. Agents are asked to report each change, and a `for_operator` item of finished work counts as finished. |
| `list_peers` | Lists the other agents in the same Git worktree. |
| `message_peer` | Sends a message to one of those agents. |
| `broadcast_peers` | Sends a message to all of them, and says which ones it reached. |
| `declare_block` | Says that the agent's own card waits for something: a pull request to merge, a ticket to close, or a Legato instance to run something. Only for its own card, not for a reviewer, and only for pull requests in repositories Legato works in. Agents are asked to declare what they know, never a guess. See [Declaring what a card waits for](/legato/reference/cli/#work-items). |
| `clear_block` | Clears one that no longer holds. An agent cannot clear one you declared. The Reeve has neither tool: it declares on any card, as itself. |
| `message_reeve` | Sends a message to this Legato's [Reeve](/legato/using/reeve/), of kind `report` (what the agent did; a final status report is one) or `question` (something it needs answered). Only a question shows the agent as waiting on the Reeve. Every agent but the Reeve has it. |
| `workflow_run`, `workflow_watch` | The Reeve reads one run or subscribes to its outcomes. |
| `agent_inspect`, `agent_message` | The Reeve checks one agent slot or proposes a message to that execution. |
| `workflow_manage`, `ticket_manage` | The Reeve manages workflow definitions and Burnlite tasks through change sets. |
| `usage_report` | The Reeve compares recorded usage by run or PR. See [examples](/legato/using/reeve/#supervising-a-run). |
| `work_items` | Only for the Reeve: reads where work stands, as [Mission Control](/legato/using/mission-control/) has it. |
| `request_access` | Asks you for a credential that Legato holds. See [Credential broker](/legato/security/credential-broker/). |
| `reply_case` | Answers a case from Argus. See [Argus](/legato/integrations/argus/). |
| `page_pin_subscribe` | [Scope](/legato/using/scope/): claims a web page's origin (such as `http://localhost:5173`) for the agent, so comments you pin on its pages with Legato's browser extension come to it. One agent holds an origin at a time; the newest takes over. |
| `page_pin_unsubscribe` | Gives an origin up. |
| `page_pin_list` | Lists the pins on the agent's origins, or on one it names. |
| `page_pin_get` | Gives the agent one pin in full: your comment, the page, the element, its styles, the component that drew it when known, and a screenshot. |
| `page_pin_resolve` | Marks a pin fixed or won't fix, with a one-line note you see on the page. |

Some tools are offered only when they can work:

- The three peer tools need tmux.
- `request_access` needs credentials in the configuration.
- `reply_case` needs `integrations.argus`.
- `knowledge_create`, `knowledge_read`, `knowledge_search`, `knowledge_edit`, `knowledge_append`, `show_knowledge_page` and the `room_*` tools need a [knowledge base](/legato/using/knowledge/) set in **Settings › Knowledge**. They are offered while one is set, even when its vault cannot be reached; a call then says why. While one is set, Legato also tells each agent to search it before starting and to write up what is worth keeping. An agent gets its tools and that guidance when it starts, so an agent started before you set the knowledge base gets them when you restart it. A page an agent writes names its own task, agent tool and repository, whatever it asks.

A swarm worker's `task_context` and `add_task_note` act on the swarm's parent task, and a swarm worker cannot subscribe to a page.

A shadow run's agent (see [Evals](/legato/using/evals/#shadow-agents)) gets only the `show_` tools, `report_stage`, `session_info`, `task_context`, `knowledge_read` and `knowledge_search`, and no tools of the MCP servers you connect.

A pure eval trial's agent (see [Evals](/legato/using/evals/#what-a-trials-agent-may-do)) gets the `show_` tools, `session_info`, `task_context`, `add_task_note`, the knowledge tools on its trial's own knowledge base, `report_stage` and `message_reeve`, which a stand-in answers instead of your Reeve. It gets no operator, peer, block or access tools and no tools of the MCP servers you connect; a call of one is refused and recorded in the trial's trace.

Agents are told to subscribe the origin of a dev server they start or know of, so you rarely need to ask. A pin you send reaches the subscribing agent as one `[legato scope]` message per batch, and waits in Legato until an agent subscribes if none has.

Outside a Legato session, `legato mcp serve` offers no tools. Each call also checks that the task still has a running agent.

## What agents show you

An agent shows you something in one of two places:

- **A card** takes the place of a reply in the conversation: a comparison, a status, a small chart.
- **An artifact** opens in the side panel beside the conversation: a design, an explanation with a diagram, a report. The panel lists every artifact of the session as a tab.

Only the web UI draws cards and artifacts. See [Web UI](/legato/using/web-ui/).

### In the web UI

- On a wide screen the side panel is a column beside the conversation. Drag its left edge to resize it. On a narrow screen it is a sheet over the page.
- A new artifact from the agent you are looking at opens the panel. One from another agent is counted on that agent's entry in the sidebar.
- When an agent shows something again under the same name, the panel keeps the earlier versions. Step between them, copy the source, download the page, or remove it.
- Click an image to see it full size. The arrow keys step through the other images.
- A button in a card can put text in your message box. Nothing is sent until you send it.

### In the TUI

The TUI cannot draw cards or artifacts. In the agents view, the selected agent gets a line that counts what it has shown, with a link to it in the web UI:

```
Shown in web UI: 2 cards · 1 artifact · latest: Sync design  o open
http://localhost:3080/agents?task=fekz3ove&artifact=ui-885e1b7a26
```

Press `o` to open the link in your browser. If no browser can start, the status bar gives the address. The link needs `web.enabled`; without it the line reads `web UI is off`.

### What is safe

An agent's HTML runs in a sandboxed frame in the web UI:

- It cannot read Legato's storage, call Legato's API as you, open windows, or submit forms.
- It cannot reach the network. It can load scripts, styles, fonts and images only from the hosts in `agents.mcp.resource_domains`.
- Every frame has a **Made by the agent** label that the content cannot remove.
- A link in the frame opens only after you confirm it.

The default hosts are the common script and font CDNs:

```yaml
agents:
  mcp:
    resource_domains:
      - cdnjs.cloudflare.com
      - cdn.jsdelivr.net
      - unpkg.com
      - fonts.googleapis.com
      - fonts.gstatic.com
```

Each entry is a plain host name. A scheme, a path, a port or a wildcard fails config loading. `resource_domains: []` allows no host, so an agent's HTML must hold everything itself. Each host you allow sees your IP address when content loads from it.

Mermaid diagrams in a frame are drawn from the first allowed host that serves Mermaid: jsDelivr, then unpkg. With neither allowed, a diagram stays as its source text.

### Images

An agent can show image files from disk, such as a screenshot it took. Legato keeps its own copy of each file, so the picture stays when the file changes or goes.

- PNG, JPEG, GIF, WebP and BMP, up to 25 MiB each. SVG is refused; an agent writes SVG into its HTML.
- At most 60 images in one card or artifact.
- A task keeps the 100 images it used most recently.

### Tools of MCP servers you connect

When you connect an MCP server to Legato and allow agents to use some of its tools, those tools appear beside Legato's own, named `<server>__<tool>` (for example `notion__search`). Legato calls them for the agent with your authorization: the agent never sees a token, and it cannot sign in to the server itself.

#### Connecting a server

In **Settings › Integrations › MCP servers**:

1. Add the server: a short name (lowercase letters, digits and dashes), its address (`https://…`), and whether it uses OAuth. A server on your own network also needs its network under **Advanced**.
2. Select **Connect**. The server's consent page opens in your browser. Sign in there and allow Legato.
3. Back in Settings, check the account, authorization server and scope, then select **Confirm**. Until you confirm, Legato does not use the authorization.
4. Open **Agent access** and add rules: which tools, for agents working in which repository, and whether to ask you each time, once a session or once every 30 minutes, to allow without asking, or to refuse.

Where the consent page's answer goes depends on where you connect from:

- **In the Legato desktop app**, the app receives the answer and hands it to the Legato server it is connected to, local or remote.
- **In a browser**, Legato listens on its own computer for the answer. This works only when the browser runs on the same computer as Legato. For a remote server, use the Legato app. If the answer never arrives, the attempt expires after 10 minutes and Settings tells you so. There is no way to paste the code by hand.

The Legato app on Android cannot connect MCP servers yet.

**Disconnect** stops Legato using the server and asks the server to revoke Legato's tokens; Settings says whether it did. Turning a server off keeps its authorization. Removing it forgets the authorization and its rules.

**Burnlite.** A connection to Burnlite's MCP address (`<burnlite>/api/llm/mcp`) is also the board's [Burnlite connection](/legato/integrations/burnlite/#connect-legato-to-burnlite), and Settings says so. Both use one authorization: **Connect** here also connects the board, and connecting the board connects this. **Disconnect** here also stops the board's sync. Turning the connection off applies only to agents, so the board keeps syncing.

#### Adding a local server

Many MCP servers are programs that speak MCP on their standard input and output, such as one a repository lists in its `.mcp.json`. Legato can run such a server for your agents.

:::caution
A local server runs on the computer Legato runs on, as you, **outside any sandbox**. It can do anything you can do there. Add only servers you trust.
:::

In **Settings › Integrations › MCP servers**, choose **Local command** and give:

- **Name**: a short name, as for a remote server.
- **Command**: the program, as an absolute path (`/home/me/.local/share/mise/installs/node/24.11.1/bin/node`), or as a bare name (`node`) that Legato finds in the `PATH` you set under **Environment**, else in its own `PATH`. Legato does not read your shell's startup files, so a `node` that mise or nvm puts on your shell's `PATH` is not found unless you set `PATH`.
- **Arguments**, one per line (`tools/design/mcp.mjs`).
- **Working directory** (`~/Development/my-repo`).
- **Environment**, one `NAME=value` per line. A value `legato://name` is the secret of that name in Legato's secret store.

Select **Add**. Legato does not add the server yet: it asks you in your approvals, showing the command line, the folder and the environment. With a phone or a passkey enrolled, the approval must be signed on it. Once you allow it, the server appears in the list. Changing what a local server runs (its command, arguments, folder or environment) asks you again in the same way. Turning it off, removing it and changing its **Agent access** do not.

The [Reeve](/legato/using/reeve/) can add, change, test and remove MCP servers for you too. Each of these is a change it proposes, and it always needs your approval: no setting or rule makes one run without asking. A local server it adds asks you a second time, in the approval above. Only you can authorize a server (**Connect**).

**Test** starts the server, lists its tools, and stops it. When the server cannot start, Test says why (for example, that `node` is not in the `PATH` it searched) and shows what the server wrote to its error output.

How Legato runs a local server:

- Each agent session that calls one of its tools gets its own process, started at its first call. Listing the tools at the start of a session uses a short-lived process that exits at once, so an agent that never calls a tool starts nothing that stays.
- The process stops when the session ends, when you change, turn off or remove the server, and when Legato stops. Everything it started stops with it, including programs it started in the background, such as a browser or a development server. A helper that the server meant to share between sessions is stopped too, and the next session that needs it starts it again.
- When the process crashes, the call that was running fails, and the agent's next call starts a new process.
- The process gets only `HOME`, your user name, the locale, the time zone, the XDG folders and `PATH` from Legato's environment, then the environment you set. Legato's own tokens are not passed.
- What it writes to its error output goes to Legato's log, marked with the server's name and the session's execution.
- A sandboxed agent needs nothing of the server's: no mounts, no `node`, no browser and no ports. It calls the tools through Legato as it calls a remote server's.

- An agent sees only the tools your rules could let it use, for the repository it works in.
- Every call is checked when it is made. Turning a server off, removing a rule or ending a grant stops calls at once, even from an agent that listed the tool earlier.
- A rule that asks you shows the call in your approvals; the agent is told it waits for you.
- Agents learn of tools when their session starts. After you add a tool or a rule, start a new session or reload the agent. Legato never restarts an agent for this.
- What a server says (its tool descriptions and its results) is shown to the agent as that server's words, and links in results are never opened by Legato. Pictures in results (PNG, JPEG, GIF and WebP) reach the agent as pictures.

## Limits on what is kept

- A card or an artifact holds at most 1 MiB of text.
- A task keeps 200 cards and artifacts. Past that, the oldest go.
- An artifact keeps its newest 20 versions.
- Cards and artifacts stay until you remove them or delete the task. They are not removed when the session ends.

## Videos and studios

Videos and studios use [libretto](https://github.com/cpave3/libretto), a separate command that makes narrated videos. Legato runs without it. Install it only if you want these two tools.

- **Videos.** An agent renders a video with libretto, then calls `show_video`. You watch it in the side panel, with chapters and captions. **Ask about this moment** pauses the video and puts a description of that moment in your message box, for a question to the agent. Legato keeps MP4 and WebM files up to 1 GiB, and the 12 videos a task showed most recently. When the app or browser you use cannot play the video's format, the panel says so and offers **Download the video** in place of a player.
- **Studios.** When you want to present something in your own voice, an agent opens a studio with `show_studio`. You and the agent plan the scenes, then you record each scene with your microphone, and your camera if you like. The agent lines the video up with what you said and renders it.

You can add a comment for the agent as soon as a studio scene appears, and take it back from that scene.

A studio needs libretto on the machine that runs Legato's web server, as well as on the agent's. When it is missing or too old, `show_studio` fails and the agent tells you what to install.

## Limits

- Only the web UI draws cards and artifacts.
- A card or an artifact can propose a message. It cannot send one, call a tool, or read anything from Legato.
- A small model may ignore the guidance and answer in text.
- Legacy Chimera subagents do not get launch-only MCP tools. Chimera mods v1 carries the bundled server into subagents too; they never take over the parent's Legato connection.

MCP servers you connect have limits of their own:

- A remote server must use HTTPS (Streamable HTTP). Legato reaches no remote server on `localhost`; run such a server as a local server instead. A server on your own network needs its network named under **Advanced**.
- A local server runs outside the sandbox, on the computer Legato runs on. Legato does not run it in a sandbox of its own, and does not read a repository's `.mcp.json` for you.
- Connecting needs the Legato desktop app, or a browser on the same computer as Legato. The Android app cannot connect servers yet. There is no hosted relay, public callback address or pasted code.
- Legato registers itself with the server's authorization server. A server that offers no registration Legato can use needs a client registered for Legato by hand, with the redirect `http://127.0.0.1:<port>/callback`; enter it under **Advanced** when you add the server. Some servers allow a loopback address on any port and some do not; when the port Legato registered is taken, it registers again.
- Each Legato authorizes on its own. A worker you hand a task to does not use the main Legato's authorization.
- A tool whose input or output description uses an older JSON Schema, or refers to schemas elsewhere, is not offered. For a local server, draft-07 is accepted too, since servers built on the TypeScript MCP SDK use it.
- Legato decides whether a tool only reads from the list of read-only tools you give it, never from what the server says.
- Agents learn of tools when their session starts.

For how the server works inside, see [Agent tools on GitHub](https://github.com/cpave3/legato/blob/main/docs/ai/agent-mcp.md).
