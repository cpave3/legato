import { describe, expect, it } from "vitest"
import { activityLabel, mergeTimelines } from "../agentActivity"

describe("activityLabel", () => {
  it("says in words how much of the strip the agent worked and what it does now", () => {
    expect(activityLabel(["working", "working", "", "", "working", ""])).toBe("Recent activity: worked in 3 of 6 stretches, now idle")
    expect(activityLabel(["", "working"])).toBe("Recent activity: worked in 1 of 2 stretches, now working")
  })

  it("names waits and errors when there were any", () => {
    expect(activityLabel(["working", "error", "waiting", "waiting"])).toBe("Recent activity: worked in 1 of 4 stretches, waited in 2, 1 with an error, now waiting")
  })

  it("says so when there is nothing yet", () => {
    expect(activityLabel([])).toBe("No recent activity")
  })
})

describe("mergeTimelines", () => {
  it("takes the most pressing state of any agent in each stretch: error, then waiting, then working", () => {
    expect(mergeTimelines([
      ["working", "", "", "waiting"],
      ["", "", "working", "error"],
      ["working", "waiting", "", "working"],
    ])).toEqual(["working", "waiting", "working", "error"])
  })

  it("lines timelines of different lengths up at their newest stretch, and skips agents with none", () => {
    expect(mergeTimelines([["working", "", "waiting"], undefined, ["", "working"]])).toEqual(["working", "", "waiting"])
    expect(mergeTimelines([undefined, []])).toEqual([])
  })
})
