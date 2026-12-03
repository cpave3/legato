import { forwardRef } from "react"
import { Check, ChevronDown, ExternalLink, Flag, History, MessageSquare, RotateCcw, Sparkles } from "lucide-react"
import { Button } from "../ui/Button"
import { BriefComposer, type ComposerKind } from "./BriefComposer"
import { BriefEvidence } from "./BriefEvidence"
import { BriefThread } from "./BriefThread"
import { BriefText, Kbd, Severity, StateChip } from "./parts"
import { clock, type BriefEntry } from "../../lib/briefItems"
import { cn } from "../../lib/utils"

// One item of a review brief (LEG-778). An item that needs you or waits
// on the agent is drawn whole: what it is, why it needs you, what changed
// since you last settled it, the recommendation, the check, the evidence,
// the thread, and the actions. A settled, carried or resolved item is one
// line with what you did, until Change opens it again.

export type BriefItemActions = {
  onFocus: () => void
  onAcknowledge: () => void
  onComposer: (kind: ComposerKind | null) => void
  onSend: (kind: ComposerKind, text: string) => void
  onExpand: (expanded: boolean) => void
}

type Props = BriefItemActions & {
  entry: BriefEntry
  repo?: string
  agentName: string
  agentState?: string
  // Where to ask when a person wrote the pull request: Legato does not
  // send them questions.
  askURL?: string
  focused: boolean
  composer: ComposerKind | null
  busy: boolean
  // A stale brief's items, and resolved ones, take no action.
  closed: boolean
  expanded: boolean
}

const outcomeWord: Record<string, string> = { acknowledged: "Acknowledged", flagged: "Flagged", asked: "Asked" }

function Label({ children }: { children: string }) {
  return <h4 className="mt-4 text-xs font-normal text-lw-text-2">{children}</h4>
}

function settledLine(entry: BriefEntry): string {
  const { item, state } = entry
  const note = item.outcome_note ? ` · “${item.outcome_note}”` : ""
  const word = outcomeWord[item.outcome ?? ""] ?? "Settled"
  if (state === "resolved") return "This revision no longer has it."
  if (state === "carried") return `${word} in revision ${item.carried_revision}${note}`
  const at = item.outcome_at ? ` at ${clock(item.outcome_at)}` : ""
  if (state === "flagged") return `${word}${at} · sent to the agent as a blocking finding${note}`
  return `${word}${at}${note}`
}

// readOnly says an item's outcome can no longer change: the brief was
// pushed past, or the latest change resolved the item. Its details stay
// readable.
function readOnly(entry: BriefEntry, closed: boolean): boolean {
  return closed || entry.state === "resolved"
}

const SettledRow = forwardRef<HTMLElement, Props>(function SettledRow({ entry, closed, focused, onFocus, onExpand }, ref) {
  const { item, state } = entry
  const heading = `${item.kind_label}: ${item.title}`
  return (
    <article ref={ref} id={`brief-item-${item.id}`} aria-label={heading} tabIndex={-1} onFocus={onFocus}
      className={cn("flex scroll-mt-4 items-start gap-3 rounded-xl border bg-lw-surface px-4 py-3 outline-none", focused ? "border-lw-accent-ring" : "border-lw-line", state === "resolved" && "opacity-70")}>
      {state === "flagged"
        ? <Flag aria-hidden size={14} className="mt-1 shrink-0 text-lw-needs" />
        : <Check aria-hidden size={14} className={cn("mt-1 shrink-0", state === "resolved" ? "text-lw-text-2" : "text-lw-done")} />}
      <div className="min-w-0 flex-1">
        <h3 className="text-sm font-medium text-lw-text"><BriefText text={item.title} /></h3>
        <p className="mt-0.5 text-xs text-lw-text-2">{settledLine(entry)}</p>
      </div>
      <Button variant="ghost" size="sm" onClick={() => onExpand(true)}>
        {readOnly(entry, closed)
          ? <><ChevronDown size={13} /> Details</>
          : <><RotateCcw size={13} /> {state === "carried" ? "Reopen" : "Change"}</>}
      </Button>
    </article>
  )
})

// ItemActions are Acknowledge, Ask (or Ask on GitHub) and Flag, and the
// open composer under them.
function ItemActions({ entry, agentName, askURL, composer, busy, expanded, onAcknowledge, onComposer, onSend, onExpand }: Props) {
  const toggle = (kind: ComposerKind) => onComposer(composer === kind ? null : kind)
  return <>
    <div className="mt-4 flex flex-wrap gap-2">
      <Button variant="outline" size="sm" disabled={busy} onClick={onAcknowledge}>
        <Check size={13} /> Acknowledge <Kbd className="hidden md:inline">A</Kbd>
      </Button>
      {askURL !== undefined ? (
        <Button asChild variant="outline" size="sm">
          <a href={askURL || undefined} target="_blank" rel="noreferrer"><MessageSquare size={13} /> Ask on GitHub <ExternalLink size={11} /></a>
        </Button>
      ) : (
        <Button variant="outline" size="sm" disabled={busy} aria-pressed={composer === "ask"} onClick={() => toggle("ask")}
          className={cn(composer === "ask" && "border-lw-accent-ring text-lw-text")}>
          <MessageSquare size={13} /> {entry.thread.length > 0 ? "Ask again" : "Ask the agent"} <Kbd className="hidden md:inline">Q</Kbd>
        </Button>
      )}
      <Button variant="outline" size="sm" disabled={busy} aria-pressed={composer === "flag"} onClick={() => toggle("flag")}
        className={cn(composer === "flag" && "border-lw-needs text-lw-text")}>
        <Flag size={13} /> Flag a change <Kbd className="hidden md:inline">F</Kbd>
      </Button>
      {expanded && <Button variant="ghost" size="sm" onClick={() => onExpand(false)}>Keep as it was</Button>}
    </div>
    {composer && (
      <BriefComposer key={composer} kind={composer} agentName={agentName} busy={busy}
        onCancel={() => onComposer(null)} onSend={(text) => onSend(composer, text)} />
    )}
  </>
}

export const BriefItemCard = forwardRef<HTMLElement, Props>(function BriefItemCard(props, ref) {
  const { entry, repo, agentName, agentState, focused, closed, expanded, onFocus, onExpand } = props
  const { item, state, thread } = entry
  const compact = ["acknowledged", "flagged", "carried", "resolved"].includes(state)
  if (compact && !expanded) return <SettledRow ref={ref} {...props} />
  const heading = `${item.kind_label}: ${item.title}`
  const pr = item.anchors[0]?.pr
  const changedSince = !item.outcome && item.prior_outcome && item.change !== "resolved"
  return (
    <article ref={ref} id={`brief-item-${item.id}`} aria-label={heading} tabIndex={-1} onFocus={onFocus}
      className={cn("scroll-mt-4 rounded-xl border bg-lw-surface p-4 outline-none md:p-5", focused ? "border-lw-accent-ring ring-1 ring-lw-accent-ring" : "border-lw-line")}>
      <header className="flex items-start gap-2">
        <p className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-1 text-xs text-lw-text-2">
          <Severity severity={item.severity} />
          <span aria-hidden className="text-lw-text-2">·</span>
          <span>{item.kind_label}</span>
          {pr !== undefined && <><span aria-hidden className="text-lw-text-2">·</span><span className="font-mono">#{pr}</span></>}
        </p>
        <StateChip state={state} />
      </header>
      <h3 className="mt-2 text-base font-semibold leading-snug text-lw-text"><BriefText text={item.title} /></h3>

      <Label>Why it needs you</Label>
      <p className="mt-1 text-sm leading-relaxed text-lw-text"><BriefText text={item.why_human} /></p>

      {changedSince && (
        <p className="mt-3 flex gap-2 rounded-md bg-lw-needs-soft px-3 py-2 text-sm text-lw-needs">
          <History aria-hidden size={14} className="mt-0.5 shrink-0" />
          <span>
            You {item.prior_outcome} this in revision {item.prior_revision}
            {item.prior_outcome_note ? <>: “{item.prior_outcome_note}”</> : null}.
            {item.change === "changed" ? " It has changed since." : ""}
          </span>
        </p>
      )}

      {item.recommendation && (
        <section aria-label="Recommendation" className="mt-3 rounded-lg border border-lw-accent-ring bg-lw-accent-soft px-3.5 py-3">
          <h4 className="flex items-center gap-1.5 text-xs font-medium text-lw-link"><Sparkles aria-hidden size={12} /> Recommendation</h4>
          <p className="mt-1 text-sm leading-relaxed text-lw-text"><BriefText text={item.recommendation} /></p>
        </section>
      )}

      {item.check && <>
        <Label>Check</Label>
        <p className="mt-1 text-sm leading-relaxed text-lw-text"><BriefText text={item.check} /></p>
      </>}

      {compact && item.outcome && <p className="mt-4 text-xs text-lw-text-2">{settledLine(entry)}</p>}

      <BriefEvidence item={item} repo={repo} />
      <BriefThread thread={thread} state={state} agentName={agentName} agentState={agentState} />

      {!readOnly(entry, closed) && <ItemActions {...props} />}
      {readOnly(entry, closed) && expanded && <Button variant="ghost" size="sm" className="mt-4" onClick={() => onExpand(false)}>Hide details</Button>}
    </article>
  )
})
