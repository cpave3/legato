import { afterEach, describe, expect, it, vi } from "vitest"
import type { AttentionItem } from "../attention"
import { attentionSection, fetchRailAttention, needsYouKind, needsYouKinds, streamRows } from "../needsYou"
import { legatoHref } from "../navigation"
import { holdsWork } from "../railSnooze"
import type { Approval } from "../approvals"
import type { PeerApproval } from "../reeve"

const { apiFetch } = vi.hoisted(() => ({ apiFetch: vi.fn() }))
vi.mock("../api", async (original) => ({ ...await original<object>(), apiFetch }))
afterEach(() => apiFetch.mockReset())

const item = (over: Partial<AttentionItem>) => ({ id: "a", producer: "work", signal_kind: "work_merge", source_key: "merge:a/b#1", tier: "needs_you", updated_at: "2026-11-20T08:00:00Z", actions: [], navigation: { kind: "work_item", target: "T-1" }, ...over }) as AttentionItem
const served = (items: AttentionItem[]) => apiFetch.mockResolvedValue(new Response(JSON.stringify({ items })))

describe("the rail's list", () => {
  it("is in the order it was served", async () => {
    served([item({ id: "old", rank: 1, updated_at: "2026-11-20T08:00:00Z" }), item({ id: "new", rank: 2, updated_at: "2026-11-21T08:00:00Z" })])
    expect((await fetchRailAttention("")).items.map((each) => each.id)).toEqual(["old", "new"])
  })

  it("is newest first of a server that ranks nothing", async () => {
    served([item({ id: "old", updated_at: "2026-11-20T08:00:00Z" }), item({ id: "new", updated_at: "2026-11-21T08:00:00Z" })])
    expect((await fetchRailAttention("")).items.map((each) => each.id)).toEqual(["new", "old"])
  })
})

describe("needsYouKind", () => {
  it.each([
    ["work_question", "Question"], ["work_approval", "Approval"], ["work_plan", "Plan"], ["work_brief", "Brief"], ["work_gate", "Gate"], ["work_manual_step", "Gate"],
    ["work_stuck_review", "Stopped"], ["work_merge", "Merge"], ["work_review", "Review"], ["work_bring_home", "Bring home"], ["work_stall", "Stalled"], ["work_cycle", "Stalled"], ["work_away", "Away"],
  ])("draws %s as %s", (signal, word) => {
    expect(needsYouKinds[needsYouKind({ signal_kind: signal })].word).toBe(word)
  })

  it("draws every alert as one", () => {
    expect(needsYouKinds[needsYouKind({ signal_kind: "restart_rolled_back", tier: "alert" })]).toEqual({ word: "Alert", tone: "error" })
    expect(needsYouKind({ signal_kind: "work_untied", tier: "alert" })).toBe("alert")
    // Of an older server, which has no tiers.
    expect(needsYouKind({ signal_kind: "restart_rolled_back" })).toBe("failed")
  })

  it("keeps the snooze for what stops no work", () => {
    expect(["work_question", "work_approval", "work_plan", "work_gate", "work_manual_step", "work_stuck_review"].map((signal_kind) => holdsWork({ signal_kind }))).toEqual([true, true, true, true, true, true])
    expect(["work_merge", "work_review", "work_brief", "work_stall", "work_away", "work_untied"].some((signal_kind) => holdsWork({ signal_kind }))).toBe(false)
  })
})

it("opens an item's own page", () => {
  expect(legatoHref({ kind: "work_item", target: "a b" })).toBe("/mission/a%20b")
  expect(legatoHref({ kind: "work", target: "untied" })).toBeNull()
})

describe("streamRows", () => {
  const approval = (id: string) => ({ id }) as Approval
  const peer = { id: "cs-1", instance_id: "i-2" } as PeerApproval
  const ids = (rows: ReturnType<typeof streamRows>) => rows.map((row) => row.kind === "approval" ? row.approval.id : row.kind === "peer" ? row.peer.id : row.item.id)

  it("puts each approval where it was served, and paired instances' after what is asked here", () => {
    const items = [
      item({ id: "q", producer: "operator_items", signal_kind: "operator_question", source_key: "oi", rank: 1 }),
      item({ id: "att-ap", producer: "approvals", signal_kind: "approval", source_key: "ap-1", rank: 2 }),
      item({ id: "merge", rank: 3 }),
    ]
    const rows = streamRows(items, [approval("ap-1")], [peer])
    expect(ids(rows)).toEqual(["q", "ap-1", "cs-1", "merge"])
    expect(rows[1]).toMatchObject({ kind: "approval", item: { id: "att-ap" } })
  })

  it("never lists an approval twice, nor one that is decided", () => {
    const items = [item({ id: "att-ap", producer: "approvals", signal_kind: "approval", source_key: "ap-1", rank: 1 }), item({ id: "merge", rank: 2 })]
    expect(ids(streamRows(items, [], []))).toEqual(["merge"])
  })

  it("leads with approvals of a server that ranks nothing", () => {
    const items = [item({ id: "q", producer: "operator_items", signal_kind: "operator_question" }), item({ id: "att-ap", producer: "approvals", signal_kind: "approval", source_key: "ap-1" })]
    expect(ids(streamRows(items, [approval("ap-1")], []))).toEqual(["ap-1", "q"])
  })

  it("opens with an approval the list does not have yet", () => {
    expect(ids(streamRows([item({ id: "merge", rank: 1 })], [approval("ap-9")], []))).toEqual(["ap-9", "merge"])
  })
})

describe("attentionSection", () => {
  it.each([
    ["asked", { signal_kind: "approval" }], ["asked", { signal_kind: "operator_question" }], ["asked", { signal_kind: "work_question" }],
    ["decisions", { signal_kind: "work_merge" }], ["decisions", { signal_kind: "work_gate" }],
    ["alerts", { signal_kind: "work_untied", tier: "alert" as const }], ["rest", { signal_kind: "workflow_trigger_input", producer: "workflow_triggers" }],
    ["fyi", { signal_kind: "review_ready", tier: "fyi" as const }],
    // A server without tiers.
    ["rest", { signal_kind: "workflow_gate", tier: undefined, producer: "workflows" }],
  ])("is %s", (section, over) => expect(attentionSection(item(over))).toBe(section))
})
