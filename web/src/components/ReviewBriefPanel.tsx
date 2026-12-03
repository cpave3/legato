import { useEffect, useState } from "react"
import { Check, FileDown, Flag, Loader2, MessageSquare, Send } from "lucide-react"
import { Button } from "./ui/Button"
import { InlineNotice } from "./ui/InlineNotice"
import { PullState } from "./PullState"
import { cn } from "../lib/utils"
import {
  postReviewBrief,
  reviewBriefMarkdown,
  setBriefItemOutcome,
  type ReviewBrief,
  type ReviewBriefItem,
  type ReviewBriefOutcome,
  type ReviewMessage,
} from "../lib/review"

// The review brief (review brief 3/3): what needs you after the review loop
// approved, each item with why a person must look, a two-minute check, its
// source and the lines it is about. Acknowledge it, Ask the author about it,
// or Flag it: a flag goes back to the review loop as a blocking finding.

const severityTone: Record<string, string> = {
  high: "border-red-800 text-red-300",
  medium: "border-amber-800 text-amber-300",
  low: "border-zinc-700 text-zinc-400",
}

const changeWord: Record<string, string> = { new: "New", changed: "Changed", unchanged: "Unchanged", resolved: "Resolved" }

const outcomeWord: Record<string, string> = { acknowledged: "Acknowledged", asked: "Asked", flagged: "Flagged" }

function blobURL(repo: string | undefined, sha: string | undefined, path: string, start: number, end: number): string | undefined {
  if (!repo || !sha) return undefined
  return `https://github.com/${repo}/blob/${sha}/${path}#L${start}-L${end}`
}

// A question about an item or its answer: the brief's own (asked from the
// Brief view), or a tour's from before briefs kept their own.
type BriefQuestion = { key: string; author: string; body: string }

function questionsFor(item: ReviewBriefItem, brief: ReviewBrief, messages: ReviewMessage[]): BriefQuestion[] {
  return [
    ...messages.filter((m) => m.brief_item_id === item.id).map((m) => ({ key: `tour-${m.id}`, author: m.author, body: m.body })),
    ...(brief.messages ?? []).filter((m) => m.brief_item_id === item.id).map((m) => ({ key: `brief-${m.id}`, author: m.author, body: m.body })),
  ]
}

type ItemProps = {
  brief: ReviewBrief
  item: ReviewBriefItem
  questions: BriefQuestion[]
  busy: boolean
  onOutcome: (item: ReviewBriefItem, outcome: Exclude<ReviewBriefOutcome, "">, note: string) => Promise<void>
}

// OutcomeBadge is what you did with an item, and the revision you did it in
// when it came over from an earlier brief.
function OutcomeBadge({ item }: { item: ReviewBriefItem }) {
  if (!item.outcome) return null
  const where = item.carried_revision ? ` in revision ${item.carried_revision}` : ""
  return <span className="rounded border border-emerald-800 px-1.5 py-0.5 text-[10px] text-emerald-300">{outcomeWord[item.outcome] ?? item.outcome}{where}</span>
}

// PriorOutcome is what you did with an item in an earlier revision, on one
// that starts open again (LEG-775).
function PriorOutcome({ item }: { item: ReviewBriefItem }) {
  if (item.outcome || !item.prior_outcome || item.change === "resolved") return null
  const note = item.prior_outcome_note ? `: “${item.prior_outcome_note}”` : ""
  const since = item.change === "changed" ? " It has changed since." : ""
  return <p className="text-xs text-amber-300">You {item.prior_outcome} this in revision {item.prior_revision}{note}.{since}</p>
}

function BriefItemCard({ brief, item, questions, busy, onOutcome }: ItemProps) {
  const [note, setNote] = useState("")
  const resolved = item.change === "resolved"
  // A stale brief's items are past acting on too.
  const closed = resolved || brief.state === "stale"
  const heading = `${item.kind_label}: ${item.title}`
  return (
    <article aria-label={heading} className={cn("space-y-2 rounded-lg border border-zinc-800 bg-zinc-950/60 p-3", resolved && "opacity-70")}>
      <header className="flex flex-wrap items-center gap-2">
        <span className="rounded border border-sky-800 px-1.5 py-0.5 text-[10px] uppercase tracking-wide text-sky-300">{item.kind_label}</span>
        <span className={cn("rounded border px-1.5 py-0.5 text-[10px] uppercase tracking-wide", severityTone[item.severity] ?? severityTone.low)}>{item.severity}</span>
        {brief.previous_id && <span className="rounded border border-zinc-700 px-1.5 py-0.5 text-[10px] text-zinc-400">{changeWord[item.change] ?? item.change}</span>}
        <OutcomeBadge item={item} />
        <h3 className="min-w-0 flex-1 text-sm font-semibold text-zinc-100">{item.title}</h3>
      </header>
      <p className="text-sm text-zinc-300"><span className="font-medium text-zinc-400">Why a person: </span>{item.why_human}</p>
      <p className="text-sm text-zinc-300"><span className="font-medium text-zinc-400">Check: </span>{item.check}</p>
      {item.source?.type && <p className="text-xs text-zinc-500">Source: {item.source.type}{item.source.ref ? ` · ${item.source.ref}` : ""}{item.source.text ? ` — ${item.source.text}` : ""}</p>}
      {item.anchors.map((anchor) => {
        const where = `${anchor.path}:${anchor.start_line}–${anchor.end_line}`
        const href = blobURL(brief.repo, anchor.head_sha, anchor.path, anchor.start_line, anchor.end_line)
        return (
          <figure key={`${anchor.pr}:${anchor.path}:${anchor.start_line}`} className="space-y-1">
            <figcaption className="font-mono text-[11px] text-zinc-500">
              #{anchor.pr} · {href ? <a href={href} target="_blank" rel="noreferrer" className="text-sky-400 hover:underline">{where}</a> : where}
            </figcaption>
            {anchor.excerpt && <pre className="overflow-x-auto rounded bg-black/40 p-2 text-[11px] leading-snug text-zinc-300">{anchor.excerpt}</pre>}
          </figure>
        )
      })}
      {item.outcome_note && <p className="text-xs text-zinc-400">Your note: {item.outcome_note}</p>}
      <PriorOutcome item={item} />
      {questions.length > 0 && <ul aria-label="Questions" className="space-y-1 text-xs text-zinc-400">
        {questions.map((q) => <li key={q.key}>{q.author === "user" ? "You asked" : "The author"}: {q.body}</li>)}
      </ul>}
      {!closed && (
        <div className="space-y-2">
          <textarea aria-label={`Note on ${item.title}`} rows={2} value={note} onChange={(event) => setNote(event.target.value)}
            placeholder="A note; for Ask, your question; for Flag, what to change"
            className="w-full rounded border border-zinc-700 bg-zinc-950 p-2 text-xs outline-none focus:border-sky-600" />
          <div className="flex flex-wrap gap-2">
            <Button size="sm" variant="outline" disabled={busy} onClick={() => void onOutcome(item, "acknowledged", note).then(() => setNote(""))}><Check size={13} /> Acknowledge</Button>
            <Button size="sm" variant="outline" disabled={busy || !note.trim()} title={note.trim() ? undefined : "Write your question first"} onClick={() => void onOutcome(item, "asked", note).then(() => setNote(""))}><MessageSquare size={13} /> Ask</Button>
            <Button size="sm" variant="warning" disabled={busy} onClick={() => void onOutcome(item, "flagged", note).then(() => setNote(""))}><Flag size={13} /> Flag change</Button>
          </div>
        </div>
      )}
    </article>
  )
}

type GroupProps = Omit<ItemProps, "item" | "questions"> & {
  title: string
  items: ReviewBriefItem[]
  questions: (item: ReviewBriefItem) => BriefQuestion[]
}

// BriefGroup folds items that need nothing of you under a title with their
// count; nothing when there are none.
function BriefGroup({ title, items, questions, ...rest }: GroupProps) {
  if (items.length === 0) return null
  return (
    <details className="rounded-lg border border-zinc-800 p-2">
      <summary className="cursor-pointer text-xs text-zinc-400">{title} ({items.length})</summary>
      <div className="mt-2 space-y-2">
        {items.map((item) => <BriefItemCard key={item.id} item={item} questions={questions(item)} {...rest} />)}
      </div>
    </details>
  )
}

export type ReviewBriefPanelProps = {
  baseUrl: string
  brief: ReviewBrief
  // The tour's messages: questions asked about the brief's items through
  // the tour before the brief kept its own (brief.messages).
  messages?: ReviewMessage[]
  // Told of the brief after each change.
  onChanged?: (brief: ReviewBrief) => void
}

export function ReviewBriefPanel({ baseUrl, brief: given, messages = [], onChanged }: ReviewBriefPanelProps) {
  // The brief the server answered an action with, until the parent hands
  // down a fresh one: the parent's is the source of truth, so a brief that
  // finishes being written, or an outcome set elsewhere, shows at once.
  const [answered, setAnswered] = useState<ReviewBrief | null>(null)
  useEffect(() => setAnswered(null), [given])
  const brief = answered && answered.id === given.id ? answered : given
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  // Items resolved in an earlier revision whose subject has not moved come
  // over with their outcome (LEG-775): they need nothing new of you.
  const carried = brief.items.filter((item) => item.change !== "resolved" && !!item.carried_revision)
  const open = brief.items.filter((item) => item.change !== "resolved" && !item.carried_revision)
  const resolved = brief.items.filter((item) => item.change === "resolved")
  const nothingWord = carried.length > 0 ? "Nothing new needs you." : "Nothing needs you."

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

  const onOutcome = (item: ReviewBriefItem, outcome: Exclude<ReviewBriefOutcome, "">, note: string) => act(async () => {
    const next = await setBriefItemOutcome(baseUrl, brief.id, item.id, outcome, note)
    setAnswered(next)
    onChanged?.(next)
    if (outcome === "flagged") setNotice("Flagged: the author is sent it as a blocking finding, and the review loop reviews the fix.")
    if (outcome === "asked") setNotice("Asked: the question went to the agent that wrote the change; its answer shows here.")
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

  return (
    <section id="brief" aria-label="Review brief" className="space-y-3 p-3 md:p-5">
      <header className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h2 className="text-base font-semibold text-zinc-100">Review brief</h2>
          <p className="text-xs text-zinc-500">Revision {brief.revision} · written after the review loop approved · only what needs you</p>
          {Object.entries(brief.pull_requests ?? {}).map(([number, status]) => <p key={number} className="text-xs"><span className="font-mono text-zinc-400">#{number}</span> <PullState status={status} /></p>)}
        </div>
        {brief.state === "ready" && <div className="flex gap-2">
          <Button size="sm" variant="outline" disabled={busy} onClick={() => void exportMarkdown()}><FileDown size={13} /> Export</Button>
          <Button size="sm" variant="outline" disabled={busy} onClick={() => void post()}><Send size={13} /> Post to PR</Button>
        </div>}
      </header>
      {error && <InlineNotice variant="error" className="text-xs">{error}</InlineNotice>}
      {notice && <InlineNotice variant="success" className="text-xs">{notice}</InlineNotice>}
      {brief.state === "stale" && <InlineNotice variant="warning" className="text-xs">Pushed to since this brief was written. The review runs again, and a new brief follows.</InlineNotice>}
      {brief.state === "collecting" || brief.state === "briefing" ? (
        <p className="flex items-center gap-2 text-sm text-zinc-400"><Loader2 size={14} className="animate-spin" /> The briefer is writing the brief.</p>
      ) : brief.state === "failed" ? (
        <InlineNotice variant="error" className="text-xs">The brief could not be written: {brief.reason}</InlineNotice>
      ) : open.length === 0 ? (
        <p className="rounded-lg border border-emerald-900 bg-emerald-950/30 p-3 text-sm text-emerald-300">{nothingWord}</p>
      ) : (
        <div className="space-y-3">
          {open.map((item) => <BriefItemCard key={item.id} brief={brief} item={item} busy={busy} onOutcome={onOutcome}
            questions={questionsFor(item, brief, messages)} />)}
        </div>
      )}
      <BriefGroup title="Already resolved" items={carried} brief={brief} busy={busy} onOutcome={onOutcome} questions={(item) => questionsFor(item, brief, messages)} />
      <BriefGroup title="Resolved since the last brief" items={resolved} brief={brief} busy={busy} onOutcome={onOutcome} questions={() => []} />
    </section>
  )
}
