import type { RefObject } from "react"
import { Check, Circle, X } from "lucide-react"
import type { ReviewPassView, ReviewStep } from "../../lib/review"
import { cn } from "../../lib/utils"
import { Chip } from "../ui/Chip"
import { SectionLabel } from "../ui/SectionLabel"
import { sentenceCase } from "../../lib/sentenceCase"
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
  return <aside ref={panelRef} role={panel.modal ? "dialog" : undefined} aria-modal={panel.modal || undefined} aria-label="Review steps" tabIndex={-1} className={`${panel.open ? "fixed inset-2 z-50 block rounded-xl border shadow-[var(--shadow-lw-overlay)]" : "hidden"} overflow-y-auto border-lw-line bg-lw-surface p-3 lg:static lg:block lg:rounded-none lg:border-y-0 lg:border-l-0 lg:border-r lg:shadow-none`}>
    <button type="button" aria-label="Close chapters" onClick={() => panel.setOpen(false)} className="absolute right-2 top-2 flex h-11 w-11 items-center justify-center rounded-md text-lw-text-2 hover:bg-lw-raised hover:text-lw-text lg:hidden"><X aria-hidden size={18}/></button>
    {passes.length > 0 && <div className="mb-3 space-y-3">
      {passes.map((passView) => <PassHistory key={passView.pass.id} passView={passView} current={passView.pass.id === activePass?.pass.id} />)}
    </div>}
    <SectionLabel as="h3" className="mb-2 px-2">Current pass</SectionLabel>
    <div className="space-y-1">
      {buttons(chapters, "Step")}
    </div>
    {commits.length > 0 && (
      <details className="mt-3">
        <summary className="cursor-pointer rounded-md px-2 py-1 text-xs font-medium text-lw-text-2 hover:text-lw-text">Commits ({commits.length})</summary>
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
    <div className="flex items-center gap-2 px-2">
      <SectionLabel as="h3">Pass {pass.number}</SectionLabel>
      <Chip>{sentenceCase(pass.status)}</Chip>
    </div>
    {pass.guidance && <p className="px-2 py-1 text-xs text-lw-needs">{pass.guidance}</p>}
    {!current && <div className="space-y-1">{passView.steps.map((step) => <div key={step.id} className="truncate rounded-md px-2 py-1 text-xs text-lw-text-2">{step.title}</div>)}</div>}
  </section>
}

function StepButton({ step, label, selected, onSelect }: { step: ReviewStep; label: string; selected: boolean; onSelect: (id: string) => void }) {
  return <button type="button" aria-label={`${label}: ${step.title}`} aria-current={selected || undefined} onClick={() => onSelect(step.id)} className={cn("min-h-11 w-full rounded-lg p-2 text-left", selected ? "bg-lw-selected" : "hover:bg-lw-raised")}>
    <div className="flex gap-2">
      {step.reviewed_at ? <Check aria-hidden size={14} className="mt-0.5 shrink-0 text-lw-live" /> : <Circle aria-hidden size={14} className="mt-0.5 shrink-0 text-lw-needs" />}
      <div className="min-w-0">
        <div className="truncate text-xs font-medium text-lw-text">{step.title}</div>
        <div className="mt-1 flex flex-wrap items-center gap-x-2 text-xs text-lw-text-2">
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
  if (isChapter(step)) return <span>{sentenceCase(step.kind)}</span>
  return <>
    {step.commit_sha && <span className="font-lw-mono">{step.commit_sha.slice(0, 8)}</span>}
    {step.orphaned_at && <span className="text-lw-needs">Rewritten</span>}
  </>
}
