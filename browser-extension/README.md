# Legato Chrome extension

A local Manifest V3 extension. Its one home is a **sidebar** (Chrome's side panel), which the toolbar button opens on every page (LEG-795). The sidebar:

- shows what the page is (a GitHub pull request, issue or repository, a Jira or Burnlite ticket, a Confluence page, or any other page) and the values Legato read from it;
- lists what Legato has for it: the card its work is on, the runs on that work, and the review loop holding a pull request;
- offers the workflows that can take the page, as Legato matches them (`GET /api/page`), favourites first, and starts them from a form that fills the page's values;
- opens a run with its steps, its Markdown review and a conversation with its agent;
- imports a ticket that is not on the board, in place;
- shows how Scope stands on your own site (pin mode starts on the page, from its shortcut or the right-click menu).

It also adds **Ask Legato** to GitHub's inline comment forms, lets you pin comments on your own site (**Scope**), and reuses Chrome's last active Legato tab for marked Stream Deck navigation when it is in the same Chrome window.

The extension is an external API client. It names no workflow and does not make GitHub API changes: which workflows fit a page is Legato's answer.

## Build and install

Requirements: Node.js 24+ and pnpm.

```bash
cd browser-extension
pnpm install
pnpm test
pnpm build
```

Then open `chrome://extensions`, enable **Developer mode**, select **Load unpacked**, and choose `browser-extension/dist`.

After rebuilding, use the extension page's reload button. This project does not automate Chrome or OpenDeck acceptance testing.

## Configure

Open the extension's **Options** page (the gear in the sidebar) and enter:

- **Legato URL**: one HTTP(S) origin, such as `http://localhost:3080`;
- **Bearer token**: the token from Legato's data directory when server authentication is enabled.

Saving requests access to that exact Legato origin and tests authenticated workflow discovery. Chrome displays broad HTTP/HTTPS capability because Manifest V3 optional host permissions must declare the origins that may later be requested; the extension requests and retains only the configured origin at runtime.

Below the form, **Favourite workflows** lists every kind of page Legato reads, by site, with its favourites to reorder (↑ ↓) or remove; **Ticket sites** lists the ticket providers Legato reports and whether the extension may use each one's site (see Ticket import); **Scope sites** lists the sites Scope runs on.

An older extension's workflow names, input names and review output key are ignored: `normalizeConfig` keeps only the address, the token and the desktop import switch.

The token is stored in `chrome.storage.local`, not sync storage. Only extension-owned contexts (the options page, the sidebar and the service worker) read it. Content scripts and page code cannot access it. It is never sent to GitHub, inserted into a page, included in navigation URLs, or logged. Use **Clear token** to remove it.

## The sidebar

`sidepanel.html` loads `src/sidepanel.ts`, which follows the active tab of its window and asks Legato `GET /api/page?url=<the tab's address>[&key=<ticket key>]`. On a ticket site, the ticket content script answers `legato:pageKey` with the key the page shows (Burnlite's open drawer), and sends `legato:pageKeyChanged` when it changes. `src/sidebar-view.ts` draws the answer from the sidebar's state, with elements only (never HTML from Legato's or a page's text); `src/page-model.ts` holds what is decided about it (groups, the launch form, a run's state, the badge), reusing the web UI's `runState`, `runSummary`, `stepSegments` and `stepMark` (`web/src/lib/workflowView.ts`).

The sidebar opens Legato's WebSocket (`/ws?token=…`) and asks again, debounced, on `cards_changed`, `workflow_changed`, `agents_changed`, `attention_changed` and `work_items_changed`. It reconnects after a drop.

### Which workflows a page offers

Legato decides (`service.FitWorkflow`): a page value fills an input of its name whose type takes it, and `task` and `repository` inputs are filled by type. A workflow's `page:` block limits the kinds of page that fill it (`page: {kinds: [github.pr]}`) or keeps it off pages (`page: {off: true}`). The sidebar groups them: **Favourites on** the kind of page, **Ready to start**, **Needs more input**, and the rest under **Other workflows** (the whole list, open, on a page with no values). A workflow with a run still going on the page opens that run instead of its form. The filter keeps those whose title, name or description hold every word.

### Launching

A workflow's form shows **From this page** (each value with **Change**), then **Inputs**: the required inputs the page does not fill and those with choices, and **Optional inputs** folded. **Start** is off until every required input has a value, and sends the page's values, what was typed, and optional inputs only when given. A `task` the page fills that is not on the board (a ticket's pending card) is imported first (`POST /api/remote/import`), unless the operator named another task. A run Legato refuses at once is read as the web UI's start dialog reads it (`refusalOf`): its failed step's error and `error_link`, such as `review_loop_active` with the loop that holds the pull request.

There is no confirmation step besides the form: its values are what the bubble used to show on its second click.

### A run

A run opens on **Steps** (`GET /api/workflow-runs/{id}`, polled every four seconds while it is open). **Review** appears when it has a `text/markdown` artifact: the output keyed `review`, else the newest. **Conversation** appears while the run's task may have a live agent (a `task_id`, the run not ended): it follows the agent over the WebSocket as the web UI's native panel does (`src/discussion-session.ts`: the snapshot from `/api/agents/<task>/chimera/snapshot`, then `subscribe_agent` events reduced by `web/src/lib/nativeAgentSync.ts`); what you type is `agent_message` (queued while it works) and a permission request is answered with `agent_permission`. A run that needs you opens on its conversation.

Markdown is treated as untrusted agent output: rendered with bundled dependencies, sanitized before insertion, without scripts, forms, frames or remote media, and with only hardened HTTP(S) links. No renderer or script is loaded from a CDN.

### Asking about lines of the diff

Each inline comment form in a pull request's diff (click a line number, or drag across several) gets an **Ask Legato** button beside **Cancel**. It opens the sidebar (`openReviewPanel`, answered in the click with `chrome.sidePanel.open`) and keeps the file and lines in the tab's session storage: ``In `path/to/file.cs`, lines 104–109: ``. Lines on the base side say so (`of the base (before this PR)`). The file comes from the diff table's `aria-label`; the range from the address GitHub keeps for a selection (`#diff-<file>R104-R109`), or the form's own line when the address names no range ending there. The sidebar puts the text in the message box of the newest run on the page whose agent may answer, on its **Conversation**; with none, it says to start one and keeps the text for the next conversation opened. The comment form is left as it was.

### Going to a file the agent cites

In the review and in the agent's replies, a file with a line is a button: `` `path/to/file.cs:104` ``, a range (`:47-53`, `:59–60`), GitHub's `#L12`, or the same in plain text. A file in inline code with a folder and no line is one too. On a pull request, a click shows that place in the tab: the page goes to **Files changed** (by GitHub's own tab, or by loading it), the file is revealed through the file tree, expanded or loaded when collapsed or large, and the line is scrolled to the middle and flashed. Agents often cite a file by its name alone, or by its full path in their worktree: the page matches either against the PR's files, and says so when a name fits more than one. A file the PR does not change, or a line outside the diff, gets a message at the foot of the sidebar. The jump code is `src/content/pr-jump.ts`; the `scripting` permission lets the sidebar put the page script into a PR tab that was open before the extension was reloaded.

### Favourite workflows

The star on a workflow's row or form adds it to, or takes it from, the favourites of the page's kind (`PUT /api/page-favorites/{kind}`), which Legato keeps per kind (`github.pr`, `jira.issue`, `site:<host>`, ...). The Options page lists them by site (`GET /api/page-favorites`).

### The badge

The service worker keeps a badge on each tab (`pageBadge` from the sidebar, and on its own, when a GitHub or ticket page loads, `GET /api/page` once): amber, the runs on the page's work that need you; else green, those going; else none. Its tooltip says what the count is.

The extension requires Chrome 116+ for `sidePanel.open()` in a user gesture. The toolbar button opens the sidebar through `chrome.sidePanel.setPanelBehavior({ openPanelOnActionClick: true })`.

## Look

The sidebar, Ask Legato and Scope's overlay follow the web app's new look: its `lw-` colours (a solid surface, one violet accent, green and red for success and failure) and Geist. The extension carries its own copy of Geist (`public/fonts`, SIL Open Font License) and adds it to the page under its own names (`Legato Geist`), so a site's own type is never changed; where a page refuses the fonts, they fall back to the system's.

## Ticket import (Jira and Burnlite)

The extension has no ticket site of its own. It asks Legato (`GET /api/ticket-providers`) for the connected providers that have a site: each one's `name`, `label`, `web_origin` and `key_pattern`. It stores the list in `chrome.storage.local` (`ticketProviders`) and, for each provider whose origin the person has allowed, registers the content script `tickets.js` there with `chrome.scripting.registerContentScripts` (id `legato-tickets-<name>`, `persistAcrossSessions`). A script whose provider moved is updated; one whose provider is gone or no longer allowed is unregistered. The service worker does this when it is installed or Chrome starts, when a host permission is added or removed (from the stored list, without asking Legato), and when the options page asks: on load, after a save, and from **Ask Legato again**. `src/ticket-sites.ts` holds the logic.

The options page lists the sites under **Ticket sites** with **Allowed** or **Not allowed**. **Allow** asks Chrome for that one origin (`chrome.permissions.request`, from the click) and then re-registers. `optional_host_permissions` already covers any http(s) origin.

On a page, `tickets.js` (`src/content/tickets.ts`) finds the provider whose `web_origin` is the page's origin and reads the key; it draws nothing. It answers the sidebar's `legato:pageKey` with it and sends `legato:pageKeyChanged` when it changes. Legato reads the same keys from the address itself (`service.ReadPage`); the script's key matters where the address has none:

- **Jira**: `/browse/<KEY>`, uppercased. Under `/wiki/` on a Jira site, the Confluence page's ID instead (`confluencePageId`, LEG-1104): from `/wiki/spaces/<space>/pages/[edit-v2/]<id>/…`, else from the page's `<meta name="ajs-page-id">` (a short link, `/wiki/x/<code>`). It is not checked against `key_pattern`. Legato reads such a page as `confluence.page`, a document that is never imported, and offers it the workflows that take its values (a user workflow can declare `page: {kinds: [confluence.page]}`).
- **Burnlite**: the open task or milestone drawer's `[data-testid="task-drawer"] [data-testid="item-key"]` or `[data-testid="milestone-drawer"] [data-testid="item-key"]` (a key link `/<KEY>` redirects to a project page with the drawer open). A milestone's key is from the same series as task keys, and Legato imports it as a card that lists the milestone's tasks. The sidebar is its own document, so using it never closes Burnlite's drawer, which is a Radix modal that closes on a press outside it.

A key counts only when it matches the provider's `key_pattern` (a Confluence page ID excepted).

On a ticket that is not on the board, the sidebar's **Import to Legato** imports it through `POST /api/remote/import` with `{ticket_id, provider}`, in place: no tab opens. The request omits `workspace_id`, so the Legato server's configured default import workspace applies. The sidebar asks Legato for the page again (and `cards_changed` would make it), so the card shows under **In Legato**; a notice offers **Open on board** (`/board?highlight_task=<id>`). Legato answers `503` when that provider is not connected and `409` when the key is already a task from another provider; the sidebar shows Legato's message, and for `409` a link to that task.

The fonts of Ask Legato and Scope's overlay are web-accessible from any site (`use_dynamic_url`), since a provider's site is not known when the extension is built.

With **Open ticket imports in the Legato desktop app** (`openImportsInDesktop`, off unless chosen), **Import to Legato** does not call Legato: it opens `legato-desktop://import?provider=<provider>&key=<KEY>` with a link click in the sidebar. The desktop app reads it, asks which server, and imports there (see `docs/ai/desktop.md` § Links from the system).

## Scope: pins on your own site

Scope lets you point at elements of a site you are building (a dev server such as `http://localhost:5173`, or a staging site), write what should change, and send the comments to Legato as one batch for an agent to act on. Each pin carries what an agent needs to find and judge the element: the page, selectors for it, its styles and a screenshot.

### Allowing a site

Scope is off everywhere until you allow a site, one origin at a time:

1. Open a page of the site.
2. Press Scope's shortcut (`Alt+Shift+P` unless you change it at `chrome://extensions/shortcuts`; the command `scope-pin-mode`), or right-click the page and choose **Scope: turn pin mode on or off** (the context menu item `scope-pin-mode`, on http(s) pages).
3. Chrome asks for access to that one origin (`http://localhost:5173/*`). Allow it.

The extension stores the origin in `chrome.storage.local` (`scopeOrigins`) and registers the content script `scope.js` there with `chrome.scripting.registerContentScripts` (id `legato-scope-<origin>`, `persistAcrossSessions`), so it runs on every page of the site from then on; a tab that was already open gets the script at once. The registrations are reconciled as the ticket sites' are (`src/scope-origins.ts`): when the extension is installed or Chrome starts, and when a host permission is added or removed. An origin whose access was removed in Chrome stays listed but gets no script. Several sites may be allowed. Allowing a new site also turns pin mode on. Chrome's match patterns ignore the port, so a script registered for `http://localhost` also lands on `http://localhost:3000`; there it stays idle, and the shortcut or the menu there allows that origin and starts pin mode without a reload.

The options page lists the sites under **Scope sites**, each with **Remove**: Remove unregisters the script and gives Chrome's access back, unless the extension still needs that origin for Legato itself or for a ticket site. A site's drafts stay in storage.

The toolbar button opens the sidebar (`openPanelOnActionClick`), which stops `chrome.action.onClicked` from firing, so Scope has a command of its own and a context-menu item (`contextMenus`, created on install); both grant `activeTab`, which a pin's screenshot needs, as the button did. A click in the sidebar grants none, so the sidebar starts nothing: its Scope section shows whether pin mode is on (the content script answers `scopePinState`, through the service worker's `scopePanel`), how many drafts the site has, and how to start pin mode on the page. When the shortcut or the menu cannot act (the page is not http(s), access was refused, the page could not be reached) the button's badge shows `!` and its tooltip says why. The drafts and sent pins stay in the on-page tray (see Pin mode).

### Pin mode

On an allowed site, the button (or shortcut) toggles pin mode. **Esc** leaves it. In pin mode:

- the element under the pointer is outlined;
- a click places a numbered marker on that element and opens a comment box; **Save** (or Ctrl/⌘+Enter) keeps the pin as a draft, **Cancel** drops it;
- the page's own handlers do not hear the presses and clicks: the overlay listens on `window` in the capture phase and calls `preventDefault` and `stopImmediatePropagation` on `pointerdown`, `mousedown`, `pointerup`, `mouseup`, `click`, `dblclick` and `auxclick`. A page listener added to `window` in the capture phase before the overlay's still runs first.

The overlay lives in a closed shadow root (`<legato-scope>`), so the site's CSS does not reach it, and is drawn in the web app's `lw-` colours and Geist, like the sidebar. Its own presses are kept from the page, so a site's modal does not close under it. While a pin's context is captured, the overlay is hidden, so it is not in the screenshot.

A marker follows its element as the page scrolls and resizes. After a reload, a draft's element is found again from its selectors and text (`locateTarget`: a selector whose element still has the pin's text, else the one element with that text, else the first selector that matches one element). When none is found, the marker stays at the pin's saved place on the page, dashed and grey, marked lost; it is looked for again whenever the page changes.

The **Scope** tray (bottom right) lists the site's drafts across its pages, with the page of each; edit a comment there, or **Delete** a draft. Click a marker to edit or delete its draft on the page. The tray collapses with its arrow. It shows while pin mode is on, or while there are drafts or sent pins.

### What a pin records

- **Page**: address, title, viewport, scroll, device pixel ratio.
- **Target**: selector candidates, stablest first, each checked to match exactly that one element: a test ID (`data-testid`, `data-test-id`, `data-test`, `data-cy`, `data-qa`), the `id`, role and accessible name (written `role=button[name="Save"]`), a class combination unique on the page (`button.btn-primary`), and last the `nth-child` path from `body`. Also a text snippet (200 characters at most) and the element's box in page coordinates.
- **Styles**: about thirty computed properties that explain most visual bugs (box, layout, colour, type), keeping only values that differ from the browser's default for that tag, read from a fresh element of the same tag in an empty iframe of the overlay's own; the class list; the inline style; the parent's layout (`display`, `position`, flex and grid properties, `gap`, `overflow`, ...).
- **Screenshot**: the service worker captures the visible tab (`chrome.tabs.captureVisibleTab`), crops it around the element with a 24-pixel margin, outlines the element, scales it to at most 1024 pixels wide and encodes a JPEG, lowering the quality and then the size until it is within 500 KB. The crop reads the ratio from the picture, so the pixel ratio and page zoom both count, and it stops at the edges of the visible page. Without a visible part of the element, the pin has no screenshot. Chrome lets an extension capture a tab only with the `activeTab` permission (or access to every site, which the extension does not ask for): the access you gave the site is not enough. `activeTab` is given for a page when you use Scope's shortcut there, which is how pin mode starts. When Chrome refuses (pin mode was turned on from the tray or the sidebar, say), the pin is kept without a screenshot and the tray says why: press the shortcut on the page, then pin again.
- **Source**: the component that drew the element, on a React 18 or 19 development build served by Vite: `{name, file, line, column, owners, confidence}`, with confidence `exact` (file and line), `file-only`, `name-only` (a production build: names only, often minified) or `none`, which is left out of the pin. When the pin is placed, the content script marks the element with `data-legato-scope-probe` and asks the service worker, which runs `scope-source.js` in the page's MAIN world (`chrome.scripting.executeScript`, `world: "MAIN"`); that script reads the element's current React fibre with [bippy](https://github.com/aidenybai/bippy)'s helpers (no DevTools hook is installed, and no script runs at `document_start`): the component's name, its owners (nearest first, at most six), and raw frames: React 19's `_debugStack` (the stack when the JSX ran) or React 18's `_debugSource` (the file and line the JSX transform wrote), then the same for each owner, the project's frames before those under `node_modules`, so a deep library cannot fill the 20 frames before the project's callsite. The service worker takes the script's value as executeScript's result, rejects it unless it has the expected shape and bounds (at most 20 frames, names that are names), keeps only frames on the page's origin, and resolves the first project frame: it fetches the module from the origin (no cookies, no redirects, 1.5 s, 8 MB) and maps the frame through the module's inline source map with `@jridgewell/trace-mapping`. Vite's URL prefixes are stripped (`/@fs/`, the origin, `?t=`, `?v=`), so a project file is named from the root (`src/App.tsx`) and a file outside it by its path on disk; dependencies (`node_modules`) and Vite's own modules are skipped, so an element a library's component drew is placed where the project used that component. React 18 gives a file on disk; its project path comes from the modules the page loaded (resource timing), else the full path. The content script waits at most 1.5 s, then saves the pin without a source.

Drafts are kept per origin in `chrome.storage.local` (`scopeDrafts:<origin>`, each screenshot under its own `scopeShot:<origin>:<id>`), so they survive reloads and navigation within the site, and every tab of the site shows the same ones. A tab reads them itself but changes them through the service worker (`scopeDraftAdd`, `scopeDraftUpdate`, `scopeDraftRemove`, `scopeClearedAdd`), which makes one change at a time: `chrome.storage` has no transactions, and two tabs rewriting the list at once would lose a draft or bring a deleted one back. **Send** first waits for comment edits still being saved, and saves one still being typed, so it never sends an older comment. The extension asks for `unlimitedStorage`, since twenty screenshots of 500 KB would fill Chrome's default 10 MB.

### Sending

**Send N pins** in the tray posts the drafts as one batch (`POST /api/scope/batches`) through the service worker, which alone reads the token. A batch takes at most 20 pins; with more drafts, the oldest 20 go and the tray says how many are left. Once Legato accepts the batch, its drafts are deleted. When Legato answers `subscribed: false`, the tray says the pins wait in Legato's pool until an agent subscribes to the site.

### Sent pins and their states

On a page of the site, the content script asks the service worker for the site's pins (`GET /api/scope/pins?origin=`). Each sent pin shows on its page as a round marker with its state, and in the tray under **Sent** with its comment and the agent's note:

| State | Marker | Means |
| --- | --- | --- |
| Sent | ↑ | Legato has it; no agent has taken it yet. |
| Delivered | → | An agent has it. |
| Fixed | ✓ | The agent fixed it; its note says how. |
| Won't fix | ✕ | The agent will not change it; its note says why. |

While a tab of the site is open, the service worker keeps Legato's WebSocket (`/ws?token=…`) open; on `scope_changed` for the site it reads the pins again and tells the site's tabs. It reconnects after a drop and reads every watched site's pins again. Chrome stops an idle service worker after 30 seconds, and an open socket alone does not keep it running; so while the socket is open the worker sends `{"type": "ping"}` every 20 seconds, which Legato answers with `pong`. A tab watches again when it comes back into view, in case the worker was stopped anyway.

- **Reopen** a fixed or won't-fix pin with a new comment (`POST /api/scope/pins/{id}/reopen`); it goes back to Sent.
- **Withdraw** a pin no agent has taken yet (state Sent; `POST /api/scope/pins/{id}/withdraw`).
- **Clear resolved** hides the fixed and won't-fix pins from the site's pages. Only this browser forgets them (`scopeCleared:<origin>`); Legato keeps them. A cleared pin that is reopened shows again.

Errors show in the tray: Legato unreachable (with the same advice about running Legato and trusting its certificate as the sidebar), the token refused (`401`), and a batch over Legato's limits (`413`). A failure to read the sent pins does not open the tray by itself.

## Stream Deck integration

Current Stream Deck builds append `legato_source=streamdeck` immediately before opening browser destinations. When Chrome sees that marker, the extension reuses the immediately preceding active tab only if:

- both tabs are in the same normal Chrome window;
- the preceding tab and destination exactly match the configured Legato origin; and
- the history snapshot predates the marked navigation.

Per the selected behavior, Chrome does not need to be the focused desktop application: its last active Legato tab can be reused. Unmarked links are never intercepted. Missing history, mismatched origins/windows, or failed tab operations leave the newly opened tab in place. The marker is removed after handling where Chrome permits it.

Without the extension, Stream Deck links remain valid ordinary Legato URLs; Legato ignores the marker.

## Troubleshooting

- **The extension may not reach Legato**: save options again and accept access to the exact configured origin.
- **Legato refused the token**: update the bearer token and use **Save and test connection**.
- **Side panel file path must exist**: rebuild with `pnpm build`, confirm `dist/sidepanel.html` exists, then reload the unpacked extension from `chrome://extensions`.
- **A workflow is not offered**: check its input names and types against the page's values, and its `page:` block. It is listed under **Other workflows** when it takes nothing from the page.
- **No ticket on a ticket page**: open the options and check that **Ticket sites** lists the provider as **Allowed**. When it is missing, check that Legato is connected to Burnlite or configured with Jira (`GET /api/ticket-providers` lists only those with a site), then click **Ask Legato again**. Reload the ticket's page. The script is registered only for the exact origin Legato reports.
- **A Scope pin has no screenshot** and the tray says Chrome did not let Scope take one: press the Scope shortcut on that page, then pin again (see [What a pin records](#what-a-pin-records)).
- **Stream Deck leaves a new tab**: confirm the extension URL matches the Stream Deck server origin exactly and that the prior Legato tab was active in the same Chrome window.

## Manual acceptance checklist

1. Configure URL/token and confirm the connection test succeeds.
2. Click the toolbar button on a GitHub PR, an issue, a repository, a Jira ticket, a Confluence page on the Jira site (by its address and by a short link), a Burnlite task with its drawer open, and a page of any other site: check the sidebar names each page and its values, and that no bubble appears on any of them. Switch tabs and navigate client-side on GitHub: check the sidebar follows.
3. On a PR, check **In Legato** lists its card and runs, **Start a workflow** lists your favourites on pull requests first, then Ready and Needs more input; star and unstar a workflow, and check the Options page's **Favourite workflows** follows. Reorder and remove one there and check the sidebar.
4. Open **Review loop** on a PR, check `repo` and `pr_number` come from the page, start it, and check the run opens in the sidebar; start it again and check Legato's refusal shows with a link to the loop.
5. Open a run with a Markdown review and check **Review** renders it; click a cited file and check the PR scrolls to it. Open a running discussion and check **Conversation** picks the agent up, answers a question typed there, and lets you allow or deny what it asks.
6. Open a comment form on one line and on a range, click **Ask Legato** on each, and check the sidebar opens on the conversation with the file and the right lines in the message box.
7. Verify a malicious Markdown artifact cannot create scripts, forms, frames, remote images, or unsafe links.
8. Stop Legato, and set a wrong token: check the sidebar says which, with what to do.
9. In the options, check **Ticket sites** lists Jira and Burnlite as Legato has them, **Allow** each, and check each turns to **Allowed**.
10. On a Jira ticket not on the board, click **Import to Legato**: check no tab opens and the card shows under **In Legato** with **Open on board**; start a workflow that takes a `task` on another ticket not on the board and check it imports the ticket first.
11. Import a Burnlite task, and a milestone, from the sidebar with its drawer open (check the drawer stays open, and the sidebar follows the drawer to another task), and check a key already imported from Jira shows Legato's refusal with a link to that task.
12. Make a Legato tab active, switch to another desktop application if desired, press each Stream Deck navigation type, and verify the prior tab is reused without a duplicate.
13. Make a non-Legato tab active and verify Stream Deck leaves the new Legato tab.
14. Disable the extension and verify Stream Deck destinations still open normally.
15. On a page of a dev server, press the Scope shortcut: Chrome asks for that origin only; allow it, and check pin mode turns on and the options page lists the site under **Scope sites**. On another dev server, right-click the page and choose **Scope: turn pin mode on or off**, and check the same, then pin and check the pin has its screenshot; check the sidebar's Scope section says pin mode is on. With `http://localhost` allowed, open `http://localhost:<another port>` and press the shortcut: check it asks for that origin and pin mode starts without a reload.
16. In pin mode, hover and click elements that have click handlers (a link, a button, a menu): check each is outlined, gets a numbered marker and a comment box, and the page does not react. Press **Esc** and check the page reacts again.
17. Save three drafts on two pages of the site; reload, navigate within the site, and open a second tab: check the tray lists all three, each marker sits on its element and follows it as you scroll and resize, and a draft whose element you removed shows dashed at its old place. Check each draft sent later carries its screenshot; on a page reached after turning pin mode on, turn it off and on from the tray, pin, and check the tray says there is no screenshot and why. Edit a draft in the tray of one tab while adding one in another, then click **Send** at once from the first: check no draft is lost and the edited comment is the one sent.
18. Press the shortcut on a site not yet allowed and refuse Chrome's prompt: check nothing is registered and the button's badge shows `!`.
19. Send the drafts with no agent subscribed to the site: check the tray says they wait in Legato's pool and the drafts are gone; check the pins show as Sent.
20. Leave a page of the site visible and untouched for two minutes, then have an agent mark one pin fixed with a note and another won't fix: check both pages update without a reload; reopen the fixed one with a comment, withdraw a Sent one, and **Clear resolved**; reload and check cleared pins stay hidden.
21. Stop Legato and press **Send**: check the tray shows the unreachable message with its advice; set a wrong token and check the token message.
22. Remove the site in the options and reload a page of it: check Scope no longer runs there.
23. On a React 19 app and a React 18 app served by `vite` (dev), pin an element your code renders and one a library component renders, send them, and check with `page_pin_get` that each names the component and the file and JSX line (`exact`), the library's at the line that uses the library component. Pin a page without React, and a `vite build && vite preview` build of the app: check the first has no component source and the second at most `name-only`, and that placing those pins does not wait.
