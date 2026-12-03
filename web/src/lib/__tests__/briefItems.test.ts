import { describe, expect, it } from "vitest"
import { briefItemState, briefModel, briefThread } from "../briefItems"
import type { ReviewBrief, ReviewBriefItem, ReviewBriefMessage } from "../review"

const item = (id: string, extra: Partial<ReviewBriefItem> = {}): ReviewBriefItem => ({
  id, key: `k-${id}`, kind: "decision", kind_label: "Decision made for you", severity: "low", risk: "low", title: id,
  why_human: "", check: "", source: { type: "diff" }, anchors: [], change: "new", ...extra,
})

const msg = (id: number, itemId: string, author: "user" | "agent", at: string, extra: Partial<ReviewBriefMessage> = {}): ReviewBriefMessage => ({
  id, kind: author === "user" ? "question" : "answer", author, body: `${author} ${id}`, created_at: at, brief_item_id: itemId, item_key: `k-${itemId}`, ...extra,
})

const brief = (items: ReviewBriefItem[], messages: ReviewBriefMessage[] = []): ReviewBrief => ({
  id: "rb-1", loop_id: "rl-1", revision: 2, state: "ready", nothing_needed: false, heads: {}, items, count: items.length, created_at: "x", messages,
})

describe("briefThread", () => {
  it("joins the tour's and the brief's messages about an item, oldest first", () => {
    const b = brief([item("bi-1")], [msg(2, "bi-1", "agent", "2026-12-03T14:04:00Z"), msg(9, "bi-2", "user", "2026-12-03T14:00:00Z")])
    const thread = briefThread(b.items[0], b, [{ id: 1, task_id: "T", step_id: "S", kind: "question", author: "user", body: "old", delivered_at: "2026-12-03T14:01:00Z", created_at: "2026-12-03T14:01:00Z", brief_item_id: "bi-1" }])
    expect(thread.map((m) => [m.author, m.body])).toEqual([["user", "old"], ["agent", "agent 2"]])
    expect(thread[0].deliveredAt).toBe("2026-12-03T14:01:00Z")
    expect(thread[1].deliveredAt).toBeUndefined()
  })
})

describe("briefItemState", () => {
  it("reads each item's state from its outcome and its thread", () => {
    const asked = item("a", { outcome: "asked" })
    expect(briefItemState(item("n"), [])).toBe("needs")
    expect(briefItemState(asked, [{ key: "1", author: "user", body: "?", at: "1" }])).toBe("waiting")
    expect(briefItemState(asked, [{ key: "1", author: "user", body: "?", at: "1" }, { key: "2", author: "agent", body: "!", at: "2" }])).toBe("answered")
    expect(briefItemState(asked, [])).toBe("waiting")
    expect(briefItemState(item("k", { outcome: "acknowledged" }), [])).toBe("acknowledged")
    expect(briefItemState(item("f", { outcome: "flagged" }), [])).toBe("flagged")
    expect(briefItemState(item("c", { outcome: "acknowledged", carried_revision: 1 }), [])).toBe("carried")
    expect(briefItemState(item("r", { change: "resolved" }), [])).toBe("resolved")
  })
})

describe("briefModel", () => {
  it("groups the items and counts what needs you, what waits and what is settled", () => {
    const b = brief([
      item("need"),
      item("wait", { outcome: "asked" }),
      item("answered", { outcome: "asked" }),
      item("ack", { outcome: "acknowledged" }),
      item("carried", { outcome: "acknowledged", carried_revision: 1 }),
      item("gone", { change: "resolved" }),
    ], [msg(1, "wait", "user", "1"), msg(2, "answered", "user", "1"), msg(3, "answered", "agent", "2")])
    const model = briefModel(b)
    expect(model.needs.map((e) => e.item.id)).toEqual(["need", "answered"])
    expect(model.waiting.map((e) => e.item.id)).toEqual(["wait"])
    expect(model.settled.map((e) => e.item.id)).toEqual(["ack"])
    expect(model.carried.map((e) => e.item.id)).toEqual(["carried"])
    expect(model.resolved.map((e) => e.item.id)).toEqual(["gone"])
    expect(model.counts).toEqual({ need: 2, waiting: 1, settled: 2 })
    expect(model.open.map((e) => e.item.id)).toEqual(["need", "answered", "wait"])
  })
})
