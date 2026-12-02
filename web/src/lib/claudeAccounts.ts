import type { AgentInfo } from "./agentWire"
import { canReloadAgent } from "./agentReload"

// A Claude account a conversation can move to: "default" names the
// implicit one (CLAUDE_CONFIG_DIR, else ~/.claude).
export interface ClaudeAccountChoice {
  name: string
  label: string
}

const defaultAccount: ClaudeAccountChoice = { name: "default", label: "Default" }

// What the person is told before a move: the new account's first turn has
// no cache to read, so it costs more of that account's limit.
export const accountMoveCacheNote = "The first turn on the new account rereads the whole conversation without the cache, so it uses more of that account's limit."

// The accounts a conversation on current can move to: the default one and
// those configured (GET /api/adapters' accounts), without current ("" for
// the default). With current not known, all of them. None when no account
// is configured, since then the default is the only one.
export function accountsToMoveTo(configured: Array<{ name: string; label: string }>, current: string | undefined): ClaudeAccountChoice[] {
  if (configured.length === 0) return []
  const all = [defaultAccount, ...configured.map(({ name, label }) => ({ name, label: label || name }))]
  if (current === undefined) return all
  const on = current === "" ? "default" : current
  return all.filter((account) => account.name !== on)
}

// Whether an agent can be moved to another Claude account: a Claude Code
// agent that can be reloaded, and not the Reeve, which keeps its own.
export function canMoveAgentAccount(agent: AgentInfo | undefined): boolean {
  return canReloadAgent(agent) && agent?.agent_kind === "claude-code" && !agent.reeve
}

// A move of a Claude Code conversation to another Claude account, as the
// dialog asks for it.
export interface AccountMoveRequest {
  // "Resume" or "Restore": what the dialog's button does.
  verb: string
  // The account the conversation is on ("" for the default), undefined
  // when not known.
  current: string | undefined
  // Moves it, or throws why it could not.
  move: (account: string) => Promise<void>
  // Told once it moved, with the account's label.
  onMoved?: (label: string) => void
}
