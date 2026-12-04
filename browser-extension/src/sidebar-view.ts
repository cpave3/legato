// The sidebar, drawn from its state (LEG-795): the page and its values, what
// Legato has for it, the workflows that fit it, a workflow's launch form,
// and a run with its steps, its review and its conversation. It builds
// elements, never HTML from Legato's or a page's text; Markdown goes
// through renderSafeMarkdown.
import type { NativeConversationItem } from "../../web/src/lib/nativeAgentSync"
import { ago, stepMark } from "../../web/src/lib/workflowView"
import { discussionStatus, renderDiscussionFeed } from "./discussion-view"
import { linkFileReferences, type FileReference } from "./file-references"
import type { PageView, PageWorkflow, WorkflowInput, WorkflowRun, WorkflowRunView } from "./legato"
import { renderSafeMarkdown } from "./markdown"
import { groupWorkflows, launchForm, liveAgentOf, missingInputs, openRunOf, runLike, showRun, splitRuns, type FormValues, type Tone } from "./page-model"

export type SidebarView =
  | { kind: "home" }
  | { kind: "launch"; workflow: string }
  | { kind: "run"; runId: string }

export type RunTab = "steps" | "review" | "conversation"

export type ConversationState = { connected: boolean; loading: boolean; busy: boolean; items: NativeConversationItem[]; error?: string }

export type ScopeState = {
  origin: string
  /** Scope runs on the site: listed and allowed. */
  allowed: boolean
  pinMode: boolean
  drafts: number
  error?: string
}

export type SidebarState = {
  /** How things stand with Legato: loading, ok, or why it cannot answer. */
  conn: "loading" | "ok" | "unreachable" | "token" | "permission" | "unreadable" | "error"
  error?: string
  server: string
  page?: PageView
  /** The tab's own title, which Legato does not know. */
  pageTitle: string
  view: SidebarView
  filter: string
  otherOpen: boolean
  finishedOpen: boolean
  optionalOpen: boolean
  form: FormValues
  editing?: string
  starting: boolean
  launchError?: { error: string; link?: string }
  importing: boolean
  importError?: string
  /** Legato refused the import: the key is a task from another provider. */
  importTaken?: boolean
  toast?: { text: string; link?: string; linkLabel?: string }
  /** markdownId is the artifact the review shows, read again when the run
   * names another. */
  run?: { id: string; view?: WorkflowRunView; markdown?: string; markdownId?: string; error?: string }
  tab: RunTab
  conversation?: ConversationState
  composer: string
  scope?: ScopeState
}

export type SidebarHandlers = {
  onFilter: (text: string) => void
  onToggle: (what: "other" | "finished" | "optional") => void
  onOpenWorkflow: (name: string) => void
  onOpenRun: (id: string) => void
  onHome: () => void
  onFavorite: (name: string) => void
  onImport: () => void
  onEdit: (name: string | undefined) => void
  onForm: (name: string, value: string) => void
  onStart: () => void
  onTab: (tab: RunTab) => void
  onOpenLegato: (path: string) => void
  onRetry: () => void
  onOptions: () => void
  onScopeToggle: () => void
  onScopeAllow: () => void
  onComposer: (text: string) => void
  onSend: () => void
  onPermission: (requestId: string, decision: "allow" | "deny") => void
  onOpenFile: (reference: FileReference) => void
}

const glyph: Record<Tone, string> = { live: "●", needs: "◆", done: "✓", error: "✕", idle: "–" }

const ICONS: Record<string, string> = {
  "github.pr": '<circle cx="4" cy="3.5" r="1.8"/><circle cx="4" cy="12.5" r="1.8"/><circle cx="12" cy="12.5" r="1.8"/><path d="M4 5.3v5.4M12 10.7V6.5a2 2 0 0 0-2-2H7.5M9 3l-1.5 1.5L9 6"/>',
  "github.issue": '<circle cx="8" cy="8" r="6"/><circle cx="8" cy="8" r="1.2" fill="currentColor"/>',
  "github.repo": '<path d="M3 2.5h8.5v9H4.5A1.5 1.5 0 0 0 3 13V2.5zM3 13a1.5 1.5 0 0 0 1.5 1.5h7v-3"/>',
  ticket: '<rect x="2" y="3" width="12" height="10" rx="2"/><path d="M5 6.5h6M5 9.5h4"/>',
  globe: '<circle cx="8" cy="8" r="6"/><path d="M2 8h12M8 2c2 2.2 2 9.8 0 12M8 2c-2 2.2-2 9.8 0 12"/>',
  gear: '<circle cx="8" cy="8" r="2.2"/><path d="M8 1.5v2M8 12.5v2M1.5 8h2M12.5 8h2M3.4 3.4l1.4 1.4M11.2 11.2l1.4 1.4M3.4 12.6l1.4-1.4M11.2 4.8l1.4-1.4"/>',
  search: '<circle cx="7" cy="7" r="4.5"/><path d="M10.5 10.5 14 14"/>',
  chev: '<path d="m6 3 5 5-5 5"/>',
  back: '<path d="m10 3-5 5 5 5"/>',
  ext: '<path d="M9 2.5h4.5V7M13.5 2.5 7 9M11.5 9.5v4h-9v-9h4"/>',
  star: '<path d="M8 1.8l1.9 3.9 4.3.6-3.1 3 .7 4.3L8 11.6l-3.8 2 .7-4.3-3.1-3 4.3-.6z" stroke-linejoin="round"/>',
  tri: '<path d="M5 2l7 6-7 6z" fill="currentColor" stroke="none"/>',
}

type Child = Node | string | null | undefined | false
type Attrs = Record<string, string | boolean | undefined | ((event: Event) => void)>

function h(doc: Document, tag: string, attrs: Attrs = {}, ...children: Child[]): HTMLElement {
  const el = doc.createElement(tag)
  for (const [name, value] of Object.entries(attrs)) {
    if (value === undefined || value === false) continue
    if (typeof value === "function") el.addEventListener(name.replace(/^on/, ""), value)
    else if (value === true) el.setAttribute(name, "")
    else el.setAttribute(name, value)
  }
  for (const child of children) if (child !== null && child !== undefined && child !== false) el.append(child)
  return el
}

function icon(doc: Document, name: string, size = 14): SVGSVGElement {
  const svg = doc.createElementNS("http://www.w3.org/2000/svg", "svg")
  svg.setAttribute("width", String(size))
  svg.setAttribute("height", String(size))
  svg.setAttribute("viewBox", "0 0 16 16")
  svg.setAttribute("fill", "none")
  svg.setAttribute("stroke", "currentColor")
  svg.setAttribute("stroke-width", "1.5")
  svg.setAttribute("aria-hidden", "true")
  svg.classList.add(`i-${name.replace(/\W/g, "-")}`)
  // The paths are this file's own constants.
  svg.innerHTML = ICONS[name] ?? ICONS.globe
  return svg
}

function kindIcon(kind: string): string {
  if (kind in ICONS) return kind
  return kind.startsWith("site:") ? "globe" : "ticket"
}

function pill(doc: Document, tone: Tone, label: string): HTMLElement {
  return h(doc, "span", { class: "pill", "data-tone": tone }, h(doc, "span", { class: "g", "aria-hidden": "true" }, glyph[tone]), label)
}

function stepbar(doc: Document, segments: string[], label: string): HTMLElement {
  return h(doc, "div", { class: "stepbar", role: "img", "aria-label": label }, ...segments.map((segment) => h(doc, "span", { "data-s": segment })))
}

/** Draws the sidebar into root. */
export function renderSidebar(root: HTMLElement, state: SidebarState, handlers: SidebarHandlers): void {
  const doc = root.ownerDocument
  const sb = h(doc, "div", { class: "sb" }, top(doc, state, handlers))
  if (state.view.kind === "launch" && state.page) {
    const workflow = state.page.workflows.find((candidate) => candidate.name === (state.view as { workflow: string }).workflow)
    if (workflow) {
      sb.append(...launch(doc, state, state.page, workflow, handlers))
    } else {
      sb.append(h(doc, "div", { class: "sb-body" }, home(doc, state, handlers)))
    }
  } else if (state.view.kind === "run" && state.run) {
    sb.append(...runView(doc, state, handlers))
  } else {
    sb.append(h(doc, "div", { class: "sb-body" }, home(doc, state, handlers)))
  }
  if (state.toast) {
    sb.append(h(doc, "div", { class: "toast", role: "status" }, h(doc, "span", {}, state.toast.text),
      state.toast.link ? h(doc, "button", { class: "link", type: "button", onclick: () => handlers.onOpenLegato(state.toast!.link!) }, state.toast.linkLabel ?? "Open") : null))
  }
  root.replaceChildren(sb)
}

function top(doc: Document, state: SidebarState, handlers: SidebarHandlers): HTMLElement {
  const tone = state.conn === "ok" ? "ok" : state.conn === "loading" ? "wait" : state.conn === "unreadable" ? "ok" : "error"
  return h(doc, "div", { class: "sb-top" },
    h(doc, "span", { class: "server", "data-tone": tone, title: "Legato server" }, h(doc, "i", {}), state.server),
    h(doc, "button", { class: "iconbtn", type: "button", "aria-label": "Options", title: "Options", onclick: handlers.onOptions }, icon(doc, "gear", 15)))
}

function context(doc: Document, state: SidebarState): HTMLElement {
  const page = state.page
  const kind = page?.kind
  const title = state.pageTitle || page?.id || ""
  const block = h(doc, "div", { class: "ctx" },
    h(doc, "div", { class: "ctx-kind" }, icon(doc, kindIcon(kind?.id ?? "site:")), kind?.label ?? "Page"),
    h(doc, "div", { class: "ctx-title" }, title),
    page && page.id !== title ? h(doc, "div", { class: "ctx-id" }, page.id) : null)
  if (page && page.values.length > 0) {
    block.append(h(doc, "div", { class: "vals", "aria-label": "Values Legato read from this page" }, ...page.values.map((value) =>
      h(doc, "span", { class: "val", "data-pending": value.pending ? "true" : undefined, title: value.note },
        h(doc, "b", {}, value.name), h(doc, "span", {}, value.pending ? `${value.value} · not on the board` : value.value)))))
  }
  return block
}

function home(doc: Document, state: SidebarState, handlers: SidebarHandlers): DocumentFragment {
  const out = doc.createDocumentFragment()
  out.append(context(doc, state))
  if (state.conn === "unreadable") {
    out.append(h(doc, "section", { class: "sec" }, h(doc, "p", { class: "empty" }, "Legato reads http and https pages.")))
    return out
  }
  if (state.conn !== "ok" && state.conn !== "loading") {
    out.append(h(doc, "section", { class: "sec" }, connectionProblem(doc, state, handlers)))
    return out
  }
  if (state.conn === "loading" || !state.page) {
    const skeleton = (height: number) => h(doc, "div", { class: "skel", style: `height:${height}px;margin-top:6px` })
    out.append(
      h(doc, "section", { class: "sec", "aria-busy": "true" }, h(doc, "h3", { class: "sec-h" }, "In Legato"), skeleton(58)),
      h(doc, "section", { class: "sec", "aria-busy": "true" }, h(doc, "h3", { class: "sec-h" }, "Start a workflow"), skeleton(32), skeleton(74), skeleton(74)),
    )
    return out
  }
  const page = state.page
  const legato = legatoSection(doc, state, page, handlers)
  if (legato) out.append(legato)
  out.append(workflowsSection(doc, state, page, handlers))
  const scope = scopeSection(doc, state, handlers)
  if (scope) out.append(scope)
  return out
}

function connectionProblem(doc: Document, state: SidebarState, handlers: SidebarHandlers): HTMLElement {
  const heading = state.conn === "token" ? "Legato refused the token."
    : state.conn === "permission" ? `The extension may not reach ${state.server} yet.`
      : state.conn === "unreachable" ? `Legato isn't answering at ${state.server}.`
        : "Legato could not answer for this page."
  const detail = state.conn === "token" ? "Paste the token from Legato's data folder in Options."
    : state.conn === "permission" ? "Save the Legato address in Options and allow it there."
      // The heading says Legato is not answering; the advice follows.
      : (state.error ?? "").replace(/^Could not reach Legato at \S+?\.\s*/, "")
  return h(doc, "div", { class: "alert", role: "alert" },
    h(doc, "b", {}, heading),
    detail ? h(doc, "div", { class: "detail" }, detail) : null,
    h(doc, "div", { class: "acts" },
      h(doc, "button", { class: "link", type: "button", onclick: handlers.onRetry }, "Try again"),
      h(doc, "button", { class: "link", type: "button", onclick: handlers.onOptions }, "Open Options")))
}

function runRow(doc: Document, run: WorkflowRun, handlers: SidebarHandlers): HTMLElement {
  const shown = showRun(run)
  return h(doc, "button", { class: "row", type: "button", "data-run": run.id, onclick: () => handlers.onOpenRun(run.id) },
    h(doc, "div", { class: "row-top" }, pill(doc, shown.tone, shown.label), h(doc, "span", { class: "row-title" }, run.workflow_title || run.workflow_name),
      h(doc, "span", { class: "ago" }, ago(run.created_at)), icon(doc, "chev", 12)),
    shown.now ? h(doc, "div", { class: "row-sub" }, shown.now) : null,
    shown.segments.length ? stepbar(doc, shown.segments, `${shown.segments.length} steps`) : null)
}

function legatoSection(doc: Document, state: SidebarState, page: PageView, handlers: SidebarHandlers): HTMLElement | null {
  const rows: HTMLElement[] = []
  if (page.task) {
    const task = page.task
    rows.push(h(doc, "button", { class: "row", type: "button", title: "Open on the board", onclick: () => handlers.onOpenLegato(`/board?highlight_task=${encodeURIComponent(task.id)}`) },
      h(doc, "div", { class: "row-top" }, h(doc, "span", { class: "key" }, task.id), h(doc, "span", { class: "row-title" }, task.title),
        h(doc, "span", { class: "col" }, task.column), icon(doc, "ext", 11))))
  }
  const { open, finished } = splitRuns(page.runs)
  for (const run of open) rows.push(runRow(doc, run, handlers))
  const shownFinished = state.finishedOpen ? finished : finished.slice(0, 1)
  for (const run of shownFinished) rows.push(runRow(doc, run, handlers))
  const loop = page.review_loop
  if (loop && !page.runs.some((run) => run.id === loop.run_id)) {
    rows.push(h(doc, "button", { class: "row", type: "button", onclick: () => handlers.onOpenLegato(loop.link) },
      h(doc, "div", { class: "row-top" }, pill(doc, loop.state === "open" ? "live" : "idle", loop.state === "open" ? "Running" : loop.state),
        h(doc, "span", { class: "row-title" }, "Review loop"), icon(doc, "ext", 11)),
      h(doc, "div", { class: "row-sub" }, loop.kind === "handoff" ? "Held by a handed-off card" : `Phase: ${loop.phase}`)))
  }
  let notice: HTMLElement | null = null
  if (page.ticket && !page.task) {
    notice = h(doc, "div", { class: "notice" }, h(doc, "b", {}, page.ticket.key), " is not on the board.",
      h(doc, "div", { class: "acts" }, h(doc, "button", { class: "btn small", type: "button", disabled: state.importing, onclick: handlers.onImport }, state.importing ? "Importing…" : "Import to Legato")))
  }
  if (!rows.length && !notice) return null
  const section = h(doc, "section", { class: "sec" }, h(doc, "h3", { class: "sec-h" }, "In Legato", rows.length ? h(doc, "span", { class: "count" }, String((page.task ? 1 : 0) + page.runs.length)) : null))
  if (notice) section.append(notice)
  if (state.importError) {
    section.append(h(doc, "div", { class: "alert", role: "alert" }, state.importError,
      page.ticket && state.importTaken ? h(doc, "div", { class: "acts" }, h(doc, "button", { class: "link", type: "button", onclick: () => handlers.onOpenLegato(`/board?highlight_task=${encodeURIComponent(page.ticket!.key)}`) }, "Open that task")) : null))
  }
  if (rows.length) section.append(h(doc, "div", { class: "rows" }, ...rows))
  if (finished.length > 1) {
    section.append(h(doc, "button", { class: "disclose", type: "button", "aria-expanded": String(state.finishedOpen), onclick: () => handlers.onToggle("finished") },
      icon(doc, "tri", 10), state.finishedOpen ? "Fewer finished" : `${finished.length - 1} more finished`))
  }
  return section
}

function star(doc: Document, workflow: PageWorkflow, page: PageView, handlers: SidebarHandlers): HTMLElement {
  const on = page.favorites.includes(workflow.name)
  const label = `${on ? "Remove from" : "Add to"} favourites on ${page.kind.plural}`
  return h(doc, "button", {
    class: "star", type: "button", "aria-pressed": String(on), "aria-label": label, title: label,
    onclick: (event) => { event.stopPropagation(); handlers.onFavorite(workflow.name) },
  }, icon(doc, "star"))
}

function workflowRow(doc: Document, workflow: PageWorkflow, page: PageView, handlers: SidebarHandlers): HTMLElement {
  const open = openRunOf(page, workflow.name)
  const meta = h(doc, "div", { class: "row-meta" })
  if (open) {
    const shown = showRun(open)
    meta.append(pill(doc, shown.tone, shown.label), h(doc, "span", { class: "open-note" }, "one is open on this page"))
  } else {
    const parts: Child[] = []
    const from = workflow.fills.map((fill) => fill.input).join(", ")
    if (from) parts.push(h(doc, "em", {}, from), " from this page")
    else if (page.values.length) parts.push("Nothing from this page")
    const pending = workflow.fills.find((fill) => fill.pending)
    if (pending) parts.push(` · imports ${pending.value} first`)
    if (workflow.asks.length) parts.push(parts.length ? " · " : "", h(doc, "span", { class: "ask" }, `asks ${workflow.asks.join(", ")}`))
    if (!parts.length) parts.push("No inputs")
    meta.append(...parts.filter((part): part is Node | string => Boolean(part)))
  }
  const activate = (): void => open ? handlers.onOpenRun(open.id) : handlers.onOpenWorkflow(workflow.name)
  return h(doc, "div", {
    class: "row", role: "button", tabindex: "0", "data-workflow": workflow.name,
    onclick: activate,
    onkeydown: (event) => {
      const key = (event as KeyboardEvent).key
      if ((key === "Enter" || key === " ") && event.target === event.currentTarget) { event.preventDefault(); activate() }
    },
  },
  h(doc, "div", { class: "row-top" }, h(doc, "span", { class: "row-title" }, workflow.title || workflow.name), star(doc, workflow, page, handlers), icon(doc, "chev", 12)),
  workflow.description ? h(doc, "div", { class: "row-sub" }, workflow.description) : null,
  meta)
}

function workflowsSection(doc: Document, state: SidebarState, page: PageView, handlers: SidebarHandlers): HTMLElement {
  const groups = groupWorkflows(page, state.filter)
  const filtering = state.filter.trim() !== ""
  const section = h(doc, "section", { class: "sec" }, h(doc, "h3", { class: "sec-h" }, "Start a workflow"),
    h(doc, "label", { class: "filter" }, icon(doc, "search", 13),
      h(doc, "input", { type: "text", placeholder: "Filter workflows", value: state.filter, "aria-label": "Filter workflows", "data-focus": "filter",
        oninput: (event) => handlers.onFilter((event.target as HTMLInputElement).value) })))
  const group = (label: string, workflows: PageWorkflow[]): void => {
    if (!workflows.length) return
    section.append(h(doc, "div", { class: "group-h" }, label), h(doc, "div", { class: "rows" }, ...workflows.map((workflow) => workflowRow(doc, workflow, page, handlers))))
  }
  group(`Favourites on ${page.kind.plural}`, groups.favorites)
  group("Ready to start", groups.ready)
  group("Needs more input", groups.needs)
  const offered = groups.favorites.length + groups.ready.length + groups.needs.length
  if (page.values.length && !offered && !filtering) section.append(h(doc, "p", { class: "empty" }, "No workflow takes a value from this page."))
  if (groups.other.length) {
    const label = page.values.length ? "Other workflows" : "All workflows"
    const open = state.otherOpen || filtering || page.values.length === 0
    section.append(h(doc, "button", { class: "disclose", type: "button", "aria-expanded": String(open), onclick: () => handlers.onToggle("other") },
      icon(doc, "tri", 10), label, h(doc, "span", { class: "count" }, String(groups.other.length))))
    if (open) section.append(h(doc, "div", { class: "rows" }, ...groups.other.map((workflow) => workflowRow(doc, workflow, page, handlers))))
  }
  if (filtering && !offered && !groups.other.length) section.append(h(doc, "p", { class: "empty" }, `No workflow matches “${state.filter.trim()}”.`))
  return section
}

function scopeSection(doc: Document, state: SidebarState, handlers: SidebarHandlers): HTMLElement | null {
  const scope = state.scope
  if (!scope) return null
  const section = h(doc, "section", { class: "sec" })
  if (!scope.allowed) {
    section.append(h(doc, "h3", { class: "sec-h" }, "Scope"),
      h(doc, "div", { class: "notice" }, "Pin comments on elements of this site and send them to an agent.",
        h(doc, "div", { class: "acts" }, h(doc, "button", { class: "btn small", type: "button", onclick: handlers.onScopeAllow }, `Allow on ${scope.origin.replace(/^https?:\/\//, "")}`))))
  } else {
    section.append(h(doc, "h3", { class: "sec-h" }, "Scope",
      h(doc, "button", { class: "switch right", type: "button", role: "switch", "aria-checked": String(scope.pinMode), onclick: handlers.onScopeToggle }, "Pin mode", h(doc, "i", {}))),
    h(doc, "p", { class: "empty" }, scope.drafts === 1 ? "1 draft on this site. Send it from the Scope tray on the page." : scope.drafts > 1 ? `${scope.drafts} drafts on this site. Send them from the Scope tray on the page.` : "No drafts on this site."),
    h(doc, "p", { class: "hint" }, h(doc, "kbd", {}, "Alt"), "+", h(doc, "kbd", {}, "Shift"), "+", h(doc, "kbd", {}, "P"), " turns pin mode on or off."))
  }
  if (scope.error) section.append(h(doc, "div", { class: "alert", role: "alert" }, scope.error))
  return section
}

function field(doc: Document, name: string, input: WorkflowInput, required: boolean, value: string | undefined, handlers: SidebarHandlers): HTMLElement {
  const current = value ?? (input.default === undefined || input.default === null ? "" : String(input.default))
  const control = (): HTMLElement => {
    if (input.type === "boolean") {
      const on = current === "true"
      return h(doc, "button", { class: "switch", type: "button", role: "switch", "aria-checked": String(on), "aria-label": name, onclick: () => handlers.onForm(name, on ? "false" : "true") }, h(doc, "i", {}), on ? "On" : "Off")
    }
    if (input.choices && input.choices.length > 0 && input.choices.length <= 3) {
      return h(doc, "div", { class: "seg", role: "group", "aria-label": name }, ...input.choices.map((choice) =>
        h(doc, "button", { type: "button", "aria-pressed": String(String(choice) === current), onclick: () => handlers.onForm(name, String(choice)) }, String(choice))))
    }
    if (input.choices && input.choices.length > 3) {
      return h(doc, "select", { "aria-label": name, onchange: (event) => handlers.onForm(name, (event.target as HTMLSelectElement).value) },
        ...input.choices.map((choice) => h(doc, "option", { value: String(choice), selected: String(choice) === current }, String(choice))))
    }
    return h(doc, "input", {
      type: input.secret ? "password" : input.type === "integer" ? "number" : "text", value: current, "aria-label": name, "data-focus": `form:${name}`,
      placeholder: input.type === "task" ? "LEG-123" : input.type === "repository" ? "A repository preset's name" : undefined,
      oninput: (event) => handlers.onForm(name, (event.target as HTMLInputElement).value),
    })
  }
  return h(doc, "div", { class: "field" },
    h(doc, "div", { class: "lab" }, name, required ? h(doc, "span", { class: "req" }, "required") : null),
    input.description ? h(doc, "div", { class: "help" }, input.description) : null,
    control())
}

function launch(doc: Document, state: SidebarState, page: PageView, workflow: PageWorkflow, handlers: SidebarHandlers): HTMLElement[] {
  const form = launchForm(workflow, page)
  const body = h(doc, "div", { class: "sb-body" },
    h(doc, "button", { class: "back", type: "button", onclick: handlers.onHome }, icon(doc, "back", 12), page.id),
    h(doc, "div", { class: "lh" },
      h(doc, "h2", {}, workflow.title || workflow.name, star(doc, workflow, page, handlers)),
      workflow.description ? h(doc, "p", {}, workflow.description) : null,
      h(doc, "div", { class: "wf" }, workflow.name)))
  if (form.given.length) {
    body.append(h(doc, "section", { class: "sec" }, h(doc, "h3", { class: "sec-h" }, "From this page"),
      h(doc, "div", { class: "given" }, ...form.given.map((given) => {
        if (state.editing === given.input) {
          return h(doc, "div", { class: "given-row" }, h(doc, "span", { class: "n" }, given.input),
            h(doc, "input", { value: state.form[given.input] ?? given.value, "aria-label": given.input, "data-focus": `form:${given.input}`,
              oninput: (event) => handlers.onForm(given.input, (event.target as HTMLInputElement).value) }),
            h(doc, "button", { class: "link", type: "button", onclick: () => handlers.onEdit(undefined) }, "Done"))
        }
        const changed = state.form[given.input] !== undefined && state.form[given.input] !== given.value
        const note = given.pending && !changed ? "Imported to the board when the run starts" : given.note
        return h(doc, "div", { class: "given-row" }, h(doc, "span", { class: "n" }, given.input),
          h(doc, "span", { class: "v" }, state.form[given.input] ?? given.value, note && !changed ? h(doc, "small", {}, note.charAt(0).toUpperCase() + note.slice(1)) : null),
          h(doc, "button", { class: "link", type: "button", onclick: () => handlers.onEdit(given.input) }, "Change"))
      }))))
  }
  const inputs = h(doc, "section", { class: "sec" })
  if (form.asked.length) {
    inputs.append(h(doc, "h3", { class: "sec-h" }, "Inputs"), ...form.asked.map((asked) => field(doc, asked.name, asked.input, asked.required, state.form[asked.name], handlers)))
  }
  if (form.optional.length) {
    inputs.append(h(doc, "button", { class: "disclose", type: "button", "aria-expanded": String(state.optionalOpen), onclick: () => handlers.onToggle("optional") },
      icon(doc, "tri", 10), "Optional inputs", h(doc, "span", { class: "count" }, String(form.optional.length))))
    if (state.optionalOpen) inputs.append(h(doc, "div", { class: "optional" }, ...form.optional.map((optional) => field(doc, optional.name, optional.input, false, state.form[optional.name], handlers))))
  }
  if (state.launchError) {
    const refusal = state.launchError
    inputs.append(h(doc, "div", { class: "alert", role: "alert" }, refusal.error,
      refusal.link ? h(doc, "div", { class: "acts" }, h(doc, "button", { class: "link", type: "button", onclick: () => handlers.onOpenLegato(refusal.link!) }, "Open it in Legato")) : null))
  }
  if (inputs.childNodes.length) body.append(inputs)
  const missing = missingInputs(workflow, state.form).length > 0
  const foot = h(doc, "div", { class: "sb-foot" },
    h(doc, "button", { class: "btn", type: "button", onclick: handlers.onHome }, "Cancel"),
    h(doc, "button", { class: `btn primary block${state.starting ? " busy" : ""}`, type: "button", disabled: missing || state.starting, onclick: handlers.onStart }, state.starting ? "Starting…" : "Start"))
  return [body, foot]
}

const tabLabels: Record<RunTab, string> = { steps: "Steps", review: "Review", conversation: "Conversation" }

/** The tabs a run has: Review when it wrote Markdown, Conversation while an
 * attempt's agent may still answer. */
export function runTabs(view: WorkflowRunView | undefined, markdown: string | undefined): RunTab[] {
  const tabs: RunTab[] = ["steps"]
  if (markdown !== undefined) tabs.push("review")
  if (liveAgentOf(view)) tabs.push("conversation")
  return tabs
}

function runView(doc: Document, state: SidebarState, handlers: SidebarHandlers): HTMLElement[] {
  const current = state.run!
  const listed = state.page?.runs.find((run) => run.id === current.id)
  const run = current.view?.run ?? listed
  const body = h(doc, "div", { class: "sb-body" },
    h(doc, "button", { class: "back", type: "button", onclick: handlers.onHome }, icon(doc, "back", 12), state.page?.id ?? "Back"))
  if (!run) {
    body.append(h(doc, "section", { class: "sec" }, current.error ? h(doc, "div", { class: "alert", role: "alert" }, current.error) : h(doc, "div", { class: "skel", style: "height:80px" })))
    return [body]
  }
  const steps = current.view?.steps ?? []
  // The run's own steps once read, else those it was listed with.
  const withSteps = { ...run, steps: steps.length ? steps.map((step) => ({ step_id: step.step_id, title: step.title, status: step.status })) : (listed?.steps ?? run.steps) }
  const shown = showRun(withSteps)
  const tabs = runTabs(current.view, current.markdown)
  const tab = tabs.includes(state.tab) ? state.tab : "steps"
  body.append(runHeader(doc, run, shown))
  if (tabs.length > 1) body.append(runTabBar(doc, tabs, tab, state.conversation ? discussionStatus(state.conversation).tone === "needs" : shown.tone === "needs", handlers))
  if (current.error) body.append(h(doc, "section", { class: "sec" }, h(doc, "div", { class: "alert", role: "alert" }, current.error)))
  if (tab === "conversation") {
    body.append(conversationFeed(doc, state.conversation, handlers))
    return [body, composer(doc, state, handlers)]
  }
  body.append(tab === "review" ? reviewArticle(doc, current.markdown ?? "", handlers) : stepList(doc, steps, withSteps))
  const foot = h(doc, "div", { class: "sb-foot" },
    h(doc, "button", { class: "btn block", type: "button", onclick: () => handlers.onOpenLegato(`/workflows/runs/${encodeURIComponent(run.id)}`) }, "Open in Legato", icon(doc, "ext", 11)))
  return [body, foot]
}

function runHeader(doc: Document, run: WorkflowRun, shown: ReturnType<typeof showRun>): HTMLElement {
  return h(doc, "div", { class: "runh" },
    h(doc, "h2", {}, run.workflow_title || run.workflow_name, pill(doc, shown.tone, shown.label)),
    h(doc, "div", { class: "meta" }, `${run.id} · started ${ago(run.started_at ?? run.created_at)} ago`),
    shown.segments.length ? stepbar(doc, shown.segments, "steps") : null,
    shown.now ? h(doc, "div", { class: "now" }, shown.now) : null)
}

function runTabBar(doc: Document, tabs: RunTab[], selected: RunTab, conversationNeeds: boolean, handlers: SidebarHandlers): HTMLElement {
  return h(doc, "div", { class: "tabs", role: "tablist" }, ...tabs.map((name) =>
    h(doc, "button", { type: "button", role: "tab", "aria-selected": String(name === selected), onclick: () => handlers.onTab(name) },
      tabLabels[name], name === "conversation" && conversationNeeds ? h(doc, "span", { class: "dot", "aria-label": "needs you" }) : null)))
}

function stepList(doc: Document, steps: NonNullable<WorkflowRunView["steps"]>, run: WorkflowRun): HTMLElement {
  return h(doc, "section", { class: "sec" }, h(doc, "ol", { class: "steps" }, ...steps.map((step) => {
    const mark = stepMark({ step_id: step.step_id, title: step.title, status: step.status }, runLike(run))
    return h(doc, "li", { "data-tone": mark.tone ?? "todo" }, h(doc, "span", { class: "g", "aria-hidden": "true" }, mark.glyph),
      h(doc, "div", {}, h(doc, "div", { class: "t" }, step.title || step.step_id), step.error ? h(doc, "div", { class: "d" }, step.error) : null))
  })))
}

function reviewArticle(doc: Document, markdown: string, handlers: SidebarHandlers): HTMLElement {
  const article = h(doc, "article", {})
  renderSafeMarkdown(article, markdown)
  linkFileReferences(article, handlers.onOpenFile)
  return h(doc, "section", { class: "sec" }, article)
}

function conversationFeed(doc: Document, conversation: ConversationState | undefined, handlers: SidebarHandlers): HTMLElement {
  const feed = h(doc, "div", { class: "feed", "aria-live": "polite" })
  if (!conversation) return feed
  renderDiscussionFeed(feed, conversation.items, { onPermission: handlers.onPermission, onOpenFile: handlers.onOpenFile })
  if (conversation.error) feed.append(h(doc, "div", { class: "alert", role: "alert" }, conversation.error))
  else if (!conversation.items.length) feed.append(h(doc, "p", { class: "empty" }, conversation.loading ? "Loading the conversation…" : "Nothing said yet."))
  return feed
}

function composer(doc: Document, state: SidebarState, handlers: SidebarHandlers): HTMLElement {
  const box = h(doc, "textarea", { rows: "2", placeholder: "Ask the agent…", "aria-label": "Message to the agent", "data-focus": "composer",
    oninput: (event) => handlers.onComposer((event.target as HTMLTextAreaElement).value),
    onkeydown: (event) => {
      const key = event as KeyboardEvent
      if (key.key === "Enter" && !key.shiftKey && !key.isComposing) { event.preventDefault(); handlers.onSend() }
    } }) as HTMLTextAreaElement
  box.value = state.composer
  return h(doc, "form", { class: "composer", onsubmit: (event) => { event.preventDefault(); handlers.onSend() } },
    box,
    h(doc, "div", { class: "cf" }, h(doc, "span", {}, "Enter sends · Shift+Enter for a new line"),
      h(doc, "button", { class: "btn small primary", type: "submit", disabled: !state.conversation?.connected }, state.conversation?.busy ? "Queue" : "Send")))
}
