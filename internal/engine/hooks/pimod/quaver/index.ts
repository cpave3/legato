// Quaver for Pi 1.12. A checkpoint is a cursor into Pi's append-only branch.
// Pi serializes compaction summaries as user text. Never put evidence there.
import type { ExtensionAPI, ExtensionContext, SessionEntry } from "@earendil-works/pi-coding-agent"
import type { AgentMessage } from "@earendil-works/pi-agent-core"

const marker = "Quaver v1: earlier messages projected from the saved session."
const checkpoint = "quaver.projection.v1"

const diagnostic = /\b(?:fail(?:ed|ure|ures)?|error|panic|fatal|exception|assertionerror)\b/i

function excerpt(text: string, limit: number, id: string) {
  if (text.length <= limit) return text
  const match = diagnostic.exec(text)
  const start = Math.max(limit / 4, (match?.index ?? 0) - 100)
  return (
    text.slice(0, limit / 4) +
    "\n[… diagnostic excerpt …]\n" +
    text.slice(start, start + limit / 2) +
    "\n[… full output in Pi session, tool " +
    id +
    " …]\n" +
    text.slice(-limit / 4)
  )
}

// Positions count non-system messages in the original branch, never the
// shortened view. Pi may replace its system messages between requests.
type Projection = { through: number; omitBefore: number; keep?: number[] }

function savedProjection(branch: SessionEntry[]): Projection {
  const entry = branch.findLast((e) => e.type === "compaction" || (e.type === "custom" && e.customType === checkpoint))
  if (entry?.type === "custom") return entry.data as Projection
  if (entry?.type === "compaction") {
    // Older Quaver checkpoints have only a size in details.
    const details = entry.details as { projection?: Projection } | undefined
    return details?.projection ?? { through: history(branch.slice(0, branch.indexOf(entry))).length, omitBefore: 0 }
  }
  return { through: 0, omitBefore: 0 }
}

function previewResult(m: Extract<AgentMessage, { role: "toolResult" }>, ageAtCheckpoint: number): AgentMessage {
  const limit = ageAtCheckpoint > 0 ? 1024 : 8192
  const text = m.content.flatMap((b) => (b.type === "text" ? [b.text] : [])).join("\n")
  const oldRead =
    ageAtCheckpoint > 16 && !m.isError && m.toolName === "read" && text.length > 300 && !diagnostic.test(text)
  if (!oldRead && text.length <= limit) return m
  const preview = oldRead
    ? "[Earlier read succeeded. Full result in Pi session: " + m.toolCallId + "]"
    : excerpt(text, limit, m.toolCallId)
  const images = m.content.filter((b) => b.type === "image")
  return { ...m, content: [{ type: "text", text: preview }, ...images] }
}

function project(messages: AgentMessage[], { through, omitBefore, keep }: Projection): AgentMessage[] {
  const retained = new Set(keep)
  const view: AgentMessage[] = []
  let index = 0
  for (let pos = 0; pos < messages.length; pos++) {
    const m = messages[pos]
    if (m.role === "system") {
      view.push(m)
      continue
    }
    const i = index++
    if (m.role === "assistant" && i < omitBefore && !retained.has(i)) {
      const calls = m.content.filter((b) => b.type === "toolCall")
      if (!calls.length && keep) continue
      const results = messages.slice(pos + 1, pos + 1 + calls.length)
      // Validation precedes projection. Keep a parallel batch intact if
      // any result failed, looks diagnostic or carries non-text evidence.
      if (
        calls.length &&
        results.length === calls.length &&
        results.every(
          (r) =>
            r.role === "toolResult" &&
            !r.isError &&
            r.content.every((b) => b.type === "text" && !diagnostic.test(b.text)),
        )
      ) {
        // Preserve the original view of older checkpoints up to the next reset.
        if (!keep) {
          const content = m.content.filter((b) => b.type === "text")
          if (content.length) view.push({ ...m, content })
        }
        pos += calls.length
        index += calls.length
        continue
      }
    }
    view.push(m.role === "toolResult" ? previewResult(m, through - i) : m)
  }
  return view
}

// Ignore Pi's local tool details (often another copy of a diff) and usage
// records. The provider guard below still measures every serialized field.
function inputSize(messages: AgentMessage[]) {
  return estimate(
    messages.map((m) => {
      if (m.role === "assistant") return { role: m.role, content: m.content }
      if (m.role === "toolResult") return { role: m.role, toolCallId: m.toolCallId, content: m.content }
      return m
    }),
  )
}

function excerptSize(messages: AgentMessage[]) {
  return inputSize(project(messages, { through: messages.length, omitBefore: 0 }))
}

// Select whole exchanges, including the assistant's report, newest first.
// A report without the actions behind it would teach a different behavior.
// Keep examples across tools even after a stretch of text-only exchanges.
function selectExamples(messages: AgentMessage[], available: number, tight: boolean) {
  const keep: number[] = []
  const seen = new Set<string>()
  let actions = 0
  let replies = 0
  let actionBudget = available * (tight ? 0.08 : 0.18)
  let replyBudget = tight ? 0 : available * 0.05
  let end = messages.length
  for (let start = end - 1; start >= -1; start--) {
    if (start >= 0 && messages[start].role !== "user") continue
    const active = end === messages.length
    const group = messages.slice(start + 1, end)
    end = start
    const assistants = group.flatMap((m, i) => (m.role === "assistant" ? [start + 1 + i] : []))
    if (!assistants.length) continue
    const tools = group.flatMap((m) => (m.role === "toolResult" && !m.isError ? [m.toolName] : []))
    if (!tools.length) {
      if (!active && replies >= 2) continue
      const size = inputSize(group)
      if (active || size <= replyBudget) {
        for (const i of assistants) keep.push(i)
        replyBudget -= size
        replies++
      }
      continue
    }
    if (tight && actions > 0) break
    if (actions >= 2 && tools.every((name) => seen.has(name))) continue
    const size = excerptSize(group)
    if (size <= actionBudget) {
      for (const i of assistants) keep.push(i)
      for (const name of tools) seen.add(name)
      actionBudget -= size
      actions++
      continue
    }
    // One long operation can fill the window. Keep recent complete
    // batches and tool diversity without replaying a detached conclusion.
    for (const i of assistants.reverse()) {
      const m = messages[i]
      if (m.role !== "assistant") continue
      const calls = m.content.filter((b) => b.type === "toolCall")
      if (!calls.length || (actions >= 2 && calls.every((c) => seen.has(c.name)))) continue
      const batch = messages.slice(i, i + 1 + calls.length)
      const cost = excerptSize(batch)
      if (actions >= 2 && cost > actionBudget) continue
      keep.push(i)
      actionBudget -= cost
      actions++
      for (const c of calls) seen.add(c.name)
    }
  }
  return keep
}

function compact(messages: AgentMessage[], prior: Projection, available: number) {
  const visible = messages.filter((m) => m.role !== "system")
  const projection: Projection = { ...prior, through: visible.length }
  let view = project(messages, projection)
  // Leave room for several turns. Excerpts alone cannot bound a growing
  // backlog of tool arguments and assistant replies.
  if (inputSize(view) > available * 0.55) {
    projection.omitBefore = visible.length
    projection.keep = selectExamples(visible, available, false)
    view = project(messages, projection)
    if (inputSize(view) > available - 2048) {
      projection.keep = selectExamples(visible, available, true)
      view = project(messages, projection)
    }
  }
  return { view, projection }
}

function history(branch: SessionEntry[]): AgentMessage[] {
  for (const e of branch) {
    if (
      e.type === "context_edit" ||
      e.type === "branch_summary" ||
      e.type === "custom_message" ||
      (e.type === "compaction" && e.summary !== marker)
    )
      throw new Error("unsupported history entry: " + e.type)
  }
  return branch.flatMap((e) => (e.type === "message" && e.message.role !== "system" ? [e.message] : []))
}

function prefix(branch: SessionEntry[], until: string): AgentMessage[] {
  const end = branch.findIndex((e) => e.id === until)
  if (end < 0) throw new Error("missing checkpoint boundary")
  return history(branch.slice(0, end))
}

// Pi catches exceptions from extensions and continues. Explicitly cancel
// compaction or abort the request instead of falling back to summarization.
function validate(messages: AgentMessage[]) {
  const pending = new Map<string, string>()
  for (const m of messages) {
    if (pending.size && m.role !== "toolResult") throw new Error("message interrupts a tool batch")
    if (m.role === "assistant") {
      for (const b of m.content) {
        if (b.type !== "toolCall") continue
        if (!b.id || pending.has(b.id)) throw new Error("missing or duplicate tool ID")
        pending.set(b.id, b.name)
      }
    } else if (m.role === "toolResult") {
      if (!pending.has(m.toolCallId) || pending.get(m.toolCallId) !== m.toolName)
        throw new Error("unpaired tool result " + m.toolCallId)
      pending.delete(m.toolCallId)
    }
  }
  if (pending.size) throw new Error("reconcile unconfirmed calls before retrying: " + [...pending.keys()].join(", "))
}

// Conservative estimate for ordinary local coding text, not a tokenizer.
function estimate(value: unknown) {
  return Math.ceil(Buffer.byteLength(JSON.stringify(value ?? "")) / 3)
}

function budget(ctx: ExtensionContext, requested?: number) {
  if (!ctx.model?.contextWindow) throw new Error("unknown context window")
  return ctx.model.contextWindow - Math.max(8192, requested || ctx.model.maxTokens || 0) - 2048
}

function stop(ctx: ExtensionContext, error: unknown) {
  ctx.ui.notify("Quaver: " + String(error), "error")
  ctx.abort()
}

export default function quaver(pi: ExtensionAPI) {
  pi.registerCommand("quaver-status", {
    description: "Quaver v1 deterministic compaction",
    handler: async (_, ctx) => ctx.ui.notify(marker, "info"),
  })

  pi.on("session_before_compact", ({ branchEntries, preparation, signal }, ctx) => {
    try {
      if (signal?.aborted) return { cancel: true }
      const anchor = branchEntries.findLast(
        (e) => e.type === "message" && (e.message.role === "user" || e.message.role === "assistant"),
      )
      if (!anchor) throw new Error("no safe boundary")
      const messages = history(branchEntries)
      validate(messages)
      const available = budget(ctx)
      const { view, projection } = compact(messages, savedProjection(branchEntries), available)
      const size = inputSize(view)
      if (size > available) throw new Error("essential history ~" + size + " exceeds input budget " + available)
      return {
        compaction: {
          summary: marker,
          firstKeptEntryId: anchor.id,
          tokensBefore: preparation.tokensBefore,
          details: { projectedTokens: size, projection },
        },
      }
    } catch (err) {
      ctx.ui.notify("Quaver: " + String(err), "error")
      return { cancel: true }
    }
  })

  pi.on("context", ({ messages }, ctx) => {
    try {
      const head = messages[0]
      if (head?.role === "compactionSummary") {
        if (head.summary !== marker) throw new Error("foreign compaction")
        const branch = ctx.sessionManager.getBranch()
        const last = branch.findLast((e) => e.type === "compaction")
        if (!last || last.summary !== marker) throw new Error("missing checkpoint")
        messages = [...prefix(branch, last.firstKeptEntryId), ...messages.slice(1)]
      }
      validate(messages)
      return { messages }
    } catch (err) {
      stop(ctx, err)
    }
  })

  // Pi restores the prompt and tool declarations between the two context hooks.
  // A custom entry is invisible to the model and follows the branch on reopen.
  pi.on("context_with_system", ({ messages }, ctx) => {
    if (ctx.signal?.aborted) return
    try {
      const branch = ctx.sessionManager.getBranch()
      const prior = savedProjection(branch)
      const view = project(messages, prior)
      const available = budget(ctx)
      const size = inputSize(view)
      const headroom = Math.min(6144, available / 4)
      if (size <= available - headroom) return { messages: view }
      const next = compact(messages, prior, available)
      // A large fixed prompt can itself exceed the soft threshold. Wait
      // for worthwhile savings unless we are close to the hard guard.
      const saved = size - inputSize(next.view)
      if (saved <= 0 || (saved < headroom / 3 && size < available - 2048)) return { messages: view }
      pi.appendEntry(checkpoint, next.projection)
      return { messages: next.view }
    } catch (err) {
      stop(ctx, err)
    }
  })

  pi.on("before_provider_request", ({ payload }, ctx) => {
    try {
      const p = payload as {
        max_tokens?: number
        max_completion_tokens?: number
        max_output_tokens?: number
        tools?: unknown
      }
      const available = budget(ctx, p.max_completion_tokens ?? p.max_output_tokens ?? p.max_tokens)
      const total = estimate(payload)
      if (total > available)
        throw new Error("request ~" + total + " (tools ~" + estimate(p.tools) + ") exceeds input budget " + available)
    } catch (err) {
      stop(ctx, err)
    }
  })
}
