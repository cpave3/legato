import { describe, expect, it } from "vitest"
import { hookGateText, hookRunLine, isHookRunRow, offReasonsInWords, placeHookRuns, type AgentManagedHookRun } from "../agentManagedHooks"
import { parseLegatoMessage } from "../legatoMessage"

const run = (outcome: string, at: string, extra: Partial<AgentManagedHookRun> = {}): AgentManagedHookRun => ({
  hook: "codeeval", event: "stop", outcome, duration_ms: 2400, turn: 1, at, ...extra,
})

describe("hook runs in the chat", () => {
  it("draws a row for each run that did not pass", () => {
    for (const outcome of ["block", "failed", "timeout", "capped", "unreported"]) {
      expect(isHookRunRow(run(outcome, "2026-11-29T10:00:00Z"))).toBe(true)
    }
    expect(isHookRunRow(run("pass", "2026-11-29T10:00:00Z"))).toBe(false)
    expect(isHookRunRow(run("canary", "2026-11-29T10:00:00Z", { hook: "", event: "canary" }))).toBe(false)
  })

  it("says what each run did, never that the work passed", () => {
    expect(hookRunLine(run("block", "", { feedback: "complexity 14 in Parse" }))).toBe("codeeval blocked the stop · complexity 14 in Parse")
    expect(hookRunLine(run("capped", ""))).toBe("codeeval gave up: the stop went through unchecked")
    expect(hookRunLine(run("timeout", "", { feedback: "timed out after 2m0s" }))).toBe("codeeval ran out of time · timed out after 2m0s")
    expect(hookRunLine(run("failed", ""))).toBe("codeeval failed")
    expect(hookRunLine(run("unreported", ""))).toBe("codeeval never answered: the stop went through unchecked")
  })

  it("places each run after the items before it, by the tool calls' times", () => {
    const t = (iso: string) => Date.parse(iso)
    const items = [
      { key: "u1", role: "user" },
      { key: "tool1", role: "tool", tool: { startedAt: t("2026-11-29T10:00:00Z"), durationMs: 1000 } },
      { key: "reply1", role: "assistant" },
      // The gate's report reaches the agent as a user turn, after its stop.
      { key: "feedback", role: "user" },
      { key: "tool2", tool: { startedAt: t("2026-11-29T10:05:00Z") } },
    ]
    const placed = placeHookRuns(items, [
      run("block", "2026-11-29T10:01:00Z"),
      run("pass", "2026-11-29T10:06:00Z"),
      run("capped", "2026-11-29T10:06:30Z"),
    ])
    expect([...placed.entries()].map(([index, runs]) => [index, runs.map((r) => r.outcome)])).toEqual([
      [2, ["block"]],
      [4, ["capped"]],
    ])
  })

  it("puts a run before the first timed item after it, and one with no time at the end", () => {
    const placed = placeHookRuns([{ key: "a", role: "assistant" }, { key: "b", role: "tool", tool: { startedAt: Date.parse("2026-11-29T12:00:00Z") } }], [
      run("block", "2026-11-29T09:00:00Z"),
      run("failed", "not a time"),
    ])
    expect([...placed.entries()]).toEqual([[0, [run("block", "2026-11-29T09:00:00Z")]], [1, [run("failed", "not a time")]]])
  })
})

describe("the gate a held stop waits on", () => {
  it("shows while the agent works and clears", () => {
    expect(hookGateText({ activity: "working", hook_gate: "checking codeeval" })).toBe("checking codeeval")
    expect(hookGateText({ activity: "working" })).toBe("")
    expect(hookGateText({ activity: "", hook_gate: "checking codeeval" })).toBe("")
  })
})

describe("off reasons in words", () => {
  it("names each reason", () => {
    expect(offReasonsInWords(["off:global", "off:spawn"])).toBe("turned off in Settings · unticked when the agent started")
    expect(offReasonsInWords(["off:workflow"])).toBe("off for this workflow")
    expect(offReasonsInWords(["off:workflow-step", "off:handoff"])).toBe("off for this workflow step · the main turned it off")
    expect(offReasonsInWords(["off:unsupported-tool"])).toBe("the agent's tool cannot run it")
    expect(offReasonsInWords(["off:missing-dependency"])).toBe("something it requires is missing")
    expect(offReasonsInWords(["off:something-new"])).toBe("off:something-new")
  })
})

describe("the gate's report in the conversation", () => {
  it("is drawn as Legato's message", () => {
    expect(parseLegatoMessage("[legato hook codeeval] Net debt rose by 14 points.")).toEqual({ label: "hook codeeval", body: "Net debt rose by 14 points." })
  })
})

describe("a card while its agent's stop is held", () => {
  it("says what the gate checks", async () => {
    const { agentStripLook } = await import("../boardCard")
    const card = { agent_state: "working", agent_kind: "claude-code", working_seconds: 0 } as never
    expect(agentStripLook({ ...(card as object), agent_hook_gate: "checking codeeval" } as never).label).toBe("Working · checking codeeval")
    expect(agentStripLook(card).label).toBe("Working")
  })
})
