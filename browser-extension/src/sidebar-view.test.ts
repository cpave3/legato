// @vitest-environment jsdom
import { describe, expect, it, vi } from "vitest"
import type { PageView, PageWorkflow, WorkflowRun } from "./legato"
import { renderSidebar, runTabs, type SidebarHandlers, type SidebarState } from "./sidebar-view"

function handlers(): SidebarHandlers {
  return {
    onFilter: vi.fn(), onToggle: vi.fn(), onOpenWorkflow: vi.fn(), onOpenRun: vi.fn(), onHome: vi.fn(), onFavorite: vi.fn(),
    onImport: vi.fn(), onEdit: vi.fn(), onForm: vi.fn(), onStart: vi.fn(), onTab: vi.fn(), onOpenLegato: vi.fn(), onRetry: vi.fn(),
    onOptions: vi.fn(), onComposer: vi.fn(), onSend: vi.fn(), onPermission: vi.fn(), onOpenFile: vi.fn(),
  }
}

const workflow = (name: string, fit: PageWorkflow["fit"], extra: Partial<PageWorkflow> = {}): PageWorkflow =>
  ({ name, title: name, fit, fills: [], asks: [], inputs: {}, ...extra })

const run = (id: string, status: string, extra: Partial<WorkflowRun> = {}): WorkflowRun =>
  ({ id, workflow_name: "discuss-pr", workflow_title: "Discuss pull request", inputs_json: "{}", status, current_step_id: "", created_at: "2026-12-04T00:00:00Z", ...extra })

function jiraPage(extra: Partial<PageView> = {}): PageView {
  return {
    kind: { id: "jira.issue", site: "Jira", label: "Jira issue", plural: "Jira issues" },
    id: "AG-9804 · Jira",
    values: [{ name: "ticket", type: "string", value: "AG-9804" }, { name: "task", type: "task", value: "AG-9804", pending: true }],
    ticket: { provider: "jira", key: "AG-9804" },
    runs: [],
    favorites: ["estimate"],
    workflows: [
      workflow("estimate", "ready", { title: "Estimate a ticket", fills: [{ input: "ticket", value: "AG-9804" }] }),
      workflow("ship", "needs", { title: "Ticket to merged pull request", fills: [{ input: "task", value: "AG-9804", pending: true }], asks: ["repo"],
        inputs: { task: { type: "task", required: true }, repo: { type: "string", required: true, description: "GitHub owner/repository" }, macro: { type: "string", default: "Implement" } } }),
      workflow("standup", "other", { title: "Morning standup" }),
    ],
    ...extra,
  }
}

function state(extra: Partial<SidebarState> = {}): SidebarState {
  return {
    conn: "ok", server: "localhost:3080", pageTitle: "Checkout fails with a gift card", view: { kind: "home" }, filter: "", otherOpen: false,
    finishedOpen: false, optionalOpen: false, form: {}, starting: false, importing: false, tab: "steps", composer: "", page: jiraPage(), ...extra,
  }
}

function draw(s: SidebarState, h = handlers()): { root: HTMLElement; h: SidebarHandlers } {
  const root = document.createElement("div")
  renderSidebar(root, s, h)
  return { root, h }
}

describe("the sidebar on a page", () => {
  it("names the page, its values, and has no logo", () => {
    const { root } = draw(state())
    expect(root.querySelector(".ctx-title")?.textContent).toBe("Checkout fails with a gift card")
    expect([...root.querySelectorAll(".val b")].map((b) => b.textContent)).toEqual(["ticket", "task"])
    expect(root.querySelector(".val[data-pending]")?.textContent).toContain("not on the board")
    expect(root.querySelector(".mark")).toBeNull()
  })

  it("lists favourites first under the kind's name, then what fits, with what each takes and asks", () => {
    const { root } = draw(state())
    expect([...root.querySelectorAll(".group-h")].map((g) => g.textContent)).toEqual(["Favourites on Jira issues", "Needs more input"])
    const ship = root.querySelector("[data-workflow='ship'] .row-meta")!
    expect(ship.textContent).toBe("task from this page · imports AG-9804 first · asks repo")
    expect(root.querySelector(".disclose")?.textContent).toContain("Other workflows1")
  })

  it("stars a workflow without opening it", () => {
    const { root, h } = draw(state())
    root.querySelector<HTMLButtonElement>("[data-workflow='ship'] .star")!.click()
    expect(h.onFavorite).toHaveBeenCalledWith("ship")
    expect(h.onOpenWorkflow).not.toHaveBeenCalled()
    expect(root.querySelector("[data-workflow='estimate'] .star")?.getAttribute("aria-pressed")).toBe("true")
  })

  it("imports the ticket in place", () => {
    const { root, h } = draw(state())
    const button = [...root.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === "Import to Legato")!
    button.click()
    expect(h.onImport).toHaveBeenCalled()
    const importing = draw(state({ importing: true })).root
    expect([...importing.querySelectorAll<HTMLButtonElement>("button")].find((b) => b.textContent === "Importing…")?.disabled).toBe(true)
  })

  it("links the task that holds the key only when Legato says another provider's does", () => {
    const failed = draw(state({ importError: "get issue: no such host" })).root
    expect(failed.querySelector(".alert")?.textContent).toBe("get issue: no such host")
    const taken = draw(state({ importError: "AG-9804: the key is a task from another provider", importTaken: true })).root
    expect(taken.querySelector(".alert button")?.textContent).toBe("Open that task")
  })

  it("opens the run of a workflow still going on the page instead of offering another", () => {
    const page = jiraPage({ runs: [run("wr-1", "running", { workflow_name: "estimate", workflow_title: "Estimate a ticket" })] })
    const { root, h } = draw(state({ page }))
    root.querySelector<HTMLElement>("[data-workflow='estimate']")!.click()
    expect(h.onOpenRun).toHaveBeenCalledWith("wr-1")
    expect(root.querySelector("[data-workflow='estimate'] .row-meta")?.textContent).toContain("one is open on this page")
  })

  it("says when nothing matches the filter", () => {
    const { root } = draw(state({ filter: "deploy" }))
    expect(root.textContent).toContain("No workflow matches “deploy”.")
  })

  it("says Legato is not answering once, then the advice", () => {
    const { root } = draw(state({ conn: "unreachable", page: undefined, error: "Could not reach Legato at http://localhost:3080. Check that Legato is running." }))
    expect(root.querySelector(".alert b")?.textContent).toBe("Legato isn't answering at localhost:3080.")
    expect(root.querySelector(".alert .detail")?.textContent).toBe("Check that Legato is running.")
  })

  it("says why Legato cannot answer, with what to do", () => {
    const { root, h } = draw(state({ conn: "token", page: undefined }))
    expect(root.querySelector(".alert")?.textContent).toContain("Legato refused the token.")
    ;[...root.querySelectorAll<HTMLButtonElement>(".alert button")].find((b) => b.textContent === "Open Options")!.click()
    expect(h.onOptions).toHaveBeenCalled()
  })
})

describe("the launch form", () => {
  it("shows the page's values apart and waits for what it asks", () => {
    const { root, h } = draw(state({ view: { kind: "launch", workflow: "ship" } }))
    expect(root.querySelector(".given-row .n")?.textContent).toBe("task")
    expect(root.querySelector(".given-row small")?.textContent).toBe("Imported to the board when the run starts")
    expect(root.querySelector(".field .lab")?.textContent).toBe("reporequired")
    const start = root.querySelector<HTMLButtonElement>(".sb-foot .btn.primary")!
    expect(start.disabled).toBe(true)
    expect(root.querySelector(".disclose")?.textContent).toContain("Optional inputs1")

    const ready = draw(state({ view: { kind: "launch", workflow: "ship" }, form: { repo: "acme/agora" } }), h).root
    ready.querySelector<HTMLButtonElement>(".sb-foot .btn.primary")!.click()
    expect(h.onStart).toHaveBeenCalled()
  })

  it("shows Legato's refusal with its link", () => {
    const { root, h } = draw(state({ view: { kind: "launch", workflow: "ship" }, launchError: { error: "already in a review loop", link: "/workflows/runs/wr-9" } }))
    expect(root.querySelector(".alert")?.textContent).toContain("already in a review loop")
    root.querySelector<HTMLButtonElement>(".alert button")!.click()
    expect(h.onOpenLegato).toHaveBeenCalledWith("/workflows/runs/wr-9")
  })
})

describe("a run", () => {
  it("has Review for its Markdown and Conversation while its agent may answer", () => {
    const live = [{ id: "1", step_id: "implement", status: "running", agent_id: "LEG-7" }]
    expect(runTabs({ run: run("a", "running", { task_id: "wf-card" }), attempts: live }, undefined)).toEqual(["steps", "conversation"])
    expect(runTabs({ run: run("a", "succeeded"), attempts: live }, "# Review")).toEqual(["steps", "review"])
    // A run whose task has no live attempt has no one to talk to.
    expect(runTabs({ run: run("a", "running", { task_id: "wf-card" }), attempts: [] }, undefined)).toEqual(["steps"])
  })

  it("draws a review as safe Markdown", () => {
    const page = jiraPage({ runs: [run("wr-1", "succeeded", { workflow_name: "review-pr", workflow_title: "Review pull request" })] })
    const { root } = draw(state({ page, view: { kind: "run", runId: "wr-1" }, tab: "review", run: { id: "wr-1", markdown: "## Findings\n<script>alert(1)</script>" } }))
    expect(root.querySelector("article h2")?.textContent).toBe("Findings")
    expect(root.querySelector("article script")).toBeNull()
  })
})

describe("Scope in the sidebar", () => {
  // A click in the sidebar gives Chrome's activeTab to nothing, so pins
  // made in a pin mode it started would have no screenshot.
  it("says how pin mode stands and how to start it on the page, with no switch of its own", () => {
    const { root } = draw(state({ scope: { origin: "http://localhost:5173", allowed: true, pinMode: true, drafts: 2 } }))
    const section = [...root.querySelectorAll("section")].find((s) => s.querySelector("h3")?.textContent?.startsWith("Scope"))!
    expect(section.querySelector("h3")?.textContent).toBe("ScopePin mode on")
    expect(section.textContent).toContain("2 drafts. Send them from the Scope tray on the page.")
    expect(section.textContent).toContain("right-click it and choose Scope: turn pin mode on or off")
    expect(section.querySelector("button")).toBeNull()
  })
})
