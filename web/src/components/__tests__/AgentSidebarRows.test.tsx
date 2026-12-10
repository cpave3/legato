import { cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { AgentSidebar } from "../AgentSidebar"
import type { AgentInfo } from "../../lib/agentWire"
import type { CardWork } from "../../lib/card-work-types"

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useToast", () => ({ useToast: () => ({ addToast: vi.fn() }) }))

function agent(task_id: string, fields: Partial<AgentInfo> = {}): AgentInfo {
  return {
    id: 1, task_id, task_title: `Title of ${task_id}`, tmux_session: `legato-${task_id}`, command: "claude", agent_kind: "claude-code",
    status: "running", activity: "working", started_at: "2026-12-01T10:00:00Z", working_seconds: 600, waiting_seconds: 0, error_seconds: 0,
    has_chimera_endpoint: true, ...fields,
  }
}

const review: CardWork = {
  task_id: "AG-11188", key: "AG-11188", state: "needs_review", lane: "needs_you", reason: "#2379 waits only on you", behind: [], as_of: "",
  decision: { id: "d1", kind: "review", verb: "Review #2379", target: "https://github.com/acme/app/pull/2379", reason: "" },
}

function sidebar(agents: AgentInfo[], props: Partial<Parameters<typeof AgentSidebar>[0]> = {}) {
  return render(<AgentSidebar agents={agents} selectedId={null} onSelect={() => {}} onSpawn={() => {}} {...props} />)
}

const row = (id: string) => screen.getByRole("button", { name: new RegExp(`^(?:Claude Code|Codex)?${id}`) })

afterEach(cleanup)

describe("AgentSidebar rows (LEG-873)", () => {
  it("draws an agent in two lines: its key and recent activity, then its title and time", () => {
    sidebar([agent("AG-11209", { task_title: "Payouts: idempotency keys", working_seconds: 180, state_timeline: ["", "working", "working"] })])
    const entry = row("AG-11209")
    expect(within(entry).getByText("AG-11209")).toBeTruthy()
    expect(within(entry).getByText("Payouts: idempotency keys")).toBeTruthy()
    expect(within(entry).getByText("3m")).toBeTruthy()
    expect(within(entry).getByRole("img", { name: "Recent activity: worked in 2 of 3 stretches, now working" })).toBeTruthy()
  })

  it("leaves the stage, the work, the tool and the context out of the row and puts them in its tooltip", () => {
    sidebar(
      [agent("AG-11188", { activity: "idle", glance: "your_turn", stage: "reviewing", stage_reason: "review passes done", work: review, account: "work", account_label: "Claude · Work" })],
      { contexts: { "AG-11188": { used: 630, window: 1000, share: 63 } } },
    )
    const entry = row("AG-11188")
    expect(within(entry).queryByText("Reviewing")).toBeNull()
    expect(within(entry).queryByText(/native/)).toBeNull()
    expect(within(entry).queryByText(/63%/)).toBeNull()
    expect(entry.getAttribute("title")?.split("\n")).toEqual([
      "AG-11188: Title of AG-11188",
      "Reviewing: review passes done",
      "Needs your review: #2379 waits only on you",
      "Claude · Work, Claude Code, native session",
      "Context 63% full",
    ])
  })

  it("marks what needs you, and says what it is", () => {
    sidebar([agent("AG-11188", { activity: "idle", glance: "your_turn", work: review })])
    expect(within(row("AG-11188")).getByRole("img", { name: "Needs your review: #2379 waits only on you" })).toBeTruthy()
  })

  it("marks an agent that waits for an answer, and one stopped on an error", () => {
    sidebar([agent("asks", { activity: "waiting", glance: "needs_you" }), agent("broke", { activity: "error", glance: "needs_you" })])
    expect(within(row("asks")).getByRole("img", { name: "Waiting for your answer" })).toBeTruthy()
    expect(within(row("broke")).getByRole("img", { name: "Stopped on an error" })).toBeTruthy()
  })

  it("marks a context window 70% full or more, and nothing below", () => {
    sidebar([agent("full"), agent("roomy")], { contexts: { full: { used: 880, window: 1000, share: 88 }, roomy: { used: 410, window: 1000, share: 41 } } })
    expect(within(row("full")).getByRole("img", { name: "Context 88% full" })).toBeTruthy()
    expect(within(row("roomy")).queryByRole("img", { name: /Context/ })).toBeNull()
  })

  it("marks sub-agents still running, a note to read, and an agent outside the sandbox", () => {
    sidebar([
      agent("bg", { activity: "background", background_jobs: [{ id: "j1", kind: "subagent", description: "Backfill", started_at: "" } as never] }),
      agent("noted", { activity: "idle", glance: "finished", stage: "finished", open_done_items: 1, open_items: 1 }),
      agent("loose", { unsandboxed: true, docker_host_network: true }),
    ])
    expect(within(row("bg")).getByRole("img", { name: /sub-agent/ })).toBeTruthy()
    expect(within(row("noted")).getByRole("img", { name: "Unread: finished with a note for you" })).toBeTruthy()
    expect(within(row("loose")).getByRole("img", { name: /Outside Legato's sandbox/ })).toBeTruthy()
    expect(within(row("loose")).getByRole("img", { name: /host's network/ })).toBeTruthy()
  })

  it("numbers only the rows a fold leaves showing", () => {
    sidebar([agent("busy-one"), agent("idle-one", { activity: "" })], { modifierHeld: true })
    expect(within(row("idle-one")).getByText("1")).toBeTruthy()
    expect(within(row("busy-one")).getByText("2")).toBeTruthy()
    fireEvent.click(screen.getByRole("button", { name: "Your turn, 1" }))
    expect(within(row("busy-one")).getByText("1")).toBeTruthy()
  })

  it("names its groups in sentence case with a count, and folds one away", () => {
    sidebar([agent("busy-one"), agent("idle-one", { activity: "" })])
    expect(screen.getAllByRole("heading").map((h) => h.textContent)).toEqual(["Your turn, 1", "Working, 1"])
    fireEvent.click(screen.getByRole("button", { name: "Working, 1" }))
    expect(screen.queryByRole("button", { name: /^(?:Claude Code|Codex)?busy-one/ })).toBeNull()
    expect(screen.getByRole("button", { name: "Working, 1" }).getAttribute("aria-expanded")).toBe("false")
    fireEvent.click(screen.getByRole("button", { name: "Working, 1" }))
    expect(row("busy-one")).toBeTruthy()
  })
})
