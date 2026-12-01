import { describe, expect, it } from "vitest"
import { cardFrame, cardMetaParts } from "../boardCardFrame"
import type { BoardCard } from "../board-types"
import type { CardWork } from "../card-work-types"
import surfaces from "./fixtures/work-surfaces.json"

const card = (more: Partial<BoardCard> = {}): BoardCard => ({
  id: "T-1", title: "t", priority: "", issue_type: "", status: "Doing", provider: "", has_warning: false,
  agent_active: true, agent_state: "working", working_seconds: 0, waiting_seconds: 0, error_seconds: 0,
  workspace_id: null, workspace_name: "", workspace_color: "", ...more,
})

describe("cardFrame", () => {
  it("shows a running agent's strip with no edge", () => {
    expect(cardFrame(card())).toEqual({ away: null, agentStrip: true, interrupted: null, edge: "" })
  })

  // The fixture items every surface is drawn from.
  it.each(Object.entries(surfaces.cards))("has the edge of %s's lane, whatever its agent does", (_, work) => {
    const edge = { needs_you: "needs", stalled: work.state === "stalled_nudge" ? "error" : "" }[work.lane as string] ?? ""
    for (const agent_state of ["working", "waiting", "error", ""]) expect(cardFrame(card({ agent_state, work: work as CardWork })).edge).toBe(edge)
  })

  it("has no edge of its own: not for a waiting agent, one in error, nor what the older fields say", () => {
    for (const more of [{ agent_state: "waiting" }, { agent_state: "error" }, { glance: "needs_you" }, { needs_you: { plans: { count: 1, plan_id: "p" }, approvals: { count: 1, id: "a", label: "x" } } }]) {
      expect(cardFrame(card(more as Partial<BoardCard>)).edge).toBe("")
    }
  })

  it("keeps a quiet agent's own strip beside the work", () => {
    expect(cardFrame(card({ agent_state: "waiting", work: surfaces.cards.asks as CardWork })).agentStrip).toBe(true)
  })

  it("says an agent a crash interrupted, while none runs", () => {
    const needs_you = { interrupted: { agent_kind: "codex", resumable: true } }
    expect(cardFrame(card({ agent_active: false, needs_you })).interrupted).toEqual({ agentKind: "codex" })
    expect(cardFrame(card({ needs_you })).interrupted).toBeNull()
  })

  it("says where an away task is in one strip, its edge the worker's state's", () => {
    const away = { worker: "vm-1", view: "needs_you", left_column: "Doing", handed_off_at: "2026-11-30T05:00:00Z", review: { pass: 2, phase: "stuck" } } as unknown as BoardCard["away"]
    const frame = cardFrame(card({ away, agent_state: "error", work: surfaces.cards.away as CardWork }))
    expect(frame).toMatchObject({ agentStrip: false, edge: "needs", away: { text: "On vm-1" } })
    expect(cardFrame(card({ away })).edge).toBe("")
  })
})

describe("cardMetaParts", () => {
  it("says what the task is, then how it is going", () => {
    const parts = cardMetaParts(card({
      priority: "High", issue_type: "Bug", workspace_name: "Web",
      swarm_stats: { total: 4, done: 1, in_review: 0, building: 0, queued: 3, rejected: 0 },
      blocked_by: ["A-1", "A-2"], milestone: "M1", labels: ["ui"],
    } as Partial<BoardCard>), true)
    expect(parts.map(p => p.text)).toEqual(["High", "Bug", "Web", "1/4 workers", "Blocked by A-1, A-2", "M1", "ui"])
    expect(parts[0].className).toBe("text-lw-error")
    expect(parts[1].className).toBeUndefined()
  })
  it("leaves out a Milestone's type, a hidden workspace, one named after the main, and an empty swarm", () => {
    expect(cardMetaParts(card({ issue_type: "Milestone", provider: "burnlite", workspace_name: "Web" }), false)).toEqual([])
    expect(cardMetaParts(card({ workspace_name: "erebus", handoff_from: { main: "erebus", main_task_id: "K" } } as Partial<BoardCard>), true)).toEqual([])
    expect(cardMetaParts(card({ swarm_stats: { total: 0, done: 0, in_review: 0, building: 0, queued: 0, rejected: 0 }, blocked_by: [] } as Partial<BoardCard>), true)).toEqual([])
  })
})
