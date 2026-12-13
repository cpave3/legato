import { QueryClientProvider } from "@tanstack/react-query"
import { createQueryClient, queryKeys } from "../../lib/query"
import { act, cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { MemoryRouter, Route, Routes } from "react-router-dom"
import { beforeEach, describe, expect, it, vi } from "vitest"
import type { ReviewRunDetails, WorkflowRunView } from "../../lib/workflow"
import { WorkflowRunPage } from "../WorkflowRunPage"
import { pull } from "../../lib/__tests__/fixtures/pullStatuses"

// The run page's review loop and its steward (spec LEG-559 stories 11–13,
// 20, 23; AC 20, 34, 36, 39; LEG-594).

const { fetchRun, anotherPass, stepAction, stopAgent, fetchGiven, fetchScope, fetchShadows } = vi.hoisted(() => ({ fetchRun: vi.fn(), anotherPass: vi.fn(), stepAction: vi.fn(), stopAgent: vi.fn(), fetchGiven: vi.fn(), fetchScope: vi.fn(), fetchShadows: vi.fn() }))

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useNow", () => ({ useNow: () => Date.parse("2026-11-26T10:00:00Z") }))
vi.mock("../../lib/reviewScope", async importOriginal => ({ ...(await importOriginal<typeof import("../../lib/reviewScope")>()), fetchReviewScope: fetchScope }))
vi.mock("../../lib/reviewPresets", async importOriginal => ({ ...(await importOriginal<typeof import("../../lib/reviewPresets")>()), listReviewPresets: () => Promise.resolve({ default: "legato-v1", presets: [{ name: "legato-v1", source: "builtin", valid: true, yaml: "" }, { name: "ocr-style", source: "builtin", valid: true, yaml: "" }] }) }))
vi.mock("../../lib/workflow", async importOriginal => ({ ...(await importOriginal<typeof import("../../lib/workflow")>()), fetchWorkflowRun: fetchRun, anotherReviewPass: anotherPass, workflowStepAction: stepAction, stopTaskAgent: stopAgent, fetchReviewPassGiven: fetchGiven, fetchReviewShadows: fetchShadows }))

const run = { id: "wr-1", workflow_name: "review-loop", workflow_title: "Review loop on acme/widget", definition_source: "builtin:review-loop", definition_digest: "d", inputs_json: '{"repo":"acme/widget"}', created_at: "2026-11-26T09:00:00Z", started_at: "2026-11-26T09:00:00Z" }
const stepRun = (path: string, step_order: number, title: string, executor_type: string, status: string, extra = {}) => ({ run_id: "wr-1", step_id: path.split("/").pop()!, path, step_order, title, executor_type, definition_json: "{}", resolved_inputs_json: "{}", outputs_json: "{}", status, latest_attempt: status === "pending" ? 0 : 1, ...extra })

const layers = [
  { number: 21, url: "https://github.com/acme/widget/pull/21", title: "Greeting", state: "merged", draft: false, status: pull("merged") },
  { number: 22, url: "https://github.com/acme/widget/pull/22", title: "Farewell", state: "open", draft: false, status: pull("conflicts") },
]
const watching: ReviewRunDetails = {
  phase: "clean", pass: 2, summary: "Stewarding", blocking_open: 0, reviews: [], loop_id: "rl-0123456789ab",
  reviewer: "claude-code:deep", reviewer_model: "opus", findings: { total: 3, blocking: 1, nits: 2, open: 0 }, layers,
  steward: { held: false, last_wake: "pushed", last_wake_at: "2026-11-26T09:30:00Z", reentries: 1, max_reentries: 5, idle_deadline: "2026-12-03T09:30:00Z" },
  actions: ["stop_watching", "end"],
}

function show(details: ReviewRunDetails, status = "waiting", path = "steward/0/watch", runStatus = "running") {
  const executor = path.endsWith("watch") || path.endsWith("author") ? "github.pr.review.wait" : "github.pr.review.pass"
  const data = { run: { ...run, status: runStatus, current_step_id: path }, steps: [stepRun("open", 0, "Open the review loop", "github.pr.review.open", "succeeded"), stepRun(path, 1, "Watch", executor, status)], attempts: [], artifacts: [], details: { [path]: details } }
  fetchRun.mockResolvedValue(data)
  const client = createQueryClient()
  client.setQueryData(queryKeys.workflowRun("", "wr-1"), data as unknown as WorkflowRunView)
  render(<QueryClientProvider client={client}><MemoryRouter initialEntries={["/workflows/runs/wr-1"]}><Routes><Route path="/workflows/runs/:runId" element={<WorkflowRunPage />} /></Routes></MemoryRouter></QueryClientProvider>)
}
const now = () => screen.getByRole("region", { name: "Now" })
// click presses a button and lets its action settle.
const click = async (button: HTMLElement) => { await act(async () => { fireEvent.click(button) }) }

describe("WorkflowRunPage review loop", () => {
  beforeEach(() => { cleanup(); fetchGiven.mockReset(); fetchShadows.mockReset(); fetchRun.mockReset(); anotherPass.mockReset(); stepAction.mockReset(); stopAgent.mockReset(); stepAction.mockResolvedValue({}); stopAgent.mockResolvedValue({}) })

  it("shows the steward's layers, mergeability, last wake, re-entries, idle deadline and reviewer", () => {
    show(watching)
    const panel = within(now())
    expect(panel.getByRole("heading", { name: /Stewarding/ })).toBeTruthy()
    const prs = within(panel.getByRole("list", { name: "Pull requests" })).getAllByRole("listitem")
    expect(prs.map(item => item.textContent)).toEqual([expect.stringContaining("Merged"), expect.stringContaining("Conflicts")])
    expect(within(prs[1]).getByRole("link", { name: "#22" }).getAttribute("href")).toBe(layers[1].url)
    const text = now().textContent ?? ""
    expect(text).toContain("Watching")
    expect(text).toContain("Last woke: a push · 30m ago")
    expect(text).toContain("Re-entries: 1 of 5")
    expect(text).toContain("Ends idle in 7 days")
    expect(text).toContain("Pass 2 · 3 findings, 1 blocking, 0 open")
    expect(text).toContain("claude-code:deep (opus)")
    expect(text).not.toContain("still stands")
  })

  it("says the loop waits for its author to come back, and what Legato put right", () => {
    show({ phase: "waiting_for_author", pass: 1, summary: "Waiting for the author to come back · 3 blocking", blocking_open: 3, reviews: [], loop_id: "rl-1", layers, actions: ["another_pass", "message"],
      author_away: { since: "2026-11-26T09:55:00Z", why: "agent CE-7 has not bound its native endpoint" },
      fixes: [{ at: "2026-11-26T09:56:00Z", text: "Resumed the author CE-7, which had been interrupted" }] }, "waiting", "review/0/author")
    const text = now().textContent ?? ""
    expect(text).toContain("Waiting for the author to come back")
    expect(text).toContain("Away 5m: agent CE-7 has not bound its native endpoint")
    expect(within(within(now()).getByRole("list", { name: "What Legato put right" })).getAllByRole("listitem")[0].textContent).toBe("Resumed the author CE-7, which had been interrupted · 4m ago")
  })

  it("shows the preset and opens each pass's manifest and prompt, marking a digest that changed", async () => {
    fetchGiven.mockImplementation((_: string, loop: string, pass: number) => Promise.resolve({ loop_id: loop, pass, state: "posted", preset: "careful", baseline_pass: pass - 1,
      manifest: { preset: "careful", digest: `sha256:${pass}` }, prompt: `Review pass ${pass} of acme/widget.` }))
    show({ ...watching, preset: "careful", preset_digest: "sha256:0123456789abcdef", passes: [
      { pass: 1, state: "posted", digest: "sha256:aaaaaaaaaaaa1111", given: true },
      { pass: 2, state: "posted", digest: "sha256:bbbbbbbbbbbb2222", given: true, preset_changed: { from: "sha256:aaaaaaaaaaaa1111", modules: [{ stage: "baseline", module: "last-posted-pass", from: 1, to: 2 }] } },
    ] })
    const panel = within(now())
    expect(now().textContent).toContain("Preset: careful 0123456789ab")
    const passes = within(panel.getByRole("list", { name: "Passes" })).getAllByRole("listitem")
    expect(passes).toHaveLength(2)
    expect(passes[0].textContent).not.toContain("Preset changed")
    expect(passes[1].textContent).toContain("Preset changed since its baseline pass: last-posted-pass v1 → v2")

    for (const [i, item] of passes.entries()) {
      const button = within(item).getByRole("button", { name: `What this pass was given: pass ${i + 1}` })
      expect(button.getAttribute("aria-expanded")).toBe("false")
      fireEvent.click(button)
      expect(button.getAttribute("aria-expanded")).toBe("true")
      expect((await within(item).findByRole("region", { name: `Pass ${i + 1} prompt` })).textContent).toContain(`Review pass ${i + 1} of acme/widget.`)
      expect(within(item).getByRole("region", { name: `Pass ${i + 1} manifest` }).textContent).toContain(`"digest": "sha256:${i + 1}"`)
    }
    expect(fetchGiven).toHaveBeenCalledWith("", "rl-0123456789ab", 2)
  })

  it("names each pass's size tier when its manifest records one (LEG-1083)", () => {
    show({ ...watching, passes: [{ pass: 1, state: "posted", given: true, size_tier: "large" }, { pass: 2, state: "posted", given: true }] })
    const passes = within(within(now()).getByRole("list", { name: "Passes" })).getAllByRole("listitem")
    expect(passes[0].textContent).toContain("Large change")
    expect(passes[1].textContent).not.toContain("change")
  })

  it("lists the nits a pass left out as repeats, with the finding each repeats (LEG-1101)", () => {
    const repeated = [{ pr: 7, title: "Name the retry again", path: "login.go", start_line: 10, line: 20, repeats: "f-1", repeats_pass: 1, repeats_title: "Name the retry" }]
    show({ ...watching, passes: [{ pass: 1, state: "posted", given: true }, { pass: 2, state: "posted", given: true, repeated }] })
    const nits = within(now()).getByRole("list", { name: "Pass 2 repeated nits" })
    expect(within(now()).queryByRole("list", { name: "Pass 1 repeated nits" })).toBeNull()
    expect(within(now()).getByText("1 repeated nit left out, not posted")).toBeTruthy()
    const item = within(nits).getByRole("listitem")
    expect(item.textContent).toContain("Name the retry again")
    expect(item.textContent).toContain("login.go:10–20")
    expect(item.textContent).toContain("Repeats pass 1: Name the retry")
  })

  it("reads an unfinished pass's manifest again when it is opened again, and keeps a finished one's", async () => {
    let refused = false
    fetchGiven.mockImplementation((_: string, loop: string, pass: number) => Promise.resolve({ loop_id: loop, pass, state: pass === 1 ? "posted" : "reviewing", preset: "legato-v1", baseline_pass: 0,
      manifest: { refused: pass === 2 && refused ? ["shape"] : [] }, prompt: pass === 2 && !refused ? null : `Review pass ${pass}.` }))
    show({ ...watching, passes: [{ pass: 1, state: "posted", given: true }, { pass: 2, state: "reviewing", given: true }] })
    const passes = within(within(now()).getByRole("list", { name: "Passes" })).getAllByRole("listitem")
    const toggle = async (item: HTMLElement, pass: number) => { await click(within(item).getByRole("button", { name: `What this pass was given: pass ${pass}` })) }
    for (const [i, item] of passes.entries()) {
      await toggle(item, i + 1)
      await within(item).findByRole("region", { name: `Pass ${i + 1} prompt` })
    }
    expect(within(passes[1]).getByRole("region", { name: "Pass 2 prompt" }).textContent).toContain("Not recorded yet")
    refused = true
    for (const [i, item] of passes.entries()) { await toggle(item, i + 1); await toggle(item, i + 1) }
    expect((await within(passes[1]).findByText("Review pass 2.")).textContent).toBe("Review pass 2.")
    expect(within(passes[1]).getByRole("region", { name: "Pass 2 manifest" }).textContent).toContain('"shape"')
    expect(fetchGiven.mock.calls.filter(call => call[2] === 1)).toHaveLength(1)
  })

  it("previews the loop's next pass, under its preset or another, and none once the loop ended", async () => {
    fetchScope.mockImplementation((_: string, target: { loopId: string }, preset: string) => Promise.resolve({ repo: "acme/widget", loop_id: target.loopId, pass: 3, prs: [{ number: 22, branch: "b", base: "main", head_sha: "abc", title: "Farewell" }],
      preset: preset || "legato-v1", preset_digest: "sha256:0123456789abcdef", manifest: { baseline: { pass: 2, module: "last-posted-pass" }, partition: [{ group: "all", prs: [22], paths: [] }] }, prompt: `# Review pass 3 of acme/widget (${preset || "own"})` }))
    show(watching)
    const button = within(now()).getByRole("button", { name: "Preview the next pass" })
    expect(fetchScope).not.toHaveBeenCalled()
    fireEvent.click(button)
    expect((await within(now()).findByRole("region", { name: "Prompt" })).textContent).toContain("# Review pass 3 of acme/widget (own)")
    expect(within(within(now()).getByRole("list", { name: "What the review stages decided" })).getAllByRole("listitem").map(li => li.textContent)).toEqual(["Baseline: pass 2 (last-posted-pass)", "Group all: #22"])
    expect(fetchScope).toHaveBeenCalledWith("", { kind: "loop", loopId: "rl-0123456789ab" }, "")
    await within(now()).findByRole("option", { name: "ocr-style" })
    fireEvent.change(within(now()).getByLabelText("Preset"), { target: { value: "ocr-style" } })
    expect((await within(now()).findByText(/\(ocr-style\)/)).textContent).toContain("# Review pass 3")
    cleanup()
    show({ ...watching, outcome: "merged" })
    expect(within(now()).queryByRole("button", { name: "Preview the next pass" })).toBeNull()
  })

  it("notes on a layer the checks its base fails too", () => {
    show({ ...watching, layers: [{ ...layers[1], status: pull("ready", { notes: ["Also failing on main: docs, e2e"] }) }] })
    const prs = within(within(now()).getByRole("list", { name: "Pull requests" })).getAllByRole("listitem")
    expect(prs[0].textContent).toContain("Also failing on main: docs, e2e")
  })

  it("says a layer is a draft Legato keeps until approved, or why it could not", () => {
    show({ ...watching, layers: [{ ...layers[1], draft: true, drafted_by_legato: "2026-11-28T10:00:00Z" }, { ...layers[1], number: 13, draft: false, draft_problem: "the author App cannot turn #13 into a draft: Resource not accessible by integration" }] })
    const prs = within(within(now()).getByRole("list", { name: "Pull requests" })).getAllByRole("listitem")
    expect(prs[0].textContent).toContain("Draft until approved")
    expect(prs[1].textContent).toContain("Not a draft: the author App cannot turn #13 into a draft")
  })

  it("Stop watching and End act on the steward's step", async () => {
    show(watching)
    await click(within(now()).getByRole("button", { name: "Stop watching" }))
    expect(stepAction).toHaveBeenCalledWith("", "wr-1", "steward/0/watch", "stop_watching", undefined)
    await click(within(now()).getByRole("button", { name: "End" }))
    // End asks first, as Attention's End does, saying the approval stays.
    const confirmation = screen.getByRole("dialog")
    expect(confirmation.textContent).toContain("End the steward?")
    expect(confirmation.textContent).toContain("approval stays on GitHub")
    expect(stepAction).not.toHaveBeenCalledWith("", "wr-1", "steward/0/watch", "end", undefined)
    await click(within(confirmation).getByRole("button", { name: "End" }))
    expect(stepAction).toHaveBeenCalledWith("", "wr-1", "steward/0/watch", "end", undefined)
    expect(within(now()).queryByRole("button", { name: "Watch again" })).toBeNull()
  })

  it("a held steward says so and that legato-reviews' approval still stands, with Watch again", async () => {
    show({ ...watching, summary: "Held", steward: { ...watching.steward!, held: true }, actions: ["watch_again", "end"], approval_stands: "legato-reviews' approval at abc1234 still stands" })
    expect(within(now()).getByRole("heading", { name: /Held/ })).toBeTruthy()
    expect(now().textContent).toContain("Held: nothing is sent and nothing is reviewed")
    expect(within(now()).getByText("legato-reviews' approval at abc1234 still stands")).toBeTruthy()
    await click(within(now()).getByRole("button", { name: "Watch again" }))
    expect(stepAction).toHaveBeenCalledWith("", "wr-1", "steward/0/watch", "watch_again", undefined)
    expect(within(now()).queryByRole("button", { name: "Stop watching" })).toBeNull()
  })

  it("a stuck wait offers Run another pass, Message the author and End", async () => {
    show({ phase: "stuck", pass: 3, summary: "Stuck: the review reached its limit of 3 passes", blocking_open: 1, needs_you: true, reviews: [], loop_id: "rl-1", findings: { total: 1, blocking: 1, nits: 0, open: 1 }, layers: [layers[1]], actions: ["another_pass", "message", "end"] }, "waiting", "review/2/pass")
    const panel = within(now())
    await click(panel.getByRole("button", { name: "Run another pass" }))
    expect(stepAction).toHaveBeenCalledWith("", "wr-1", "review/2/pass", "another_pass", undefined)
    expect(anotherPass).not.toHaveBeenCalled()
    fireEvent.click(panel.getByRole("button", { name: "Message the author" }))
    const box = panel.getByRole("textbox", { name: "Message to the author" })
    expect((panel.getByRole("button", { name: "Send" }) as HTMLButtonElement).disabled).toBe(true)
    fireEvent.change(box, { target: { value: "Split the refactor out." } })
    await click(panel.getByRole("button", { name: "Send" }))
    expect(stepAction).toHaveBeenCalledWith("", "wr-1", "review/2/pass", "message", "Split the refactor out.")
    await click(panel.getByRole("button", { name: "End" }))
    const confirmation = screen.getByRole("dialog")
    expect(confirmation.textContent).toContain("End the review loop as stuck?")
    await click(within(confirmation).getByRole("button", { name: "End" }))
    expect(stepAction).toHaveBeenCalledWith("", "wr-1", "review/2/pass", "end", undefined)
  })

  it("a steward stuck at its budget says its approval still stands and offers Watch again", () => {
    show({ ...watching, phase: "stuck", summary: "Stuck: a push came after 5 re-entries", needs_you: true, steward: { ...watching.steward!, reentries: 5 }, actions: ["watch_again", "message", "end"], approval_stands: "legato-reviews' approval at abc1234 still stands" })
    expect(within(now()).getByText("legato-reviews' approval at abc1234 still stands")).toBeTruthy()
    expect(now().textContent).toContain("Re-entries: 5 of 5")
    for (const name of ["Watch again", "Message the author", "End"]) expect(within(now()).getByRole("button", { name })).toBeTruthy()
    expect(within(now()).queryByRole("button", { name: "Run another pass" })).toBeNull()
  })

  it("says the author agent was left running after the loop ended, and stops it", async () => {
    show({ phase: "ended", pass: 2, summary: "Ended while stuck", blocking_open: 1, reviews: [], loop_id: "rl-1", outcome: "stuck", author_task: "board-1", author_left_running: true }, "succeeded", "review/1/pass", "succeeded")
    const left = screen.getByRole("region", { name: "Author agent" })
    expect(left.textContent).toContain("board-1's agent was left running")
    fireEvent.click(within(left).getByRole("button", { name: "Stop" }))
    expect(stopAgent).toHaveBeenCalledWith("", "board-1")
    expect(await within(left).findByText("Stopped.")).toBeTruthy()
  })

  it("says nothing of the author when it was not left running", () => {
    show({ phase: "clean", pass: 1, summary: "Approved", blocking_open: 0, reviews: [], loop_id: "rl-1", outcome: "approved", author_task: "board-1" }, "succeeded", "review/0/pass", "succeeded")
    expect(screen.queryByRole("region", { name: "Author agent" })).toBeNull()
  })
  // Acceptance (LEG-1094): a loop with one shadow variant over two passes
  // shows both passes side by side, with matched findings aligned.
  it("shows each pass's real review beside its shadow passes, matched findings in one row", async () => {
    const finding = (title: string, path: string, end: number, severity = "nit", start = 0) => ({ pr: 7, path, start: start || end, end, severity, title })
    const side = (extra: Record<string, unknown>) => ({ findings: 0, blocking: 0, tokens: null, wall_s: null, prompt_chars: null, ...extra })
    fetchShadows.mockResolvedValue({ loop_id: "rl-0123456789ab", shadows: [{ eval: "presets", variant: "scoped", preset: "scoped" }], passes: [
      { pass: 1, real: side({ state: "posted", verdict: "changes", findings: 2, blocking: 1, tokens: 1500, wall_s: 120, prompt_chars: 14 }),
        shadows: [side({ state: "captured", verdict: "changes", findings: 2, blocking: 1, tokens: 700, wall_s: 240, prompt_chars: 22 })],
        rows: [{ real: { id: "r1", ...finding("Unchecked error", "a.go", 12, "blocking", 10) }, shadows: [finding("Error dropped", "a.go", 11, "blocking")] },
          { real: { id: "r2", ...finding("Name it", "b.go", 40) }, shadows: [null] },
          { real: null, shadows: [finding("Stray import", "z.go", 1)] }] },
      { pass: 2, real: side({ state: "posted", verdict: "clean", findings: 1 }),
        shadows: [side({ state: "skipped", reason: "max_concurrent" })],
        rows: [{ real: { id: "r3", ...finding("Comment", "c.go", 5) }, shadows: [null] }] },
    ] })
    show({ ...watching, shadow_reviews: 1 })
    const section = await within(now()).findByRole("region", { name: "Shadow reviews" })
    expect(fetchShadows).toHaveBeenCalledWith("", "rl-0123456789ab")
    const one = await within(section).findByRole("table", { name: "Pass 1" })
    const two = within(section).getByRole("table", { name: "Pass 2" })
    const heads = within(one).getAllByRole("columnheader").map(th => th.textContent)
    expect(heads[1]).toContain("Real review")
    expect(heads[2]).toContain("scoped")
    expect(heads[2]).toContain("presets")

    const cells = (table: HTMLElement, label: string) => within(within(table).getByRole("row", { name: label })).getAllByRole("cell").map(td => td.textContent)
    expect(cells(one, "Verdict")).toEqual(["Changes requested", "Changes requested"])
    expect(cells(one, "Blocking")).toEqual(["1 of 2 findings", "1 of 2 findings"])
    expect(cells(one, "Tokens")).toEqual(["1,500", "700"])
    expect(cells(one, "Wall time")).toEqual(["2m", "4m"])
    expect(cells(one, "Prompt")).toEqual(["14 characters", "22 characters"])

    const findings = within(within(one).getByRole("rowgroup", { name: "Findings" })).getAllByRole("row")
    expect(findings).toHaveLength(3)
    const [matched, missed, extra] = findings.map(row => within(row).getAllByRole("cell"))
    expect(matched[0].textContent).toContain("Unchecked error")
    expect(matched[0].textContent).toContain("a.go:10–12")
    expect(matched[1].textContent).toContain("Error dropped")
    expect(matched[1].textContent).toContain("a.go:11")
    expect(missed[0].textContent).toContain("Name it")
    expect(missed[1].textContent).toContain("Nothing on these lines")
    expect(extra[0].textContent).toContain("Nothing on these lines")
    expect(extra[1].textContent).toContain("Stray import")

    expect(cells(two, "Verdict")).toEqual(["Clean", "Skipped: max_concurrent"])
    expect(cells(two, "Tokens")).toEqual(["Not captured", "Not applicable: skipped"])
  })

  it("asks for no shadow reviews when none ride the loop", () => {
    show(watching)
    expect(within(now()).queryByRole("region", { name: "Shadow reviews" })).toBeNull()
    expect(fetchShadows).not.toHaveBeenCalled()
  })
})
