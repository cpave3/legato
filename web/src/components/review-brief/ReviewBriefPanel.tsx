import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react"
import { ChevronRight, FileDown, Loader2, Send } from "lucide-react"
import { Button } from "../ui/Button"
import { InlineNotice } from "../ui/InlineNotice"
import { PullState } from "../PullState"
import { BriefItemCard } from "./BriefItemCard"
import { BriefIndex } from "./BriefIndex"
import { BriefProgress } from "./parts"
import { useUndoToast } from "./useUndoToast"
import type { ComposerKind } from "./BriefComposer"
import { briefModel, type BriefEntry } from "../../lib/briefItems"
import {
  postReviewBrief,
  reviewBriefMarkdown,
  setBriefItemOutcome,
  type ReviewBrief,
  type ReviewBriefOutcome,
  type ReviewMessage,
} from "../../lib/review"

// The review brief (LEG-778): what needs you after the review loop
// approved, grouped as needs you, waiting on the agent, settled and
// already resolved. Each item leads with why it needs you and the
// recommendation, its evidence one click away and its questions to the
// agent as a thread. Acknowledge is one click with Undo; Ask and Flag each
// open their own composer; a flag goes back to the review loop as a
// blocking finding. J/K move between the open items; A, Q and F act on
// the focused one.

export type ReviewBriefPanelProps = {
  baseUrl: string
  brief: ReviewBrief
  // The tour's messages: questions asked about the brief's items through
  // the tour before the brief kept its own (brief.messages).
  messages?: ReviewMessage[]
  // Told of the brief after each change.
  onChanged?: (brief: ReviewBrief) => void
  // The brief page draws the progress, the pull requests, Export and Post
  // in its own header; a tour's Brief tab leaves them to the panel.
  withHeader?: boolean
  // The agent questions go to, and its state.
  agent?: { task_id: string; state: string }
  // Set when a person wrote the pull requests: Ask goes there on GitHub.
  askURL?: string
}

function errorText(cause: unknown) {
  return cause instanceof Error ? cause.message : String(cause)
}

function typing(target: EventTarget | null) {
  const el = target as HTMLElement | null
  return !!el && (el.tagName === "INPUT" || el.tagName === "TEXTAREA" || el.tagName === "SELECT" || el.isContentEditable)
}

function Group({ title, count, aside, children }: { title: string; count: number; aside?: string; children: ReactNode }) {
  if (count === 0) return null
  return (
    <section aria-label={title} className="space-y-3">
      <div className="flex flex-wrap items-baseline justify-between gap-x-4">
        <h2 className="text-sm font-semibold text-lw-text">{title} <span className="ml-1 font-normal text-lw-text-2">{count}</span></h2>
        {aside && <span className="text-xs text-lw-text-2">{aside}</span>}
      </div>
      {children}
    </section>
  )
}

function Folded({ title, count, aside, children }: { title: string; count: number; aside?: string; children: ReactNode }) {
  if (count === 0) return null
  return (
    <details className="group space-y-3">
      <summary className="flex cursor-pointer list-none flex-wrap items-baseline justify-between gap-x-4 [&::-webkit-details-marker]:hidden">
        <h2 className="inline-flex items-center gap-1.5 text-sm font-semibold text-lw-text">
          <ChevronRight aria-hidden size={14} className="transition-transform group-open:rotate-90" />{title} <span className="ml-1 font-normal text-lw-text-2">{count}</span>
        </h2>
        {aside && <span className="text-xs text-lw-text-2">{aside}</span>}
      </summary>
      <div className="mt-3 space-y-2">{children}</div>
    </details>
  )
}

export function ReviewBriefPanel({ baseUrl, brief: given, messages = [], onChanged, withHeader = true, agent, askURL }: ReviewBriefPanelProps) {
  // The brief the server answered an action with, until the parent hands
  // down a fresh one: the parent's is the source of truth, so a brief that
  // finishes being written, or an outcome set elsewhere, shows at once.
  const [answered, setAnswered] = useState<ReviewBrief | null>(null)
  useEffect(() => setAnswered(null), [given])
  const brief = answered && answered.id === given.id ? answered : given
  const model = useMemo(() => briefModel(brief, messages), [brief, messages])
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  const [focused, setFocused] = useState<string | null>(null)
  const [composer, setComposer] = useState<{ itemId: string; kind: ComposerKind } | null>(null)
  const [expanded, setExpanded] = useState<Set<string>>(new Set())
  const toast = useUndoToast()
  const cards = useRef(new Map<string, HTMLElement>())
  const agentName = agent?.task_id ? `${agent.task_id}'s agent` : "The agent"
  const agentTo = agent?.task_id ? agentName : "the agent"
  // A stale brief's items are past acting on.
  const closed = brief.state === "stale"
  const ready = brief.state === "ready" || brief.state === "stale"
  const current = focused && brief.items.some((item) => item.id === focused) ? focused : model.open[0]?.item.id ?? null

  const jump = useCallback((itemId: string) => {
    setFocused(itemId)
    const el = cards.current.get(itemId)
    el?.scrollIntoView?.({ block: "start", behavior: "smooth" })
    el?.focus({ preventScroll: true })
  }, [])

  async function act(run: () => Promise<void>) {
    setBusy(true)
    setError(null)
    setNotice(null)
    try {
      await run()
    } catch (cause) {
      setError(errorText(cause))
    } finally {
      setBusy(false)
    }
  }

  async function record(itemId: string, outcome: ReviewBriefOutcome, note: string) {
    const next = await setBriefItemOutcome(baseUrl, brief.id, itemId, outcome, note)
    setAnswered(next)
    onChanged?.(next)
    setExpanded((was) => { const set = new Set(was); set.delete(itemId); return set })
    return next
  }

  // nextOpen is the open item after this one, for the focus to move to
  // once it is settled.
  function nextOpen(itemId: string): string | null {
    const open = model.open.map((e) => e.item.id)
    const at = open.indexOf(itemId)
    return open.slice(at + 1).concat(open.slice(0, Math.max(at, 0))).find((id) => id !== itemId) ?? null
  }

  const acknowledge = (entry: BriefEntry) => act(async () => {
    const id = entry.item.id
    const next = nextOpen(id)
    await record(id, "acknowledged", "")
    setComposer(null)
    if (next && entry.state !== "acknowledged") jump(next)
    toast.show(`Acknowledged “${entry.item.title.replace(/`/g, "")}”.`, entry.item.outcome ? undefined : () => act(async () => {
      await record(id, "", "")
      jump(id)
    }))
  })

  const send = (entry: BriefEntry, kind: ComposerKind, text: string) => act(async () => {
    await record(entry.item.id, kind === "ask" ? "asked" : "flagged", text)
    setComposer(null)
    toast.show(kind === "ask" ? `Question sent to ${agentTo}.` : "Flagged: the agent gets it as a blocking finding, and the review loop reviews the fix.")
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

  // The keys work while no dialog is open and nothing is being typed.
  const keyState = useRef({ model, current, closed, busy, acknowledge, jump })
  keyState.current = { model, current, closed, busy, acknowledge, jump }
  useEffect(() => {
    function onKey(event: KeyboardEvent) {
      if (event.defaultPrevented || event.metaKey || event.ctrlKey || event.altKey || typing(event.target)) return
      if (document.querySelector('[role="dialog"],[role="menu"]')) return
      const { model, current, closed, busy, acknowledge, jump } = keyState.current
      const open = model.open
      const at = open.findIndex((e) => e.item.id === current)
      const key = event.key.toLowerCase()
      if (key === "j" || key === "k") {
        if (open.length === 0) return
        event.preventDefault()
        const step = key === "j" ? 1 : -1
        const next = at < 0 ? 0 : (at + step + open.length) % open.length
        jump(open[next].item.id)
        return
      }
      const entry = open[at]
      if (!entry || closed || busy) return
      if (key === "a") { event.preventDefault(); void acknowledge(entry) }
      if (key === "q" && askURL === undefined) { event.preventDefault(); setComposer({ itemId: entry.item.id, kind: "ask" }) }
      if (key === "f") { event.preventDefault(); setComposer({ itemId: entry.item.id, kind: "flag" }) }
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [askURL])

  const card = (entry: BriefEntry) => (
    <BriefItemCard
      key={entry.item.id}
      ref={(el) => { if (el) cards.current.set(entry.item.id, el); else cards.current.delete(entry.item.id) }}
      entry={entry}
      repo={brief.repo}
      agentName={agentName}
      agentState={agent?.state}
      askURL={askURL}
      focused={current === entry.item.id}
      composer={composer?.itemId === entry.item.id ? composer.kind : null}
      busy={busy}
      closed={closed}
      expanded={expanded.has(entry.item.id)}
      onFocus={() => setFocused(entry.item.id)}
      onAcknowledge={() => void acknowledge(entry)}
      onComposer={(kind) => { setFocused(entry.item.id); setComposer(kind ? { itemId: entry.item.id, kind } : null) }}
      onSend={(kind, text) => void send(entry, kind, text)}
      onExpand={(open) => setExpanded((was) => { const set = new Set(was); if (open) set.add(entry.item.id); else set.delete(entry.item.id); return set })}
    />
  )

  const nothingWord = model.carried.length > 0 ? "Nothing new needs you." : "Nothing needs you."

  return (
    <section id="brief" aria-label="Review brief" className="p-3 md:px-6 md:py-5">
      {withHeader && (
        <header className="mb-5 space-y-3">
          <div className="flex flex-wrap items-start justify-between gap-2">
            <div>
              <h2 className="text-base font-semibold text-lw-text">Review brief</h2>
              <p className="text-xs text-lw-text-2">Revision {brief.revision}</p>
              {Object.entries(brief.pull_requests ?? {}).map(([number, status]) => <p key={number} className="text-xs"><span className="font-mono text-lw-text-2">#{number}</span> <PullState status={status} /></p>)}
            </div>
            {brief.state === "ready" && <div className="flex gap-2">
              <Button size="sm" variant="outline" disabled={busy} onClick={() => void exportMarkdown()}><FileDown size={13} /> Export</Button>
              <Button size="sm" variant="outline" disabled={busy} onClick={() => void post()}><Send size={13} /> Post to PR</Button>
            </div>}
          </div>
          {ready && brief.items.length > 0 && <BriefProgress counts={model.counts} />}
        </header>
      )}
      <div className="space-y-3">
        {error && <InlineNotice variant="error" className="text-xs">{error}</InlineNotice>}
        {notice && <InlineNotice variant="success" className="text-xs">{notice}</InlineNotice>}
        {brief.state === "stale" && <InlineNotice variant="warning" className="text-xs">Pushed to since this brief was written. The review runs again, and a new brief follows.</InlineNotice>}
      </div>
      {brief.state === "collecting" || brief.state === "briefing" ? (
        <p className="flex items-center gap-2 text-sm text-lw-text-2"><Loader2 size={14} className="animate-spin" /> The briefer is writing the brief.</p>
      ) : brief.state === "failed" ? (
        <InlineNotice variant="error" className="text-xs">The brief could not be written: {brief.reason}</InlineNotice>
      ) : (
        <div className="mt-3 flex gap-8">
          <BriefIndex model={model} focused={current} onJump={jump} keys={!closed && model.open.length > 0} />
          <div className="min-w-0 max-w-[820px] flex-1 space-y-8">
            {model.open.length === 0 && (
              <p className="rounded-lg border border-lw-live-soft bg-lw-live-soft p-3 text-sm text-lw-live">{nothingWord}</p>
            )}
            <Group title="Needs you" count={model.needs.length}>{model.needs.map(card)}</Group>
            <Group title="Waiting on the agent" count={model.waiting.length}>{model.waiting.map(card)}</Group>
            <Group title="Settled" count={model.settled.length}><div className="space-y-2">{model.settled.map(card)}</div></Group>
            <Folded title="Already resolved" count={model.carried.length} aside="Unchanged since you settled them">{model.carried.map(card)}</Folded>
            <Folded title="Resolved since the last brief" count={model.resolved.length}>{model.resolved.map(card)}</Folded>
          </div>
        </div>
      )}
      {toast.element}
    </section>
  )
}
