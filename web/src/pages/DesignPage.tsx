import { useCallback, useState, type ReactNode } from "react"
import { useParams } from "react-router-dom"
import { MapPin, X } from "lucide-react"
import { useServer } from "../hooks/useServer"
import { useDesign } from "../hooks/useDesign"
import { useMediaQuery } from "../hooks/useMediaQuery"
import { addDesignComment, updateDesignComment, type DesignComment, type DesignView } from "../lib/design"
import { cn } from "../lib/utils"
import { Button } from "../components/ui/Button"
import { PageHeader } from "../components/shell/PageHeader"
import { InlineNotice } from "../components/ui/InlineNotice"
import { LoadingState } from "../components/ui/LoadingState"
import { DesignCanvas, type CanvasProps } from "../components/design/DesignCanvas"
import { DesignPhoneCanvas } from "../components/design/DesignPhoneCanvas"
import { DesignComments } from "../components/design/DesignComments"
import { DesignHeader } from "../components/design/DesignHeader"
import { DraftBox } from "../components/design/DraftBox"
import { useDesignPins, usePinFlow } from "../components/design/usePinFlow"
import { useDesignDecision, useRevisionParam } from "../components/design/useDesignDecision"

type Focus = { comment: DesignComment; seq: number }

function PinToolbar({ pinMode, onTogglePin, showResolved, onShowResolved }: { pinMode: boolean; onTogglePin: () => void; showResolved: boolean; onShowResolved: (show: boolean) => void }) {
  return (
    <>
      <Button variant={pinMode ? "primary" : "outline"} size="sm" aria-pressed={pinMode} onClick={onTogglePin} title="Click a frame to pin a comment (Esc to stop)">
        <MapPin size={14} aria-hidden="true" />Pin
      </Button>
      <label className="flex min-h-6 items-center gap-1.5 text-xs text-lw-text-2">
        <input type="checkbox" checked={showResolved} onChange={event => onShowResolved(event.target.checked)} className="accent-lw-accent" />
        Show resolved
      </label>
      {pinMode && <span className="text-xs text-lw-text-2">Click a frame to place a pin.</span>}
    </>
  )
}

// Where the frames go: the canvas, one frame at a time on a phone, or why
// they cannot show.
function Frames({ data, phone, canvas }: { data: DesignView; phone: boolean; canvas: CanvasProps }) {
  if (!data.content_origin) {
    return <div className="m-3 md:m-6"><InlineNotice variant="warning">The design's frames cannot be shown: Legato's design content origin is not running (see the server log). Its comments are below.</InlineNotice></div>
  }
  return phone ? <DesignPhoneCanvas {...canvas} /> : <DesignCanvas {...canvas} />
}

function PhoneLayout({ frames, comments }: { frames: ReactNode; comments: ReactNode }) {
  // The gutter stays, so the frame's scale never moves a scroll bar in and out.
  return (
    <div className="min-h-0 flex-1 overflow-y-auto [scrollbar-gutter:stable]">
      {frames}
      <div className="border-t border-lw-line p-3">{comments}</div>
    </div>
  )
}

function DesktopLayout({ frames, comments, panelOpen, onClosePanel }: { frames: ReactNode; comments: ReactNode; panelOpen: boolean; onClosePanel: () => void }) {
  return (
    <div className="flex min-h-0 flex-1">
      <div className="flex min-h-0 min-w-0 flex-1 flex-col">{frames}</div>
      <aside aria-label="Design feedback" className={cn("min-h-0 w-96 shrink-0 flex-col overflow-y-auto border-l border-lw-line bg-lw-surface p-4", panelOpen ? "fixed inset-y-2 right-2 z-40 flex rounded-xl border shadow-[var(--shadow-lw-overlay)] lg:static lg:rounded-none lg:border-y-0 lg:border-r-0 lg:shadow-none" : "hidden lg:flex")}>
        <div className="mb-3 flex items-center justify-between lg:hidden">
          <h2 className="m-0 text-base font-semibold">Comments</h2>
          <button type="button" aria-label="Close comments" onClick={onClosePanel} className="flex size-9 items-center justify-center rounded-md text-lw-text-2 hover:bg-lw-raised hover:text-lw-text"><X size={16} aria-hidden="true" /></button>
        </div>
        {comments}
      </aside>
    </div>
  )
}

// Choosing a comment selects it and brings its pin into view; choosing a
// pin selects its comment and shows it in the list.
function useSelection() {
  const [selected, setSelected] = useState<string | null>(null)
  const [focus, setFocus] = useState<Focus | null>(null)
  const [panelOpen, setPanelOpen] = useState(false)
  const selectComment = useCallback((comment: DesignComment) => {
    setSelected(comment.id)
    setFocus(current => ({ comment, seq: (current?.seq ?? 0) + 1 }))
  }, [])
  const selectPin = useCallback((comment: DesignComment) => {
    setSelected(comment.id)
    setPanelOpen(true)
    requestAnimationFrame(() => document.querySelector(`[data-comment-id="${CSS.escape(comment.id)}"]`)?.scrollIntoView?.({ block: "nearest" }))
  }, [])
  return { selected, focus, panelOpen, setPanelOpen, selectComment, selectPin }
}

function DesignScreen({ data, designId, refresh }: { data: DesignView; designId: string; refresh: () => Promise<void> }) {
  const { baseUrl } = useServer()
  const phone = useMediaQuery("(max-width: 767px)")
  const { pick } = useRevisionParam()
  const [showResolved, setShowResolved] = useState(false)
  const shownRevision = data.revision.revision
  const pins = useDesignPins(data.comments, shownRevision, showResolved)
  const flow = usePinFlow(baseUrl, designId, data, refresh)
  const selection = useSelection()
  const decision = useDesignDecision(baseUrl, designId, refresh)

  const draft = flow.draft
  const controls = {
    origin: data.content_origin, pinsFor: pins.pinsFor, pinMode: flow.pinMode, draft, selectedPin: selection.selected,
    onPlace: flow.place, onSelectPin: selection.selectPin,
    renderDraft: () => draft && <DraftBox key={`${draft.frameId}:${draft.x}:${draft.y}`} draft={draft} onSave={flow.save} onCancel={() => flow.setDraft(null)} />,
  }
  const toolbar = <PinToolbar pinMode={flow.pinMode} onTogglePin={flow.togglePinMode} showResolved={showResolved} onShowResolved={setShowResolved} />
  const frames = <Frames data={data} phone={phone} canvas={{ frames: data.frames, sections: data.sections, controls, focus: selection.focus, toolbar }} />
  const comments = (
    <DesignComments
      comments={data.comments}
      frames={data.frames}
      numbers={pins.numbers}
      shownRevision={shownRevision}
      selected={selection.selected}
      onSelect={selection.selectComment}
      onSave={async (comment, body) => { await updateDesignComment(baseUrl, designId, comment.id, { body }); await refresh() }}
      onResolve={async (comment, resolved) => { await updateDesignComment(baseUrl, designId, comment.id, { resolved }); await refresh() }}
      onAddGeneral={async body => { await addDesignComment(baseUrl, designId, { revision: shownRevision, body }); await refresh() }}
    />
  )

  return (
    <div className="flex h-full min-h-0 flex-col bg-lw-ground font-lw text-lw-text">
      <DesignHeader data={data} busy={decision.busy} phone={phone} onPick={revision => { flow.setDraft(null); pick(revision, data.design.latest_revision) }}
        onDecide={action => void decision.decide(action)} onToggleComments={() => selection.setPanelOpen(open => !open)} />
      {decision.notice && <InlineNotice variant={decision.notice.variant} className="rounded-none border-x-0 border-t-0 px-5 py-2 text-xs">{decision.notice.message}</InlineNotice>}
      {phone
        ? <PhoneLayout frames={frames} comments={comments} />
        : <DesktopLayout frames={frames} comments={comments} panelOpen={selection.panelOpen} onClosePanel={() => selection.setPanelOpen(false)} />}
    </div>
  )
}

// A design: its frames live on a canvas, the operator's pins and comments,
// and the verdict (LEG-768). design_changed refreshes it.
export function DesignPage() {
  const { designId = "" } = useParams()
  const id = decodeURIComponent(designId)
  const { revision } = useRevisionParam()
  const { data, loading, error, refresh } = useDesign(id, revision)
  if (!data) {
    return <div className="flex h-full min-h-0 flex-col bg-lw-ground font-lw text-lw-text">
      <PageHeader title="Designs" />
      {loading && <LoadingState label="Loading the design…" />}
      {error && <InlineNotice variant="error" className="m-4 sm:m-6">Could not load the design: {error}</InlineNotice>}
    </div>
  }
  return <DesignScreen data={data} designId={id} refresh={refresh} />
}
