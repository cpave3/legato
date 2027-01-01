// Quaver for Pi 1.12. A checkpoint is a cursor into Pi's append-only branch.
// Pi serializes compaction summaries as user text. Never put evidence there.
import type { ExtensionAPI, ExtensionContext, SessionEntry } from "@earendil-works/pi-coding-agent"
import type { AgentMessage } from "@earendil-works/pi-agent-core"

const marker = "Quaver v1: earlier messages projected from the saved session."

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

// Keep each call and result paired. Only change the model-facing text.
// Recent reads made *after* a checkpoint still get the larger allowance.
function project(messages: AgentMessage[], compactThrough: number): AgentMessage[] {
  return messages.map((m, i) => {
    if (m.role !== "toolResult") return m
    const limit = i < compactThrough ? 1024 : 8192
    const text = m.content.flatMap((b) => (b.type === "text" ? [b.text] : [])).join("\n")
    const images = m.content.filter((b) => b.type === "image")
    const oldRead =
      i < compactThrough - 16 && !m.isError && m.toolName === "read" && text.length > 300 && !diagnostic.test(text)
    if (!oldRead && text.length <= limit) return m
    const preview = oldRead
      ? "[Earlier read succeeded. Full result in Pi session: " + m.toolCallId + "]"
      : excerpt(text, limit, m.toolCallId)
    return { ...m, content: [{ type: "text" as const, text: preview }, ...images] }
  })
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
function checked(messages: AgentMessage[], compactThrough: number) {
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
  return project(messages, compactThrough)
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
      const size = estimate(checked(messages, messages.length))
      if (size > budget(ctx)) throw new Error("essential history ~" + size + " exceeds input budget " + budget(ctx))
      return { compaction: { summary: marker, firstKeptEntryId: anchor.id, tokensBefore: preparation.tokensBefore, details: { projectedTokens: size } } }
    } catch (err) {
      ctx.ui.notify("Quaver: " + String(err), "error")
      return { cancel: true }
    }
  })

  pi.on("context", ({ messages }, ctx) => {
    try {
      let boundary = 0
      const head = messages[0]
      if (head?.role === "compactionSummary") {
        if (head.summary !== marker) throw new Error("foreign compaction")
        const branch = ctx.sessionManager.getBranch()
        const last = branch.findLast((e) => e.type === "compaction")
        if (!last || last.summary !== marker) throw new Error("missing checkpoint")
        messages = [...prefix(branch, last.firstKeptEntryId), ...messages.slice(1)]
        boundary = history(branch.slice(0, branch.indexOf(last))).length
      }
      const view = checked(messages, boundary)
      return { messages: estimate(view) > budget(ctx) ? project(messages, messages.length) : view }
    } catch (err) {
      stop(ctx, err)
    }
  })

  pi.on("before_provider_request", ({ payload }, ctx) => {
    try {
      const p = payload as { max_tokens?: number; max_completion_tokens?: number; tools?: unknown }
      const available = budget(ctx, p.max_completion_tokens ?? p.max_tokens)
      const total = estimate(payload)
      if (total > available)
        throw new Error("request ~" + total + " (tools ~" + estimate(p.tools) + ") exceeds input budget " + available)
    } catch (err) {
      stop(ctx, err)
    }
  })
}
