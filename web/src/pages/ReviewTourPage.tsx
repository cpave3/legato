import { useMemo, useState, type CSSProperties } from "react"
import { useParams } from "react-router-dom"
import { HandoffView } from "../components/handoff/HandoffView"
import { ReviewBriefPanel } from "../components/review-brief/ReviewBriefPanel"
import { FeedbackPanel } from "../components/review-tour/FeedbackPanel"
import { StepList } from "../components/review-tour/StepList"
import { StepPane } from "../components/review-tour/StepPane"
import { DeleteDialog, RegenerateDialog } from "../components/review-tour/TourDialogs"
import { TourHeader } from "../components/review-tour/TourHeader"
import { reviewProgress, stepRecords, tourPasses } from "../components/review-tour/tourParts"
import { useTourActions } from "../components/review-tour/useTourActions"
import { usePhonePanels, useQAWidth, useTourView } from "../components/review-tour/useTourLayout"
import { useFeedbackDrafts, useStepDiff, useStepSelection } from "../components/review-tour/useTourStep"
import { PageBody } from "../components/shell/PageFrame"
import { PageHeader } from "../components/shell/PageHeader"
import { InlineNotice } from "../components/ui/InlineNotice"
import { LoadingState } from "../components/ui/LoadingState"
import { useReviewTour } from "../hooks/useReview"
import { useServer } from "../hooks/useServer"
import { useVoiceEnabled } from "../hooks/useVoiceEnabled"

export function ReviewTourPage() {
  const { tourId = "" } = useParams()
  const decodedTourId = decodeURIComponent(tourId)
  const { baseUrl } = useServer()
  const { data, loading, error, refresh } = useReviewTour(decodedTourId)
  const voiceEnabled = useVoiceEnabled(baseUrl)
  const actions = useTourActions(baseUrl, decodedTourId, refresh)
  const { view, show, handoffVisited } = useTourView(!!data?.brief)
  const panels = usePhonePanels(view === "diff" && !!data)
  const qaWidth = useQAWidth()
  const drafts = useFeedbackDrafts()
  const [regenerating, setRegenerating] = useState(false)
  const [confirmingDelete, setConfirmingDelete] = useState(false)

  const { passes, activePass } = tourPasses(data)
  const steps = useMemo(() => activePass?.steps ?? data?.steps ?? [], [activePass?.steps, data?.steps])
  const { selectedStep, selectedStepId, select } = useStepSelection(steps)
  const stepDiff = useStepDiff(baseUrl, decodedTourId, selectedStepId, actions.setError)

  if (!data) {
    return <div className="flex h-full min-h-0 min-w-0 flex-1 flex-col bg-lw-ground font-lw text-lw-text">
      <PageHeader title="Review" />
      {loading && <LoadingState label="Loading the review" />}
      {error && <InlineNotice variant="error" className="m-4 sm:m-6">Could not load the review: {error}</InlineNotice>}
    </div>
  }

  const { messages, hunkNotes, findings } = stepRecords(data, activePass, selectedStep)

  return (
    <div className="flex h-full min-h-0 min-w-0 flex-1 flex-col bg-lw-ground font-lw text-lw-text">
      <TourHeader
        data={data}
        actions={actions}
        progress={reviewProgress(steps)}
        view={view}
        onShow={show}
        onSteps={() => panels.steps.setOpen(true)}
        onNotes={() => panels.qa.setOpen(true)}
        onRegenerate={() => setRegenerating(true)}
        onDelete={() => setConfirmingDelete(true)}
      />
      <RegenerateDialog open={regenerating} onClose={() => setRegenerating(false)} actions={actions} onRegenerated={() => select(null)} />
      <DeleteDialog open={confirmingDelete} onClose={() => setConfirmingDelete(false)} actions={actions} />

      {actions.error && <InlineNotice variant="error" className="rounded-none border-x-0 border-t-0 px-4 py-2 sm:px-6">{actions.error}</InlineNotice>}
      {actions.notice && <InlineNotice variant={actions.notice.variant} className="rounded-none border-x-0 border-t-0 px-4 py-2 sm:px-6">{actions.notice.message}</InlineNotice>}

      {view === "brief" && data.brief && <PageBody width="list">
        <ReviewBriefPanel baseUrl={baseUrl} brief={data.brief} messages={data.messages} onChanged={() => void refresh()} />
      </PageBody>}
      {handoffVisited && <div hidden={view !== "handoff"} className={view === "handoff" ? "flex min-h-0 flex-1 flex-col" : "hidden"}><HandoffView active={view === "handoff"} key={`${baseUrl}:${decodedTourId}`} tourId={decodedTourId} review={data} onChapter={(id) => { select(id); show("diff") }} /></div>}
      {view === "diff" && <div
        data-review-layout
        style={{ "--qa-width": `${qaWidth.widthRem}rem` } as CSSProperties}
        className="grid min-h-0 flex-1 grid-cols-1 lg:grid-cols-[18rem_minmax(0,1fr)_var(--qa-width)]"
      >
        <StepList panel={panels.steps} panelRef={panels.stepsRef} passes={passes} activePass={activePass} steps={steps} selectedId={selectedStep?.id} onSelect={select} />
        <main className="min-w-0 overflow-x-hidden overflow-y-auto p-3 md:p-5">
          {selectedStep && <StepPane
            data={data}
            activePass={activePass}
            step={selectedStep}
            actions={actions}
            diff={stepDiff}
            hunkNotes={hunkNotes}
          />}
        </main>
        <FeedbackPanel
          panel={panels.qa}
          panelRef={panels.qaRef}
          resize={qaWidth}
          data={data}
          actions={actions}
          drafts={drafts}
          findings={findings}
          messages={messages}
          voiceEnabled={voiceEnabled}
          step={selectedStep}
          selection={stepDiff.selection}
          setSelection={stepDiff.setSelection}
        />
      </div>}
    </div>
  )
}
