import type { RefObject } from "react"
import { Check, Circle, X } from "lucide-react"
import type { ReviewPassView, ReviewStep } from "../../lib/review"
import { cn } from "../../lib/utils"
import { isChapter, riskColor } from "./tourParts"
import type { PhonePanel } from "./useTourLayout"

type StepListProps = {
  panel: PhonePanel
  panelRef: RefObject<HTMLElement | null>
  passes: ReviewPassView[]
  activePass: ReviewPassView | undefined
  steps: ReviewStep[]
  selectedId: string | undefined
  onSelect: (id: string) => void
}

// StepList is the tour's steps: earlier passes for context, then the
// current pass's chapters, then the commits they were cut from, folded.
export function StepList({ panel, panelRef, passes, activePass, steps, selectedId, onSelect }: StepListProps) {
  const chapters = steps.filter(isChapter)
  const commits = steps.filter((step) => !isChapter(step))
  const choose = (id: string) => {
    onSelect(id)
    panel.setOpen(false)
  }
  const buttons = (group: ReviewStep[], label: string) => group.map((step, index) =>
    <StepButton key={step.id} step={step} label={`${label} ${index + 1}`} selected={selectedId === step.id} onSelect={choose} />)
  return <aside ref={panelRef} role={panel.modal ? "dialog" : undefined} aria-modal={panel.modal || undefined} aria-label="Review steps" tabIndex={-1} className={`${panel.open ? "fixed inset-2 z-50 block rounded-lg border shadow-2xl" : "hidden"} overflow-y-auto border-zinc-800 bg-zinc-950 p-3 lg:static lg:block lg:rounded-none lg:border-y-0 lg:border-l-0 lg:border-r`}>
    <button aria-label="Close chapters" onClick={() => panel.setOpen(false)} className="absolute right-2 top-2 flex h-11 w-11 items-center justify-center lg:hidden"><X size={18}/></button>
    {passes.length > 0 && <div className="mb-3 space-y-3">
      {passes.map((passView) => <PassHistory key={passView.pass.id} passView={passView} current={passView.pass.id === activePass?.pass.id} />)}
    </div>}
    <div className="mb-2 px-2 text-[10px] font-semibold uppercase tracking-wider text-zinc-600">Current pass</div>
    <div className="space-y-1">
      {buttons(chapters, "Step")}
    </div>
    {commits.length > 0 && (
      <details className="mt-3">
        <summary className="cursor-pointer px-2 py-1 text-[10px] font-semibold uppercase tracking-wider text-zinc-600 hover:text-zinc-400">Commits ({commits.length})</summary>
        <div className="mt-1 space-y-1">
          {buttons(commits, "Commit")}
        </div>
      </details>
    )}
  </aside>
}

// PassHistory heads a pass with its status and the guidance it was written
// with; an earlier pass lists its steps, dimmed.
function PassHistory({ passView, current }: { passView: ReviewPassView; current: boolean }) {
  const { pass } = passView
  return <section aria-label={`Pass ${pass.number}`}>
    <div className="px-2 text-[10px] font-semibold uppercase tracking-wider text-zinc-500">Pass {pass.number} · {pass.status}</div>
    {pass.guidance && <p className="px-2 py-1 text-[10px] text-amber-300">{pass.guidance}</p>}
    {!current && <div className="space-y-1 opacity-60">{passView.steps.map((step) => <div key={step.id} className="truncate rounded px-2 py-1 text-xs text-zinc-400">{step.title}</div>)}</div>}
  </section>
}

function StepButton({ step, label, selected, onSelect }: { step: ReviewStep; label: string; selected: boolean; onSelect: (id: string) => void }) {
  return <button aria-label={`${label}: ${step.title}`} onClick={() => onSelect(step.id)} className={cn("min-h-11 w-full rounded p-2 text-left", selected ? "bg-zinc-800" : "hover:bg-zinc-900")}>
    <div className="flex gap-2">
      {step.reviewed_at ? <Check size={14} className="mt-0.5 shrink-0 text-emerald-400" /> : <Circle size={14} className="mt-0.5 shrink-0 text-amber-300" />}
      <div className="min-w-0">
        <div className="truncate text-xs font-medium text-zinc-200">{step.title}</div>
        <div className="mt-1 flex items-center gap-2 text-[10px] uppercase text-zinc-600">
          <StepFacts step={step} />
          {step.risk && <span className={riskColor[step.risk]}>Risk: {step.risk}</span>}
        </div>
      </div>
    </div>
  </button>
}

// StepFacts says what a step is: a chapter its kind, a commit its short SHA
// and whether history was rewritten under it.
function StepFacts({ step }: { step: ReviewStep }) {
  if (isChapter(step)) return <span>{step.kind}</span>
  return <>
    {step.commit_sha && <span className="font-mono">{step.commit_sha.slice(0, 8)}</span>}
    {step.orphaned_at && <span className="text-amber-500">rewritten</span>}
  </>
}
