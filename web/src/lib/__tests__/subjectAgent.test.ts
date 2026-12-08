import { describe, expect, it } from "vitest"
import type { AgentInfo } from "../agentWire"
import { subjectAgent } from "../subjectAgent"

function agent(task_id: string, status: string, extra: Partial<AgentInfo> = {}): AgentInfo {
  return {
    id: 1, task_id, task_title: "Test", tmux_session: "", command: "", agent_kind: "claude-code",
    status, activity: "", started_at: "", working_seconds: 0, waiting_seconds: 0, error_seconds: 0, ...extra,
  }
}

const reviewer = (status: string) => agent("T_reviewer", status, { card_task_id: "T", slot: "reviewer", attribution_task_id: "T" })

describe("subjectAgent", () => {
  it("gives the task's live main agent", () => {
    const got = subjectAgent([agent("T", "running")], { taskId: "T" })
    expect(got.live?.task_id).toBe("T")
    expect(got.ended).toBeNull()
  })

  it("gives no live agent once the agent has ended, and names the ended one", () => {
    const got = subjectAgent([agent("T", "dead")], { taskId: "T" })
    expect(got.live).toBeNull()
    expect(got.ended?.task_id).toBe("T")
  })

  it("gives nothing for an object with no task", () => {
    const got = subjectAgent([agent("T", "running")], {})
    expect(got).toEqual({ live: null, ended: null, related: [] })
  })

  it("gives nothing for a task no agent has worked on", () => {
    const got = subjectAgent([agent("OTHER", "running"), agent("OTHER", "dead")], { taskId: "T" })
    expect(got).toEqual({ live: null, ended: null, related: [] })
  })

  it("prefers the main slot to a live named slot when the page names no agent", () => {
    expect(subjectAgent([reviewer("running"), agent("T", "running")], { taskId: "T" }).live?.task_id).toBe("T")
  })

  it("gives the agent the page is about when it is live, over the main slot", () => {
    expect(subjectAgent([agent("T", "running"), reviewer("running")], { taskId: "T", agentId: "T_reviewer" }).live?.task_id).toBe("T_reviewer")
  })

  it("falls back to the main slot when the agent the page is about has ended", () => {
    const got = subjectAgent([agent("T", "running"), reviewer("dead")], { taskId: "T", agentId: "T_reviewer" })
    expect(got.live?.task_id).toBe("T")
  })

  it("finds a sole agent tied to the task only through its card", () => {
    const got = subjectAgent([agent("T_triage", "running", { card_task_id: "T", slot: "triage" })], { taskId: "T" })
    expect(got.live?.task_id).toBe("T_triage")
  })

  it("finds a sole agent tied to the task through its attribution", () => {
    const got = subjectAgent([agent("wf-1", "running", { attribution_task_id: "T" })], { taskId: "T" })
    expect(got.live?.task_id).toBe("wf-1")
  })

  it("names no agent when several related agents run and none is the main slot, but lists them", () => {
    const got = subjectAgent([
      agent("wf-1", "running", { attribution_task_id: "T" }),
      agent("wf-2", "running", { attribution_task_id: "T" }),
    ], { taskId: "T" })
    expect(got.live).toBeNull()
    expect(got.ended).toBeNull()
    expect(got.related.map(each => each.task_id)).toEqual(["wf-1", "wf-2"])
  })

  it("lists only live agents as related", () => {
    const got = subjectAgent([agent("T", "running"), reviewer("dead")], { taskId: "T" })
    expect(got.related.map(each => each.task_id)).toEqual(["T"])
  })

  it("tries the fallback task when the task has no agent", () => {
    const got = subjectAgent([agent("CARD", "running")], { taskId: "RUN", fallbackTaskId: "CARD" })
    expect(got.live?.task_id).toBe("CARD")
  })

  it("prefers a live agent of the fallback task to an ended agent of the task", () => {
    const got = subjectAgent([agent("RUN", "dead"), agent("CARD", "running")], { taskId: "RUN", fallbackTaskId: "CARD" })
    expect(got.live?.task_id).toBe("CARD")
  })

  it("names the agent the page is about as ended before the main slot", () => {
    const got = subjectAgent([agent("T", "dead"), reviewer("dead")], { taskId: "T", agentId: "T_reviewer" })
    expect(got.ended?.task_id).toBe("T_reviewer")
  })

  it("finds the agent the page is about when it is the only thing named", () => {
    expect(subjectAgent([agent("wf-1", "running")], { agentId: "wf-1" }).live?.task_id).toBe("wf-1")
  })
})
