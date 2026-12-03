import { useMemo, useState, type ReactNode } from "react"
import { ArrowLeft, Check, ExternalLink, FileDown, Loader2, MessageSquare, MoreHorizontal, Send, Trash2 } from "lucide-react"
import { Link, useNavigate, useParams } from "react-router-dom"
import { DiffView } from "../components/DiffView"
import { ReviewBriefPanel } from "../components/review-brief/ReviewBriefPanel"
import { BriefProgress, BriefText, SeverityDot } from "../components/review-brief/parts"
import { Button } from "../components/ui/Button"
import { Dialog, DialogBody, DialogClose, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "../components/ui/Dialog"
import { Dropdown } from "../components/ui/Dropdown"
import { InlineNotice } from "../components/ui/InlineNotice"
import { LoadingState } from "../components/ui/LoadingState"
import { useReviewBriefDiff, useReviewBriefEntry } from "../hooks/useReview"
import { useServer } from "../hooks/useServer"
import { briefModel, type BriefEntry } from "../lib/briefItems"
import { pullText, pullToneClass } from "../lib/pullStatus"
import {
  bulkRemoveReviewBriefs, completeReviewBrief, postReviewBrief, reviewBriefMarkdown,
  type ReviewBriefLayerDiff,
} from "../lib/review"
import { cn } from "../lib/utils"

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
        PR #{layer.pr}{layer.title ? ` · ${layer.title}` : ""}
        {layer.head && <span className="ml-2 font-mono text-[11px] font-normal text-lw-text-2">{shortSHA(layer.head)}</span>}
      </h3>
      {layer.error ? (
        <InlineNotice variant="warning" className="text-xs">{layer.error}</InlineNotice>
      ) : layer.files.length === 0 ? (
        <p className="text-xs text-lw-text-2">No changes.</p>
      ) : (
        <DiffView files={layer.files} />
      )}
    </section>
  )
}

// diffSize counts the lines the layers add and remove.
function diffSize(layers: ReviewBriefLayerDiff[]): { add: number; del: number } {
  let add = 0
  let del = 0
  for (const layer of layers) for (const file of layer.files) for (const hunk of file.hunks) for (const line of hunk.lines) {
    if (line.kind === "add") add++
    else if (line.kind === "del") del++
  }
  return { add, del }
}

function plural(n: number, one: string, many: string) {
  return n === 1 ? one : many
}

function OpenItemIcon({ entry }: { entry: BriefEntry }) {
  if (entry.state === "answered") return <MessageSquare aria-hidden size={13} className="mt-0.5 shrink-0 text-lw-needs" />
  if (entry.state === "waiting") return <span aria-hidden className="mt-1.5 size-2 shrink-0 rounded-full bg-lw-live" />
  return <SeverityDot severity={entry.item.severity} className="mt-1.5" />
}

function MenuItem({ icon, label, detail, onClick, danger }: { icon: ReactNode; label: string; detail: string; onClick: () => void; danger?: boolean }) {
  return (
    <button type="button" role="menuitem" onClick={onClick} className="flex w-full items-start gap-2.5 px-3 py-2 text-left hover:bg-lw-raised">
      <span className={cn("mt-0.5", danger ? "text-lw-danger" : "text-lw-text-2")}>{icon}</span>
      <span className="min-w-0">
        <span className={cn("block text-sm", danger ? "text-lw-danger" : "text-lw-text")}>{label}</span>
        <span className="block text-xs text-lw-text-2">{detail}</span>
      </span>
    </button>
  )
}

export function ReviewBriefPage() {
  const { baseUrl } = useServer()
  const navigate = useNavigate()
  const { loopId = "" } = useParams()
  const decodedLoopId = decodeURIComponent(loopId)
  const { data, loading, error, refresh } = useReviewBriefEntry(decodedLoopId)
  const [view, setView] = useState<"brief" | "diff">("brief")
  const [diffOpened, setDiffOpened] = useState(false)
  const diff = useReviewBriefDiff(decodedLoopId, data?.brief.id ?? "", view === "diff" || diffOpened)
  const [busy, setBusy] = useState(false)
  const [actionError, setActionError] = useState<string | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  const [menuOpen, setMenuOpen] = useState(false)
  const [confirmingRemove, setConfirmingRemove] = useState(false)
  // The brief the operator is asked about and its open items then: a newer
  // one may arrive meanwhile, and is unseen.
  const [confirmingComplete, setConfirmingComplete] = useState<{ briefId: string; open: BriefEntry[] } | null>(null)
  const model = useMemo(() => data ? briefModel(data.brief) : null, [data])
  const size = useMemo(() => diff.data ? diffSize(diff.data) : null, [diff.data])

  async function run(work: () => Promise<unknown>, after?: () => void) {
    setBusy(true)
    setActionError(null)
    setNotice(null)
    try {
      await work()
      after?.()
    } catch (cause) {
      setActionError(cause instanceof Error ? cause.message : String(cause))
      void refresh()
    } finally {
      setBusy(false)
      setConfirmingRemove(false)
      setConfirmingComplete(null)
    }
  }

  if (loading && !data) return <LoadingState label="Loading the review brief…" />
  if (error && !data) return <div role="alert" className="m-6 rounded border border-red-900 bg-red-950/40 p-3 text-red-300">{error}</div>
  if (!data || !model) return null

  const brief = data.brief
  const ready = brief.state === "ready"
  const open = ready ? model.open : []
  const label = data.task_id || data.title
  const leave = () => navigate("/review", { state: { left: { loopId: decodedLoopId, label } } })
  const complete = (acknowledgeOpen: string) => run(() => completeReviewBrief(baseUrl, decodedLoopId, acknowledgeOpen), leave)
  const remove = () => run(async () => {
    if (await bulkRemoveReviewBriefs(baseUrl, [decodedLoopId]) === 0) {
      throw new Error("The review loop waits on this brief's items: acknowledge or flag each one, or complete the brief.")
    }
  }, leave)
  const post = () => run(async () => {
    const { posts } = await postReviewBrief(baseUrl, brief.id)
    setNotice(`Posted to ${posts.map((p) => `#${p.pr}`).join(", ")}.`)
  })
  const exportMarkdown = () => run(async () => {
    const text = await reviewBriefMarkdown(baseUrl, brief.id)
    const url = URL.createObjectURL(new Blob([text], { type: "text/markdown" }))
    const link = document.createElement("a")
    link.href = url
    link.download = `review-brief-${brief.id}.md`
    link.click()
    URL.revokeObjectURL(url)
  })
  const askURL = data.agent_author ? undefined : data.prs[data.prs.length - 1]?.url ?? ""
  const showTab = (next: "brief" | "diff") => {
    setView(next)
    if (next === "diff") setDiffOpened(true)
  }

  return (
    <div className="flex h-full min-h-0 min-w-0 flex-1 flex-col bg-lw-ground font-lw text-lw-text">
      <header className="border-b border-lw-line px-4 pt-3 md:px-6 md:pt-4">
        <div className="flex items-start justify-between gap-3">
          <div className="min-w-0">
            <nav aria-label="Breadcrumb" className="flex flex-wrap items-center gap-1.5 text-xs text-lw-text-2">
              <Link to="/review" className="inline-flex items-center gap-1 hover:text-lw-text"><ArrowLeft size={13} /> <span className="hidden sm:inline">Review queue</span><span className="sm:hidden">Queue</span></Link>
              {data.task_id && <><span aria-hidden>/</span><span className="font-mono">{data.task_id}</span></>}
              <span aria-hidden>/</span>
              <span><span className="hidden sm:inline">Brief, revision</span><span className="sm:hidden">Rev</span> {brief.revision}</span>
              {data.loop_state !== "open" && <span className="rounded bg-lw-raised px-1.5 py-0.5 text-[10px] uppercase">loop {data.loop_state}</span>}
              {data.queue_done && <span className="rounded bg-lw-raised px-1.5 py-0.5 text-[10px] uppercase">out of the queue</span>}
            </nav>
            <h1 className="mt-1.5 text-lg font-semibold leading-snug md:text-xl">{data.title}</h1>
          </div>
          <div className="flex shrink-0 items-start gap-1">
            <Dropdown open={menuOpen} onOpenChange={setMenuOpen} minWidth={260}
              trigger={<Button variant="ghost" size="icon-sm" aria-label="More actions" onClick={() => setMenuOpen(!menuOpen)}><MoreHorizontal size={16} /></Button>}>
              {ready && <MenuItem icon={<FileDown size={14} />} label="Export as Markdown" detail="Downloads the brief as a .md file" onClick={() => { setMenuOpen(false); void exportMarkdown() }} />}
              {ready && <MenuItem icon={<Send size={14} />} label="Post to the pull requests" detail="Comments the brief on GitHub as the reviewer App" onClick={() => { setMenuOpen(false); void post() }} />}
              <MenuItem danger icon={<Trash2 size={14} />} label="Remove from the queue" detail="The brief and its review loop stay" onClick={() => { setMenuOpen(false); setConfirmingRemove(true) }} />
            </Dropdown>
            <div className="flex flex-col items-end">
              <Button size="sm" disabled={busy || data.queue_done || !ready}
                onClick={() => open.length > 0 ? setConfirmingComplete({ briefId: brief.id, open }) : void complete("")}>
                {busy ? <Loader2 size={13} className="animate-spin" /> : <Check size={13} />} <span className="hidden sm:inline">Complete review</span><span className="sm:hidden">Complete</span>
              </Button>
              {ready && !data.queue_done && <p className="mt-1 hidden text-[11px] text-lw-text-2 md:block">
                {open.length > 0 ? `${open.length} open ${plural(open.length, "item is", "items are")} acknowledged` : "Takes the brief out of your queue"}
              </p>}
            </div>
          </div>
        </div>
        {data.prs.length > 0 && <ul aria-label="Pull requests" className="mt-2 flex flex-wrap gap-2">
          {data.prs.map((pr) => {
            const status = brief.pull_requests?.[String(pr.number)]
            const inner = <>
              <span className="font-mono text-lw-link">#{pr.number}</span>
              {pr.title && <span className="hidden max-w-[260px] truncate text-lw-text md:inline">{pr.title}</span>}
              {status && <span className={pullToneClass(status.tone)}>{pullText(status)}</span>}
              {pr.url && <ExternalLink size={11} className="shrink-0 text-lw-text-2" />}
            </>
            const chip = "inline-flex max-w-full items-center gap-1.5 rounded-md border border-lw-line bg-lw-surface px-2 py-1 text-xs"
            return <li key={pr.number}>{pr.url ? <a href={pr.url} target="_blank" rel="noreferrer" className={cn(chip, "hover:border-lw-line-strong")}>{inner}</a> : <span className={chip}>{inner}</span>}</li>
          })}
        </ul>}
        {ready && brief.items.length > 0 && <BriefProgress counts={model.counts} className="mt-3" />}
        <div role="tablist" aria-label="Review view" className="mt-3 flex gap-1">
          <button type="button" role="tab" aria-selected={view === "brief"} onClick={() => showTab("brief")}
            className={cn("-mb-px inline-flex items-center gap-2 border-b-2 px-3 pb-2.5 pt-1 text-sm", view === "brief" ? "border-lw-accent font-medium text-lw-text" : "border-transparent text-lw-text-2 hover:text-lw-text")}>
            Brief
            {model.counts.need > 0 && <span className="rounded bg-lw-needs-soft px-1.5 py-px text-[11px] text-lw-needs">{model.counts.need} need you</span>}
          </button>
          <button type="button" role="tab" aria-selected={view === "diff"} onClick={() => showTab("diff")}
            className={cn("-mb-px inline-flex items-center gap-1.5 border-b-2 px-3 pb-2.5 pt-1 text-sm", view === "diff" ? "border-lw-accent font-medium text-lw-text" : "border-transparent text-lw-text-2 hover:text-lw-text")}>
            Changes
            <span className="text-[11px] text-lw-text-2">{data.prs.length} {plural(data.prs.length, "PR", "PRs")}</span>
            {size && <span className="font-mono text-[11px]"><span className="text-lw-live">+{size.add}</span> <span className="text-lw-error">−{size.del}</span></span>}
          </button>
        </div>
      </header>

      {actionError && <InlineNotice variant="error" className="rounded-none border-x-0 border-t-0 px-6 py-2 text-xs">{actionError}</InlineNotice>}
      {notice && <InlineNotice variant="success" className="rounded-none border-x-0 border-t-0 px-6 py-2 text-xs">{notice}</InlineNotice>}
      {data.tour_id && (
        <InlineNotice variant="info" className="rounded-none border-x-0 border-t-0 px-6 py-2 text-xs">
          The task's review tour carries this brief. <Link to={`/review/${encodeURIComponent(data.tour_id)}#brief`} className="text-lw-link hover:underline">Open the tour</Link>
        </InlineNotice>
      )}

      <Dialog open={confirmingRemove} onClose={() => setConfirmingRemove(false)} dismissible={!busy}>
        <DialogPanel className="max-w-sm">
          <DialogHeader><DialogTitle>Remove the brief from the queue?</DialogTitle><DialogClose disabled={busy} /></DialogHeader>
          <DialogBody className="text-sm text-lw-text-2">The brief and its review loop stay, and a later brief comes back to the queue. A brief the loop waits on stays until you work through it.</DialogBody>
          <DialogFooter>
            <Button variant="outline" size="sm" disabled={busy} onClick={() => setConfirmingRemove(false)}>Cancel</Button>
            <Button variant="destructive" size="sm" disabled={busy} onClick={() => void remove()}>Remove</Button>
          </DialogFooter>
        </DialogPanel>
      </Dialog>

      {confirmingComplete && <Dialog open onClose={() => setConfirmingComplete(null)} dismissible={!busy}>
        <DialogPanel className="max-w-md">
          <DialogHeader><DialogTitle>Complete with {confirmingComplete.open.length} open?</DialogTitle><DialogClose disabled={busy} /></DialogHeader>
          <DialogBody className="space-y-3 text-sm text-lw-text">
            <p>{confirmingComplete.open.length === 1 ? "This is marked acknowledged:" : "These are marked acknowledged:"}</p>
            <ul aria-label="Open items" className="divide-y divide-lw-line overflow-hidden rounded-lg border border-lw-line">
              {confirmingComplete.open.map((entry) => (
                <li key={entry.item.id} className="flex gap-2.5 px-3 py-2.5">
                  <OpenItemIcon entry={entry} />
                  <div className="min-w-0">
                    <p><BriefText text={entry.item.title} /></p>
                    {entry.state === "waiting" && <p className="mt-0.5 text-xs text-lw-text-2">Your question stays with it. A late answer still shows on the brief.</p>}
                  </div>
                </li>
              ))}
            </ul>
            <p>The brief leaves your review queue, and the review loop goes on.</p>
          </DialogBody>
          <DialogFooter>
            <Button variant="outline" size="sm" disabled={busy} onClick={() => setConfirmingComplete(null)}>Keep reviewing</Button>
            <Button size="sm" disabled={busy} onClick={() => void complete(confirmingComplete.briefId)}>Acknowledge {confirmingComplete.open.length} and complete</Button>
          </DialogFooter>
        </DialogPanel>
      </Dialog>}

      {view === "brief" && <div className="min-h-0 flex-1 overflow-y-auto">
        <ReviewBriefPanel baseUrl={baseUrl} brief={brief} onChanged={() => void refresh()} withHeader={false} agent={data.agent} askURL={askURL} />
      </div>}
      {view === "diff" && <div className="min-h-0 flex-1 space-y-5 overflow-y-auto p-3 md:p-6">
        {diff.loading && !diff.data && <div className="flex justify-center py-10 text-lw-text-2"><Loader2 className="animate-spin" size={20} /></div>}
        {diff.error && <InlineNotice variant="warning" className="text-xs">{diff.error}</InlineNotice>}
        {diff.data?.map((layer) => <LayerChanges key={layer.pr} layer={layer} />)}
      </div>}
    </div>
  )
}

