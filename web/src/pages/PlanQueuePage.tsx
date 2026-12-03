import { ArrowRight, ChevronDown, ChevronRight, RefreshCw } from "lucide-react"
import { useState } from "react"
import { Link } from "react-router-dom"
import { usePlans } from "../hooks/usePlan"
import { useServer } from "../hooks/useServer"
import { Button } from "../components/ui/Button"
import { LoadingState } from "../components/ui/LoadingState"
import { useConfirm } from "../components/ui/useConfirm"
import type { PlanGate, PlanKind, PlanListItem, PlanStatus } from "../lib/plan"
import { workflowStepAction } from "../lib/workflow"
import { ago } from "../lib/workflowView"

const KINDS: PlanKind[] = ["plan", "spec", "triage", "design"]
const STATUSES: PlanStatus[] = ["proposed", "changes_requested", "approved", "rejected", "completed", "published"]
const words = (status: string) => status.replace("_", " ")

// PlanQueuePage is the Plans page (LEG-776): the plans waiting for the
// operator (proposed, or a published plan a workflow gate waits on), those
// updated in the last 7 days, and every plan behind a filter.
export function PlanQueuePage() {
  const { data, loading, error, refresh } = usePlans()
  const [allOpen, setAllOpen] = useState(false)
  const plans = data ?? []
  const waiting = plans.filter(plan => plan.group === "waiting")
  const recent = plans.filter(plan => plan.group === "recent")
  return <div className="flex h-full flex-col overflow-hidden bg-[var(--theme-canvas,#0a0a0f)] text-zinc-200">
    <header className="flex items-center justify-between border-b border-zinc-800 px-4 py-3 md:px-6 md:py-4"><h1 className="text-lg font-semibold">Plans</h1><button aria-label="Refresh plans" onClick={() => void refresh()} className="flex size-11 items-center justify-center rounded text-zinc-500 hover:bg-zinc-900"><RefreshCw size={16} /></button></header>
    <div className="flex-1 overflow-y-auto p-3 md:p-6">
      {loading && !data && <LoadingState label="Loading plans…" />}
      {error && <div role="alert" className="rounded border border-red-900 bg-red-950/40 p-3 text-sm text-red-300">{error}</div>}
      {data && <div className="mx-auto grid max-w-4xl gap-6">
        <Group name="Waiting for you" empty="Nothing is waiting for you.">{waiting.map(plan => <PlanRow key={plan.plan_id} plan={plan} onActed={refresh} />)}</Group>
        <Group name="Recently updated" empty="No other plan changed in the last 7 days.">{recent.map(plan => <PlanRow key={plan.plan_id} plan={plan} />)}</Group>
        <div>
          <button aria-expanded={allOpen} onClick={() => setAllOpen(open => !open)} className="flex min-h-11 items-center gap-1 text-sm font-semibold text-zinc-400 hover:text-zinc-200">
            {allOpen ? <ChevronDown size={16} /> : <ChevronRight size={16} />}All plans ({plans.length})
          </button>
          {allOpen && <AllPlans plans={plans} />}
        </div>
      </div>}
    </div>
  </div>
}

function Group({ name, empty, children }: { name: string; empty: string; children: React.ReactNode[] }) {
  return <section aria-label={name} className="grid gap-3">
    <h2 className="text-sm font-semibold text-zinc-400">{name}</h2>
    {children.length === 0 ? <p className="text-sm text-zinc-500">{empty}</p> : children}
  </section>
}

// AllPlans is every plan, newest first within its group, filtered by kind
// and status.
function AllPlans({ plans }: { plans: PlanListItem[] }) {
  const [kind, setKind] = useState("")
  const [status, setStatus] = useState("")
  const shown = plans.filter(plan => (!kind || (plan.kind ?? "plan") === kind) && (!status || plan.status === status))
  const select = "min-h-11 rounded border border-zinc-700 bg-zinc-950 px-2 text-sm text-zinc-200"
  return <section aria-label="All plans" className="mt-2 grid gap-3">
    <div className="flex flex-wrap gap-3">
      <label className="flex items-center gap-2 text-xs text-zinc-500">Kind<select className={select} value={kind} onChange={event => setKind(event.target.value)}><option value="">Any</option>{KINDS.map(k => <option key={k} value={k}>{k}</option>)}</select></label>
      <label className="flex items-center gap-2 text-xs text-zinc-500">Status<select className={select} value={status} onChange={event => setStatus(event.target.value)}><option value="">Any</option>{STATUSES.map(s => <option key={s} value={s}>{words(s)}</option>)}</select></label>
    </div>
    {shown.length === 0 ? <p className="text-sm text-zinc-500">No plans match.</p> : shown.map(plan => <PlanRow key={plan.plan_id} plan={plan} compact />)}
  </section>
}

// PlanRow is one plan: a link to it, and under it the gate that waits on
// it with its choices, unless compact.
function PlanRow({ plan, compact, onActed }: { plan: PlanListItem; compact?: boolean; onActed?: () => Promise<unknown> | void }) {
  const updated = plan.updated_at ? ago(plan.updated_at) : ""
  return <div className="rounded border border-zinc-800 bg-zinc-950">
    <Link to={`/plans/${encodeURIComponent(plan.plan_id)}`} className="group flex flex-col items-start justify-between gap-3 p-4 hover:bg-zinc-900 sm:flex-row sm:gap-4">
      <div className="min-w-0">
        <div className="flex flex-wrap items-center gap-2">
          <span className="rounded bg-zinc-800 px-1.5 py-0.5 text-[10px] uppercase text-zinc-300">{plan.kind ?? "plan"}</span>
          <span className="font-mono text-xs text-zinc-500">{plan.task_id}</span>
          <span className="rounded bg-zinc-800 px-1.5 py-0.5 text-[10px] uppercase text-zinc-400">{words(plan.status)}</span>
          <span className="text-xs text-zinc-600">rev {plan.revision}</span>
          {updated && <span className="text-xs text-zinc-600">{updated === "now" ? "updated just now" : `updated ${updated} ago`}</span>}
        </div>
        <h3 className="mt-1 break-words font-semibold text-zinc-100">{plan.title}</h3>
        {!compact && plan.summary && <p className="mt-2 text-sm text-zinc-400">{plan.summary}</p>}
      </div>
      <div className="flex items-center gap-3">
        {plan.status === "proposed" && <span className="text-xs text-amber-300">{plan.unanswered_required ? `${plan.unanswered_required} required` : "Ready for decision"}</span>}
        <ArrowRight size={16} />
      </div>
    </Link>
    {!compact && plan.gate && <GateBar gate={plan.gate} onActed={onActed} />}
  </div>
}

// GateBar is the workflow gate that waits on a plan: what it asks, its
// choices, and the run it belongs to. Stop ends the run, so it asks first.
function GateBar({ gate, onActed }: { gate: PlanGate; onActed?: () => Promise<unknown> | void }) {
  const { baseUrl } = useServer()
  const { confirm, dialog } = useConfirm()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  const choose = async (option: string) => {
    if (option.toLowerCase() === "stop" && !await confirm({ title: "Stop the run?", message: `${gate.run_title} ends as stopped.`, confirmLabel: "Stop the run", destructive: true })) return
    setBusy(true)
    setError("")
    try {
      await workflowStepAction(baseUrl, gate.run_id, gate.step, `choose:${option}`)
      await onActed?.()
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(false)
    }
  }
  return <div className="flex flex-col gap-2 border-t border-zinc-800 px-4 py-3 sm:flex-row sm:items-center sm:justify-between">
    <div className="min-w-0 text-sm">
      <p className="break-words text-zinc-200">{gate.title}</p>
      <p className="text-xs text-zinc-500">{gate.run_title} · <Link className="text-indigo-300 underline" to={`/workflows/runs/${encodeURIComponent(gate.run_id)}`}>Open run</Link></p>
      {error && <p role="alert" className="mt-1 text-xs text-red-300">{error}</p>}
    </div>
    <div className="flex flex-wrap gap-2">
      {gate.options.map((option, i) => <Button key={option} size="sm" variant={i === 0 ? "primary" : option.toLowerCase() === "stop" ? "ghost" : "outline"} disabled={busy} onClick={() => { void choose(option) }}>{option}</Button>)}
    </div>
    {dialog}
  </div>
}
