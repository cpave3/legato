import { ArrowRight, ClipboardList } from "lucide-react"
import { useState } from "react"
import { usePlans } from "../hooks/usePlan"
import { useServer } from "../hooks/useServer"
import { KindChip, StatusChip } from "../components/document/DocumentChips"
import { statusLabel, updatedText } from "../components/document/documentWords"
import { GateFrame } from "../components/document/listParts"
import { FilterBar, FilterSelect } from "../components/shell/FilterBar"
import { EmptyLine, ListRow, ListRows, ListSection } from "../components/shell/ListParts"
import { ListPage } from "../components/shell/PageFrame"
import { PageHeader } from "../components/shell/PageHeader"
import { DisclosureIcon } from "../components/ui/DisclosureIcon"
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
// updated in the last 7 days, and every plan behind a filter. A list page
// (DESIGN.md § Page archetypes).
export function PlanQueuePage() {
  const { data, loading, error, refresh, updatedAt, refreshing } = usePlans()
  const [allOpen, setAllOpen] = useState(false)
  const plans = data ?? []
  const waiting = plans.filter(plan => plan.group === "waiting")
  const recent = plans.filter(plan => plan.group === "recent")
  return <ListPage header={<PageHeader title="Plans" updatedAt={updatedAt || undefined} onRefresh={() => void refresh()} refreshing={refreshing && !!data} />}>
    {loading && !data && <LoadingState label="Loading plans…" />}
    {error && <InlineNotice variant="error" className="mb-4">Could not load plans: {error}</InlineNotice>}
    {data && plans.length === 0 && <EmptyState icon={ClipboardList} title="No plans yet" fact="A plan shows here when an agent proposes one." />}
    {data && plans.length > 0 && <div className="flex flex-col gap-8">
      <ListSection title="Waiting for you" count={waiting.length} tone="needs" empty="Nothing is waiting for you.">
        {waiting.length > 0 && <ListRows label="Waiting for you">{waiting.map(plan => <PlanRow key={plan.plan_id} plan={plan} onActed={refresh} />)}</ListRows>}
      </ListSection>
      <ListSection title="Recently updated" count={recent.length} empty="No other plan changed in the last 7 days.">
        {recent.length > 0 && <ListRows label="Recently updated">{recent.map(plan => <PlanRow key={plan.plan_id} plan={plan} />)}</ListRows>}
      </ListSection>
      <ListSection title="All plans" empty={null} heading={
        <button type="button" aria-expanded={allOpen} onClick={() => setAllOpen(open => !open)} className="-ml-1 flex min-h-11 items-center gap-1 rounded-md px-1 text-base font-semibold text-lw-text hover:text-lw-text-2">
          <DisclosureIcon open={allOpen} />All plans<span className="ml-1 text-sm font-normal tabular-nums text-lw-text-2">{plans.length}</span>
        </button>}>
        {allOpen && <AllPlans plans={plans} />}
      </ListSection>
    </div>}
  </ListPage>
}

// AllPlans is every plan, newest first within its group, filtered by kind
// and status.
function AllPlans({ plans }: { plans: PlanListItem[] }) {
  const [kind, setKind] = useState("")
  const [status, setStatus] = useState("")
  const shown = plans.filter(plan => (!kind || (plan.kind ?? "plan") === kind) && (!status || plan.status === status))
  return <div className="flex flex-col gap-3">
    <FilterBar label="Filter plans">
      <FilterSelect label="Kind" value={kind} onChange={setKind} options={KINDS.map(k => ({ value: k.kind, label: k.label }))} />
      <FilterSelect label="Status" value={status} onChange={setStatus} options={STATUSES.map(s => ({ value: s, label: statusLabel(s) }))} />
    </FilterBar>
    {shown.length === 0
      ? <EmptyLine>No plans match. <button type="button" className="text-lw-link hover:underline" onClick={() => { setKind(""); setStatus("") }}>Clear filters</button></EmptyLine>
      : <ListRows label="All plans">{shown.map(plan => <PlanRow key={plan.plan_id} plan={plan} compact />)}</ListRows>}
  </div>
}

// PlanRow is one plan: a link to it, and under it the gate that waits on
// it with its choices, unless compact.
function PlanRow({ plan, compact, onActed }: { plan: PlanListItem; compact?: boolean; onActed?: () => Promise<unknown> | void }) {
  const updated = updatedText(plan.updated_at)
  return <ListRow to={`/plans/${encodeURIComponent(plan.plan_id)}`} title={plan.title}
    meta={<>
      <KindChip kind={plan.kind} />
      <span className="font-lw-mono">{plan.task_id}</span>
      <StatusChip status={plan.status} />
      <span>Revision {plan.revision}</span>
      {updated && <span>{updated}</span>}
    </>}
    summary={!compact && plan.summary ? plan.summary : undefined}
    trailing={<>
      {plan.status === "proposed" && <span className="font-medium text-lw-needs">{plan.unanswered_required ? `${plan.unanswered_required} required` : "Ready for decision"}</span>}
      <ArrowRight size={16} aria-hidden="true" />
    </>}
    footer={!compact && plan.gate ? <GateBar gate={plan.gate} onActed={onActed} /> : undefined} />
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
