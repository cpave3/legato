import { useMemo, useState } from "react"
import { Link, useNavigate, useParams } from "react-router-dom"
import { DiffView } from "../components/DiffView"
import { CompleteDialog, RemoveBriefDialog } from "../components/review-brief/BriefDialogs"
import { BriefPageHeader, type BriefView } from "../components/review-brief/BriefPageHeader"
import { ReviewBriefPanel } from "../components/review-brief/ReviewBriefPanel"
import { PageHeader } from "../components/shell/PageHeader"
import { InlineNotice } from "../components/ui/InlineNotice"
import { LoadingState } from "../components/ui/LoadingState"
import { useReviewBriefDiff, useReviewBriefEntry } from "../hooks/useReview"
import { useServer } from "../hooks/useServer"
import { briefModel, type BriefEntry } from "../lib/briefItems"
import {
  bulkRemoveReviewBriefs, completeReviewBrief, postReviewBrief, reviewBriefMarkdown,
  type ReviewBriefEntry, type ReviewBriefLayerDiff,
} from "../lib/review"

// A review loop's brief opened from the review queue (LEG-778): with
// agents.reviews off there is no tour, so the brief is the review. The
// header says what is left (a bar of need you, waiting on the agent and
// settled) and what Complete will do; Export, Post and Remove are in ⋯.
// The Changes tab is the loop's pull requests at the heads the brief was
// written for.

function shortSHA(sha?: string): string {
  return sha ? sha.slice(0, 12) : ""
}

function LayerChanges({ layer }: { layer: ReviewBriefLayerDiff }) {
  return (
    <section aria-label={`PR #${layer.pr} changes`} className="space-y-2">
      <h3 className="text-sm font-semibold text-lw-text">
        PR #{layer.pr}{layer.title ? `: ${layer.title}` : ""}
        {layer.head && <span className="ml-2 font-lw-mono text-xs font-normal text-lw-text-2">{shortSHA(layer.head)}</span>}
      </h3>
      {layer.error ? (
        <InlineNotice variant="warning">{layer.error}</InlineNotice>
      ) : layer.files.length === 0 ? (
        <p className="text-sm text-lw-text-2">No changes.</p>
      ) : (
        <DiffView files={layer.files} />
      )}
    </section>
  )
}

// diffSize counts the lines the layers add and remove.
function diffSize(layers: ReviewBriefLayerDiff[]): { add: number; del: number } {
  const lines = layers.flatMap((layer) => layer.files.flatMap((file) => file.hunks.flatMap((hunk) => hunk.lines)))
  return { add: lines.filter((line) => line.kind === "add").length, del: lines.filter((line) => line.kind === "del").length }
}

// useBriefPageActions is what the page's header does: complete and remove
// (back to the queue, which offers Undo), post and export.
function useBriefPageActions(baseUrl: string, loopId: string, data: ReviewBriefEntry | null, refresh: () => Promise<void>) {
  const navigate = useNavigate()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [notice, setNotice] = useState<string | null>(null)

  async function run(work: () => Promise<unknown>, after?: () => void) {
    setBusy(true)
    setError(null)
    setNotice(null)
    try {
      await work()
      after?.()
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause))
      void refresh()
    } finally {
      setBusy(false)
    }
  }

  const leave = () => navigate("/review", { state: { left: { loopId, label: data?.task_id || data?.title } } })
  const briefId = data?.brief.id ?? ""
  return {
    busy, error, notice,
    complete: (acknowledgeOpen: string) => run(() => completeReviewBrief(baseUrl, loopId, acknowledgeOpen), leave),
    remove: () => run(async () => {
      if (await bulkRemoveReviewBriefs(baseUrl, [loopId]) === 0) {
        throw new Error("The review loop waits on this brief's items: acknowledge or flag each one, or complete the brief.")
      }
    }, leave),
    post: () => run(async () => {
      const { posts } = await postReviewBrief(baseUrl, briefId)
      setNotice(`Posted to ${posts.map((p) => `#${p.pr}`).join(", ")}.`)
    }),
    exportMarkdown: () => run(async () => {
      const url = URL.createObjectURL(new Blob([await reviewBriefMarkdown(baseUrl, briefId)], { type: "text/markdown" }))
      const link = document.createElement("a")
      link.href = url
      link.download = `review-brief-${briefId}.md`
      link.click()
      URL.revokeObjectURL(url)
    }),
  }
}

export function ReviewBriefPage() {
  const { baseUrl } = useServer()
  const { loopId = "" } = useParams()
  const decodedLoopId = decodeURIComponent(loopId)
  const { data, loading, error, refresh } = useReviewBriefEntry(decodedLoopId)
  const [view, setView] = useState<BriefView>("brief")
  const [diffOpened, setDiffOpened] = useState(false)
  const diff = useReviewBriefDiff(decodedLoopId, data?.brief.id ?? "", view === "diff" || diffOpened)
  const actions = useBriefPageActions(baseUrl, decodedLoopId, data, refresh)
  const [confirmingRemove, setConfirmingRemove] = useState(false)
  // The brief the operator is asked about and its open items then: a newer
  // one may arrive meanwhile, and is unseen.
  const [confirmingComplete, setConfirmingComplete] = useState<{ briefId: string; open: BriefEntry[] } | null>(null)
  const model = useMemo(() => data ? briefModel(data.brief) : null, [data])
  const size = useMemo(() => diff.data ? diffSize(diff.data) : null, [diff.data])

  if (!data || !model) {
    return <div className="flex h-full min-h-0 min-w-0 flex-1 flex-col bg-lw-ground font-lw text-lw-text">
      <PageHeader title="Review" />
      {loading && <LoadingState label="Loading the review brief" />}
      {error && <InlineNotice variant="error" className="m-4 sm:m-6">Could not load the review brief: {error}</InlineNotice>}
    </div>
  }

  const brief = data.brief
  const askURL = data.agent_author ? undefined : data.prs[data.prs.length - 1]?.url ?? ""
  const complete = () => model.open.length > 0 ? setConfirmingComplete({ briefId: brief.id, open: model.open }) : void actions.complete("")
  const notice = "rounded-none border-x-0 border-t-0 px-4 py-2 sm:px-6"

  return (
    <div className="flex h-full min-h-0 min-w-0 flex-1 flex-col bg-lw-ground font-lw text-lw-text">
      <BriefPageHeader data={data} model={model} view={view} size={size} busy={actions.busy}
        onView={(next) => { setView(next); if (next === "diff") setDiffOpened(true) }}
        onComplete={complete} onExport={() => void actions.exportMarkdown()} onPost={() => void actions.post()} onRemove={() => setConfirmingRemove(true)} />

      {actions.error && <InlineNotice variant="error" className={notice}>{actions.error}</InlineNotice>}
      {actions.notice && <InlineNotice variant="success" className={notice}>{actions.notice}</InlineNotice>}
      {data.tour_id && (
        <InlineNotice variant="info" className={notice}>
          The task's review tour carries this brief. <Link to={`/review/${encodeURIComponent(data.tour_id)}#brief`} className="text-lw-link hover:underline">Open the tour</Link>
        </InlineNotice>
      )}

      <RemoveBriefDialog open={confirmingRemove} busy={actions.busy} onCancel={() => setConfirmingRemove(false)}
        onConfirm={() => void actions.remove().then(() => setConfirmingRemove(false))} />
      {confirmingComplete && <CompleteDialog open={confirmingComplete.open} busy={actions.busy} onCancel={() => setConfirmingComplete(null)}
        onConfirm={() => void actions.complete(confirmingComplete.briefId).then(() => setConfirmingComplete(null))} />}

      {view === "brief" && <div className="min-h-0 flex-1 overflow-y-auto">
        <ReviewBriefPanel baseUrl={baseUrl} brief={brief} onChanged={() => void refresh()} withHeader={false} agent={data.agent} askURL={askURL} />
      </div>}
      {view === "diff" && <div className="min-h-0 flex-1 space-y-5 overflow-y-auto p-3 md:p-6">
        {diff.loading && !diff.data && <LoadingState label="Loading the changes" className="py-10" />}
        {diff.error && <InlineNotice variant="warning">{diff.error}</InlineNotice>}
        {diff.data?.map((layer) => <LayerChanges key={layer.pr} layer={layer} />)}
      </div>}
    </div>
  )
}
