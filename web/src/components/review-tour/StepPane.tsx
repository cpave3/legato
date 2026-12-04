import { Loader2 } from "lucide-react"
import { setStepReviewed, type ReviewHunkNote, type ReviewPassView, type ReviewStep, type ReviewTourView } from "../../lib/review"
import { cn } from "../../lib/utils"
import { DiffView } from "../DiffView"
import { DocumentMarkdown } from "./DocumentMarkdown"
import { unmatchedHunkNotes } from "./tourParts"
import type { TourActions } from "./useTourActions"
import type { StepDiff } from "./useTourStep"

type StepPaneProps = {
  data: ReviewTourView
  activePass: ReviewPassView | undefined
  step: ReviewStep
  actions: TourActions
  diff: StepDiff
  hunkNotes: ReviewHunkNote[]
}

// StepPane is the step under review: the plan the pass was written against,
// the step's narration, its diff with its hunk notes, and the notes whose
// hunk is gone.
export function StepPane({ data, activePass, step, actions, diff, hunkNotes }: StepPaneProps) {
  const plan = activePass?.captured_plan
  const planImages = activePass && data.plan_images?.[activePass.pass.id]
  return <div className="mx-auto max-w-6xl space-y-4">
    {plan && <details className="rounded border border-indigo-900 bg-indigo-950/20 p-4">
      <summary className="cursor-pointer text-sm font-semibold text-indigo-200">Plan context: {plan.title} · revision {plan.revision}</summary>
      <div className="mt-4 text-zinc-300"><DocumentMarkdown body={plan.markdown} images={planImages} renderPlanVisuals /></div>
    </details>}
    <div data-sticky-review-action className="sticky -top-5 z-20 -mx-5 flex justify-end border-b border-zinc-800/80 bg-[var(--theme-canvas,#0a0a0f)]/95 px-5 py-2 backdrop-blur">
      <button disabled={actions.busy} onClick={() => void actions.run(() => setStepReviewed(actions.baseUrl, actions.tourId, step.id, !step.reviewed_at))} className={cn("rounded border px-3 py-1.5 text-xs shadow-lg", step.reviewed_at ? "border-zinc-700 bg-zinc-900 text-zinc-400 hover:text-zinc-200" : "border-emerald-800 bg-emerald-950 text-emerald-300 hover:bg-emerald-900")}>
        {step.reviewed_at ? "Mark unreviewed" : "Mark step reviewed"}
      </button>
    </div>
    <section className="rounded border border-zinc-800 bg-zinc-950 p-4">
      <div className="flex items-start justify-between gap-4">
        <div>
          <h2 className="font-semibold text-zinc-100">{step.title}</h2>
          {step.commit_sha && <div className="mt-1 font-mono text-[10px] text-zinc-600">{step.commit_sha.slice(0, 12)}</div>}
          {step.orphaned_at && <div className="mt-3 rounded border border-amber-800 bg-amber-950/30 px-3 py-2 text-xs text-amber-200">History rewritten — this step is no longer on the current branch.</div>}
          {step.narration && <div data-step-narration className="mt-3 text-zinc-400"><DocumentMarkdown body={step.narration} images={data.step_images?.[step.id]} /></div>}
        </div>
      </div>
    </section>

    {diff.loading
      ? <div className="flex justify-center py-10 text-zinc-600"><Loader2 className="animate-spin" size={20} /></div>
      : <>
        <DiffView key={step.id} files={diff.files} hunkNotes={hunkNotes} selection={diff.selection} onSelectionChange={diff.setSelection} />
        <UnmatchedNotes notes={unmatchedHunkNotes(diff.files, hunkNotes)} />
      </>}
  </div>
}

function UnmatchedNotes({ notes }: { notes: ReviewHunkNote[] }) {
  if (notes.length === 0) return null
  return <section role="alert" aria-label="Unmatched hunk notes" className="rounded border border-amber-800 bg-amber-950/30 p-4 text-amber-100">
    <h3 className="text-sm font-semibold">Unmatched hunk notes</h3>
    <p className="mt-1 text-xs text-amber-300">These notes no longer match a hunk in the selected step.</p>
    <div className="mt-3 space-y-2">
      {notes.map((note) => (
        <div key={note.id} className="rounded bg-amber-950/50 px-3 py-2 text-sm">
          <div className="mb-1 font-mono text-[10px] text-amber-400">{note.file_path}</div>
          {note.body}
        </div>
      ))}
    </div>
  </section>
}
