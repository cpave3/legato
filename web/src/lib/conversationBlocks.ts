import { placeHookRuns, type AgentManagedHookRun } from "./agentManagedHooks"
import { forOperatorCall, knowledgePageCall, legatoUICall, speakText } from "./agentUi"
import type { NativeConversationItem, NativeToolItem } from "./nativeAgentSync"

// The conversation as the native panel draws it: one row for each block.

// A step is something the agent did on its way to a reply: a tool call, or a
// thought.
export type ConversationBlock =
  | { kind: "item"; key: string; item: NativeConversationItem }
  | { kind: "steps"; key: string; rows: NativeConversationItem[] }

// shownUICall returns the call when a tool call asked Legato to show
// something and has not failed: that call is drawn as what it shows. A failed
// one stays an ordinary tool row, where its error can be read.
export function shownUICall(tool: NativeToolItem) {
  const call = legatoUICall(tool)
  return call && call.state !== "failed" ? call : null
}

// shownPageCall is a show_knowledge_page call that has not failed, drawn as
// its page's card; a failed one stays a tool row with its error.
export function shownPageCall(tool: NativeToolItem) {
  const call = knowledgePageCall(tool)
  return call && call.state !== "failed" ? call : null
}

function isStep(item: NativeConversationItem): boolean {
  if (item.role === "reasoning") return true
  const { tool } = item
  return item.role === "tool" && tool !== undefined && tool.toolName !== "spawn_agent"
    && !shownUICall(tool) && speakText(tool) === null && forOperatorCall(tool) === null && shownPageCall(tool) === null
}

// conversationBlocker groups a conversation's items into blocks. It looks at
// each item once however often it is called, and gives back the block it
// gave before when nothing in it changed, so the row can stay as it is.
//
// Tool calls made back to back are drawn as one block, with what the agent
// thought between them. A subagent spawn keeps its own card, and so does a
// call that showed a card or an artifact or said something out loud, so each
// also ends the run before it. So does the start of a window of the
// conversation (NativeConversationItem.startsWindow).
export function conversationBlocker(): (items: NativeConversationItem[]) => ConversationBlock[] {
  const steps = new WeakMap<NativeConversationItem, boolean>()
  let last = new Map<string, ConversationBlock>()
  return (items) => {
    const blocks: ConversationBlock[] = []
    for (const item of items) {
      let step = steps.get(item)
      if (step === undefined) steps.set(item, step = isStep(item))
      const open = blocks[blocks.length - 1]
      if (!step) blocks.push({ kind: "item", key: item.key, item })
      else if (open?.kind === "steps" && !item.startsWindow) open.rows.push(item)
      else blocks.push({ kind: "steps", key: item.key, rows: [item] })
    }
    const reused = blocks.map((block) => {
      const before = last.get(block.key)
      return before && sameBlock(before, block) ? before : block
    })
    last = new Map(reused.map((block) => [block.key, block]))
    return reused
  }
}

function sameBlock(a: ConversationBlock, b: ConversationBlock): boolean {
  if (a.kind === "item") return b.kind === "item" && a.item === b.item
  return b.kind === "steps" && a.rows.length === b.rows.length && a.rows.every((row, index) => row === b.rows[index])
}

// waitsForOperator is a block that asks the operator for something still
// open. Its row is always drawn, however far away it is.
export function waitsForOperator(block: ConversationBlock): boolean {
  if (block.kind !== "item") return false
  const status = (block.item.permission ?? block.item.question)?.status
  return status === "pending" || status === "submitting"
}

// When the oldest call among the loaded messages started, 0 when none says.
function firstCallTime(items: NativeConversationItem[]): number {
  const first = items.find((item) => item.messageIndex !== undefined && item.tool?.startedAt)
  return first?.tool?.startedAt ?? 0
}

// hookRunsByBlock is where each run goes: after the block holding the item
// placeHookRuns puts it after, by the block's key ("" before them all). When
// older messages are not loaded, runs from before the oldest loaded call are
// left out: their place is not here yet.
export function hookRunsByBlock(items: NativeConversationItem[], blocks: ConversationBlock[], runs: AgentManagedHookRun[], hasOlder: boolean): Map<string, AgentManagedHookRun[]> {
  const out = new Map<string, AgentManagedHookRun[]>()
  if (runs.length === 0) return out
  const oldest = hasOlder ? firstCallTime(items) : 0
  const blockOf = new Map(blocks.flatMap((block) => block.kind === "steps"
    ? block.rows.map((row) => [row.key, block.key] as const)
    : [[block.key, block.key] as const]))
  const shown = runs.filter((run) => !(Date.parse(run.at) < oldest))
  for (const [index, placed] of placeHookRuns(items, shown)) {
    const key = index < 0 ? "" : blockOf.get(items[index]?.key ?? "") ?? ""
    out.set(key, [...(out.get(key) ?? []), ...placed])
  }
  return out
}
