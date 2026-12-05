import { ArrowRight, ChevronDown, ChevronRight, ClipboardList } from "lucide-react"
import { useState } from "react"
import { Link } from "react-router-dom"
import { usePlans } from "../hooks/usePlan"
import { useServer } from "../hooks/useServer"
import { KindChip, StatusChip } from "../components/document/DocumentChips"
import { statusLabel, updatedText } from "../components/document/documentWords"
import { selectClass } from "../components/document/fields"
import { GateFrame } from "../components/document/listParts"
import { PageHeader } from "../components/shell/PageHeader"
import { Button } from "../components/ui/Button"
import { EmptyState } from "../components/ui/EmptyState"
import { InlineNotice } from "../components/ui/InlineNotice"
import { LoadingState } from "../components/ui/LoadingState"
import { useConfirm } from "../components/ui/useConfirm"
import type { PlanGate, PlanKind, PlanListItem, PlanStatus } from "../lib/plan"
import { workflowStepAction } from "../lib/workflow"

const KINDS: { kind: PlanKind; label: string }[] = [{ kind: "plan", label: "Plan" }, { kind: "spec", label: "Spec" }, { kind: "triage", label: "Triage" }, { kind: "design", label: "Design" }]
const STATUSES: PlanStatus[] = ["proposed", "changes_requested", "approved", "rejected", "completed", "published"]

// PlanQueuePage is the Plans page (LEG-776): the plans waiting for the
// operator (proposed, or a published plan a workflow gate waits on), those
// updated in the last 7 days, and every plan behind a filter.
export function PlanQueuePage() {
  const { data, loading, error, refresh, updatedAt, refreshing } = usePlans()
  const [allOpen, setAllOpen] = useState(false)
  const plans = data ?? []
  const waiting = plans.filter(plan => plan.group === "waiting")
  const recent = plans.filter(plan => plan.group === "recent")
  return <div className="flex h-full flex-col overflow-hidden bg-lw-ground font-lw text-lw-text">
    <PageHeader title="Plans" updatedAt={updatedAt || undefined} onRefresh={() => void refresh()} refreshing={refreshing && !!data} />
    <div className="flex min-h-0 flex-1 flex-col overflow-y-auto px-4 py-4 sm:px-6">
      {loading && !data && <LoadingState label="Loading plans…" />}
      {error && <InlineNotice variant="error" className="mb-4">Could not load plans: {error}</InlineNotice>}
      {data && plans.length === 0 && <EmptyState icon={ClipboardList} title="No plans yet" fact="A plan shows here when an agent proposes one." />}
      {data && plans.length > 0 && <div className="grid gap-8">
        <Group name="Waiting for you" empty="Nothing is waiting for you.">{waiting.map(plan => <PlanRow key={plan.plan_id} plan={plan} onActed={refresh} />)}</Group>
        <Group name="Recently updated" empty="No other plan changed in the last 7 days.">{recent.map(plan => <PlanRow key={plan.plan_id} plan={plan} />)}</Group>
        <div>
          <button type="button" aria-expanded={allOpen} onClick={() => setAllOpen(open => !open)} className="flex min-h-11 items-center gap-1 rounded-md text-sm font-medium text-lw-text-2 hover:text-lw-text">
            {allOpen ? <ChevronDown size={16} aria-hidden="true" /> : <ChevronRight size={16} aria-hidden="true" />}All plans ({plans.length})
          </button>
          {allOpen && <AllPlans plans={plans} />}
        </div>
      </div>}
    </div>
  </div>
}

function Group({ name, empty, children }: { name: string; empty: string; children: React.ReactNode[] }) {
  return <section aria-label={name} className="grid gap-3">
    <h2 className="m-0 text-base font-semibold">{name}</h2>
    {children.length === 0 ? <p className="m-0 text-sm text-lw-text-2">{empty}</p> : children}
  </section>
}

// AllPlans is every plan, newest first within its group, filtered by kind
// and status.
function AllPlans({ plans }: { plans: PlanListItem[] }) {
  const [kind, setKind] = useState("")
  const [status, setStatus] = useState("")
  const shown = plans.filter(plan => (!kind || (plan.kind ?? "plan") === kind) && (!status || plan.status === status))
  return <section aria-label="All plans" className="mt-2 grid gap-3">
    <div className="flex flex-wrap gap-3">
      <label className="flex items-center gap-2 text-xs font-medium text-lw-text-2">Kind<select className={selectClass} value={kind} onChange={event => setKind(event.target.value)}><option value="">Any</option>{KINDS.map(k => <option key={k.kind} value={k.kind}>{k.label}</option>)}</select></label>
      <label className="flex items-center gap-2 text-xs font-medium text-lw-text-2">Status<select className={selectClass} value={status} onChange={event => setStatus(event.target.value)}><option value="">Any</option>{STATUSES.map(s => <option key={s} value={s}>{statusLabel(s)}</option>)}</select></label>
    </div>
    {shown.length === 0 ? <p className="m-0 text-sm text-lw-text-2">No plans match.</p> : shown.map(plan => <PlanRow key={plan.plan_id} plan={plan} compact />)}
  </section>
}

// PlanRow is one plan: a link to it, and under it the gate that waits on
// it with its choices, unless compact.
function PlanRow({ plan, compact, onActed }: { plan: PlanListItem; compact?: boolean; onActed?: () => Promise<unknown> | void }) {
  const updated = updatedText(plan.updated_at)
  return <div className="overflow-hidden rounded-lg border border-lw-line bg-lw-surface">
    <Link to={`/plans/${encodeURIComponent(plan.plan_id)}`} className="group flex flex-col items-start justify-between gap-3 p-4 hover:bg-lw-raised sm:flex-row sm:gap-4">
      <div className="min-w-0">
        <div className="flex flex-wrap items-center gap-2 text-xs text-lw-text-2">
          <KindChip kind={plan.kind} />
          <span className="font-lw-mono">{plan.task_id}</span>
          <StatusChip status={plan.status} />
          <span>Revision {plan.revision}</span>
          {updated && <span>{updated}</span>}
        </div>
        <h3 className="m-0 mt-2 break-words text-sm font-semibold text-lw-text">{plan.title}</h3>
        {!compact && plan.summary && <p className="m-0 mt-1 text-sm text-lw-text-2">{plan.summary}</p>}
      </div>
      <div className="flex items-center gap-3 text-lw-text-2">
        {plan.status === "proposed" && <span className="text-xs font-medium text-lw-needs">{plan.unanswered_required ? `${plan.unanswered_required} required` : "Ready for decision"}</span>}
        <ArrowRight size={16} aria-hidden="true" />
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
      setError(`Could not choose ${option}: ${err instanceof Error ? err.message : String(err)}`)
    } finally {
      setBusy(false)
    }
  }
  return <GateFrame gate={gate} error={error}>
    {gate.options.map((option, i) => <Button key={option} size="sm" variant={i === 0 ? "primary" : option.toLowerCase() === "stop" ? "danger-outline" : "outline"} disabled={busy} onClick={() => { void choose(option) }}>{option}</Button>)}
    {dialog}
  </GateFrame>
}
