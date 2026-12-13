import { cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { CardContextMenu } from "../CardContextMenu"
import { cardWorkflowOptions } from "../../../lib/card-workflows"
import type { BoardCard } from "../../../lib/board-types"

const card = { id: "T-1", title: "Context card" } as BoardCard
const workflow = { definition: { schema_version: 1, name: "triage", title: "Triage", source: "triage.yaml", steps: [] }, taskInput: "subject" } as never

beforeEach(() => {
  Object.defineProperty(window, "innerWidth", { value: 1024, configurable: true })
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(function (this: HTMLElement) {
    if (this.getAttribute('role') === 'menu') return new DOMRect(Number.parseFloat(this.style.left) || 0, Number.parseFloat(this.style.top) || 0, this.getAttribute('aria-label')?.startsWith('Workflows') ? 280 : 240, 196)
    if (this.getAttribute('aria-haspopup') === 'menu') return new DOMRect(Number.parseFloat(this.parentElement!.style.left), 100, 232, 40)
    return new DOMRect()
  })
})
afterEach(() => { cleanup(); vi.restoreAllMocks() })

describe("CardContextMenu", () => {
  it("clamps to the viewport and dismisses with Escape or outside click", () => {
    Object.defineProperty(window, "innerWidth", { value: 320, configurable: true })
    Object.defineProperty(window, "innerHeight", { value: 300, configurable: true })
    const onClose = vi.fn()
    const { rerender } = render(<CardContextMenu card={card} position={{ x: 999, y: 999 }} onAction={() => {}} onClose={onClose} />)
    const menu = screen.getByRole("menu")
    expect(menu.style.left).toBe("72px")
    expect(menu.style.top).toBe("96px")

    fireEvent.keyDown(document.activeElement!, { key: "Escape" })
    expect(onClose).toHaveBeenCalledTimes(1)

    onClose.mockClear()
    rerender(<CardContextMenu card={card} position={{ x: 10, y: 10 }} onAction={() => {}} onClose={onClose} />)
    fireEvent.pointerDown(screen.getByTestId("card-context-backdrop"))
    expect(onClose).toHaveBeenCalledTimes(1)
  })

  it("lists the task's macros and starts the one chosen", () => {
    const onMacro = vi.fn()
    const onClose = vi.fn()
    const macros = [{ name: "Plan", keys: "p", applies_to: "task" as const }, { name: "tests", keys: "t" }]
    const { unmount } = render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} macros={macros} onMacro={onMacro} onAction={() => {}} onClose={onClose} />)
    expect(screen.getByText("Macros")).toBeTruthy()
    fireEvent.click(screen.getByRole("menuitem", { name: "Macro: Plan" }))
    expect(onMacro).toHaveBeenCalledWith(macros[0])
    expect(onClose).toHaveBeenCalled()
    unmount()
    render(<CardContextMenu card={{ ...card, away: { worker: "w" } } as BoardCard} position={{ x: 10, y: 10 }} macros={macros} onMacro={onMacro} onAction={() => {}} onClose={() => {}} />)
    expect(screen.queryByRole("menuitem", { name: "Macro: Plan" })).toBeNull()
  })

  it("names the agent and tier a macro starts only when it sets them, and links to the Macros page", () => {
    const onManageMacros = vi.fn()
    const macros = [{ name: "Plan", keys: "p" }, { name: "Implement", keys: "i", agent: "codex" }, { name: "Deep", keys: "d", agent: "claude-code", tier: "large" }]
    render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} macros={macros} onMacro={() => {}} onManageMacros={onManageMacros} onAction={() => {}} onClose={() => {}} />)
    expect(screen.getByRole("menuitem", { name: "Macro: Plan" }).textContent).toBe("Plan")
    expect(screen.getByRole("menuitem", { name: "Macro: Implement" }).textContent).toBe("ImplementCodex")
    expect(screen.getByRole("menuitem", { name: "Macro: Deep" }).textContent).toBe("DeepClaude Code · large tier")
    fireEvent.click(screen.getByRole("menuitem", { name: "Manage macros" }))
    expect(onManageMacros).toHaveBeenCalled()
  })

  // Each pull request's lookup: no loop, a person's unless agent lists it.
  const lookups = (numbers: number[], agent: number[] = numbers, held: Record<number, string> = {}) => Object.fromEntries(numbers.map(n => [`acme/widget#${n}`, {
    loop: held[n] ? { loop_id: `rl-${n}`, kind: "run" as const, run_id: held[n], step_path: "review", phase: "waiting", state: "open", held: false, outcome: "", link: `/workflows/runs/${held[n]}` } : null,
    agent_author: agent.includes(n),
  }]))

  it("offers a review of each of a card's pull requests, saying whether it is an agent's or a person's", () => {
    const onReviewPasses = vi.fn()
    const pr = (n: number) => ({ repo: "acme/widget", branch: `b${n}`, pr_number: n, pr_url: "", state: "OPEN" }) as never
    render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} reviewPasses={[pr(12), pr(13)]} reviewLoops={lookups([12, 13], [12])} onReviewPasses={onReviewPasses} onAction={() => {}} onClose={() => {}} />)
    expect(screen.getByRole("menuitem", { name: "Review passes · #12 · agent" })).toBeTruthy()
    fireEvent.click(screen.getByRole("menuitem", { name: "Review passes · #13 · person" }))
    expect(onReviewPasses).toHaveBeenCalledWith(expect.objectContaining({ pr_number: 13 }))
    cleanup()
    // Until the pull requests are looked up, no review is offered.
    render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} reviewPasses={[pr(12)]} onReviewPasses={onReviewPasses} onAction={() => {}} onClose={() => {}} />)
    expect(screen.queryByRole("menuitem", { name: /Review passes/ })).toBeNull()
    cleanup()
    render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} onAction={() => {}} onClose={() => {}} />)
    expect(screen.queryByRole("menuitem", { name: /Review passes/ })).toBeNull()
  })

  it("previews the review a pull request's item would start (LEG-1078)", () => {
    const onReviewPasses = vi.fn()
    const onPreviewReview = vi.fn()
    const pr = (n: number) => ({ repo: "acme/widget", branch: `b${n}`, pr_number: n, pr_url: "", state: "OPEN" }) as never
    render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} reviewPasses={[pr(12)]} reviewLoops={lookups([12], [])} onReviewPasses={onReviewPasses} onPreviewReview={onPreviewReview} onAction={() => {}} onClose={() => {}} />)
    fireEvent.click(screen.getByRole("menuitem", { name: "Preview review · #12" }))
    expect(onPreviewReview).toHaveBeenCalledWith(expect.objectContaining({ pr_number: 12 }), undefined)
    expect(onReviewPasses).not.toHaveBeenCalled()
  })

  it("opens the loop that holds a pull request instead of offering another", () => {
    const onReviewPasses = vi.fn()
    const onOpenReviewLoop = vi.fn()
    const pr = (n: number) => ({ repo: "acme/widget", branch: `b${n}`, pr_number: n, pr_url: "", state: "OPEN" }) as never
    render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} reviewPasses={[pr(137), pr(138)]} reviewStack reviewLoops={lookups([137, 138], [137, 138], { 138: "wr-9" })} onReviewPasses={onReviewPasses} onOpenReviewLoop={onOpenReviewLoop} onAction={() => {}} onClose={() => {}} />)
    // A held layer offers no stack review.
    expect(screen.getAllByRole("menuitem", { name: /review/i }).map(item => item.textContent)).toEqual(["Review passes · #137 · agent", "Open review loop · #138"])
    fireEvent.click(screen.getByRole("menuitem", { name: "Open review loop · #138" }))
    expect(onOpenReviewLoop).toHaveBeenCalledWith(expect.objectContaining({ loop_id: "rl-138", link: "/workflows/runs/wr-9" }))
    expect(onReviewPasses).not.toHaveBeenCalled()
    cleanup()
    // The layer no loop holds is reviewed alone, not with the held one.
    render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} reviewPasses={[pr(137), pr(138)]} reviewStack reviewLoops={lookups([137, 138], [137, 138], { 138: "wr-9" })} onReviewPasses={onReviewPasses} onOpenReviewLoop={onOpenReviewLoop} onAction={() => {}} onClose={() => {}} />)
    fireEvent.click(screen.getByRole("menuitem", { name: "Review passes · #137 · agent" }))
    expect(onReviewPasses).toHaveBeenCalledWith(expect.objectContaining({ pr_number: 137 }), "pr")
  })

  it("offers the whole stack first when the card's pull requests are a stack", () => {
    const onReviewPasses = vi.fn()
    const pr = (n: number) => ({ repo: "acme/widget", branch: `b${n}`, pr_number: n, pr_url: "", state: "OPEN" }) as never
    render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} reviewPasses={[pr(137), pr(138), pr(139)]} reviewLoops={lookups([137, 138, 139])} reviewStack onReviewPasses={onReviewPasses} onAction={() => {}} onClose={() => {}} />)
    const items = screen.getAllByRole("menuitem", { name: /Review passes/ }).map(item => item.textContent)
    expect(items).toEqual(["Review passes · stack #137–#139 · agent", "Review passes · #137 · agent", "Review passes · #138 · agent", "Review passes · #139 · agent"])
    fireEvent.click(screen.getByRole("menuitem", { name: "Review passes · stack #137–#139 · agent" }))
    expect(onReviewPasses).toHaveBeenCalledWith(expect.objectContaining({ pr_number: 137 }), "stack", true)
    cleanup()
    // A stack with a person's pull request in it is a person's, and is
    // started as one.
    render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} reviewPasses={[pr(137), pr(138)]} reviewLoops={lookups([137, 138], [137])} reviewStack onReviewPasses={onReviewPasses} onAction={() => {}} onClose={() => {}} />)
    fireEvent.click(screen.getByRole("menuitem", { name: "Review passes · stack #137–#138 · person" }))
    expect(onReviewPasses).toHaveBeenLastCalledWith(expect.objectContaining({ pr_number: 137 }), "stack", false)
    cleanup()
    render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} reviewPasses={[pr(137), pr(138)]} reviewLoops={lookups([137, 138], [137])} reviewStack onReviewPasses={onReviewPasses} onAction={() => {}} onClose={() => {}} />)
    fireEvent.click(screen.getByRole("menuitem", { name: "Review passes · #138 · person" }))
    expect(onReviewPasses).toHaveBeenLastCalledWith(expect.objectContaining({ pr_number: 138 }), "pr")
    cleanup()
    // One pull request: unchanged.
    render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} reviewPasses={[pr(12)]} reviewLoops={lookups([12])} reviewStack onReviewPasses={onReviewPasses} onAction={() => {}} onClose={() => {}} />)
    expect(screen.getAllByRole("menuitem", { name: /Review passes/ }).map(item => item.textContent)).toEqual(["Review passes · #12 · agent"])
    fireEvent.click(screen.getByRole("menuitem", { name: "Review passes · #12 · agent" }))
    expect(onReviewPasses).toHaveBeenLastCalledWith(expect.objectContaining({ pr_number: 12 }))
  })

  it("reviews pull requests of different repositories each alone, with no stack", () => {
    const onReviewPasses = vi.fn()
    const pr = (repo: string, n: number) => ({ repo, branch: `b${n}`, pr_number: n, pr_url: "", state: "OPEN" }) as never
    const reviewLoops = { "acme/widget#1": { loop: null, agent_author: true }, "acme/gadget#2": { loop: null, agent_author: false } }
    render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} reviewPasses={[pr("acme/widget", 1), pr("acme/gadget", 2)]} reviewLoops={reviewLoops} reviewStack onReviewPasses={onReviewPasses} onAction={() => {}} onClose={() => {}} />)
    expect(screen.getAllByRole("menuitem", { name: /Review passes/ }).map(item => item.textContent)).toEqual(["Review passes · #1 · agent", "Review passes · #2 · person"])
    fireEvent.click(screen.getByRole("menuitem", { name: "Review passes · #2 · person" }))
    expect(onReviewPasses).toHaveBeenCalledWith(expect.objectContaining({ pr_number: 2 }))
    expect(onReviewPasses.mock.calls[0]).toHaveLength(1)
  })

  it("says why no review can start in place of the review items", () => {
    const pr = { repo: "acme/widget", branch: "b", pr_number: 12, pr_url: "", state: "OPEN" } as never
    const reviewLoops = { "acme/widget#12": { loop: null, agent_author: true } }
    const { rerender } = render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} reviewPasses={[pr]} reviewLoops={reviewLoops} reviewUnavailable="No Legato here runs the review engine." onReviewPasses={() => {}} onAction={() => {}} onClose={() => {}} />)
    expect(screen.getByText("No Legato here runs the review engine.")).toBeTruthy()
    expect(screen.queryByRole("menuitem", { name: /Review passes/ })).toBeNull()
    // Nothing to say for a card without pull requests.
    rerender(<CardContextMenu card={card} position={{ x: 10, y: 10 }} reviewPasses={[]} reviewUnavailable="No Legato here runs the review engine." onReviewPasses={() => {}} onAction={() => {}} onClose={() => {}} />)
    expect(screen.queryByText("No Legato here runs the review engine.")).toBeNull()
  })

  it("offers Recall for an away task its worker can be asked to return, and no worker link without an address", () => {
    const onAction = vi.fn()
    const away = { ...card, away: { worker: "vm-1", view: "working" } } as BoardCard
    render(<CardContextMenu card={away} position={{ x: 10, y: 10 }} onAction={onAction} onClose={() => {}} />)
    expect(screen.getAllByRole("menuitem").map(item => item.textContent)).toEqual(["Open details", "Recall…"])
    fireEvent.click(screen.getByRole("menuitem", { name: "Recall…" }))
    expect(onAction).toHaveBeenCalledWith("recall")
  })

  it("lists a task's actions in order, Delete in the danger ink", () => {
    render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} canHandOff onAction={() => {}} onClose={() => {}} />)
    expect(screen.getAllByRole("menuitem").map(item => item.textContent)).toEqual(["Open details", "Move", "Hand off…", "Delete", "Workflows"])
    expect(screen.getByRole("menuitem", { name: "Delete" }).className).toContain("text-lw-danger")
    expect(screen.getByRole("menuitem", { name: "Move" }).className).toContain("text-lw-text")
  })

  it("says while workflows load, when none fits, and a warning about them", () => {
    const { rerender } = render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} workflowLoading onAction={() => {}} onClose={() => {}} />)
    fireEvent.click(screen.getByRole("menuitem", { name: "Workflows" }))
    expect(screen.getByText("Loading workflows…")).toBeTruthy()
    expect(screen.queryByText("No eligible workflows")).toBeNull()
    rerender(<CardContextMenu card={card} position={{ x: 10, y: 10 }} workflowWarning="Some workflows could not be read." onAction={() => {}} onClose={() => {}} />)
    expect(screen.getByText("No eligible workflows")).toBeTruthy()
    expect(screen.getByText("Some workflows could not be read.")).toBeTruthy()
  })

  it("emits existing card actions", () => {
    const onAction = vi.fn()
    render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} onAction={onAction} onClose={() => {}} />)
    const open = screen.getByRole("menuitem", { name: "Open details" })
    const move = screen.getByRole("menuitem", { name: "Move" })
    open.focus()
    fireEvent.keyDown(document.activeElement!, { key: "ArrowDown" })
    expect(document.activeElement).toBe(move)
    fireEvent.click(move)
    expect(onAction).toHaveBeenCalledWith("move")
  })

  it("opens a scrollable workflow flyout without closing on internal scroll", () => {
    const onClose = vi.fn()
    render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} workflows={[workflow]} onAction={() => {}} onClose={onClose} />)
    fireEvent.mouseEnter(screen.getByRole("menuitem", { name: "Workflows" }))
    const flyout = screen.getByRole("menu", { name: "Workflows for Context card" })
    fireEvent.scroll(flyout)
    expect(onClose).not.toHaveBeenCalled()
    expect(screen.getByRole("menuitem", { name: "Triage" })).toBeTruthy()

    fireEvent.scroll(document.body)
    expect(onClose).not.toHaveBeenCalled()
  })

  it("flips the workflow flyout left near the viewport edge", () => {
    Object.defineProperty(window, "innerWidth", { value: 900, configurable: true })
    Object.defineProperty(window, "innerHeight", { value: 300, configurable: true })
    render(<CardContextMenu card={card} position={{ x: 890, y: 40 }} workflows={[workflow]} onAction={() => {}} onClose={() => {}} />)
    fireEvent.mouseEnter(screen.getByRole("menuitem", { name: "Workflows" }))
    const primary = screen.getByRole("menu", { name: "Actions for Context card" })
    const flyout = screen.getByRole("menu", { name: "Workflows for Context card" })
    expect(Number.parseInt(flyout.style.left)).toBeLessThan(Number.parseInt(primary.style.left))
    expect(flyout.style.maxHeight).not.toBe("")
  })

  it("enters and leaves the flyout with keyboard controls", () => {
    const onClose = vi.fn()
    const onWorkflow = vi.fn()
    render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} workflows={[workflow]} onAction={() => {}} onWorkflow={onWorkflow} onClose={onClose} />)
    const trigger = screen.getByRole("menuitem", { name: "Workflows" })
    trigger.focus()
    fireEvent.keyDown(document.activeElement!, { key: "ArrowRight" })
    const item = screen.getByRole("menuitem", { name: "Triage" })
    expect(document.activeElement).toBe(item)
    fireEvent.keyDown(document.activeElement!, { key: "ArrowLeft" })
    expect(document.activeElement).toBe(trigger)
    fireEvent.keyDown(trigger, { key: "ArrowRight" })
    fireEvent.keyDown(document.activeElement!, { key: "Escape" })
    expect(onClose).not.toHaveBeenCalled()
    expect(document.activeElement).toBe(trigger)
    fireEvent.keyDown(trigger, { key: "Escape" })
    expect(onClose).toHaveBeenCalledTimes(1)
    fireEvent.keyDown(trigger, { key: "ArrowRight" })
    fireEvent.click(screen.getByRole("menuitem", { name: "Triage" }))
    expect(onWorkflow).toHaveBeenCalledWith(workflow)

  })

  it("shows only definitions with exactly one task input, including triggered definitions", () => {
    const base = { schema_version: 1, title: "Test", source: "test.yaml", steps: [] }
    const options = cardWorkflowOptions([
      { ...base, name: "one", title: "One task", inputs: { subject: { type: "task" } }, on: { task: { entered_column: { columns: ["Done"] } } } },
      { ...base, name: "zero", inputs: { label: { type: "string" } } },
      { ...base, name: "two", inputs: { source: { type: "task" }, target: { type: "task" } } },
    ] as never)
    expect(options.map(option => [option.definition.name, option.taskInput])).toEqual([["one", "subject"]])
  })

  it("offers Hand off… once a worker is paired", () => {
    const onAction = vi.fn()
    const { rerender } = render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} onAction={onAction} onClose={() => {}} />)
    expect(screen.queryByRole("menuitem", { name: "Hand off…" })).toBeNull()
    rerender(<CardContextMenu card={card} position={{ x: 10, y: 10 }} canHandOff onAction={onAction} onClose={() => {}} />)
    fireEvent.click(screen.getByRole("menuitem", { name: "Hand off…" }))
    expect(onAction).toHaveBeenCalledWith("handoff")
  })

  it("offers only what an away task allows", () => {
    const onAction = vi.fn()
    const away = { ...card, away: { worker: "vm-1", url: "https://vm-1.lan:3080/board?highlight_task=w-1" } } as BoardCard
    render(<CardContextMenu card={away} position={{ x: 10, y: 10 }} canHandOff onAction={onAction} onClose={() => {}} />)
    for (const name of ["Move", "Delete", "Hand off…"]) expect(screen.queryByRole("menuitem", { name })).toBeNull()
    fireEvent.click(screen.getByRole("menuitem", { name: "Open on vm-1" }))
    expect(onAction).toHaveBeenCalledWith("openOnWorker")
  })

  it("lists each open pull request's macros, suggested first, and starts the one chosen on that PR", () => {
    const onPRMacro = vi.fn()
    const onClose = vi.fn()
    const pr = (n: number, extra = {}) => ({ repo: "acme/app", branch: `b${n}`, pr_number: n, pr_url: `https://github.com/acme/app/pull/${n}`, state: "OPEN", is_draft: false, review_decision: "", check_status: "pass", comment_count: 0, pinned: false, match_method: "", sync_outcome: "", sync_error: "", ...extra })
    const fix = { name: "Address feedback", keys: "a", applies_to: "pr" as const }
    const review = { name: "Review", keys: "r", applies_to: "pr" as const }
    const plan = { name: "Plan", keys: "p", applies_to: "task" as const }
    const prs = [pr(194), pr(200, { pinned: true })]
    render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} macros={[plan, fix, review]} suggested={{ task: "Plan", my_pr: "Address feedback", others_pr: "Review" }} macroPRs={prs} onPRMacro={onPRMacro} onAction={() => {}} onClose={onClose} />)
    const triggers = screen.getAllByRole("menuitem", { name: /^Macros for #/ })
    expect(triggers.map(item => item.getAttribute("aria-label"))).toEqual(["Macros for #194", "Macros for #200"])
    fireEvent.click(triggers[1])
    const flyout = screen.getByRole("menu", { name: "Macros for #200" })
    const items = Array.from(flyout.querySelectorAll('[role="menuitem"]')).map(item => item.textContent)
    expect(items).toEqual(["Review", "Address feedback"])
    fireEvent.click(screen.getByRole("menuitem", { name: "Macro: Review" }))
    expect(onPRMacro).toHaveBeenCalledWith(prs[1], review)
    expect(onClose).toHaveBeenCalled()
  })

  it("lists the favourite macros, the task's and each pull request's, and the rest behind Show all", () => {
    const onMacro = vi.fn()
    const onPRMacro = vi.fn()
    const pr = { repo: "acme/app", branch: "b", pr_number: 7, pr_url: "", state: "OPEN", is_draft: false, review_decision: "", check_status: "", comment_count: 0, pinned: false, match_method: "", sync_outcome: "", sync_error: "" }
    const plan = { name: "Plan", keys: "p", applies_to: "task" as const, favorite: true }
    const ticket = { name: "Ticket to PR", keys: "t", applies_to: "task" as const }
    const review = { name: "Review", keys: "r", applies_to: "pr" as const, favorite: true }
    const deep = { name: "Deep review", keys: "d", applies_to: "pr" as const }
    render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} macros={[plan, review, ticket, deep]} onMacro={onMacro} macroPRs={[pr]} onPRMacro={onPRMacro} onAction={() => {}} onClose={() => {}} />)
    expect(screen.getByRole("menuitem", { name: "Macro: Plan" })).toBeTruthy()
    expect(screen.queryByRole("menuitem", { name: "Macro: Ticket to PR" })).toBeNull()
    fireEvent.click(screen.getByRole("menuitem", { name: "Show all (1 more)" }))
    expect(screen.getByRole("menuitem", { name: "Macro: Ticket to PR" })).toBeTruthy()

    fireEvent.click(screen.getByRole("menuitem", { name: "Macros for #7" }))
    const flyout = screen.getByRole("menu", { name: "Macros for #7" })
    expect(within(flyout).queryByRole("menuitem", { name: "Macro: Deep review" })).toBeNull()
    fireEvent.click(within(flyout).getByRole("menuitem", { name: "Show all (1 more)" }))
    expect(within(flyout).getAllByRole("menuitem").map(item => item.textContent)).toEqual(["Review", "Deep review"])
    fireEvent.click(within(flyout).getByRole("menuitem", { name: "Macro: Deep review" }))
    expect(onPRMacro).toHaveBeenCalledWith(pr, deep)
  })

  it("keeps the unstarred behind Show all when the only star is on a pull request's macro", () => {
    const pr = { repo: "acme/app", branch: "b", pr_number: 7, pr_url: "", state: "OPEN", is_draft: false, review_decision: "", check_status: "", comment_count: 0, pinned: false, match_method: "", sync_outcome: "", sync_error: "" }
    const macros = [{ name: "Plan", keys: "p", applies_to: "task" as const }, { name: "Review", keys: "r", applies_to: "pr" as const, favorite: true }]
    render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} macros={macros} onMacro={() => {}} macroPRs={[pr]} onPRMacro={() => {}} onAction={() => {}} onClose={() => {}} />)
    expect(screen.queryByRole("menuitem", { name: "Macro: Plan" })).toBeNull()
    expect(screen.queryByRole("menuitem", { name: "Macro: Review" })).toBeNull()
    fireEvent.click(screen.getByRole("menuitem", { name: "Show all (1 more)" }))
    expect(screen.getByRole("menuitem", { name: "Macro: Plan" })).toBeTruthy()
  })

  it("lists every macro while none is starred", () => {
    render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} macros={[{ name: "Plan", keys: "p" }, { name: "Ticket to PR", keys: "t" }]} onMacro={() => {}} onAction={() => {}} onClose={() => {}} />)
    expect(screen.getByRole("menuitem", { name: "Macro: Ticket to PR" })).toBeTruthy()
    expect(screen.queryByRole("menuitem", { name: /show all/i })).toBeNull()
  })

  it("lists a pull request's macros on a phone, with a way back", () => {
    Object.defineProperty(window, "innerWidth", { value: 390, configurable: true })
    const pr = { repo: "acme/app", branch: "b", pr_number: 7, pr_url: "", state: "OPEN", is_draft: false, review_decision: "", check_status: "", comment_count: 0, pinned: false, match_method: "", sync_outcome: "", sync_error: "" }
    const onPRMacro = vi.fn()
    render(<CardContextMenu card={card} position={{ x: 10, y: 10 }} macros={[{ name: "Address feedback", keys: "a" }]} macroPRs={[pr]} onPRMacro={onPRMacro} onAction={() => {}} onClose={() => {}} />)
    fireEvent.click(screen.getByRole("menuitem", { name: "Macros for #7" }))
    expect(screen.getByRole("menuitem", { name: "Back" })).toBeTruthy()
    fireEvent.click(screen.getByRole("menuitem", { name: "Macro: Address feedback" }))
    expect(onPRMacro).toHaveBeenCalledWith(pr, { name: "Address feedback", keys: "a" })
  })

  it("opens the ticket at its source when the task has one", () => {
    const onAction = vi.fn()
    const { rerender } = render(<CardContextMenu card={{ ...card, provider: "burnlite", source_url: "https://burnlite.dev/LEG-386" } as BoardCard} position={{ x: 10, y: 10 }} onAction={onAction} onClose={() => {}} />)
    fireEvent.click(screen.getByRole("menuitem", { name: "Open in Burnlite" }))
    expect(onAction).toHaveBeenCalledWith("openSource")
    rerender(<CardContextMenu card={{ ...card, provider: "jira-copy", source_url: "https://acme.atlassian.net/browse/AG-1" } as BoardCard} position={{ x: 10, y: 10 }} onAction={onAction} onClose={() => {}} />)
    expect(screen.getByRole("menuitem", { name: "Open in Jira" })).toBeTruthy()
    rerender(<CardContextMenu card={{ ...card, provider: "" } as BoardCard} position={{ x: 10, y: 10 }} onAction={onAction} onClose={() => {}} />)
    expect(screen.queryByRole("menuitem", { name: /^Open in / })).toBeNull()
  })
})
