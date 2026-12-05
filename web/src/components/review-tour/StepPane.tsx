import { AlertTriangle, Check } from "lucide-react"
import { setStepReviewed, type ReviewHunkNote, type ReviewPassView, type ReviewStep, type ReviewTourView } from "../../lib/review"
import { DiffView } from "../DiffView"
import { Button } from "../ui/Button"
import { InlineNotice } from "../ui/InlineNotice"
import { LoadingState } from "../ui/LoadingState"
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
    {plan && <details className="rounded-xl border border-lw-line bg-lw-surface p-4">
      <summary className="cursor-pointer text-sm font-semibold text-lw-text">Plan context: {plan.title}, revision {plan.revision}</summary>
      <div className="mt-4 text-lw-text"><DocumentMarkdown body={plan.markdown} images={planImages} renderPlanVisuals /></div>
    </details>}
    <div data-sticky-review-action className="sticky -top-3 z-20 -mx-3 flex justify-end border-b border-lw-line bg-lw-ground px-3 py-2 md:-top-5 md:-mx-5 md:px-5">
      <Button variant={step.reviewed_at ? "outline" : "primary"} size="sm" disabled={actions.busy} onClick={() => void actions.run(() => setStepReviewed(actions.baseUrl, actions.tourId, step.id, !step.reviewed_at))}>
        {step.reviewed_at ? "Mark unreviewed" : <><Check aria-hidden size={14} /> Mark step reviewed</>}
      </Button>
    </div>
    <section className="rounded-xl border border-lw-line bg-lw-surface p-4">
      <h3 className="text-base font-semibold text-lw-text">{step.title}</h3>
      {step.commit_sha && <div className="mt-1 font-lw-mono text-xs text-lw-text-2">{step.commit_sha.slice(0, 12)}</div>}
      {step.orphaned_at && <InlineNotice variant="warning" className="mt-3">History rewritten — this step is no longer on the current branch.</InlineNotice>}
      {step.narration && <div data-step-narration className="mt-3 text-lw-text"><DocumentMarkdown body={step.narration} images={data.step_images?.[step.id]} /></div>}
    </section>

    {diff.loading
      ? <LoadingState label="Loading the step's changes" className="py-10" />
      : <>
        <DiffView key={step.id} files={diff.files} hunkNotes={hunkNotes} selection={diff.selection} onSelectionChange={diff.setSelection} />
        <UnmatchedNotes notes={unmatchedHunkNotes(diff.files, hunkNotes)} />
      </>}
  </div>
}

function UnmatchedNotes({ notes }: { notes: ReviewHunkNote[] }) {
  if (notes.length === 0) return null
  return <section role="alert" aria-label="Unmatched hunk notes" className="rounded-xl border border-lw-needs/40 bg-lw-needs-soft p-4 text-lw-text">
    <h3 className="flex items-center gap-2 text-sm font-semibold text-lw-needs"><AlertTriangle aria-hidden size={16} /> Unmatched hunk notes</h3>
    <p className="mt-1 text-sm text-lw-text-2">These notes no longer match a hunk in the selected step.</p>
    <div className="mt-3 space-y-2">
      {notes.map((note) => (
        <div key={note.id} className="rounded-lg bg-lw-surface px-3 py-2 text-sm">
          <div className="mb-1 font-lw-mono text-xs text-lw-text-2">{note.file_path}</div>
          {note.body}
        </div>
      ))}
    </div>
  </section>
}
