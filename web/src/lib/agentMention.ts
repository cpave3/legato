import type { AgentPlace } from "./agentGraph"
import type { AgentInfo } from "./agentWire"

// The native composer's @ mention picker: which agents a conversation may
// mention, how a typed @ narrows them, and what picking one puts in the
// draft. The picker itself is components/NativeMentionMenu.tsx; this file
// holds only the decisions, so they are testable without a browser.

// One row of the picker, drawn from an agent list entry and its place on
// the agents graph. repo is "" when the agent works outside Git or its
// place says nothing; the row then omits it rather than inventing one.
export interface MentionAgent {
  id: string
  name: string
  repo: string
  kind: string | undefined
}

// A @ mention under the caret: start is the @ itself, caret the position
// the search runs to, query what was typed after the @.
export interface MentionToken {
  start: number
  caret: number
  query: string
}

const WORD_CHAR = /[\w.-]/

// mentionTokenAt finds the @ mention at the caret, or null when the caret
// is not inside one. A mention runs from an @ to the caret with no
// whitespace between, and opens only at the start of the draft or after a
// character that is not part of a word: an @ after a word character is
// inside an email address, not a mention. A query that reads as a path
// (a slash, backslash or dot, or a leading ~) belongs to the @path
// attachment expansion, so the picker stays out of the way and Enter
// still sends.
export function mentionTokenAt(draft: string, caret: number): MentionToken | null {
  const end = Math.max(0, Math.min(caret, draft.length))
  let start = end
  while (start > 0 && !/\s/.test(draft[start - 1])) start--
  if (draft[start] !== "@") return null
  if (start > 0 && WORD_CHAR.test(draft[start - 1])) return null
  const query = draft.slice(start + 1, end)
  if (query.includes("@") || /[\\/]|\./.test(query) || query.startsWith("~")) return null
  return { start, caret: end, query }
}

// eligibleMentionAgents is who the picker may offer, in the order the
// agent list gave them. Only running, non-eval agents, never the agent
// being written to. The Reeve's conversation sees every active agent
// across worktrees and repos; an ordinary conversation sees only its
// worktree's siblings, as Legato's peer scope defines them: agents whose
// graph place puts them in the same Git worktree root. A different
// checkout of the same repo is not a sibling, and an agent with no
// worktree has none.
export function eligibleMentionAgents({
  agents,
  places,
  currentId,
  isReeve,
}: {
  agents: AgentInfo[]
  places: Record<string, AgentPlace>
  currentId: string
  isReeve: boolean
}): MentionAgent[] {
  const currentWorktree = places[currentId]?.worktree ?? ""
  const rows: MentionAgent[] = []
  for (const agent of agents) {
    if (agent.task_id === currentId || agent.status !== "running" || agent.eval) continue
    // The Reeve is reached through its own conversation, not as a sibling.
    if (!isReeve && agent.reeve) continue
    if (!isReeve && (currentWorktree === "" || places[agent.task_id]?.worktree !== currentWorktree)) continue
    rows.push({
      id: agent.task_id,
      name: agent.task_title,
      repo: places[agent.task_id]?.repo || agent.clone?.repo || "",
      kind: agent.agent_kind,
    })
  }
  return rows
}

// filterMentionAgents narrows the eligible rows to a query: a
// case-insensitive substring of the agent's ID or its display name. An
// empty query leaves the eligible list as it stands.
export function filterMentionAgents(rows: MentionAgent[], query: string): MentionAgent[] {
  if (query === "") return rows
  const needle = query.toLowerCase()
  return rows.filter((row) => row.id.toLowerCase().includes(needle) || row.name.toLowerCase().includes(needle))
}

// applyMention replaces the current mention with @<agent-id> and leaves
// the rest of the draft untouched; the caret lands just after the inserted
// reference. Nothing is added around it: what followed the mention was
// already there, and what comes next is the person's to type. When the
// caret sits inside the mention word, the replacement runs through the
// end of that word, so picking does not glue the remaining tail of the
// old mention onto the new reference.
export function applyMention(
  draft: string,
  token: MentionToken,
  agentId: string,
): { draft: string; caret: number } {
  let end = token.caret
  while (end < draft.length && !/\s/.test(draft[end])) end++
  const inserted = `@${agentId}`
  return {
    draft: draft.slice(0, token.start) + inserted + draft.slice(end),
    caret: token.start + inserted.length,
  }
}

// A list's identity: a highlight is kept only while the same list stands.
export function mentionListKey(rows: MentionAgent[]): string {
  return rows.map((row) => row.id).join("\n")
}
