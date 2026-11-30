import { useState } from "react"
import { Link } from "react-router-dom"
import { RefreshCw } from "lucide-react"
import { useShipping } from "../hooks/useShipping"
import { useServer } from "../hooks/useServer"
import { useLoopUsage } from "../hooks/useTokenUsage"
import { usageLink, usageWords, type UsageRow } from "../lib/tokenUsage"
import { useNow } from "../hooks/useNow"
import { workflowStepAction, type ReviewLoopAction } from "../lib/workflow"
import { authorState, ciTrouble, ciWords, draftProblemWords, inFilter, refreshErrorWords, shippingStatus, sortShipping, statusLabel, stewardWords, updatedWords, type ShippingFilter, type ShippingLoop, type ShippingStatus } from "../lib/shipping"
import { endConfirmation, reviewLoopActionLabels } from "../lib/reviewLoopActions"
import { ago } from "../lib/workflowView"
import { Button } from "../components/ui/Button"
import { ReconcileNotes } from "../components/ReviewLoopFacts"
import { AsOf } from "../components/PullState"
import { LoadingState } from "../components/ui/LoadingState"
import { useConfirm } from "../components/ui/useConfirm"
import { cn } from "../lib/utils"

// The Shipping page (LEG-706, LEG-714): every review loop Legato looks
// after, whichever caller opened it, each led by its status (ready to
// merge, needs you, agent working, in review, approved but not ready,
// ended), with its pull requests' CI and mergeability, the steward, the
// author and the reviewer, and the actions its waiting step takes.
// Refresh reads GitHub again for the listed pull requests. See
// docs/ai/web-ui.md § Shipping.

const filters: { value: ShippingFilter; label: string }[] = [
  { value: "ready", label: "Ready to merge" },
  { value: "needs", label: "Needs you" },
  { value: "active", label: "Active" },
  { value: "ended", label: "Recently ended" },
]

// Each status's glyph and tones, in the board's vocabulary: needs you is
// amber ◆; ready to merge is green ✓ and the only tinted row; the author
// at work is the accent ●; a review under way blue ◎; approved but not
// ready, and ended, neutral.
const looks: Record<ShippingStatus, { glyph: string; chip: string; row: string }> = {
  ready: { glyph: "✓", chip: "bg-lw-live text-lw-ground", row: "border-lw-live bg-lw-live-soft border-l-4" },
  needs: { glyph: "◆", chip: "bg-lw-needs-soft text-lw-needs", row: "border-lw-needs border-l-4" },
  agent: { glyph: "●", chip: "bg-lw-accent-soft text-lw-accent-text", row: "border-lw-line border-l-4 border-l-lw-accent" },
  review: { glyph: "◎", chip: "bg-lw-done-soft text-lw-done", row: "border-lw-line border-l-4 border-l-lw-done" },
  approved: { glyph: "○", chip: "bg-lw-idle-soft text-lw-text-2", row: "border-lw-line border-l-4 border-l-lw-line-strong" },
  ended: { glyph: "■", chip: "bg-lw-idle-soft text-lw-text-2", row: "border-lw-line" },
}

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
            {item.label} <span className={cn("font-lw-mono text-xs", count > 0 && item.value === "needs" && "text-lw-needs", count > 0 && item.value === "ready" && "font-semibold text-lw-live")}>{count}</span>
          </button>
        })}
      </div>}
      {!shipping.loading && !shipping.error && !anyOpen && (filter === "active" || filter === "ready") && <p className="mt-6 text-sm text-lw-text-2">No review loops are open.</p>}
      {shown.length > 0 && <ul aria-label="Review loops" className="mt-4 flex flex-col gap-3">
        {shown.map(loop => <ShippingRow key={loop.loop_id} loop={loop} usage={usage[loop.loop_id]} now={now} reload={shipping.reload} />)}
      </ul>}
      {loops.length > 0 && shown.length === 0 && (filter === "needs" || filter === "ended" || (filter === "ready" && anyOpen)) && <p className="mt-6 text-sm text-lw-text-2">{emptyWords[filter]}</p>}
    </div>
  </main>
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

function ShippingRow({ loop, usage, now, reload }: { loop: ShippingLoop; usage?: UsageRow; now: number; reload: () => Promise<void> }) {
  const { baseUrl } = useServer()
  const { confirm, dialog } = useConfirm()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  const status = shippingStatus(loop)
  const look = looks[status]
  const active = status !== "ended"
  const actions = loop.run_id && loop.step ? (loop.actions ?? []).filter(action => rowActions.includes(action)) : []
  const ci = ciWords(loop)
  const draftProblem = draftProblemWords(loop)
  const steward = stewardWords(loop, now)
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

  const when = loop.closed_at ? ago(loop.closed_at, now) : ""
  return <li data-status={status} className={cn("min-w-0 rounded-lg border p-3 text-sm md:grid md:grid-cols-[minmax(0,2fr)_minmax(0,2fr)_minmax(0,1.5fr)] md:gap-4",
    status === "ready" ? look.row : cn("bg-lw-surface", look.row))}>
    <div className="min-w-0">
      <p className={cn("inline-flex max-w-full items-baseline gap-1.5 rounded-xl px-2.5 py-0.5 text-xs font-semibold", look.chip)}>
        <span aria-hidden="true">{look.glyph}</span><span className="min-w-0 break-words">{statusLabel(loop)}</span>
      </p>
      <div className="mt-1.5">
        {loop.task ? <Link to={taskLink(loop)} className={cn("break-words font-medium underline-offset-2 hover:underline", active ? "text-lw-text" : "text-lw-text-2")}>{title}</Link> : <span className="break-words font-medium">{title}</span>}
      </div>
      <p className="mt-0.5 flex flex-wrap items-baseline gap-x-1.5 text-xs text-lw-text-2">
        <span className="break-all font-lw-mono">{loop.repo}</span>
        {loop.layers.map(layer => <a key={layer.number} href={layer.url} target="_blank" rel="noreferrer" title={layer.title}
          className={cn("font-lw-mono text-lw-link underline", layer.draft && "opacity-80")}>#{layer.number}</a>)}
      </p>
      <p className="mt-0.5 text-xs text-lw-faint">{loop.caller}</p>
    </div>
    <div className="mt-2 min-w-0 space-y-0.5 md:mt-0">
      {loop.phase === "stuck" && loop.reason && <p className="text-xs text-lw-text-2">{loop.reason}</p>}
      {active && <div className="text-xs text-lw-text-2"><ReconcileNotes away={loop.author_away} fixes={loop.fixes?.slice(0, 1)} now={now} /></div>}
      {active && ci && <p className={cn("text-xs", ciTrouble(loop) ? "text-lw-needs" : "text-lw-text-2")}>{ci}</p>}
      {active && <p className="text-xs text-lw-faint">{loop.read_at ? <AsOf readAt={loop.read_at} /> : "Not all read from GitHub yet"}</p>}
      {active && draftProblem && <p className="text-xs text-lw-needs">{draftProblem}</p>}
      {active && loop.steward && <p className="text-xs text-lw-text-2">{loop.steward.held ? "Steward held" : "Steward watching"}{steward && ` · ${steward}`}</p>}
      {loop.settling && <p className="text-xs text-lw-text-2">{loop.outcome === "merged" ? "Merged" : "Closed"} on GitHub · Legato is catching up</p>}
      {!active && !loop.settling && when && <p className="text-xs text-lw-text-2">{when === "now" ? "just now" : `${when} ago`}</p>}
    </div>
    <div className="mt-2 min-w-0 text-xs text-lw-text-2 md:mt-0">
      {loop.author && <p>Author: {loop.author.task} · {authorState(loop.author.state)}</p>}
      {loop.reviewer && <p className="break-words">Reviewer: {loop.reviewer}</p>}
      <LoopUsage usage={usage} />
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
