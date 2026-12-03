import { useCallback, useLayoutEffect, useMemo, useRef, useState } from "react"
import { FileDown, Loader2, Send } from "lucide-react"
import { Button } from "../ui/Button"
import { InlineNotice } from "../ui/InlineNotice"
import { PullState } from "../PullState"
import { BriefGroups } from "./BriefGroups"
import { BriefItemCard } from "./BriefItemCard"
import { BriefIndex } from "./BriefIndex"
import { BriefProgress } from "./parts"
import { useBriefActions } from "./useBriefActions"
import { useUndoToast } from "./useUndoToast"
import { useWindowKeys } from "./useWindowKeys"
import { briefModel, type BriefEntry, type BriefModel } from "../../lib/briefItems"
import type { ReviewBrief, ReviewMessage } from "../../lib/review"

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

type HeaderProps = { brief: ReviewBrief; model: BriefModel; busy: boolean; onExport: () => void; onPost: () => void }

function PanelHeader({ brief, model, busy, onExport, onPost }: HeaderProps) {
  return (
    <header className="mb-5 space-y-3">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div>
          <h2 className="text-base font-semibold text-lw-text">Review brief</h2>
          <p className="text-xs text-lw-text-2">Revision {brief.revision}</p>
          {Object.entries(brief.pull_requests ?? {}).map(([number, status]) => <p key={number} className="text-xs"><span className="font-mono text-lw-text-2">#{number}</span> <PullState status={status} /></p>)}
        </div>
        {brief.state === "ready" && <div className="flex gap-2">
          <Button size="sm" variant="outline" disabled={busy} onClick={onExport}><FileDown size={13} /> Export</Button>
          <Button size="sm" variant="outline" disabled={busy} onClick={onPost}><Send size={13} /> Post to PR</Button>
        </div>}
      </div>
      {(brief.state === "ready" || brief.state === "stale") && brief.items.length > 0 && <BriefProgress counts={model.counts} />}
    </header>
  )
}

// useBriefFocus is the focused item (the first open one until you pick
// another) and the cards to scroll to.
function useBriefFocus(brief: ReviewBrief, model: BriefModel) {
  const [focused, setFocused] = useState<string | null>(null)
  const cards = useRef(new Map<string, HTMLElement>())
  const current = focused && brief.items.some((item) => item.id === focused) ? focused : model.open[0]?.item.id ?? null
  const jump = useCallback((itemId: string) => {
    setFocused(itemId)
    const el = cards.current.get(itemId)
    el?.scrollIntoView?.({ block: "start", behavior: "smooth" })
    el?.focus({ preventScroll: true })
  }, [])
  return { current, setFocused, jump, cards }
}

export function ReviewBriefPanel({ baseUrl, brief: given, messages = [], onChanged, withHeader = true, agent, askURL }: ReviewBriefPanelProps) {
  const toast = useUndoToast()
  const agentName = agent?.task_id ? `${agent.task_id}'s agent` : "The agent"
  const jumpRef = useRef<(itemId: string) => void>(() => {})
  const actions = useBriefActions({ baseUrl, given, onChanged, show: toast.show, jump: (id) => jumpRef.current(id), agentTo: agent?.task_id ? agentName : "the agent" })
  const { brief, busy, composer, setComposer } = actions
  const model = useMemo(() => briefModel(brief, messages), [brief, messages])
  const focus = useBriefFocus(brief, model)
  useLayoutEffect(() => { jumpRef.current = focus.jump }, [focus.jump])
  // A stale brief's items are past acting on.
  const closed = brief.state === "stale"

  useWindowKeys((key) => {
    const open = model.open
    const at = open.findIndex((e) => e.item.id === focus.current)
    const k = key.toLowerCase()
    if ((k === "j" || k === "k") && open.length > 0) {
      focus.jump(open[at < 0 ? 0 : (at + (k === "j" ? 1 : -1) + open.length) % open.length].item.id)
      return true
    }
    const entry = open[at]
    if (!entry || closed || busy) return false
    if (k === "a") void actions.acknowledge(entry, model)
    else if (k === "q" && askURL === undefined) setComposer({ itemId: entry.item.id, kind: "ask" })
    else if (k === "f") setComposer({ itemId: entry.item.id, kind: "flag" })
    else return false
    return true
  })

  const card = (entry: BriefEntry) => {
    const id = entry.item.id
    return (
      <BriefItemCard
        key={id}
        ref={(el) => { if (el) focus.cards.current.set(id, el); else focus.cards.current.delete(id) }}
        entry={entry} repo={brief.repo} agentName={agentName} agentState={agent?.state} askURL={askURL}
        focused={focus.current === id} composer={composer?.itemId === id ? composer.kind : null}
        busy={busy} closed={closed} expanded={actions.expanded.has(id)}
        onFocus={() => focus.setFocused(id)}
        onAcknowledge={() => void actions.acknowledge(entry, model)}
        onComposer={(kind) => { focus.setFocused(id); setComposer(kind ? { itemId: id, kind } : null) }}
        onSend={(kind, text) => void actions.send(entry, kind, text)}
        onExpand={(open) => actions.expand(id, open)}
      />
    )
  }

  const writing = brief.state === "collecting" || brief.state === "briefing"
  return (
    <section id="brief" aria-label="Review brief" className="p-3 md:px-6 md:py-5">
      {withHeader && <PanelHeader brief={brief} model={model} busy={busy} onExport={() => void actions.exportMarkdown()} onPost={() => void actions.post()} />}
      <div className="space-y-3">
        {actions.error && <InlineNotice variant="error" className="text-xs">{actions.error}</InlineNotice>}
        {actions.notice && <InlineNotice variant="success" className="text-xs">{actions.notice}</InlineNotice>}
        {closed && <InlineNotice variant="warning" className="text-xs">Pushed to since this brief was written. The review runs again, and a new brief follows.</InlineNotice>}
      </div>
      {writing && <p className="flex items-center gap-2 text-sm text-lw-text-2"><Loader2 size={14} className="animate-spin" /> The briefer is writing the brief.</p>}
      {brief.state === "failed" && <InlineNotice variant="error" className="text-xs">The brief could not be written: {brief.reason}</InlineNotice>}
      {!writing && brief.state !== "failed" && (
        <div className="mt-3 flex gap-8">
          <BriefIndex model={model} focused={focus.current} onJump={focus.jump} keys={!closed && model.open.length > 0} />
          <div className="min-w-0 max-w-[820px] flex-1 space-y-8">
            <BriefGroups model={model} card={card} />
          </div>
        </div>
      )}
      {toast.element}
    </section>
  )
}
