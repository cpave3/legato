---
title: Browser extension
description: A sidebar for Legato on every page in Chrome. It shows what Legato has for the pull request or ticket you are reading and starts the workflows that can take it, imports tickets, and lets you pin comments on your own site.
sidebar:
  order: 100
---

:::caution
The browser extension is experimental. It runs in Chrome only, and you build it from source and load it unpacked.
:::

The Legato extension for Chrome is a sidebar: Chrome's side panel, with Legato in it. Click the extension's button in the toolbar to open it. It follows the tab you are on. The extension is a client of Legato's API: it starts Legato [workflows](/legato/using/workflows/) and makes no changes on GitHub or in your ticket tracker.

## The sidebar

From top to bottom:

- **The page.** What kind of page it is (a pull request, an issue, a repository, a Jira or Burnlite ticket, a Confluence page, or any other page), its title, and the values Legato read from it, such as `repo`, `pr_number`, `ticket` and `task`. A `task` is the card the page's work is on: the card that tracks a pull request, or a ticket's card. A ticket that is not on the board yet shows its `task` as **not on the board**.
- **In Legato.** The card, and the workflow runs on the page's work, newest first. Runs still going always show. Of the finished ones, only the newest shows; **N more finished** shows the rest. A review loop that holds the pull request shows here too. Click a card to open it on the board, and a run to open it in the sidebar.
- **Start a workflow.** The workflows that can take the page, in groups:
  - **Favourites on** this kind of page, in your order. See [Favourite workflows](#favourite-workflows).
  - **Ready to start**: the page fills every input the workflow needs.
  - **Needs more input**: the page fills some; the row says what it still asks for.
  - **Other workflows**: those that take nothing from the page. On a page Legato does not read, this is the whole list.

  Each row says which inputs the page fills, such as `repo, pr_number from this page`. A workflow with a run still going on the page says so, and opens that run instead. **Filter workflows** keeps those whose title, name or description hold every word you type.
- **Scope**, on a site you can pin comments on: whether pin mode is on, and how many drafts the site has. Pin mode starts on the page, with `Alt+Shift+P` or the right-click menu, so that pins get their screenshots. See [Scope](/legato/using/scope/).

The sidebar asks Legato again whenever Legato says cards, runs or agents changed, so it stays current while it is open.

## Start a workflow

Click a workflow to open its form:

- **From this page** lists the values the page fills. **Change** edits one.
- **Inputs** asks for the required inputs the page does not fill, and the inputs that have a fixed set of choices.
- **Optional inputs** folds away the rest, with their defaults.

**Start** stays off until every required input has a value. The run then opens in the sidebar. When Legato refuses the start (a review loop already holds the pull request, say), the form shows Legato's message, with a link to what holds it.

A workflow that takes a `task` on a ticket that is not on the board imports the ticket first. The form says so beside the `task` value.

## A run

A run opens on **Steps**, with its state in the web UI's words and the step it is at. It may have two more tabs:

- **Review**, when the run wrote a Markdown file, such as a review. The output named `review` is shown, else the newest Markdown file.
- **Conversation**, while the run's agent can still answer. You talk to the agent as in the web UI: what you type is sent to it, and you allow or deny what it asks. It needs an agent tool with a live connection: Chimera, or Claude Code or Codex through their bridges.

In the review and the conversation, a file and line the agent names are buttons. On a pull request, a click scrolls the page to that line in **Files changed**.

**Ask Legato**, beside **Cancel** in each inline comment form of a pull request's diff, opens the sidebar on the conversation of the agent answering on that pull request, with the file and the lines you selected in its message box. With no agent answering there, start **Discuss pull request** first.

**Open in Legato** opens the run's page in your Legato tab.

## Favourite workflows

Click the star on a workflow, in its row or its form, to keep it first on that kind of page. Favourites belong to a kind of page, not to one page: favourites on pull requests show on every pull request, and favourites on Jira tickets on every Jira ticket. On a page Legato does not read, they belong to the site.

Legato keeps them, so every browser connected to it shows the same ones. To reorder or remove them, open the extension's **Options** page: **Favourite workflows** lists each kind of page by site.

## Which workflows fit a page

Legato decides, not the extension. A value from the page fills a workflow input of the same name and type: `repo` and `pr_number` on a pull request, `repo` and `issue_number` on an issue, `repo` on a repository, `ticket` and `provider` on a ticket, `page_url`, `page_id` and `space` on a Confluence page. Inputs of type `task` and `repository` are filled by their type, whatever their names: `task` by the page's card, and `repository` by the one [repository preset](/legato/reference/configuration/) whose `repo` is the page's.

A workflow can limit the pages that offer it with `page:`. See [Workflows](/legato/using/workflows/#which-pages-offer-a-workflow).

## The toolbar button

The button opens the sidebar on any page. On a pull request or a ticket, its badge counts the runs on that page's work: amber for those that need you, else green for those going. Hover over it to read what the count is.

## Build and load it

You need Node.js 24 or later, pnpm, and Chrome 116 or later.

1. Build the extension:

   ```bash
   cd browser-extension
   pnpm install
   pnpm build
   ```

2. Open `chrome://extensions` and turn on **Developer mode**.
3. Click **Load unpacked** and choose `browser-extension/dist`.

After you build again, press the extension's reload button on `chrome://extensions`.

## Connect it to Legato

Open the extension's **Options** page (the gear in the sidebar) and fill in:

| Field | What to enter |
| --- | --- |
| **Legato URL** | Your Legato web server's origin, such as `http://localhost:3080`. |
| **Bearer token** | Legato's web token, from `legato auth token`. |

Saving asks Chrome for access to that one Legato origin and tests the connection. With TLS on, Chrome must trust Legato's certificate; see [Web server](/legato/running/web-server/).

The extension keeps the token in Chrome's local storage. Only the extension's own pages read it. It never sends the token to GitHub or puts it in a page or an address. **Clear token** removes it.

## Import tickets

The sidebar knows the ticket you are reading on the sites of the ticket providers Legato uses:

- **Jira**, when Legato is set up with your Jira site; see [Jira](/legato/integrations/jira/). A ticket page is `/browse/<KEY>`, or a board with a ticket open.
- **Burnlite**, when Legato is connected to it; see [Burnlite](/legato/integrations/burnlite/). The task or milestone open in Burnlite's drawer. A milestone imports as a card that lists its tasks; see [Import a milestone](/legato/integrations/burnlite/#import-a-milestone).

The extension learns each provider's site from Legato. You choose which sites it may read:

1. Open the extension's **Options** page.
2. Under **Ticket sites**, find the provider. Each line shows its site and **Allowed** or **Not allowed**.
3. Click **Allow** and accept Chrome's prompt.
4. Reload the provider's page.

The extension asks Legato for its providers when Chrome starts, when you save the options, and when you click **Ask Legato again**.

On a ticket that is not on the board, **In Legato** offers **Import to Legato**. The ticket is imported into the workspace Legato imports to by default, and the sidebar shows its card at once, with **Open on board**; no tab opens. When Legato is not connected to that provider, or the key is already a card from another provider, the sidebar shows Legato's message.

### Import into the desktop app

If you use the [desktop app](/legato/running/desktop-app/) with several servers, the desktop app can do the import instead, into the server you choose:

1. Open the extension's **Options** page.
2. Select **Open ticket imports in the Legato desktop app**, then **Save and test connection**.

**Import to Legato** then opens the desktop app, which asks which of its servers to import the ticket into. The first time, Chrome asks whether to open the Legato desktop app. The app must be installed and opened once, so that your system knows it opens these links.

## Confluence pages

On your Jira site, the sidebar also reads Confluence pages: `/wiki/spaces/<space>/pages/<id>/<title>`. Short links (`/wiki/x/…`) work too, once you have allowed the Jira site under **Ticket sites**, because the extension then reads the page's ID from the page itself. A Confluence page is a document, not a ticket, so the sidebar does not import it.

The sidebar offers the built-in workflow **Work from a Confluence page** (`confluence-page`) there. Its form takes the page's address, ID and space from the page and asks for your instruction, such as "Make a Jira ticket from this page". It can also take a repository or a directory when the work needs code. **Start** starts an agent with the page's link and your instruction. The agent reads the page itself with the Atlassian access it has, so it works from the page as it is now. See [Work from a Confluence page](/legato/using/workflows/#work-from-a-confluence-page).

Confluence is read only on the site of the Jira that Legato is set up with. Confluence on another site is any other page.

## Troubleshooting

- **The extension may not reach Legato yet**: save the options again and accept access to the Legato origin.
- **Legato refused the token**: enter the token again and click **Save and test connection**.
- **Legato isn't answering**: check that Legato is running and the address in the options is right. With HTTPS, Chrome must trust Legato's certificate; the sidebar says how.
- **A workflow is not offered**: check its input names and types, and its `page:` block; see [Which workflows fit a page](#which-workflows-fit-a-page). It is still listed under **Other workflows**.
- **No ticket on a ticket page**: open the options and check that **Ticket sites** lists the provider as **Allowed**. When it is not listed, check that Legato is connected to Burnlite or set up with Jira, then click **Ask Legato again**. Reload the ticket's page.
