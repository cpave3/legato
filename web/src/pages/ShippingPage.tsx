import { useState } from "react"
import { Link } from "react-router-dom"
import { RefreshCw } from "lucide-react"
import { useShipping } from "../hooks/useShipping"
import { useServer } from "../hooks/useServer"
import { useLoopUsage } from "../hooks/useTokenUsage"
import { usageLink, usageWords, type UsageRow } from "../lib/tokenUsage"
import { useNow } from "../hooks/useNow"
import { workflowStepAction, type ReviewLoopAction } from "../lib/workflow"
import { useWorkItems } from "../hooks/useWorkItems"
import { actedItem } from "../lib/cardWork"
import type { CardWork } from "../lib/card-work-types"
import { clock, engineLate, itemLastKnown, knownAt, missionPath } from "../lib/mission"
import type { WorkItem, WorkView } from "../lib/workItems"
import { authorState, ciWords, draftProblemWords, inFilter, loopThread, phaseWords, refreshErrorWords, shippingLook, shippingPlace, shippingWords, sortShipping, stewardWords, updatedWords, type ShippingFilter, type ShippingLoop } from "../lib/shipping"
import { endConfirmation, reviewLoopActionLabels } from "../lib/reviewLoopActions"
import { ago } from "../lib/workflowView"
import { ActsProvider } from "../components/mission/act/ActsProvider"
import { ActSaid, DecisionAction } from "../components/mission/act/DecisionAction"
import { Stopped } from "../components/mission/Notices"
import { Chip } from "../components/mission/parts"
import { ChooseCard } from "../components/mission/UntiedLane"
import { useAnswered, type Retry } from "../components/mission/useAnswered"
import { Button } from "../components/ui/Button"
import { ReconcileNotes } from "../components/ReviewLoopFacts"
import { AsOf } from "../components/PullState"
import { LoadingState } from "../components/ui/LoadingState"
import { useConfirm } from "../components/ui/useConfirm"
import type { Tone } from "../components/mission/look"
import { cn } from "../lib/utils"

// The Shipping page (LEG-706, LEG-714): every review loop Legato looks
// after, whichever caller opened it, each led by the state of its work item as
// the state engine has it, with that item's decision (LEG-747), and then the
// loop's own: its phase, its pull requests' CI and mergeability, the steward,
// the author and the reviewer, and the actions its waiting step takes. The
// page works out no state. Refresh reads GitHub again for the listed pull
// requests. See docs/ai/web-ui.md § Shipping.

const filters: { value: ShippingFilter; label: string }[] = [
  { value: "ready", label: "Ready to merge" },
  { value: "needs", label: "Needs you" },
  { value: "active", label: "Active" },
  { value: "ended", label: "Recently ended" },
]

// The edge of a row, in its lane's tone.
const edges: Record<Tone, string> = { needs: "border-l-lw-needs", error: "border-l-lw-error", live: "border-l-lw-live", done: "border-l-lw-done", plain: "border-l-lw-line-strong" }

// The actions a row offers: those of the run page but Message the author,
// which needs the run page's message box.
const rowActions: ReviewLoopAction[] = ["another_pass", "stop_watching", "watch_again", "end"]

export function ShippingPage() {
  const shipping = useShipping()
  const now = useNow(5_000)
  const [filter, setFilter] = useState<ShippingFilter>("active")
  const loops = sortShipping(shipping.data?.loops ?? [])
  const shown = loops.filter(loop => inFilter(loop, filter))
  const anyOpen = loops.some(loop => inFilter(loop, "active"))
  const work = useWork(now)
  const usage = useLoopUsage(shown.map(loop => loop.loop_id))
  const updated = updatedWords(shipping.updatedAt, now)
  return <main className="flex min-h-0 flex-1 flex-col overflow-y-auto px-4 py-4 font-lw text-lw-text sm:px-6 md:py-6">
    <div className="mx-auto w-full min-w-0 max-w-5xl">
      <header className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <h1 className="text-xl font-semibold">Shipping</h1>
        <div className="flex items-center gap-3">
          <span aria-live="polite" className="text-xs text-lw-text-2" title={shipping.githubReadAt ? `GitHub read ${new Date(shipping.githubReadAt).toLocaleTimeString()}` : undefined}>
            {shipping.refreshing ? "Reading GitHub…" : updated}
          </span>
          <Button variant="outline" size="sm" disabled={shipping.refreshing} aria-busy={shipping.refreshing} onClick={() => { void shipping.refresh() }}>
            <RefreshCw size={14} aria-hidden="true" className={cn(shipping.refreshing && "animate-spin")} />
            {shipping.refreshing ? "Refreshing" : "Refresh"}
          </Button>
        </div>
      </header>
      {shipping.refreshErrors.length > 0 && <div role="alert" className="mt-3 rounded-md border border-lw-needs bg-lw-needs-soft px-3 py-2 text-sm text-lw-text">
        {shipping.refreshErrors.map((error, i) => <p key={i}>{refreshErrorWords(error, now)}</p>)}
      </div>}
      {shipping.loading && <LoadingState label="Loading review loops…" size="inline" className="mt-6" />}
      {shipping.error && <p role="alert" className="mt-4 text-sm text-lw-error">{shipping.error}</p>}
      {loops.length > 0 && <div role="group" aria-label="Show" className="mt-4 flex flex-wrap gap-2">
        {filters.map(item => {
          const count = loops.filter(loop => inFilter(loop, item.value)).length
          return <button key={item.value} type="button" aria-pressed={filter === item.value} onClick={() => setFilter(item.value)}
            className={cn("inline-flex min-h-9 items-center gap-1.5 rounded-full border px-3 text-[13px]", filter === item.value ? "border-lw-accent bg-lw-selected text-lw-text" : "border-lw-line-strong bg-lw-surface text-lw-text-2 hover:text-lw-text")}>
            {item.label} <span className={cn("font-lw-mono text-xs", count > 0 && (item.value === "needs" || item.value === "ready") && "text-lw-needs")}>{count}</span>
          </button>
        })}
      </div>}
      {!shipping.loading && !shipping.error && !anyOpen && (filter === "active" || filter === "ready") && <p className="mt-6 text-sm text-lw-text-2">No review loops are open.</p>}
      <Late work={work} loops={loops} />
      <ActsProvider items={acted(loops, work.view)} off={work.off}>
        {shown.length > 0 && <ul aria-label="Review loops" className="mt-4 flex flex-col gap-3">
          {shown.map(loop => <ShippingRow key={loop.loop_id} loop={loop} usage={usage[loop.loop_id]} now={now} reload={shipping.reload} work={work} />)}
        </ul>}
      </ActsProvider>
      {loops.length > 0 && shown.length === 0 && (filter === "needs" || filter === "ended" || (filter === "ready" && anyOpen)) && <p className="mt-6 text-sm text-lw-text-2">{emptyWords[filter]}</p>}
    </div>
  </main>
}

interface Work {
  view?: WorkView
  // Nothing acts: no states are worked out, or none were read yet.
  off: boolean
  late: { title: string; detail: string } | null
  retry: Retry
}

// useWork is whether the states shown are current, as Mission Control has it.
function useWork(now: number): Work {
  const query = useWorkItems()
  const { retry, unanswered } = useAnswered(query, now)
  const view = query.data
  if (!view) return { view, off: true, retry, late: query.isError ? { title: "Legato did not say where work stands.", detail: query.error.message } : null }
  const late = unanswered || engineLate(view.sources)
  const from = clock(view.as_of, now)
  return { view, off: late, retry, late: late ? {
    title: unanswered ? "Legato is not answering." : `Legato stopped working out states at ${from}.`,
    detail: `The states below are from ${from}. Their buttons are off until it answers.`,
  } : null }
}

function Late({ work, loops }: { work: Work; loops: ShippingLoop[] }) {
  return work.late && loops.length > 0 ? <div className="mt-3"><Stopped {...work.late} {...work.retry} /></div> : null
}

// acted are the items of the rows, as the rows have them; a dialog finds its
// decision there.
function acted(loops: ShippingLoop[], view?: WorkView): WorkItem[] {
  const rows = loops.flatMap(loop => loop.work ? [actedItem(loop.work)] : [])
  return rows.map(row => ({ ...view?.items.find(item => item.task_id === row.task_id), ...row, also: rows.filter(each => each.task_id === row.task_id).flatMap(each => each.also ?? []) }))
}

const emptyWords: Record<ShippingFilter, string> = {
  ready: "Nothing is ready to merge.",
  needs: "Nothing needs you.",
  active: "No review loops are open.",
  ended: "No review loop ended in the last 7 days.",
}

function taskLink(loop: ShippingLoop): string {
  return `/board?highlight_task=${encodeURIComponent(loop.task?.id ?? "")}`
}

function LoopUsage({ usage }: { usage?: UsageRow }) {
  if (!usage) return null
  return <p><Link to={usageLink({ loop: usage.key }, "execution")} className="text-lw-link underline-offset-2 hover:underline">{usageWords(usage)}</Link></p>
}

// StewardLine is the steward, which the phase says already while it watches or
// is held, and what it last did.
function StewardLine({ loop, words }: { loop: ShippingLoop; words: string }) {
  const said = loop.phase === "watching" || loop.phase === "held"
  const text = [said ? "" : loop.steward?.held ? "Steward held" : "Steward watching", words].filter(Boolean).join(" · ")
  return text ? <p className="text-xs text-lw-text-2">{text}</p> : null
}

// StateChip leads a row.
function StateChip({ loop }: { loop: ShippingLoop }) {
  const look = shippingLook(loop)
  return <p className="m-0 flex max-w-full flex-wrap items-center gap-1.5">
    <Chip tone={look.tone}><span aria-hidden="true" className="mr-1.5">{look.glyph}</span>{shippingWords(loop)}</Chip>
    {loop.work && itemLastKnown(loop.work) && <Chip>Last known</Chip>}
  </p>
}

// Why is the item's reason, as of when it is known, and how a press went.
function Why({ work, view, now }: { work: CardWork; view?: WorkView; now: number }) {
  const item = actedItem(work)
  const at = itemLastKnown(work) ? `At ${clock(knownAt(item, view?.sources ?? []), now)}: ` : ""
  const why = work.decision?.reason || work.reason
  return <>
    {why && !work.decision?.waiting && <p className="m-0 mt-1 break-words text-[13px] text-lw-text">{at}{why}</p>}
    {item.decision && <ActSaid item={item} decision={item.decision} />}
  </>
}

// Decisions are the buttons of the item's decision, and of the loop's own
// others.
function Decisions({ work }: { work: CardWork }) {
  const item = actedItem(work)
  if (!item.decision) return null
  return <div className="mt-2 flex flex-col gap-2">
    <DecisionAction item={item} decision={item.decision} place="row" />
    {item.also?.map(decision => <div key={decision.id} className="flex flex-col gap-1">
      <p className="m-0 break-words">Also: {decision.reason}</p>
      <ActSaid item={item} decision={decision} />
      <DecisionAction item={item} decision={decision} place="also" />
    </div>)}
  </div>
}

// Untied says a loop is tied to no work, which nothing is known of, and has
// its card chosen.
function Untied({ loop, off, reload }: { loop: ShippingLoop; off: boolean; reload: () => Promise<void> }) {
  const [choosing, setChoosing] = useState(false)
  const thread = loopThread(loop)
  return <>
    <p className="m-0 mt-1 text-[13px] text-lw-text-2">Legato says whether it needs you once it has a card.</p>
    <Button variant="outline" size="sm" className="mt-2 max-md:min-h-11" disabled={off} aria-label={`Choose a card for ${thread.title}`} onClick={() => setChoosing(true)}>Choose a card</Button>
    {choosing && <ChooseCard thread={thread} off={off} onClose={() => { setChoosing(false); void reload() }} />}
  </>
}

// Threads are the loop's own: its phase, its pull requests and its steward; or
// how it ended.
function Threads({ loop, active, now }: { loop: ShippingLoop; active: boolean; now: number }) {
  return <div className="mt-2 min-w-0 space-y-0.5 md:mt-0">
    {active && (loop.work || loop.untied) && <p className="text-xs font-medium text-lw-text">{phaseWords(loop)}{loop.head_moved && " · new commits since approval"}</p>}
    {loop.phase === "stuck" && loop.reason && <p className="text-xs text-lw-text-2">{loop.reason}</p>}
    {active ? <Standing loop={loop} now={now} /> : <Ended loop={loop} now={now} />}
  </div>
}

function Standing({ loop, now }: { loop: ShippingLoop; now: number }) {
  const ci = ciWords(loop)
  const draftProblem = draftProblemWords(loop)
  return <>
    <div className="text-xs text-lw-text-2"><ReconcileNotes away={loop.author_away} fixes={loop.fixes?.slice(0, 1)} now={now} /></div>
    {ci && <p className="text-xs text-lw-text-2">{ci}</p>}
    <p className="text-xs text-lw-faint">{loop.read_at ? <AsOf readAt={loop.read_at} /> : "Not all read from GitHub yet"}</p>
    {draftProblem && <p className="text-xs text-lw-text">{draftProblem}</p>}
    {loop.steward && <StewardLine loop={loop} words={stewardWords(loop, now)} />}
  </>
}

function Ended({ loop, now }: { loop: ShippingLoop; now: number }) {
  if (loop.settling) return <p className="text-xs text-lw-text-2">{loop.outcome === "merged" ? "Merged" : "Closed"} on GitHub · Legato is catching up</p>
  const when = loop.closed_at ? ago(loop.closed_at, now) : ""
  return when ? <p className="text-xs text-lw-text-2">{when === "now" ? "just now" : `${when} ago`}</p> : null
}

function ShippingRow({ loop, usage, now, reload, work }: { loop: ShippingLoop; usage?: UsageRow; now: number; reload: () => Promise<void>; work: Work }) {
  const { baseUrl } = useServer()
  const { confirm, dialog } = useConfirm()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  const place = shippingPlace(loop)
  const active = place !== "ended"
  const actions = loop.run_id && loop.step ? (loop.actions ?? []).filter(action => rowActions.includes(action)) : []
  const title = loop.task?.title || loop.task?.id || loop.repo

  async function act(action: ReviewLoopAction) {
    if (!loop.run_id || !loop.step) return
    if (action === "end" && !(await confirm(endConfirmation(Boolean(loop.steward))))) return
    setError("")
    setBusy(true)
    try {
      await workflowStepAction(baseUrl, loop.run_id, loop.step, action)
      await reload()
    } catch (c) {
      setError(c instanceof Error ? c.message : String(c))
    } finally {
      setBusy(false)
    }
  }

  return <li data-place={place} className={cn("@container min-w-0 rounded-lg border border-l-4 border-lw-line bg-lw-surface p-3 text-sm md:grid md:grid-cols-[minmax(0,2fr)_minmax(0,2fr)_minmax(0,1.5fr)] md:gap-4", active && edges[shippingLook(loop).tone])}>
    <div className="min-w-0">
      <StateChip loop={loop} />
      <div className="mt-1.5">
        {loop.task ? <Link to={taskLink(loop)} className={cn("break-words font-medium underline-offset-2 hover:underline", active ? "text-lw-text" : "text-lw-text-2")}>{title}</Link> : <span className="break-words font-medium">{title}</span>}
        {loop.work && <Link to={missionPath(loop.work.task_id)} aria-label={`${loop.work.key} on Mission Control`} className="ml-2 font-lw-mono text-xs text-lw-link underline-offset-2 hover:underline">{loop.work.key}</Link>}
      </div>
      <p className="mt-0.5 flex flex-wrap items-baseline gap-x-1.5 text-xs text-lw-text-2">
        <span className="break-all font-lw-mono">{loop.repo}</span>
        {loop.layers.map(layer => <a key={layer.number} href={layer.url} target="_blank" rel="noreferrer" title={layer.title}
          className={cn("font-lw-mono text-lw-link underline", layer.draft && "opacity-80")}>#{layer.number}</a>)}
      </p>
      <p className="mt-0.5 text-xs text-lw-faint">{loop.caller}</p>
      {loop.work && <Why work={loop.work} view={work.view} now={now} />}
      {place === "untied" && <Untied loop={loop} off={work.off} reload={reload} />}
    </div>
    <Threads loop={loop} active={active} now={now} />
    <div className="mt-2 min-w-0 text-xs text-lw-text-2 md:mt-0">
      {loop.author && <p>Author: {loop.author.task} · {authorState(loop.author.state)}</p>}
      {loop.reviewer && <p className="break-words">Reviewer: {loop.reviewer}</p>}
      <LoopUsage usage={usage} />
      {loop.work && <Decisions work={loop.work} />}
      <div className="mt-2 flex flex-wrap items-center gap-2">
        {loop.link && <Button asChild variant="outline" size="sm"><Link to={loop.link}>{loop.kind === "handoff" && !loop.run_id ? "Open card" : "Open run"}</Link></Button>}
        {active && actions.map(action => <Button key={action} size="sm" variant={action === "end" ? "ghost" : "outline"} disabled={busy} onClick={() => { void act(action) }}>
          {reviewLoopActionLabels[action]}
        </Button>)}
      </div>
      {error && <p role="alert" className="mt-1 text-lw-error">{error}</p>}
    </div>
    {dialog}
  </li>
}
