import { afterEach, describe, expect, it, vi } from "vitest"
import type { AgentInfo } from "../agentWire"
import { accountsToMoveTo, canMoveAgentAccount } from "../claudeAccounts"
import { restartOnAccount } from "../agentReload"
import { resumeInterruptedAgent } from "../interruptedAgents"
import { restoreSession } from "../sessionHistory"

const agent = (extra: Partial<AgentInfo> = {}) => ({ task_id: "T-1", agent_kind: "claude-code", status: "running", ...extra }) as AgentInfo
const configured = [{ name: "work", label: "Work", provider: "claude" }, { name: "spare", label: "Spare", provider: "claude" }]

afterEach(() => vi.unstubAllGlobals())

describe("moving a conversation to another Claude account", () => {
  it("offers the default account and the configured ones, except the one it is on", () => {
    expect(accountsToMoveTo(configured, "work")).toEqual([{ name: "default", label: "Default" }, { name: "spare", label: "Spare" }])
    // An agent on the default account names none.
    expect(accountsToMoveTo(configured, "")).toEqual([{ name: "work", label: "Work" }, { name: "spare", label: "Spare" }])
    // Not known: all of them, the server refuses the one it is on.
    expect(accountsToMoveTo(configured, undefined)).toHaveLength(3)
    // With no accounts configured there is nowhere to go.
    expect(accountsToMoveTo([], "")).toEqual([])
  })

  it("is offered for a Claude Code agent that can be reloaded, not for others or the Reeve", () => {
    expect(canMoveAgentAccount(agent())).toBe(true)
    expect(canMoveAgentAccount(agent({ agent_kind: "codex" }))).toBe(false)
    expect(canMoveAgentAccount(agent({ reeve: true }))).toBe(false)
    expect(canMoveAgentAccount(agent({ status: "dead" }))).toBe(false)
    expect(canMoveAgentAccount(agent({ role: "backend", parent_task_id: "P-1" }))).toBe(false)
  })

  it("restarts a running agent on the account, and gives the server's reason when it cannot", async () => {
    const fetch = vi.fn()
      .mockResolvedValueOnce(new Response(JSON.stringify({ restarted: true, account: "spare", account_label: "Spare" }), { status: 200 }))
      .mockResolvedValueOnce(new Response(JSON.stringify({ error: "task session cannot be resumed: the conversation is already on Claude account Spare" }), { status: 409 }))
    vi.stubGlobal("fetch", fetch)

    await restartOnAccount("http://legato", "T-1", "spare")
    expect(fetch.mock.calls[0][0]).toBe("http://legato/api/agents/T-1/restart")
    expect(fetch.mock.calls[0][1]).toMatchObject({ method: "POST", body: JSON.stringify({ account: "spare" }) })
    await expect(restartOnAccount("http://legato", "T-1", "spare")).rejects.toThrow("already on Claude account Spare")
  })

  it("resumes an interrupted agent on the account", async () => {
    const fetch = vi.fn().mockResolvedValue(new Response(JSON.stringify({ resumed: true }), { status: 200 }))
    vi.stubGlobal("fetch", fetch)

    await resumeInterruptedAgent("http://legato", "T-1", false, "spare")
    expect(fetch.mock.calls[0][0]).toBe("http://legato/api/agents/T-1/resume")
    expect(fetch.mock.calls[0][1]).toMatchObject({ method: "POST", body: JSON.stringify({ account: "spare" }) })
  })

  it("restores a session on the account", async () => {
    const fetch = vi.fn().mockResolvedValue(new Response(JSON.stringify({ status: "ok", task_id: "T-1" }), { status: 200 }))
    vi.stubGlobal("fetch", fetch)

    await expect(restoreSession("http://legato", 7, "task", undefined, "spare")).resolves.toBe("T-1")
    expect(fetch.mock.calls[0][0]).toBe("http://legato/api/sessions/7/restore")
    expect(fetch.mock.calls[0][1]).toMatchObject({ method: "POST", body: JSON.stringify({ target: "task", account: "spare" }) })
  })
})
