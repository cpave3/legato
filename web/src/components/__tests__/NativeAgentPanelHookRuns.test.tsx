import { cleanup, render, screen } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { NativeAgentPanel } from "../NativeAgentPanel"

vi.mock("../../hooks/useWebSocket", () => ({
  useWebSocket: () => ({ connected: true, send: vi.fn(), subscribe: () => () => {} }),
}))
vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  localStorage.clear()
})

const started = Date.parse("2026-11-29T10:00:00Z")

function mockSession() {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const url = String(input)
    if (url.includes("/snapshot")) {
      return new Response(JSON.stringify({
        id: "task-1", status: "idle", pendingPermissions: [],
        messages: [
          { role: "user", content: "You are an agent." },
          { role: "user", content: "Add a parser." },
          { role: "assistant", content: [{ type: "tool-call" }] },
          { role: "assistant", content: "Done: the parser is in." },
          { role: "user", content: "[legato hook codeeval] Net debt rose by 14 points." },
          { role: "assistant", content: "Refactored it." },
        ],
        toolCalls: [{ callId: "c1", name: "Write", args: { path: "/work/parse.go" }, result: { ok: true }, startedAt: started, endedAt: started + 1000 }],
      }), { status: 200 })
    }
    if (url.includes("/managed-hooks")) {
      return new Response(JSON.stringify({
        task_id: "task-1", execution_id: "ex-1", recorded: true, hooks: [],
        runs: [
          { hook: "codeeval", event: "stop", outcome: "pass", duration_ms: 2000, turn: 1, at: "2026-11-29T10:06:00Z" },
          { hook: "codeeval", event: "stop", outcome: "block", duration_ms: 2400, turn: 1, feedback: "complexity 14 in Parse", at: "2026-11-29T10:01:00Z" },
        ],
      }), { status: 200 })
    }
    return new Response("[]", { status: 200 })
  })
}

describe("NativeAgentPanel and managed hook runs", () => {
  it("draws a run that blocked as a Legato event row, and none for a pass", async () => {
    mockSession()
    render(<NativeAgentPanel agentId="task-1" />)
    const row = await screen.findByText("codeeval blocked the stop · complexity 14 in Parse")
    expect(row.closest("button")?.textContent).toContain("Legato · hook")
    expect(screen.queryByText(/codeeval passed/)).toBeNull()
    // The gate's report to the agent is Legato's message, not the operator's.
    expect(screen.getByText("Legato · hook codeeval")).toBeTruthy()
  })
})
