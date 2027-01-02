import { describe, expect, it } from "vitest"
import type { AgentInfo } from "../agentWire"
import type { AgentPlace } from "../agentGraph"
import {
  applyMention,
  eligibleMentionAgents,
  filterMentionAgents,
  mentionTokenAt,
  type MentionAgent,
} from "../agentMention"

function agent(overrides: Partial<AgentInfo> & { task_id: string }): AgentInfo {
  return {
    id: 1,
    task_title: overrides.task_title ?? overrides.task_id,
    tmux_session: `legato-${overrides.task_id}`,
    command: "shell",
    agent_kind: overrides.agent_kind ?? "chimera",
    status: overrides.status ?? "running",
    activity: "working",
    started_at: "2027-01-01T00:00:00Z",
    working_seconds: 0,
    waiting_seconds: 0,
    error_seconds: 0,
    ...overrides,
  }
}

const places: Record<string, AgentPlace> = {
  "LEG-1": { repo: "cpave3/legato", worktree: "/repo" },
  "LEG-2": { repo: "cpave3/legato", worktree: "/repo" },
  "LEG-3": { repo: "cpave3/legato", worktree: "/other-checkout" },
  "LEG-4": { worktree: "/repo" },
  "LEG-5": { repo: "acme/other" },
  reeve: { repo: "cpave3/legato", worktree: "/repo" },
}

const fleet = [
  agent({ task_id: "LEG-1", task_title: "Fix the composer" }),
  agent({ task_id: "LEG-2", task_title: "Fix the composer" }),
  agent({ task_id: "LEG-3", task_title: "Same repo, other checkout" }),
  agent({ task_id: "LEG-4", task_title: "No repo agent", agent_kind: "pi" }),
  agent({ task_id: "LEG-5", task_title: "Elsewhere" }),
  agent({ task_id: "LEG-6", task_title: "Ended agent", status: "ended" }),
  agent({ task_id: "LEG-7", task_title: "Eval agent", eval: true }),
  agent({ task_id: "reeve", task_title: "The Reeve", reeve: true }),
]

describe("mentionTokenAt", () => {
  it("finds a mention at the start of the draft", () => {
    expect(mentionTokenAt("@LEG", 4)).toEqual({ start: 0, caret: 4, query: "LEG" })
  })

  it("finds a mention mid-draft, after a space", () => {
    expect(mentionTokenAt("ping @LEG please", 9)).toEqual({ start: 5, caret: 9, query: "LEG" })
  })

  it("opens on a bare @ with an empty query", () => {
    expect(mentionTokenAt("hi @", 4)).toEqual({ start: 3, caret: 4, query: "" })
  })

  it("ignores a mention once the caret has moved past a space", () => {
    expect(mentionTokenAt("ping @LEG please", 14)).toBeNull()
  })

  it("does not trigger inside an email address", () => {
    expect(mentionTokenAt("mail cameron@example.com", 24)).toBeNull()
    expect(mentionTokenAt("me@home", 6)).toBeNull()
  })

  it("does not trigger for a path-like query, which @path expansion owns", () => {
    expect(mentionTokenAt("@src/index.ts", 12)).toBeNull()
    expect(mentionTokenAt("see @./notes", 12)).toBeNull()
    expect(mentionTokenAt("@~/notes", 8)).toBeNull()
  })

  it("clamps a caret past the end of the draft", () => {
    expect(mentionTokenAt("@ab", 99)).toEqual({ start: 0, caret: 3, query: "ab" })
  })
})

describe("eligibleMentionAgents", () => {
  it("shows only worktree siblings in an ordinary conversation, excluding self", () => {
    const rows = eligibleMentionAgents({ agents: fleet, places, currentId: "LEG-1", isReeve: false })
    expect(rows.map((row) => row.id)).toEqual(["LEG-2", "LEG-4"])
  })

  it("shows every active agent across worktrees in the Reeve conversation", () => {
    const rows = eligibleMentionAgents({ agents: fleet, places, currentId: "reeve", isReeve: true })
    expect(rows.map((row) => row.id)).toEqual(["LEG-1", "LEG-2", "LEG-3", "LEG-4", "LEG-5"])
  })

  it("keeps duplicate display names distinguishable by id and carries repo and kind", () => {
    const rows = eligibleMentionAgents({ agents: fleet, places, currentId: "LEG-1", isReeve: false })
    const dup = rows.filter((row) => row.name === "Fix the composer")
    expect(dup).toHaveLength(1)
    expect(dup[0]).toMatchObject({ id: "LEG-2", repo: "cpave3/legato", kind: "chimera" })
    const noRepo = rows.find((row) => row.id === "LEG-4")
    expect(noRepo).toMatchObject({ repo: "" })
  })
})

describe("filterMentionAgents", () => {
  const rows: MentionAgent[] = [
    { id: "LEG-1", name: "Fix the composer", repo: "cpave3/legato", kind: "chimera" },
    { id: "ex-abc", name: "Review the PR", repo: "", kind: "pi" },
  ]

  it("matches an empty query against every row", () => {
    expect(filterMentionAgents(rows, "")).toEqual(rows)
  })

  it("matches id and display name case-insensitively as substrings", () => {
    expect(filterMentionAgents(rows, "leg").map((r) => r.id)).toEqual(["LEG-1"])
    expect(filterMentionAgents(rows, "REVIEW").map((r) => r.id)).toEqual(["ex-abc"])
    expect(filterMentionAgents(rows, "abc").map((r) => r.id)).toEqual(["ex-abc"])
    expect(filterMentionAgents(rows, "zzz")).toEqual([])
  })
})

describe("applyMention", () => {
  it("replaces only the current mention and keeps the surrounding draft", () => {
    expect(applyMention("ping @LE please", { start: 5, caret: 8, query: "LE" }, "LEG-2"))
      .toEqual({ draft: "ping @LEG-2 please", caret: 11 })
  })

  it("replaces through the end of the word when the caret is inside a mention", () => {
    expect(applyMention("@LEG-2 ping", { start: 0, caret: 3, query: "LE" }, "LEG-3"))
      .toEqual({ draft: "@LEG-3 ping", caret: 6 })
  })

  it("replaces a bare @ at the end of the draft", () => {
    expect(applyMention("ping @", { start: 5, caret: 6, query: "" }, "LEG-2"))
      .toEqual({ draft: "ping @LEG-2", caret: 11 })
  })
})
