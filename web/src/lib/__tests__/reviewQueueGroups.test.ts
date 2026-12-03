import { describe, expect, it } from "vitest"
import { queueGroup, queueGroups } from "../reviewQueueGroups"
import type { ReviewQueueItem } from "../review"

const entry = (extra: Partial<ReviewQueueItem>): ReviewQueueItem => ({
  kind: "brief", task_id: "T", tour_id: "", name: "", title: "t", status: "brief", summary: "", unreviewed: 0,
  updated_at: "", ready_at: null, activity_at: "", loop_id: "rl", ...extra,
})

describe("queueGroup", () => {
  it("puts an entry where what it needs puts it", () => {
    expect(queueGroup(entry({ brief_need: 1 }))).toBe("needs")
    expect(queueGroup(entry({ brief_need: 0, brief_answered: 1, brief_waiting: 1 }))).toBe("needs")
    expect(queueGroup(entry({ brief_need: 0, brief_waiting: 2 }))).toBe("waiting")
    expect(queueGroup(entry({ brief_need: 0, brief_count: 0, nothing_needed: true }))).toBe("nothing")
    expect(queueGroup(entry({ kind: "tour", tour_id: "rt", status: "ready", unreviewed: 3 }))).toBe("needs")
    expect(queueGroup(entry({ kind: "tour", tour_id: "rt", status: "capturing", unreviewed: 3 }))).toBe("capturing")
  })

  // A server from before LEG-778 sends only brief_count.
  it("reads brief_count when the entry has no breakdown", () => {
    expect(queueGroup(entry({ brief_count: 2 }))).toBe("needs")
    expect(queueGroup(entry({ brief_count: 0 }))).toBe("nothing")
  })
})

describe("queueGroups", () => {
  it("keeps the server's order inside each group and counts them", () => {
    const groups = queueGroups([entry({ loop_id: "a", brief_need: 0 }), entry({ loop_id: "b", brief_need: 1 }), entry({ loop_id: "c", brief_need: 2 })])
    expect(groups.needs.map((e) => e.loop_id)).toEqual(["b", "c"])
    expect(groups.nothing.map((e) => e.loop_id)).toEqual(["a"])
  })
})
