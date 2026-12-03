import { useEffect, useState } from "react"
import type { ComposerKind } from "./BriefComposer"
import type { BriefEntry, BriefModel } from "../../lib/briefItems"
import { postReviewBrief, reviewBriefMarkdown, setBriefItemOutcome, type ReviewBrief, type ReviewBriefOutcome } from "../../lib/review"

// useBriefActions is what the brief panel does with the server: the
// outcomes (Acknowledge with Undo, Ask, Flag), posting and exporting, with
// the brief each answers with until the parent hands down a fresh one.

type Options = {
  baseUrl: string
  given: ReviewBrief
  onChanged?: (brief: ReviewBrief) => void
  // Told of each acknowledgement and its undo, to say so and move on.
  show: (message: string, undo?: () => void) => void
  jump: (itemId: string) => void
  agentTo: string
}

export function useBriefActions({ baseUrl, given, onChanged, show, jump, agentTo }: Options) {
  // The parent's brief is the source of truth: a brief that finishes being
  // written, or an outcome set elsewhere, shows at once.
  const [answered, setAnswered] = useState<ReviewBrief | null>(null)
  useEffect(() => setAnswered(null), [given])
  const brief = answered && answered.id === given.id ? answered : given
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  const [composer, setComposer] = useState<{ itemId: string; kind: ComposerKind } | null>(null)
  const [expanded, setExpanded] = useState<Set<string>>(new Set())

  const expand = (itemId: string, open: boolean) => setExpanded((was) => {
    const set = new Set(was)
    if (open) set.add(itemId)
    else set.delete(itemId)
    return set
  })

  async function act(run: () => Promise<void>) {
    setBusy(true)
    setError(null)
    setNotice(null)
    try {
      await run()
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause))
    } finally {
      setBusy(false)
    }
  }

  async function record(itemId: string, outcome: ReviewBriefOutcome, note: string) {
    const next = await setBriefItemOutcome(baseUrl, brief.id, itemId, outcome, note)
    setAnswered(next)
    onChanged?.(next)
    expand(itemId, false)
  }

  const acknowledge = (entry: BriefEntry, model: BriefModel) => act(async () => {
    const id = entry.item.id
    const next = nextOpen(model, id)
    await record(id, "acknowledged", "")
    setComposer(null)
    if (next) jump(next)
    const undo = entry.item.outcome ? undefined : () => void act(async () => { await record(id, "", ""); jump(id) })
    show(`Acknowledged “${entry.item.title.replace(/`/g, "")}”.`, undo)
  })

  const send = (entry: BriefEntry, kind: ComposerKind, text: string) => act(async () => {
    await record(entry.item.id, kind === "ask" ? "asked" : "flagged", text)
    setComposer(null)
    show(kind === "ask" ? `Question sent to ${agentTo}.` : "Flagged: the agent gets it as a blocking finding, and the review loop reviews the fix.")
  })

  const post = () => act(async () => {
    const { posts } = await postReviewBrief(baseUrl, brief.id)
    setNotice(`Posted to ${posts.map((p) => `#${p.pr}`).join(", ")}.`)
  })

  const exportMarkdown = () => act(async () => {
    const text = await reviewBriefMarkdown(baseUrl, brief.id)
    const url = URL.createObjectURL(new Blob([text], { type: "text/markdown" }))
    const link = document.createElement("a")
    link.href = url
    link.download = `review-brief-${brief.id}.md`
    link.click()
    URL.revokeObjectURL(url)
  })

  return { brief, busy, error, notice, composer, setComposer, expanded, expand, acknowledge, send, post, exportMarkdown }
}

// nextOpen is the open item after this one, for the focus to move to once
// it is settled.
function nextOpen(model: BriefModel, itemId: string): string | null {
  const open = model.open.map((e) => e.item.id)
  const at = open.indexOf(itemId)
  return open.slice(at + 1).concat(open.slice(0, Math.max(at, 0))).find((id) => id !== itemId) ?? null
}
