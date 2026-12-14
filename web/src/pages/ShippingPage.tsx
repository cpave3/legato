import { useId, useState, type ReactNode } from "react"
import { Link } from "react-router-dom"
import { CheckCircle2, RefreshCw } from "lucide-react"
import { useShipping } from "../hooks/useShipping"
import { useServer } from "../hooks/useServer"
import { useNow } from "../hooks/useNow"
import { workflowStepAction, type ReviewLoopAction } from "../lib/workflow"
import { useWorkNow, type WorkNow } from "../hooks/useWorkNow"
import { actedItem } from "../lib/cardWork"
import type { CardWork } from "../lib/card-work-types"
import { age, clock, itemLastKnown, knownAt, missionPath, stateText } from "../lib/mission"
import type { WorkItem, WorkView } from "../lib/workItems"
import { draftProblemWords, isActive, loopThread, openLayers, refreshErrorWords, replacedWords, updatedWords, type ShippingLoop } from "../lib/shipping"
import { afterBrief, briefLeads, passLabel, shippingSections, shippingStatus, type ShippingSection, type ShippingStatus, type ShippingTone } from "../lib/shippingStatus"
import { briefKindLabel } from "../lib/briefOutcomes"
import { layerStatus } from "../lib/pullStatus"
import { endConfirmation, reviewLoopActionLabels } from "../lib/reviewLoopActions"
import { ago } from "../lib/workflowView"
import { ActsProvider } from "../components/mission/act/ActsProvider"
import { ActSaid, DecisionAction } from "../components/mission/act/DecisionAction"
import { Stopped } from "../components/mission/Notices"
import { KeepPlace, LastKnown, More } from "../components/mission/parts"
import { PageColumn } from "../components/shell/PageFrame"
import { PageHeader } from "../components/shell/PageHeader"
import { useFold } from "../components/mission/look"
import { ChooseCard } from "../components/mission/UntiedLane"
import { HistoryList, HistoryToggle, PassTrack, ReadyPath, Stack, StatusChip, WhyLine } from "../components/shipping/ShippingParts"
import { Button } from "../components/ui/Button"
import { ReconcileNotes } from "../components/ReviewLoopFacts"
import { AsOf } from "../components/PullState"
import { LoadingState } from "../components/ui/LoadingState"
import { useConfirm } from "../components/ui/useConfirm"
import { cn } from "../lib/utils"

// The Shipping page (LEG-706, LEG-714, LEG-788): every review loop Legato
// looks after, in the order the operator reads it: what waits for them
// (briefs first), what is ready to merge, what is in progress, and what
// merged in the last 7 days. Each row says why it is not ready and who acts
// next, with its passes, the steps left and a history that explains a new
// approval or a step back to draft. Whether a loop needs the operator, or is
// ready, is its work item's state (LEG-747), as the state engine has it. See
// docs/ai/web-ui.md § Shipping.

// The actions a row offers: those of the run page but Message the author,
// which needs the run page's message box.
const rowActions: ReviewLoopAction[] = ["another_pass", "stop_watching", "watch_again", "end"]

const sectionTitles: Record<ShippingSection, string> = { you: "Waiting for you", ready: "Ready to merge", progress: "In progress", ended: "Ended in the last 7 days" }
const sectionInks: Record<ShippingSection, string> = { you: "text-lw-needs", ready: "text-lw-live", progress: "text-lw-text", ended: "text-lw-done" }

// A card stands alone when the row asks something of the operator: a wash
// of its tone, from the top left. Everything else sits in a grouped panel.
const card = "rounded-xl border bg-lw-surface p-4 shadow-[var(--shadow-lw-panel)]"
const washes: Partial<Record<ShippingTone, string>> = {
  needs: "border-lw-needs/45 bg-[radial-gradient(110%_160%_at_0%_0%,var(--color-lw-needs-soft),var(--color-lw-surface)_50%)]",
  ready: "border-lw-live/40 bg-[radial-gradient(110%_160%_at_0%_0%,var(--color-lw-live-soft),var(--color-lw-surface)_50%)]",
}
const grouped = "m-0 list-none overflow-hidden rounded-xl border border-lw-line bg-lw-surface p-0 shadow-[var(--shadow-lw-panel)]"
const groupedRow = "border-t border-lw-line px-4 py-3.5 first:border-t-0"
const failWash = "bg-[radial-gradient(90%_120%_at_0%_0%,var(--color-lw-error-soft),transparent_55%)]"
const rowGrid = "grid min-w-0 gap-x-5 gap-y-1 text-sm md:grid-cols-[minmax(0,1.6fr)_minmax(0,1.25fr)_auto]"

export function ShippingPage() {
  const shipping = useShipping()
  const now = useNow(5_000)
  const loops = shipping.data?.loops ?? []
  const sections = shippingSections(loops)
  const anyOpen = loops.some(isActive)
  const work = useWorkNow(now, "The states below are", loops.some(loop => loop.work || loop.untied))
  const updated = updatedWords(shipping.updatedAt, now)
  const row = (loop: ShippingLoop, look: "card" | "grouped") => <LoopRow key={loop.loop_id} loop={loop} look={look} now={now} reload={shipping.reload} work={work} />
  return <div className="flex h-full min-h-0 min-w-0 flex-1 flex-col overflow-hidden bg-lw-ground font-lw text-lw-text">
    <PageHeader width="list" title="Shipping" actions={<>
      <span aria-live="polite" className="text-xs text-lw-text-2" title={shipping.githubReadAt ? `GitHub read ${new Date(shipping.githubReadAt).toLocaleTimeString()}` : undefined}>
        {shipping.refreshing ? "Reading GitHub…" : updated}
      </span>
      <Button variant="outline" size="sm" disabled={shipping.refreshing} aria-busy={shipping.refreshing} onClick={() => { void shipping.refresh() }}>
        <RefreshCw size={14} aria-hidden="true" className={cn(shipping.refreshing && "animate-spin motion-reduce:animate-none")} />
        {shipping.refreshing ? "Refreshing" : "Refresh"}
      </Button>
    </>} />
    <KeepPlace className="min-h-0 flex-1 overflow-y-auto"><PageColumn width="list" className="py-4 md:py-6">
      {shipping.refreshErrors.length > 0 && <div role="alert" className="mb-3 rounded-md border border-lw-needs bg-lw-needs-soft px-3 py-2 text-sm text-lw-text">
        {shipping.refreshErrors.map((error, i) => <p key={i} className="m-0">{refreshErrorWords(error, now)}</p>)}
      </div>}
      {shipping.loading && <LoadingState label="Loading review loops…" size="inline" className="mt-6" />}
      {shipping.error && <p role="alert" className="mt-4 text-sm text-lw-error">{shipping.error}</p>}
      {loops.length > 0 && <Strip sections={sections} />}
      {!shipping.loading && !shipping.error && !anyOpen && <Quiet />}
      <Late work={work} loops={loops} />
      <ActsProvider items={acted(loops, work.view)} off={work.off}>
        {anyOpen && <Section id="you" count={sections.you.length}>
          {sections.you.length > 0
            ? <ul aria-label="Waiting for you" className="m-0 flex list-none flex-col gap-2.5 p-0">{sections.you.map(loop => briefLeads(loop) ? <BriefCard key={loop.loop_id} loop={loop} now={now} work={work} /> : row(loop, "card"))}</ul>
            : <p className="m-0 text-sm text-lw-text-2">Nothing waits for you.</p>}
        </Section>}
        {sections.ready.length > 0 && <Section id="ready" count={sections.ready.length}>
          <ul aria-label="Ready to merge" className="m-0 flex list-none flex-col gap-2.5 p-0">{sections.ready.map(loop => row(loop, "card"))}</ul>
        </Section>}
        {sections.progress.length > 0 && <Section id="progress" count={sections.progress.length} aside="Nothing for you yet: each row says who acts next">
          <ul aria-label="In progress" className={grouped}>{sections.progress.map(loop => row(loop, "grouped"))}</ul>
        </Section>}
      </ActsProvider>
      {sections.ended.length > 0 && <Section id="ended" count={sections.ended.length} title={sections.ended.every(loop => loop.outcome === "merged") ? "Merged in the last 7 days" : undefined}><Ended loops={sections.ended} now={now} /></Section>}
  </PageColumn></KeepPlace>
  </div>
}

// Strip is a count per section, each a jump to it.
function Strip({ sections }: { sections: Record<ShippingSection, ShippingLoop[]> }) {
  const words: Record<ShippingSection, (n: number) => string> = {
    you: n => n === 1 ? "waits for you" : "wait for you", ready: () => "ready to merge", progress: () => "in progress", ended: () => "ended this week",
  }
  return <nav aria-label="Sections" className="flex flex-wrap gap-2">
    {(["you", "ready", "progress", "ended"] as ShippingSection[]).map(key => {
      const count = sections[key].length
      const loud = count > 0 && key === "you"
      return <a key={key} href={`#shipping-${key}`} aria-label={`${count} ${words[key](count)}`} className={cn("inline-flex min-h-9 items-baseline gap-1.5 rounded-full border px-3 py-2 text-[13px] leading-[18px] no-underline",
        loud ? "border-lw-needs bg-lw-needs-soft text-lw-text" : "border-lw-line-strong bg-lw-surface text-lw-text-2 hover:text-lw-text")}>
        <span className={cn("font-lw-mono text-xs font-medium", count === 0 ? "text-lw-text-2" : loud ? "text-lw-needs" : key === "ready" ? "text-lw-live" : "text-lw-text")}>{count}</span>
        {words[key](count)}
      </a>
    })}
  </nav>
}

function Section({ id, count, title = sectionTitles[id], aside, children }: { id: ShippingSection; count: number; title?: string; aside?: string; children: ReactNode }) {
  return <section id={`shipping-${id}`} aria-labelledby={`shipping-${id}-title`} className="mt-7 scroll-mt-4">
    <div className="mb-3 flex flex-wrap items-baseline gap-x-2 gap-y-1 after:h-px after:min-w-10 after:flex-1 after:self-center after:bg-lw-line">
      <h2 id={`shipping-${id}-title`} className={cn("m-0 text-sm font-semibold", sectionInks[id])}>{title}</h2>
      <span className="font-lw-mono text-xs text-lw-text-2">{count}</span>
      {aside && <span className="text-xs text-lw-text-2">{aside}</span>}
    </div>
    {children}
  </section>
}

function Quiet() {
  return <div className="mt-4 flex items-center gap-3.5 rounded-xl border border-lw-line bg-lw-surface px-5 py-6 shadow-[var(--shadow-lw-panel)]">
    <CheckCircle2 size={22} aria-hidden="true" className="shrink-0 text-lw-live" />
    <div>
      <p className="m-0 text-base font-semibold">Nothing is shipping</p>
      <p className="m-0 text-sm text-lw-text-2">No review loops are open.</p>
    </div>
  </div>
}

function Late({ work, loops }: { work: WorkNow; loops: ShippingLoop[] }) {
  return work.late && loops.length > 0 ? <div className="mt-3"><Stopped {...work.late} {...work.retry} /></div> : null
}

// acted are the items of the rows, as the rows have them; a dialog finds its
// decision there.
function acted(loops: ShippingLoop[], view?: WorkView): WorkItem[] {
  const rows = loops.flatMap(loop => loop.work ? [actedItem(loop.work)] : [])
  return rows.map(row => ({ ...view?.items.find(item => item.task_id === row.task_id), ...row, also: rows.filter(each => each.task_id === row.task_id).flatMap(each => each.also ?? []) }))
}

function taskLink(loop: ShippingLoop): string {
  return `/board?highlight_task=${encodeURIComponent(loop.task?.id ?? "")}`
}

// presetChanged says a pass of the loop ran under another digest than its
// baseline pass's: a Legato upgrade raised a module's version (LEG-1076).
function presetChanged(loop: ShippingLoop): boolean {
  return (loop.passes ?? []).some(pass => pass.preset_changed)
}

// Title is the task, its work item on Mission Control with the item's
// state there, the pull requests, and the review preset.
function Title({ loop, muted }: { loop: ShippingLoop; muted?: boolean }) {
  const title = loop.task?.title || loop.task?.id || loop.repo
  return <>
    <div className="mt-1.5 flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5">
      {loop.work && <Link to={missionPath(loop.work.task_id)} aria-label={`${loop.work.key} on Mission Control`} className="shrink-0 font-lw-mono text-xs font-medium text-lw-text-2 no-underline hover:underline">{loop.work.key}</Link>}
      {loop.task ? <Link data-keep={`title:${loop.loop_id}`} to={taskLink(loop)} className={cn("min-w-0 break-words font-medium no-underline hover:underline", muted ? "text-lw-text-2" : "text-lw-text")}>{title}</Link>
        : <span className="min-w-0 break-words font-medium">{title}</span>}
    </div>
    <p className="m-0 mt-0.5 flex flex-wrap items-baseline gap-x-1.5 text-xs text-lw-text-2">
      <span className="break-all font-lw-mono">{loop.repo}</span>
      {loop.layers.map(layer => <a key={layer.number} href={layer.url} target="_blank" rel="noreferrer" title={layer.title} className="font-lw-mono text-lw-link underline">#{layer.number}</a>)}
      {loop.work && <span>· {stateText(loop.work)}</span>}
      {loop.preset && <span>· Preset <span className="text-lw-text">{loop.preset}</span>{presetChanged(loop) && <span className="text-lw-needs"> (changed since an earlier pass)</span>}</span>}
    </p>
  </>
}

// ItemReason is the work item's own reason, as Mission Control says it,
// where the row's line says something else; as of when it is known.
function ItemReason({ work, status, view, now }: { work: CardWork; status: ShippingStatus; view?: WorkView; now: number }) {
  const item = actedItem(work)
  const why = work.decision?.reason || work.reason
  const at = itemLastKnown(work) ? `At ${clock(knownAt(item, view?.sources ?? []), now)}: ` : ""
  return <>
    {why && !work.decision?.waiting && (at || why !== status.why) && <p className="m-0 mt-1 break-words text-xs text-lw-text-2">{at}{why}</p>}
    {item.decision && <ActSaid item={item} decision={item.decision} />}
  </>
}

// Decisions are the buttons of the item's decision, and of the loop's own
// others.
function Decisions({ work, keep }: { work: CardWork; keep: string }) {
  const item = actedItem(work)
  if (!item.decision) return null
  return <div className="flex w-full flex-col gap-2">
    <DecisionAction item={item} decision={item.decision} place="row" keep={keep} />
    {item.also?.map(decision => <div key={decision.id} className="flex flex-col gap-1 text-xs text-lw-text-2">
      <p className="m-0 break-words">Also: {decision.reason}</p>
      <ActSaid item={item} decision={decision} />
      <DecisionAction item={item} decision={decision} place="also" keep={`${keep}/${decision.id}`} />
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

// Notes are what Legato put right about the loop, and what stands in the
// way of its drafts.
function Notes({ loop, now }: { loop: ShippingLoop; now: number }) {
  const draftProblem = draftProblemWords(loop)
  const notes = [...new Set(openLayers(loop).flatMap(layer => layerStatus(layer).notes ?? []))]
  return <>
    <div className="mt-1 text-xs text-lw-text-2"><ReconcileNotes away={loop.author_away} fixes={loop.fixes?.slice(0, 1)} now={now} /></div>
    {notes.length > 0 && <p className="m-0 mt-1 text-xs text-lw-text-2">{notes.join(" · ")}</p>}
    {draftProblem && <p className="m-0 mt-1 text-xs text-lw-text">{draftProblem}</p>}
    <Replaced loop={loop} now={now} />
  </>
}

// Replaced are the ended loops of the card this newer loop replaced, each
// with a link to its run (LEG-787).
function Replaced({ loop, now }: { loop: ShippingLoop; now: number }) {
  if (!loop.replaced?.length) return null
  return <>{loop.replaced.map(earlier => <p key={earlier.loop_id} className="m-0 mt-1 w-full text-xs text-lw-text-2">
    {earlier.link ? <Link to={earlier.link} className="text-lw-link underline-offset-2 hover:underline">{replacedWords(earlier, now)}</Link> : replacedWords(earlier, now)}
  </p>)}</>
}

// When is how long it has waited for the operator, or when GitHub was read.
function When({ loop, now }: { loop: ShippingLoop; now: number }) {
  const since = loop.needs_you ? age(loop.work?.decision?.since, now) : ""
  if (since) return <span className="text-xs text-lw-text-2">Waiting {since}</span>
  return <span className="text-xs text-lw-text-2">{loop.read_at ? <AsOf readAt={loop.read_at} /> : "Not all read from GitHub yet"}</span>
}

// useLoopActions takes a loop's actions through its waiting step, End only
// once confirmed.
function useLoopActions(loop: ShippingLoop, reload: () => Promise<void>) {
  const { baseUrl } = useServer()
  const { confirm, dialog } = useConfirm()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  const actions = loop.run_id && loop.step ? (loop.actions ?? []).filter(action => rowActions.includes(action)) : []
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
  const buttons = <div className="flex flex-wrap items-center gap-2 md:justify-end">
    {loop.link && <Button asChild variant="outline" size="sm"><Link to={loop.link}>{loop.kind === "handoff" && !loop.run_id ? "Open card" : "Open run"}</Link></Button>}
    {actions.map(action => <Button key={action} size="sm" variant={action === "end" ? "ghost" : "outline"} disabled={busy} onClick={() => { void act(action) }}>{reviewLoopActionLabels[action]}</Button>)}
  </div>
  return { buttons, dialog, error }
}

function LoopRow({ loop, look, now, reload, work }: { loop: ShippingLoop; look: "card" | "grouped"; now: number; reload: () => Promise<void>; work: WorkNow }) {
  const status = shippingStatus(loop)
  const { buttons, dialog, error } = useLoopActions(loop, reload)
  const [historyOpen, setHistoryOpen] = useState(false)
  const historyId = useId()
  const place = loop.ready ? "ready" : loop.untied ? "untied" : loop.work?.lane ?? ""
  return <li data-place={place} className={cn(rowGrid, look === "card" ? cn(card, washes[status.tone] ?? "border-lw-line") : cn(groupedRow, status.tone === "fail" && failWash))}>
    <div className="min-w-0">
      <p className="m-0 flex max-w-full flex-wrap items-center gap-1.5">
        <StatusChip status={status} />
        {loop.work && itemLastKnown(loop.work) && <LastKnown />}
      </p>
      <Title loop={loop} />
      <WhyLine status={status} />
      {loop.untied && <Untied loop={loop} off={work.off} reload={reload} />}
      {loop.work && <ItemReason work={loop.work} status={status} view={work.view} now={now} />}
      <Notes loop={loop} now={now} />
    </div>
    <div className="mt-2 min-w-0 md:mt-0">
      <PassTrack loop={loop} />
      <ReadyPath loop={loop} />
      <HistoryToggle loop={loop} open={historyOpen} controls={historyId} onToggle={() => setHistoryOpen(was => !was)} />
    </div>
    <div className="mt-2 flex min-w-0 flex-col gap-2 md:mt-0 md:w-48 md:items-end">
      {loop.work && <Decisions work={loop.work} keep={loop.loop_id} />}
      {buttons}
      <When loop={loop} now={now} />
      {error && <p role="alert" className="m-0 text-xs text-lw-error">{error}</p>}
    </div>
    <Stack loop={loop} />
    {historyOpen && <HistoryList loop={loop} id={historyId} />}
    {dialog}
  </li>
}

// BriefCard is a loop that waits for the operator to work through its brief:
// the loudest row on the page, with how many things, the first of them, and
// what is left after it.
function BriefCard({ loop, now, work }: { loop: ShippingLoop; now: number; work: WorkNow }) {
  const brief = loop.brief!
  const status = shippingStatus(loop)
  const things = brief.pending === 1 ? "thing" : "things"
  const more = brief.pending - brief.items.length
  const after = afterBrief(loop)
  const decision = loop.work?.decision
  return <li data-place="needs_you" aria-label={`Brief for ${loop.task?.title || loop.repo}: ${brief.pending} ${things}`}
    className={cn(card, washes.needs, "grid min-w-0 gap-x-5 gap-y-2 text-sm md:grid-cols-[5.5rem_minmax(0,1fr)_auto] md:pl-0")}>
    <div className="flex items-baseline gap-1.5 md:flex-col md:items-center md:gap-0.5 md:pt-0.5 md:text-center">
      <span className="font-lw-mono text-[26px] font-medium leading-[30px] text-lw-needs md:text-[34px] md:leading-[38px]">{brief.pending}</span>
      <span className="text-[11px] leading-[14px] text-lw-text-2">{things} in the brief</span>
    </div>
    <div className="min-w-0">
      <StatusChip status={status} />
      <Title loop={loop} />
      <ul aria-label="In the brief" className="m-0 mt-2.5 list-none border-t border-lw-line p-0">
        {brief.items.map((item, i) => <li key={i} className="grid gap-x-3 gap-y-0.5 border-b border-lw-line py-1.5 text-[13px] leading-[18px] md:grid-cols-[9rem_minmax(0,1fr)]">
          <span className={cn("text-xs", item.severity === "high" ? "font-medium text-lw-needs" : "text-lw-text-2")}>{briefKindLabel(item.kind)}</span>
          <span className="min-w-0 break-words text-lw-text">{item.title}</span>
        </li>)}
      </ul>
      {more > 0 && <p className="m-0 mt-1.5 text-[13px] text-lw-text-2">{more} more in the brief</p>}
      <p className="m-0 mt-2 text-[13px] leading-[18px] text-lw-text-2">{passLabel(loop)}.{after && ` After the brief: ${after}.`}</p>
      {loop.work && <ItemReason work={loop.work} status={status} view={work.view} now={now} />}
    </div>
    <div className="flex min-w-0 flex-col gap-2 md:w-48 md:items-end md:pr-0">
      {decision?.kind === "brief" && loop.work ? <Decisions work={loop.work} keep={loop.loop_id} />
        : <Button asChild size="sm" className="min-h-11 w-full md:min-h-9"><Link to={brief.link}>Work through brief</Link></Button>}
      {loop.link && <Button asChild variant="outline" size="sm" className="w-full md:w-auto"><Link to={loop.link}>Open run</Link></Button>}
      <When loop={loop} now={now} />
    </div>
  </li>
}

// Ended is what merged or closed in the last 7 days, the newest first.
function Ended({ loops, now }: { loops: ShippingLoop[]; now: number }) {
  const fold = useFold(loops)
  return <div className={grouped}>
    <ul id={fold.id} aria-label="Recently ended" className="m-0 list-none p-0">
      {fold.shown.map(loop => <EndedRow key={loop.loop_id} loop={loop} now={now} />)}
    </ul>
    <More fold={fold.more} />
  </div>
}

// endedWhen says when a loop ended, or that GitHub says so before Legato
// caught up, and how many passes it took.
function endedWhen(loop: ShippingLoop, now: number): string {
  const outcome = loop.outcome === "merged" ? "Merged" : "Closed"
  const since = loop.closed_at ? ago(loop.closed_at, now) : ""
  const when = loop.settling ? `${outcome} on GitHub · Legato is catching up` : since === "now" ? "just now" : since && `${since} ago`
  const passes = loop.passes?.length ?? 0
  return [when, passes ? `${passes} ${passes === 1 ? "pass" : "passes"}` : ""].filter(Boolean).join(" · ")
}

function EndedRow({ loop, now }: { loop: ShippingLoop; now: number }) {
  return <li data-place="ended" className={cn(groupedRow, "flex flex-wrap items-center justify-between gap-x-4 gap-y-1 py-2.5 text-sm")}>
    <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
      <StatusChip status={shippingStatus(loop)} />
      {loop.task ? <Link to={taskLink(loop)} className="min-w-0 break-words font-medium text-lw-text no-underline hover:underline">{loop.task.title || loop.task.id}</Link> : <span className="font-medium">{loop.repo}</span>}
      <span className="flex flex-wrap gap-x-1.5 text-xs text-lw-text-2"><span className="font-lw-mono">{loop.repo}</span>
        {loop.layers.map(layer => <a key={layer.number} href={layer.url} target="_blank" rel="noreferrer" className="font-lw-mono text-lw-link underline">#{layer.number}</a>)}</span>
    </div>
    <span className="text-xs text-lw-text-2">{endedWhen(loop, now)}</span>
    <Replaced loop={loop} now={now} />
  </li>
}
