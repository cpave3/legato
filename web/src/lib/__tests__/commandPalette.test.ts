import { describe, expect, it, beforeEach } from "vitest"
import type { AgentInfo } from "../agentWire"
import { createAgentProvider } from "../commandPalette/agentProvider"
import { highlightSegments } from "../commandPalette/highlight"
import { readRecentAgents, recordRecentAgent } from "../commandPalette/recentAgents"
import { shouldOpenCommandPalette } from "../commandPalette/shortcut"

function makeAgent(overrides: Partial<AgentInfo> & { task_id: string }): AgentInfo {
  return {
    id: 1,
    task_title: "Default title",
    tmux_session: `legato-${overrides.task_id}`,
    command: "legato",
    agent_kind: "claude-code",
    status: "running",
    activity: "working",
    glance: "working",
    started_at: "2026-12-08T00:00:00Z",
    working_seconds: 120,
    waiting_seconds: 0,
    error_seconds: 0,
    ...overrides,
  }
}

describe("highlightSegments", () => {
  it("marks case-insensitive token matches without splitting text into gaps", () => {
    expect(highlightSegments("Antigravity", ["grav"])).toEqual([
      { text: "Anti", match: false },
      { text: "grav", match: true },
      { text: "ity", match: false },
    ])
  })

  it("merges overlapping or adjacent token matches", () => {
    expect(highlightSegments("LEG-959", ["leg", "eg-9"])).toEqual([
      { text: "LEG-9", match: true },
      { text: "59", match: false },
    ])
  })
})

describe("recentAgents", () => {
  beforeEach(() => {
    localStorage.clear()
  })

  it("keeps at most 3 recent agents per server, newest first, deduplicated", () => {
    recordRecentAgent("", "A-1")
    recordRecentAgent("", "A-2")
    recordRecentAgent("", "A-3")
    recordRecentAgent("", "A-4")
    recordRecentAgent("", "A-2")
    expect(readRecentAgents("")).toEqual(["A-2", "A-4", "A-3"])
    expect(readRecentAgents("https://other")).toEqual([])
  })
})

describe("createAgentProvider", () => {
  const agents: AgentInfo[] = [
    makeAgent({
      task_id: "LEG-1023",
      task_title: "Command palette: press / anywhere",
      agent_kind: "antigravity",
      glance: "needs_you",
      activity: "waiting",
      stage: "planning",
      clone: { repo: "cpave3/legato", branch: "legato/LEG-1023-command-palette" },
      working_dir: "/home/cameron/.local/share/legato/jobs/ex-zipawsoe/legato",
      workflow_run_id: "wr-921eabf73546",
    }),
    makeAgent({
      task_id: "LEG-959_reviewer",
      card_task_id: "LEG-959",
      slot: "reviewer",
      task_title: "Antigravity in the native panel",
      agent_kind: "claude-code",
      account_label: "Work",
      glance: "needs_you",
      activity: "waiting",
      stage: "reviewing",
      clone: { repo: "cpave3/legato", branch: "legato/LEG-959-badge" },
      workflow_run_id: "wr-884c2a190b12",
    }),
    makeAgent({
      task_id: "AUT-412",
      task_title: "Retry Stripe invoice webhooks",
      agent_kind: "codex",
      engram: "hestia",
      glance: "working",
      activity: "working",
      stage: "implementing",
      clone: { repo: "autopilot-dev/autopilot", branch: "legato/AUT-412-stripe" },
    }),
    makeAgent({
      task_id: "LEG-700",
      task_title: "Ended session",
      status: "stopped",
      glance: "ended",
      activity: "idle",
    }),
  ]

  const provider = createAgentProvider({ onOpen: () => {} })

  it("shows Recent then Needs you & active on an empty query and excludes stopped agents", () => {
    const sections = provider.search("", { agents, recentIds: ["AUT-412"], baseUrl: "" })
    expect(sections.map((s) => s.label)).toEqual(["Recent", "Needs you & active"])
    expect(sections[0].items.map((i) => i.id)).toEqual(["AUT-412"])
    expect(sections[1].items.map((i) => i.id)).toEqual(["LEG-1023", "LEG-959_reviewer"])
  })

  it("matches Antigravity agents with forgiving substring 'grav' without noisy secondary pills", () => {
    const sections = provider.search("grav", { agents, recentIds: [], baseUrl: "" })
    expect(sections).toHaveLength(1)
    const ids = sections[0].items.map((i) => i.id)
    expect(ids).toContain("LEG-1023")
    expect(ids).toContain("LEG-959_reviewer")
    expect(ids).not.toContain("AUT-412")
    const leg1023 = sections[0].items.find((i) => i.id === "LEG-1023")!
    expect(leg1023.matches).toEqual([])
  })

  it("matches multi-word queries across secondary fields and reports why they matched", () => {
    const sections = provider.search("reviewer wr-884", { agents, recentIds: [], baseUrl: "" })
    expect(sections).toHaveLength(1)
    expect(sections[0].items).toHaveLength(1)
    const hit = sections[0].items[0]
    expect(hit.id).toBe("LEG-959_reviewer")
    expect(hit.matches.map((m) => m.label)).toEqual(["Slot", "Workflow run"])
  })

  it("matches working_dir, branch, engram, account, and stage", () => {
    expect(provider.search("ex-zipawsoe", { agents, recentIds: [], baseUrl: "" })[0].items[0].matches[0].label).toBe("Folder")
    expect(provider.search("hestia", { agents, recentIds: [], baseUrl: "" })[0].items[0].id).toBe("AUT-412")
    expect(provider.search("planning", { agents, recentIds: [], baseUrl: "" })[0].items[0].id).toBe("LEG-1023")
  })

  it("returns empty sections when nothing matches", () => {
    expect(provider.search("billing-v3", { agents, recentIds: [], baseUrl: "" })).toEqual([])
  })
})

describe("shouldOpenCommandPalette", () => {
  function keyEvent(init: KeyboardEventInit, target?: HTMLElement): KeyboardEvent {
    const event = new KeyboardEvent("keydown", { cancelable: true, ...init })
    if (target) Object.defineProperty(event, "target", { value: target })
    return event
  }

  it("opens on / from non-editable targets when no modal is open", () => {
    expect(shouldOpenCommandPalette(keyEvent({ key: "/" }, document.body), false)).toBe(true)
    expect(shouldOpenCommandPalette(keyEvent({ key: "/" }, document.body), true)).toBe(false)
    expect(shouldOpenCommandPalette(keyEvent({ key: "/", ctrlKey: true }, document.body), false)).toBe(false)
  })

  it("ignores / inside inputs, textareas, contenteditable, xterm, and CodeMirror", () => {
    const input = document.createElement("input")
    const textarea = document.createElement("textarea")
    const editable = document.createElement("div")
    editable.setAttribute("contenteditable", "true")
    const xterm = document.createElement("div")
    xterm.className = "xterm"
    const xtermChild = document.createElement("div")
    xterm.appendChild(xtermChild)
    const cm = document.createElement("div")
    cm.className = "cm-editor"
    const cmChild = document.createElement("div")
    cm.appendChild(cmChild)

    for (const el of [input, textarea, editable, xtermChild, cmChild]) {
      expect(shouldOpenCommandPalette(keyEvent({ key: "/" }, el), false)).toBe(false)
    }
  })

  it("opens on Cmd/Ctrl+K outside xterm when no modal is open", () => {
    const input = document.createElement("input")
    const xterm = document.createElement("div")
    xterm.className = "xterm"
    const xtermChild = document.createElement("div")
    xterm.appendChild(xtermChild)

    expect(shouldOpenCommandPalette(keyEvent({ key: "k", metaKey: true }, document.body), false)).toBe(true)
    expect(shouldOpenCommandPalette(keyEvent({ key: "k", ctrlKey: true }, input), false)).toBe(true)
    expect(shouldOpenCommandPalette(keyEvent({ key: "k", ctrlKey: true }, xtermChild), false)).toBe(false)
    expect(shouldOpenCommandPalette(keyEvent({ key: "k", metaKey: true }, document.body), true)).toBe(false)
  })
})
