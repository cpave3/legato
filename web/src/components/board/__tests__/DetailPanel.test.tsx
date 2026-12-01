import { describe, expect, it, afterEach, vi } from "vitest"
import { render as renderPlain, screen, cleanup, fireEvent, within } from "@testing-library/react"
import type { ReactElement } from "react"
import { MemoryRouter } from "react-router-dom"
import userEvent from "@testing-library/user-event"
import { DetailPanel } from "../DetailPanel"
import type { CardDetail, PRMetaView } from "../../../lib/board-types"
import { pull } from "../../../lib/__tests__/fixtures/pullStatuses"

// The panel has links to other pages.
const render = (ui: ReactElement) => renderPlain(ui, { wrapper: MemoryRouter })
vi.mock("../TaskAgentAction",()=>({TaskAgentAction:({ taskId, worktreePath, rememberedWorkingDir, resumableAgentKinds }: { taskId: string; worktreePath?: string; rememberedWorkingDir?: string; resumableAgentKinds?: string[] })=> <button data-task-primary-action data-task-id={taskId} data-worktree-path={worktreePath} data-remembered-working-dir={rememberedWorkingDir} data-resumable-agent-kinds={JSON.stringify(resumableAgentKinds)} className="min-h-9 w-full" type="button">Open agent</button>}))
vi.mock("../TaskActivityTabs",()=>({TaskActivityTabs:()=>null}))
vi.mock("../EarlierSessions",()=>({EarlierSessions:()=>null}))

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

function makeCard(overrides: Partial<CardDetail> = {}): CardDetail {
  return {
    id: "T-1",
    title: "Test title",
    description_md: "Desc text",
    local_description_md: "Desc text",
    remote_description_md: "",
    status: "Doing",
    priority: "High",
    provider: "",
    remote_id: "",
    remote_meta: {},
    workspace_id: null,
    pr_meta: null,
    code_context: null,
    has_chimera_session: false,
    resumable_agent_kinds: [],
    swarm_active_step: 0,
    swarm_step_names: [],
    created_at: "2025-01-01",
    updated_at: "2025-01-01",
    ...overrides,
  }
}

function renderPanel(card = makeCard(), overrides: Partial<React.ComponentProps<typeof DetailPanel>> = {}) {
  const props: React.ComponentProps<typeof DetailPanel> = {
    card, onClose: vi.fn(), onEditTitle: vi.fn(), onEditDescription: vi.fn(), onMove: vi.fn(), onDelete: vi.fn(),
    onLinkPR: vi.fn(), onRefreshPR: vi.fn(), onRediscoverPR: vi.fn(), onCopyDescription: vi.fn(), onCopyFull: vi.fn(),
    onOpenURL: vi.fn(), onCancelSwarm: vi.fn(), ...overrides,
  }
  return { ...render(<DetailPanel {...props} />), props }
}

describe("DetailPanel", () => {
  it.each([false, true])("contains modal keyboard focus and restores the opener on close (desktop=%s)", async (desktop) => {
    vi.stubGlobal("matchMedia", (query: string) => ({ matches: desktop, media: query, addEventListener() {}, removeEventListener() {} }))
    const user = userEvent.setup()
    render(<button type="button">Open details</button>)
    const opener = screen.getByRole("button", { name: "Open details" })
    opener.focus()
    const { unmount } = renderPanel()
    const dialog = screen.getByRole("dialog", { name: "Test title" })
    expect(dialog.contains(document.activeElement)).toBe(true)
    const first = within(dialog).getByRole("button", { name: "Close task details" })
    first.focus()
    await user.keyboard("{Shift>}{Tab}{/Shift}")
    expect(document.activeElement).toBe(within(dialog).getByRole("button", { name: "Delete task" }))
    unmount()
    expect(document.activeElement).toBe(opener)
  })

  it("places the agent action before mobile content while preserving its desktop Work placement", () => {
    const worktree = { primary_dir: "/repo", path: "/trees/t-1", branch: "t-1", base_branch: "main" }
    const code_context = { repo: "acme/widget", branch: "", head_sha: "", working_dir: "/repos/remembered", base_branch: "", repo_source: "manual", branch_source: "" }
    const { container } = renderPanel(makeCard({ worktree, code_context, resumable_agent_kinds: ["claude-code", "codex"] }), { worktreesEnabled: true })
    const dialog = screen.getByRole("dialog", { name: "Test title" })
    const layout = container.querySelector("[data-task-detail-layout]")
    const mobileAction = container.querySelector("[data-task-agent-action='mobile']")
    const desktopAction = container.querySelector("[data-task-agent-action='desktop']")

    expect(dialog.className).toContain("max-w-5xl")
    expect(layout?.className).toContain("lg:grid-cols-[minmax(0,1fr)_18rem]")
    expect(mobileAction?.className).toContain("lg:hidden")
    expect(mobileAction?.nextElementSibling).toBe(layout)
    expect(desktopAction?.className).toContain("hidden")
    expect(desktopAction?.className).toContain("lg:block")
    expect(screen.getByRole("main", { name: "Task content" })).toBeTruthy()
    expect(screen.getByRole("complementary", { name: "Task properties and actions" })).toBeTruthy()
    expect(within(screen.getByRole("heading", { name: "Work" }).parentElement as HTMLElement).getByRole("button", { name: "Open agent" })).toBeTruthy()
    expect(screen.getByRole("heading", { name: "Edit" })).toBeTruthy()
    expect(screen.getByRole("heading", { name: "More actions" })).toBeTruthy()

    for (const placement of [mobileAction, desktopAction]) {
      const action = placement?.querySelector("[data-task-primary-action]")
      expect(action?.getAttribute("data-task-id")).toBe("T-1")
      expect(action?.getAttribute("data-worktree-path")).toBe("/trees/t-1")
      expect(action?.getAttribute("data-remembered-working-dir")).toBe("/repos/remembered")
      expect(action?.getAttribute("data-resumable-agent-kinds")).toBe(JSON.stringify(["claude-code", "codex"]))
    }
    const actions = container.querySelector("[data-task-actions]")
    for (const action of Array.from(actions?.querySelectorAll("button") ?? [])) {
      expect(action.className).toContain("w-full")
    }
    expect(screen.getByRole("button", { name: "Delete task" }).className).toContain("text-red")
  })

  it("offers creation only when enabled and displays an existing worktree", () => {
    const onCreateWorktree = vi.fn()
    const rendered = renderPanel(makeCard(), { worktreesEnabled: true, onCreateWorktree })
    fireEvent.click(screen.getByRole("button", { name: "Create worktree" }))
    expect(onCreateWorktree).toHaveBeenCalledOnce()

    const worktree = { primary_dir: "/repo", path: "/trees/t-1", branch: "t-1", base_branch: "main" }
    rendered.rerender(<DetailPanel {...rendered.props} card={makeCard({ worktree })} worktreesEnabled />)
    expect(screen.queryByRole("button", { name: "Create worktree" })).toBeNull()
    expect(screen.getByText("/trees/t-1")).toBeTruthy()
  })

  it("shows context and invokes targeted PR actions", () => {
    const onRefreshPR = vi.fn()
    const onRediscoverPR = vi.fn()
    renderPanel(makeCard({
      code_context: { repo: "acme/widget", branch: "feature/T-1", head_sha: "", working_dir: "", base_branch: "main", repo_source: "worktree", branch_source: "worktree" },
      pr_meta: { repo: "acme/widget", branch: "feature/T-1", pr_number: 42, pr_url: "https://github.com/acme/widget/pull/42", state: "OPEN", is_draft: false, review_decision: "", check_status: "", comment_count: 0, pinned: false, match_method: "branch", sync_outcome: "linked", sync_error: "" },
    }), { onRefreshPR, onRediscoverPR })
    expect(screen.getByText("acme/widget")).toBeTruthy()
    expect(screen.getByText("feature/T-1")).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: "Refresh pull request" }))
    fireEvent.click(screen.getByRole("button", { name: "Rediscover pull request" }))
    expect(onRefreshPR).toHaveBeenCalledOnce()
    expect(onRediscoverPR).toHaveBeenCalledOnce()
  })

  it("lists every pull request of a stack in order, each with its state", () => {
    const pr = (number: number, more: Partial<PRMetaView> = {}): PRMetaView => ({ repo: "acme/widget", branch: `stack-${number}`, pr_number: number, pr_url: `https://github.com/acme/widget/pull/${number}`, state: "OPEN", is_draft: false, review_decision: "", check_status: "", comment_count: 0, pinned: false, match_method: "branch", sync_outcome: "linked", sync_error: "", ...more })
    renderPanel(makeCard({
      pr_meta: pr(11),
      pull_requests: [pr(11, { status: pull("failing") }), pr(12, { is_draft: true, status: pull("draft") }), pr(13, { state: "MERGED", status: pull("merged") })],
    }))
    const list = screen.getByRole("list", { name: "Pull requests" })
    const items = within(list).getAllByRole("listitem")
    expect(items.map(item => within(item).getByRole("link").textContent)).toEqual(["#11", "#12", "#13"])
    expect(within(items[0]).getByRole("link").getAttribute("href")).toBe("https://github.com/acme/widget/pull/11")
    expect(within(items[0]).getByText("CI failing: go")).toBeTruthy()
    expect(within(items[1]).getByText("stack-12")).toBeTruthy()
    expect(within(items[2]).getByText("Merged")).toBeTruthy()
  })

  it("names where a pull request stands and its comments", () => {
    const pr = (number: number, more: Partial<PRMetaView> = {}): PRMetaView => ({ repo: "acme/widget", branch: "", pr_number: number, pr_url: `https://github.com/acme/widget/pull/${number}`, state: "OPEN", is_draft: false, review_decision: "", check_status: "", comment_count: 0, pinned: false, match_method: "branch", sync_outcome: "linked", sync_error: "", ...more })
    renderPanel(makeCard({
      pr_meta: pr(1),
      pull_requests: [
        pr(1, { status: pull("ready", { notes: ["Also failing on main: docs"] }), comment_count: 3 }),
        pr(2, { status: pull(["changes", "running"]) }),
      ],
    }))
    const items = within(screen.getByRole("list", { name: "Pull requests" })).getAllByRole("listitem")
    expect(within(items[0]).getByText("Ready to merge").className).toContain("text-lw-live")
    expect(within(items[0]).getByText("· Also failing on main: docs")).toBeTruthy()
    expect(within(items[0]).getByText("3 comments")).toBeTruthy()
    expect(within(items[1]).getByText("Changes requested · Checks running (E2E)").className).toContain("text-lw-error")
    // No branch name beside a pull request without one.
    expect(items[0].querySelector(".font-mono")).toBeNull()
    expect(screen.getByText("Pull requests", { selector: "dt" })).toBeTruthy()
  })

  it("names one pull request in the singular, without its branch", () => {
    const pr: PRMetaView = { repo: "acme/widget", branch: "fix", pr_number: 5, pr_url: "u", state: "OPEN", is_draft: false, review_decision: "", check_status: "", comment_count: 0, pinned: false, match_method: "branch", sync_outcome: "linked", sync_error: "" }
    renderPanel(makeCard({ pr_meta: pr, pull_requests: [pr] }))
    expect(screen.getByText("Pull request", { selector: "dt" })).toBeTruthy()
    expect(screen.queryByText("fix")).toBeNull()
    expect(screen.getByRole("button", { name: "Open in browser" })).toBeTruthy()
  })

  it("says how syncing the pull request went when none is linked", () => {
    renderPanel(makeCard({
      pr_meta: { repo: "acme/widget", branch: "b", pr_number: 0, pr_url: "", state: "", is_draft: false, review_decision: "", check_status: "", comment_count: 0, pinned: false, match_method: "", sync_outcome: "not_found", sync_error: "no PR for branch" },
      pull_requests: [],
    }))
    const properties = screen.getByRole("complementary", { name: "Task properties and actions" })
    expect(within(properties).getByText("PR sync", { selector: "dt" }).nextElementSibling?.textContent).toBe("not found — no PR for branch")
    expect(screen.queryByRole("button", { name: "Refresh pull request" })).toBeNull()
    expect(screen.queryByRole("button", { name: "Rediscover pull request" })).toBeNull()
    expect(screen.queryByRole("button", { name: "Open in browser" })).toBeNull()
  })

  it("names the repository without a code branch, and offers the provider's page", () => {
    renderPanel(makeCard({
      provider: "jira",
      remote_meta: { url: "https://acme.atlassian.net/browse/A-1", issue_type: "Bug" },
      code_context: { repo: "acme/widget", branch: "", head_sha: "", working_dir: "", base_branch: "", repo_source: "manual", branch_source: "" },
    }))
    const properties = screen.getByRole("complementary", { name: "Task properties and actions" })
    expect(within(properties).getByText("Repository", { selector: "dt" })).toBeTruthy()
    expect(within(properties).queryByText("Code branch", { selector: "dt" })).toBeNull()
    expect(within(properties).getByText("Type", { selector: "dt" }).nextElementSibling?.textContent).toBe("Bug")
    expect(screen.getByRole("button", { name: "Open in browser" })).toBeTruthy()
    expect(screen.getByRole("button", { name: "Rediscover pull request" })).toBeTruthy()
  })

  it("says Open issue for a link without a provider", () => {
    renderPanel(makeCard({ remote_meta: { url: "https://example.com/1" } }))
    expect(screen.getByRole("link", { name: "Open issue" })).toBeTruthy()
  })

  it("says a local task has no description, and edits it by name", () => {
    const onEditDescription = vi.fn()
    renderPanel(makeCard({ description_md: "" }), { onEditDescription })
    expect(screen.getByText("No description")).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: "Edit" }))
    expect(onEditDescription).toHaveBeenCalledOnce()
  })

  it("leaves the status and priority out when a task has none", () => {
    renderPanel(makeCard({ status: "", priority: "" }))
    expect(screen.queryByText(/priority/)).toBeNull()
    expect(screen.queryByText("Doing")).toBeNull()
    renderPanel(makeCard())
    expect(screen.getByText("High priority")).toBeTruthy()
  })

  it("links an away task's session history on its worker, and hides the swarm's cancel", () => {
    const away = {
      worker_instance_id: "srv-1", worker: "vm-1", handoff_id: "ho-1", worker_task_id: "w-1", purpose: "find-out", kind: "pushed-branch",
      repo: "acme/widget", branch: "fix/x", left_column: "Doing", handed_off_at: "2026-11-05T09:00:00Z", url: "https://vm-1.lan:3080/board?highlight_task=w-1",
    }
    renderPanel(makeCard({ swarm_working_dir: "/tmp/w" }), { away })
    const link = screen.getByRole("link", { name: "Session history on vm-1" })
    expect(link.getAttribute("href")).toContain("vm-1.lan:3080")
    expect(screen.getByText("Changes come from vm-1 when the task comes back.")).toBeTruthy()
    expect(screen.getByText("fix/x")).toBeTruthy()
    expect(screen.queryByRole("button", { name: "Cancel swarm" })).toBeNull()
  })

  it("says nothing of a worker's pages when the away task has no address", () => {
    const away = {
      worker_instance_id: "srv-1", worker: "vm-1", handoff_id: "ho-1", worker_task_id: "w-1", purpose: "make-change", kind: "new-branch",
      repo: "acme/widget", branch: "legato/t-1", left_column: "Doing", handed_off_at: "2026-11-05T09:00:00Z",
    }
    renderPanel(makeCard(), { away })
    expect(screen.queryByRole("link", { name: /on vm-1/ })).toBeNull()
  })

  it("closes on a click outside, but not inside", () => {
    const onClose = vi.fn()
    const { container } = renderPanel(makeCard(), { onClose })
    fireEvent.click(screen.getByRole("dialog"))
    expect(onClose).not.toHaveBeenCalled()
    fireEvent.click(container.firstElementChild as HTMLElement)
    expect(onClose).toHaveBeenCalledOnce()
  })

  it("stays below action modals in the board stacking order", () => {
    const { container } = render(
      <DetailPanel card={makeCard()} onClose={() => {}} onEditTitle={() => {}} onEditDescription={() => {}} onMove={() => {}} onDelete={() => {}} onLinkPR={() => {}} onCopyDescription={() => {}} onCopyFull={() => {}} onOpenURL={() => {}} onCancelSwarm={() => {}} />
    )
    expect(container.firstElementChild?.className).toContain("z-40")
  })

  it("renders title", () => {
    render(<DetailPanel card={makeCard()} onClose={() => {}} onEditTitle={() => {}} onEditDescription={() => {}} onMove={() => {}} onDelete={() => {}} onLinkPR={() => {}} onCopyDescription={() => {}} onCopyFull={() => {}} onOpenURL={() => {}} onCancelSwarm={() => {}} />)
    expect(screen.getByText("Test title")).toBeTruthy()
    expect(screen.getByRole("link", { name: "Open in Mission Control" }).getAttribute("href")).toBe(`/mission/${makeCard().id}`)
  })

  it("shows edit buttons for local task", () => {
    render(<DetailPanel card={makeCard({ provider: "" })} onClose={() => {}} onEditTitle={() => {}} onEditDescription={() => {}} onMove={() => {}} onDelete={() => {}} onLinkPR={() => {}} onCopyDescription={() => {}} onCopyFull={() => {}} onOpenURL={() => {}} onCancelSwarm={() => {}} />)
    expect(screen.getByText(/Edit title/)).toBeTruthy()
    expect(screen.getByText(/Edit desc/)).toBeTruthy()
  })

  it("shows remote and Legato details as independent expanded accordions", () => {
    const { container } = renderPanel(makeCard({
      provider: "jira",
      description_md: "## Remote acceptance\n\n- A long remote description\n\n## Legato approach\n\n1. A long local description",
      remote_description_md: "## Remote acceptance\n\n- A long remote description",
      local_description_md: "## Legato approach\n\n1. A long local description",
    }))

    const remote = container.querySelector("[data-description-section='remote']") as HTMLDetailsElement
    const local = container.querySelector("[data-description-section='local']") as HTMLDetailsElement
    expect(remote.open).toBe(true)
    expect(local.open).toBe(true)
    expect(within(remote).getByRole("heading", { name: "Remote acceptance" })).toBeTruthy()
    expect(within(remote).getByRole("list").tagName).toBe("UL")
    expect(within(local).getByRole("heading", { name: "Legato approach" })).toBeTruthy()
    expect(within(local).getByRole("list").tagName).toBe("OL")
    expect(screen.queryByText(/## Legato approach/)).toBeNull()

    fireEvent.click(screen.getByText("Remote ticket details"))
    expect(remote.open).toBe(false)
    expect(local.open).toBe(true)
    fireEvent.click(screen.getByText("Legato details"))
    expect(local.open).toBe(false)
  })

  it("shows empty Legato details separately from provider content", () => {
    renderPanel(makeCard({ provider: "jira", description_md: "Provider only", remote_description_md: "Provider only", local_description_md: "" }))
    expect(screen.getByText("Provider only")).toBeTruthy()
    expect(screen.getByText("No Legato details")).toBeTruthy()
  })

  it("shows a handed-off Jira task's text read only under its key, with only its Legato details editable", () => {
    const onEditDescription = vi.fn()
    const { container } = renderPanel(makeCard({
      provider: "jira-copy",
      remote_id: "ACME-12",
      remote_description_md: "Carts over 50 items time out.",
      local_description_md: "Start with the serializer.",
      remote_meta: { url: "https://acme.atlassian.net/browse/ACME-12" },
    }), { onEditDescription })
    const remote = container.querySelector("[data-description-section='remote']") as HTMLDetailsElement
    expect(within(remote).getByText("From Jira ACME-12 (read only)")).toBeTruthy()
    expect(within(remote).getByText("Carts over 50 items time out.")).toBeTruthy()
    expect(screen.queryByText(/Edit title/)).toBeNull()
    fireEvent.click(screen.getAllByRole("button", { name: "Edit Legato details" })[0])
    expect(onEditDescription).toHaveBeenCalledOnce()
    expect(screen.getByRole("link", { name: "Open in Jira" })).toBeTruthy()
  })

  it("shows a handed-off Burnlite task's text read only under its key", () => {
    const { container } = renderPanel(makeCard({
      provider: "burnlite-copy",
      remote_id: "LEG-33",
      remote_description_md: "A card should say how long its task is estimated to take.",
      local_description_md: "Keep it to one line.",
      remote_meta: { url: "https://burnlite.example/LEG-33" },
    }))
    const remote = container.querySelector("[data-description-section='remote']") as HTMLDetailsElement
    expect(within(remote).getByText("From Burnlite LEG-33 (read only)")).toBeTruthy()
    expect(screen.queryByText(/Edit title/)).toBeNull()
    expect(screen.getByRole("link", { name: "Open in Burnlite" })).toBeTruthy()
  })

  it("offers Legato detail editing but not title editing for a remote task", () => {
    const onEditDescription = vi.fn()
    render(<DetailPanel card={makeCard({ provider: "jira" })} onClose={() => {}} onEditTitle={() => {}} onEditDescription={onEditDescription} onMove={() => {}} onDelete={() => {}} onLinkPR={() => {}} onCopyDescription={() => {}} onCopyFull={() => {}} onOpenURL={() => {}} onCancelSwarm={() => {}} />)
    expect(screen.queryByText(/Edit title/)).toBeNull()
    const buttons = screen.getAllByRole("button", { name: "Edit Legato details" })
    expect(buttons.length).toBeGreaterThan(0)
    fireEvent.click(buttons[0])
    expect(onEditDescription).toHaveBeenCalledOnce()
  })

  it("shows cancel swarm button when swarm_working_dir is present", () => {
    render(<DetailPanel card={makeCard({ swarm_working_dir: "/tmp/work" })} onClose={() => {}} onEditTitle={() => {}} onEditDescription={() => {}} onMove={() => {}} onDelete={() => {}} onLinkPR={() => {}} onCopyDescription={() => {}} onCopyFull={() => {}} onOpenURL={() => {}} onCancelSwarm={() => {}} />)
    expect(screen.getByText(/Cancel swarm/)).toBeTruthy()
  })

  it("shows cancel swarm button when swarm_stats is present", () => {
    render(<DetailPanel card={makeCard({ swarm_stats: { total: 2, done: 1, in_review: 0, building: 0, queued: 1, rejected: 0 } })} onClose={() => {}} onEditTitle={() => {}} onEditDescription={() => {}} onMove={() => {}} onDelete={() => {}} onLinkPR={() => {}} onCopyDescription={() => {}} onCopyFull={() => {}} onOpenURL={() => {}} onCancelSwarm={() => {}} />)
    expect(screen.getByText(/Cancel swarm/)).toBeTruthy()
  })

  it("hides cancel swarm button when no swarm state", () => {
    render(<DetailPanel card={makeCard()} onClose={() => {}} onEditTitle={() => {}} onEditDescription={() => {}} onMove={() => {}} onDelete={() => {}} onLinkPR={() => {}} onCopyDescription={() => {}} onCopyFull={() => {}} onOpenURL={() => {}} onCancelSwarm={() => {}} />)
    expect(screen.queryByText(/Cancel swarm/)).toBeNull()
  })

  it("names a Burnlite task's milestone and claim holder in Burnlite's words, with its estimate and blockers", () => {
    renderPanel(makeCard({
      provider: "burnlite",
      priority: "",
      remote_meta: {
        issue_type: "Work", epic_key: "EST-1", epic_name: "Launch", assignee: "claude-7", labels: "web, api",
        size: "Medium", uncertainty: "High", blocked_by: "EST-40, EST-41", url: "https://burnlite.example/EST-42",
      },
    }))
    const properties = screen.getByRole("complementary", { name: "Task properties and actions" })
    const value = (label: string) => within(properties).getByText(label, { selector: "dt" }).nextElementSibling?.textContent
    expect(value("Milestone")).toBe("Launch")
    expect(value("Claimed by")).toBe("claude-7")
    expect(value("Size")).toBe("Medium")
    expect(value("Uncertainty")).toBe("High")
    expect(value("Blocked by")).toBe("EST-40, EST-41")
    expect(value("Labels")).toBe("web, api")
    expect(within(properties).queryByText("Epic", { selector: "dt" })).toBeNull()
    expect(within(properties).getByRole("link", { name: "Open in Burnlite" }).getAttribute("href")).toBe("https://burnlite.example/EST-42")
    expect(screen.queryByText(/priority/)).toBeNull()
  })

  it("says how a closed task was resolved, whatever its provider", () => {
    renderPanel(makeCard({ provider: "jira", remote_meta: { resolution: "Shipped in v1.2", epic_name: "Platform", assignee: "Ada" } }))
    const properties = screen.getByRole("complementary", { name: "Task properties and actions" })
    const value = (label: string) => within(properties).getByText(label, { selector: "dt" }).nextElementSibling?.textContent
    expect(value("Resolution")).toBe("Shipped in v1.2")
    expect(value("Epic")).toBe("Platform")
    expect(value("Assignee")).toBe("Ada")
    expect(within(properties).queryByText("Milestone", { selector: "dt" })).toBeNull()
  })

  it("shows an away task read-only, naming the worker", () => {
    const away = {
      worker_instance_id: "srv-1", worker: "vm-1", handoff_id: "ho-1", worker_task_id: "w-1", purpose: "make-change", kind: "new-branch",
      repo: "acme/widget", branch: "legato/t-1", left_column: "Doing", handed_off_at: "2026-11-05T09:00:00Z", url: "https://vm-1.lan:3080/board?highlight_task=w-1",
    }
    renderPanel(makeCard(), { away, worktreesEnabled: true })
    const dialog = screen.getByRole("dialog", { name: "Test title" })
    expect(within(dialog).getByText(/away on vm-1/i)).toBeTruthy()
    expect(within(dialog).getByText(/read-only while away/i)).toBeTruthy()
    expect(within(dialog).getByRole("link", { name: "Open on vm-1" })).toBeTruthy()
    for (const name of [/^Edit/, "Move task", "Delete task", "Link pull request", "Open agent", "Create worktree"]) {
      expect(within(dialog).queryByRole("button", { name })).toBeNull()
    }
    expect(within(dialog).getByRole("button", { name: "Copy description" })).toBeTruthy()
  })
})
