// The sidebar (LEG-795): Chrome's side panel, the extension's one home. It
// follows the active tab, asks Legato what the page is (GET /api/page), and
// asks again when Legato's WebSocket says cards, runs or agents changed.
import { browserDependencies, createDiscussionSession, type DiscussionState } from "./discussion-session"
import { showInPullRequest, type JumpReply } from "./file-jump"
import type { FileReference } from "./file-references"
import { LegatoClient, LegatoRequestError, socketUrl, type PageView } from "./legato"
import { badgeOf, importBeforeStart, isOpenRun, liveAgentOf, missingInputs, pageIdentity, artifactToRead, refusalOf, showRun, startInputs, toggledFavorites } from "./page-model"
import { hasOriginPermission } from "./permissions"
import { takeDiscussionDraft } from "./review-context"
import { renderSidebar, type RunTab, type ScopeState, type SidebarHandlers, type SidebarState } from "./sidebar-view"
import { loadConfig } from "./storage"
import type { ExtensionConfig } from "./config"

const root = document.querySelector<HTMLElement>("#app")!
const state: SidebarState = {
  conn: "loading", server: "", pageTitle: "", view: { kind: "home" }, filter: "", otherOpen: false, finishedOpen: false,
  optionalOpen: false, form: {}, starting: false, importing: false, tab: "steps", composer: "",
}
let windowId: number | undefined
let tabId: number | undefined
let tabUrl = ""
let config: ExtensionConfig | undefined
let generation = 0
let tabChosen = false
let following: number | undefined
let pendingDraft: string | null = null
let session: ReturnType<typeof createDiscussionSession> | undefined
let sessionTask = ""
let runTimer: number | undefined
let toastTimer: number | undefined

function client(): LegatoClient {
  return new LegatoClient(config!.baseUrl, config!.token)
}

function errorText(error: unknown): string {
  return error instanceof Error ? error.message : String(error)
}

// Keeps the focused field and its caret across a redraw.
function render(): void {
  const active = document.activeElement as HTMLInputElement | HTMLTextAreaElement | null
  const focus = active?.dataset?.focus
  const selection = focus && "selectionStart" in active! ? [active.selectionStart, active.selectionEnd] : null
  // .sb-body is what scrolls; the feed grows inside it.
  const scroller = root.querySelector<HTMLElement>(".sb-body")
  const scroll = scroller?.scrollTop ?? 0
  const nearBottom = scroller ? scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight < 80 : true
  renderSidebar(root, state, handlers)
  const body = root.querySelector<HTMLElement>(".sb-body")
  if (body) body.scrollTop = state.view.kind === "run" && state.tab === "conversation" && nearBottom ? body.scrollHeight : scroll
  if (focus) {
    const next = root.querySelector<HTMLInputElement | HTMLTextAreaElement>(`[data-focus="${CSS.escape(focus)}"]`)
    if (next) {
      next.focus()
      if (selection && selection[0] !== null) {
        // codeeval-ignore lost-errors/empty-handler: a number field has no selection to put back; its focus is
        try { next.setSelectionRange(selection[0], selection[1]) } catch { /* a number field has no selection */ }
      }
    }
  }
}

function toast(text: string, link?: string, linkLabel?: string): void {
  state.toast = { text, link, linkLabel }
  window.clearTimeout(toastTimer)
  toastTimer = window.setTimeout(() => { state.toast = undefined; render() }, 6_000)
  render()
}

// ---------- Following the tab and asking Legato ----------

async function follow(id: number | undefined): Promise<void> {
  if (id === undefined) return
  // codeeval-ignore lost-errors/error-to-success: a tab that has closed has no page to follow
  const tab = await chrome.tabs.get(id).catch(() => undefined)
  if (!tab) return
  const changed = id !== tabId || (tab.url ?? "") !== tabUrl
  tabId = id
  state.pageTitle = tab.title ?? ""
  if (!changed) { render(); return }
  tabUrl = tab.url ?? ""
  // Another tab is another page at once; a move within a tab is only when
  // Legato names another page (refresh).
  if (id !== following) {
    following = id
    leavePage()
  }
  await refresh()
  // codeeval-ignore lost-errors/error-to-success: a draft that cannot be read is not offered; its text is still in the comment form it came from
  const draft = await takeDiscussionDraft(id).catch(() => null)
  if (draft) offerDraft(draft)
}

// Back to the page's home, the open run and its draft let go.
function leavePage(): void {
  leaveRun()
  Object.assign(state, { view: { kind: "home" }, page: undefined, filter: "", form: {}, launchError: undefined, importError: undefined, scope: undefined, finishedOpen: false })
}

async function pageKey(id: number): Promise<string | undefined> {
  try {
    const answer = await chrome.tabs.sendMessage(id, { type: "legato:pageKey" }) as { key?: unknown } | undefined
    return typeof answer?.key === "string" ? answer.key : undefined
  // codeeval-ignore lost-errors/error-to-success: a tab with no ticket script (most pages) has no key; the address alone names the page
  } catch {
    return undefined
  }
}

let refreshTimer: number | undefined
function refreshSoon(): void {
  window.clearTimeout(refreshTimer)
  refreshTimer = window.setTimeout(() => { void refresh() }, 300)
}

async function refresh(): Promise<void> {
  const mine = ++generation
  try {
    config = await loadConfig()
  } catch (error) {
    Object.assign(state, { conn: "error", error: errorText(error) })
    render()
    return
  }
  state.server = new URL(config.baseUrl).host
  if (!/^https?:/.test(tabUrl)) {
    leavePage()
    Object.assign(state, { conn: "unreadable" })
    setBadge(null)
    render()
    return
  }
  if (!state.page) { state.conn = "loading"; render() }
  if (!(await hasOriginPermission(config.baseUrl))) {
    state.conn = "permission"
    render()
    return
  }
  const id = tabId!
  void loadScope(id)
  try {
    const page = await client().page(tabUrl, await pageKey(id))
    if (mine !== generation) return
    if (state.page && pageIdentity(state.page) !== pageIdentity(page)) leavePage()
    Object.assign(state, { conn: "ok", error: undefined, page })
    setBadge(page)
    connectSocket()
  } catch (error) {
    if (mine !== generation) return
    const status = error instanceof LegatoRequestError ? error.status : 0
    Object.assign(state, {
      conn: connOfStatus(status),
      error: errorText(error), page: undefined,
    })
    setBadge(null)
  }
  if (state.view.kind === "run") void loadRun(state.view.runId)
  render()
}

function setBadge(page: PageView | null): void {
  if (tabId === undefined) return
  // codeeval-ignore lost-errors/error-to-success: the badge is a hint beside what the sidebar itself shows; a closed tab has none
  void chrome.runtime.sendMessage({ type: "pageBadge", tabId, badge: badgeOf(page) }).catch(() => undefined)
}

// ---------- Legato's WebSocket: ask again when something changed ----------

let socket: WebSocket | undefined
let socketFor = ""
let socketRetry = 0
let socketTimer: number | undefined
const LIVE_TYPES = new Set(["cards_changed", "workflow_changed", "agents_changed", "attention_changed", "work_items_changed"])

function connectSocket(): void {
  if (!config) return
  const url = socketUrl(config.baseUrl, config.token)
  if (socket && socketFor === url) return
  socket?.close()
  socketFor = url
  const ws = new WebSocket(url)
  socket = ws
  ws.onopen = () => { socketRetry = 0 }
  ws.onmessage = (event) => {
    try {
      const message = JSON.parse(String(event.data)) as { type?: string }
      if (message.type && LIVE_TYPES.has(message.type)) refreshSoon()
    // codeeval-ignore lost-errors/empty-handler: a socket message that is not JSON is not one of Legato's
    } catch { /* not ours */ }
  }
  ws.onclose = () => {
    if (socket !== ws) return
    socket = undefined
    const delay = [1_000, 2_000, 5_000, 10_000][Math.min(socketRetry++, 3)]
    window.clearTimeout(socketTimer)
    socketTimer = window.setTimeout(() => { socketFor = ""; connectSocket(); refreshSoon() }, delay)
  }
}

// ---------- Scope ----------

async function loadScope(id: number): Promise<void> {
  try {
    const answer = await chrome.runtime.sendMessage({ type: "scopePanel", action: "state", tabId: id }) as { ok: boolean; scope?: ScopeState | null }
    if (id !== tabId) return
    state.scope = answer?.ok ? answer.scope ?? undefined : undefined
    render()
  } catch {
    state.scope = undefined
  }
}


// ---------- Runs ----------

function leaveRun(): void {
  window.clearTimeout(runTimer)
  runTimer = undefined
  session?.stop()
  session = undefined
  sessionTask = ""
  state.conversation = undefined
  state.run = undefined
  state.composer = ""
}

function openRun(id: string, tab?: RunTab): void {
  if (state.run?.id !== id) leaveRun()
  state.view = { kind: "run", runId: id }
  state.run = state.run ?? { id }
  const listed = state.page?.runs.find((run) => run.id === id)
  tabChosen = Boolean(tab)
  state.tab = tab ?? (listed && listed.task_id && isOpenRun(listed) && showRun(listed).tone === "needs" ? "conversation" : "steps")
  render()
  void loadRun(id)
}

// connOfStatus is what a failed page read says of the connection: no status
// is no answer at all.
function connOfStatus(status: number): SidebarState["conn"] {
  if (status === 401) return "token"
  if (status === 400) return "unreadable"
  return status ? "error" : "unreachable"
}

async function loadRun(id: string): Promise<void> {
  window.clearTimeout(runTimer)
  try {
    const view = await client().workflowRun(id)
    if (state.run?.id !== id) return
    state.run = { ...state.run, view, error: undefined }
    const artifact = artifactToRead(view.artifacts, state.run.markdownId)
    if (artifact) {
      const markdown = await client().artifactText(artifact.id)
      if (state.run?.id !== id) return
      state.run = { ...state.run, markdown, markdownId: artifact.id }
      if (!tabChosen && state.tab === "steps") state.tab = "review"
    }
    const agent = liveAgentOf(view)
    const showConversation = state.tab === "conversation" || (!tabChosen && view.run.needs_attention)
    if (agent && showConversation) {
      if (!tabChosen) state.tab = "conversation"
      followConversation(agent)
    }
    if (isOpenRun(view.run)) runTimer = window.setTimeout(() => { void loadRun(id) }, 4_000)
  } catch (error) {
    if (state.run?.id === id) state.run = { ...state.run, error: errorText(error) }
  }
  render()
}

function followConversation(agentId: string | undefined): void {
  if (!agentId || !config || sessionTask === agentId) return
  session?.stop()
  sessionTask = agentId
  state.conversation = { connected: false, loading: true, busy: false, items: [] }
  session = createDiscussionSession({ baseUrl: config.baseUrl, token: config.token, taskId: agentId }, browserDependencies, (next: DiscussionState) => {
    state.conversation = { connected: next.connected, loading: next.loading, busy: next.busy, items: next.items, error: next.error ?? undefined }
    render()
  })
  session.start()
}

// What the person picked on the pull request with Ask Legato goes to the
// newest agent still answering there.
function offerDraft(draft: string): void {
  const run = state.page?.runs.find((candidate) => candidate.task_id && isOpenRun(candidate))
  if (!run) {
    pendingDraft = draft
    toast("No agent is answering on this pull request. Start Discuss pull request, then open it here.")
    return
  }
  pendingDraft = null
  // Its agent is followed once the run is read (loadRun).
  openRun(run.id, "conversation")
  state.composer = state.composer.trim() ? `${state.composer.trim()}\n${draft}` : draft
  render()
  root.querySelector<HTMLTextAreaElement>("[data-focus='composer']")?.focus()
}

// ---------- Opening Legato ----------

async function openLegato(path: string): Promise<void> {
  if (!config) return
  const url = path.startsWith("http") ? path : `${config.baseUrl}${path}`
  const matching = await chrome.tabs.query({ url: `${config.baseUrl}/*` })
  const existing = matching.find((tab) => tab.id !== undefined)
  if (existing?.id !== undefined) {
    await chrome.tabs.update(existing.id, { url, active: true })
    if (existing.windowId !== undefined) await chrome.windows.update(existing.windowId, { focused: true })
  } else {
    await chrome.tabs.create({ url, active: true })
  }
}

// ---------- A cited file, shown in the pull request ----------

const jumpNotice = document.querySelector<HTMLElement>("#jump-notice")!
let jumpTimer: number | undefined
function showJumpNotice(text: string, tone: "info" | "error", sticky = false): void {
  window.clearTimeout(jumpTimer)
  jumpNotice.hidden = false
  jumpNotice.dataset.tone = tone
  jumpNotice.textContent = text
  if (!sticky) jumpTimer = window.setTimeout(() => { jumpNotice.hidden = true }, tone === "error" ? 8_000 : 5_000)
}
function showJumpReply(reply: JumpReply | undefined): void {
  if (reply?.status === "navigating") showJumpNotice(reply.message ?? "Opening Files changed…", "info", true)
  else if (!reply?.ok || reply.partial) showJumpNotice(reply?.message ?? "Could not show the file.", reply?.ok ? "info" : "error")
  else jumpNotice.hidden = true
}
async function openFile(reference: FileReference): Promise<void> {
  if (tabId === undefined) return
  if (state.page?.kind.id !== "github.pr") {
    showJumpNotice("Open the pull request in this tab to see the file.", "info")
    return
  }
  try {
    showJumpReply(await showInPullRequest(tabId, reference))
  } catch (error) {
    showJumpNotice(`Could not reach the pull request's tab: ${errorText(error)}`, "error")
  }
}

// ---------- What the person does ----------

const handlers: SidebarHandlers = {
  onFilter: (text) => { state.filter = text; render() },
  onToggle: (what) => {
    if (what === "other") state.otherOpen = !state.otherOpen
    if (what === "finished") state.finishedOpen = !state.finishedOpen
    if (what === "optional") state.optionalOpen = !state.optionalOpen
    render()
  },
  onOpenWorkflow: (name) => {
    leaveRun()
    Object.assign(state, { view: { kind: "launch", workflow: name }, form: {}, editing: undefined, launchError: undefined, optionalOpen: false, starting: false })
    render()
  },
  onOpenRun: (id) => openRun(id),
  onHome: () => {
    leaveRun()
    Object.assign(state, { view: { kind: "home" }, launchError: undefined, editing: undefined })
    render()
  },
  onFavorite: (name) => {
    const page = state.page
    if (!page) return
    const before = page.favorites
    page.favorites = toggledFavorites(before, name)
    render()
    void client().setPageFavorites(page.kind.id, page.favorites).catch((error: unknown) => {
      page.favorites = before
      toast(`Legato did not keep the favourite: ${errorText(error)}`)
    })
  },
  onImport: () => {
    const ticket = state.page?.ticket
    if (!ticket || state.importing || !config) return
    if (config.openImportsInDesktop) {
      // The desktop app imports it, into the server the person picks there.
      const link = document.createElement("a")
      link.href = `legato-desktop://import?${new URLSearchParams({ provider: ticket.provider, key: ticket.key })}`
      link.click()
      toast("Sent to the Legato desktop app.")
      return
    }
    Object.assign(state, { importing: true, importError: undefined, importTaken: false })
    render()
    void client().importRemoteTicket(ticket.key, ticket.provider).then((task) => {
      toast(`${ticket.key} imported${task.status ? ` to ${task.status}` : ""}.`, `/board?highlight_task=${encodeURIComponent(task.id)}`, "Open on board")
      return refresh()
    }).catch((error: unknown) => {
      state.importError = errorText(error)
      state.importTaken = error instanceof LegatoRequestError && error.status === 409
    }).finally(() => {
      state.importing = false
      render()
    })
  },
  onEdit: (name) => { state.editing = name; render() },
  onForm: (name, value) => {
    state.form = { ...state.form, [name]: value }
    // Typing keeps the field; a choice or switch redraws.
    const typed = document.activeElement instanceof HTMLInputElement && document.activeElement.dataset.focus === `form:${name}`
    if (typed) {
      const workflow = state.page?.workflows.find((candidate) => state.view.kind === "launch" && candidate.name === state.view.workflow)
      const start = root.querySelector<HTMLButtonElement>(".sb-foot .btn.primary")
      if (workflow && start) start.disabled = missingInputs(workflow, state.form).length > 0 || state.starting
      return
    }
    render()
  },
  onStart: () => {
    const page = state.page
    const workflow = page?.workflows.find((candidate) => state.view.kind === "launch" && candidate.name === state.view.workflow)
    if (!page || !workflow || state.starting || missingInputs(workflow, state.form).length) return
    Object.assign(state, { starting: true, launchError: undefined })
    render()
    void (async () => {
      const ticket = importBeforeStart(workflow, page, state.form)
      if (ticket) {
        const task = await client().importRemoteTicket(ticket.key, ticket.provider)
        state.form = { ...state.form, ...Object.fromEntries(workflow.fills.filter((fill) => fill.pending).map((fill) => [fill.input, task.id])) }
      }
      const view = await client().startWorkflow(workflow.name, startInputs(workflow, state.form))
      const refused = refusalOf(view)
      if (refused) {
        state.launchError = refused
        return
      }
      state.starting = false
      openRun(view.run.id)
      refreshSoon()
    })().catch((error: unknown) => {
      state.launchError = { error: errorText(error) }
    }).finally(() => {
      state.starting = false
      render()
    })
  },
  onTab: (tab) => {
    tabChosen = true
    state.tab = tab
    if (tab === "conversation") {
      followConversation(liveAgentOf(state.run?.view))
      if (pendingDraft) { state.composer = pendingDraft; pendingDraft = null }
    }
    render()
  },
  onOpenLegato: (path) => { void openLegato(path) },
  onRetry: () => { void refresh() },
  onOptions: () => { void chrome.runtime.openOptionsPage() },
  onComposer: (text) => { state.composer = text },
  onSend: () => {
    const text = state.composer.trim()
    if (!text || !session) return
    session.send(text)
    state.composer = ""
    render()
  },
  onPermission: (requestId, decision) => session?.resolvePermission(requestId, decision),
  onOpenFile: (reference) => { void openFile(reference) },
}

// ---------- Wiring ----------

chrome.tabs.onActivated.addListener((info) => {
  if (info.windowId === windowId) void follow(info.tabId)
})
chrome.tabs.onUpdated.addListener((updated, change, tab) => {
  if (!tab.active || tab.windowId !== windowId) return
  if (change.url || (updated === tabId && change.title)) void follow(updated)
})
chrome.runtime.onMessage.addListener((message: unknown, sender) => {
  const request = message as { type?: string; tabId?: number; result?: JumpReply }
  // Ask Legato on the pull request: the lines wait for the panel.
  if (request.type === "sidebarDraft" && request.tabId !== undefined && request.tabId === tabId) {
    void takeDiscussionDraft(request.tabId).then((draft) => { if (draft) offerDraft(draft) })
  }
  // Pin mode turned on or off on the tab's page (the shortcut, the menu,
  // the tray, Esc).
  if (request.type === "legato:scopeChanged" && sender.tab?.id === tabId && tabId !== undefined) void loadScope(tabId)
  // A ticket page's drawer opened another ticket, or closed.
  if (request.type === "legato:pageKeyChanged" && sender.tab?.id === tabId) refreshSoon()
  // A jump the page finished after loading Files changed.
  if (request.type === "legato:jumpResult" && sender.tab?.id === tabId) showJumpReply(request.result)
  return false
})
chrome.storage.onChanged.addListener((changes, area) => {
  if (area === "local" && "legatoConfig" in changes) { socketFor = ""; void refresh() }
  // A draft added, changed or sent on the tab's site.
  if (area === "local" && state.scope && tabId !== undefined && `scopeDrafts:${state.scope.origin}` in changes) void loadScope(tabId)
})
window.addEventListener("unload", () => { leaveRun(); socket?.close() })

render()
void chrome.windows.getCurrent().then((current) => {
  windowId = current.id
  // Holding a port tells the service worker this window's panel is open.
  if (windowId !== undefined) chrome.runtime.connect({ name: `sidepanel:${windowId}` })
  return chrome.tabs.query({ active: true, windowId })
}).then((tabs) => follow(tabs[0]?.id))
