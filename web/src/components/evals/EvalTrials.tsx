// An eval's recent trials (LEG-914): each trial it started or changed, the
// newest first, with its mode, variant, state, the reason it was skipped
// or not scored, and its run; Cancel beside a pending or running one, and
// Release beside one a budget holds.
import { useState } from "react"
import { Link } from "react-router-dom"
import { trialCancellable, trialReleasable, type EvalTrial } from "../../lib/evalScorecard"
import { trialReason } from "../../lib/evalTrials"
import { Button } from "../ui/Button"
import { Chip, type ChipTone } from "../ui/Chip"
import { Dialog, DialogBody, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "../ui/Dialog"
import { EmptyLine, ListRow, ListRows, ListSection } from "../shell/ListParts"

const states: Record<string, { label: string; tone: ChipTone }> = {
  pending: { label: "Pending", tone: "idle" },
  applied: { label: "Applied", tone: "done" },
  mixed: { label: "Mixed", tone: "needs" },
  skipped: { label: "Skipped", tone: "needs" },
  unscored: { label: "Unscored", tone: "error" },
}

// onCancel cancels one trial; the caller reports how it went.
type CancelTrial = (trial: EvalTrial) => Promise<void>

function TrialRow({ trial, now, onCancel, onRelease }: { trial: EvalTrial; now: number; onCancel?: (trial: EvalTrial) => void; onRelease?: CancelTrial }) {
  const state = states[trial.status] ?? { label: trial.status, tone: "idle" as ChipTone }
  const minutes = Math.max(0, Math.round((now - trial.created_ms) / 60_000))
  const when = minutes < 1 ? "just now" : minutes < 60 ? `${minutes}m ago` : minutes < 1440 ? `${Math.floor(minutes / 60)}h ago` : `${Math.floor(minutes / 1440)}d ago`
  return <ListRow label={trial.id}
    meta={<><Chip>{trial.mode}</Chip><Chip tone={state.tone}>{state.label}</Chip>{trial.stage && <Chip>Stage {trial.stage}</Chip>}{trial.over_budget && <Chip>Over budget</Chip>}<span title={new Date(trial.created_ms).toLocaleString()}>{when}</span></>}
    title={trial.case ? <>{trial.case} · {trial.variant || "no variant"} · repeat {trial.repeat}</> : <>Variant {trial.variant}</>}
    summary={trial.reason && <ReasonLine reason={trial.reason} />}
    actions={<TrialActions trial={trial} onCancel={onCancel} onRelease={onRelease} />}
    footer={trial.primary_run_id && <p className="m-0 px-4 pb-3 text-xs text-lw-text-2">Beside <Link to={`/workflows/runs/${encodeURIComponent(trial.primary_run_id)}`} className="font-lw-mono text-lw-link hover:underline">{trial.primary_run_id}</Link></p>} />
}

// TrialActions are a trial's run link, its Release while a budget holds
// it, and, while it is pending or running, its Cancel.
function TrialActions({ trial, onCancel, onRelease }: { trial: EvalTrial; onCancel?: (trial: EvalTrial) => void; onRelease?: CancelTrial }) {
  const cancel = onCancel && trialCancellable(trial)
  const release = onRelease && trialReleasable(trial)
  const [releasing, setReleasing] = useState(false)
  if (!trial.run_id && !cancel && !release) return null
  const doRelease = async () => {
    setReleasing(true)
    try {
      await onRelease?.(trial)
    } finally {
      setReleasing(false)
    }
  }
  return <div className="flex items-center gap-2 px-4">
    {trial.run_id && <Link to={`/workflows/runs/${encodeURIComponent(trial.run_id)}`} className="font-lw-mono text-xs text-lw-link hover:underline">Run {trial.run_id}</Link>}
    {release && <Button type="button" variant="outline" size="sm" aria-label={`Release trial ${trial.id}`} disabled={releasing} aria-busy={releasing}
      title="Start it whatever the eval's own budget says; evals.budgets, the global caps and meter_ceiling still apply" onClick={() => void doRelease()}>Release</Button>}
    {cancel && <Button type="button" variant="danger-outline" size="sm" aria-label={`Cancel trial ${trial.id}`} onClick={() => onCancel(trial)}>Cancel</Button>}
  </div>
}

// ReasonLine says why a trial was skipped, waits or was not scored, in
// words, with its code and details after them (LEG-923).
function ReasonLine({ reason }: { reason: string }) {
  const { words, code, details } = trialReason(reason)
  if (!words) return <span className="font-lw-mono text-xs">{reason}</span>
  return <span>{words}{details && <>: {details}</>} <span className="font-lw-mono text-xs text-lw-faint">{code}</span></span>
}

export function EvalTrials({ trials, error, now, onCancel, onRelease }: { trials: EvalTrial[] | null; error: string | null; now: number; onCancel?: CancelTrial; onRelease?: CancelTrial }) {
  const list = trials ?? []
  const [asking, setAsking] = useState<EvalTrial | null>(null)
  return <ListSection title="Recent trials" count={list.length} aside="Newest first">
    {error && <EmptyLine>Could not read the trials: {error}</EmptyLine>}
    {!error && list.length === 0 && <EmptyLine>No trials yet. A live eval scores its subject's runs without trials; shadow, rotate and pure evals make them.</EmptyLine>}
    {list.length > 0 && <ListRows label="Recent trials">{list.map(trial => <TrialRow key={trial.id} trial={trial} now={now} onCancel={onCancel && setAsking} onRelease={onRelease} />)}</ListRows>}
    {asking && onCancel && <CancelDialog trial={asking} onCancel={onCancel} onClose={() => setAsking(null)} />}
  </ListSection>
}

// CancelDialog says what cancelling a trial does before it does it.
function CancelDialog({ trial, onCancel, onClose }: { trial: EvalTrial; onCancel: CancelTrial; onClose: () => void }) {
  const [busy, setBusy] = useState(false)
  const pending = trial.status === "pending"
  const cancel = async () => {
    setBusy(true)
    try {
      await onCancel(trial)
    } finally {
      setBusy(false)
      onClose()
    }
  }
  return <Dialog open onClose={onClose}>
    <DialogPanel className="max-w-sm">
      <DialogHeader><DialogTitle>Cancel trial {trial.id}</DialogTitle></DialogHeader>
      <DialogBody className="flex flex-col gap-2 text-sm text-lw-text">
        {pending
          ? <p className="m-0">It is skipped as cancelled and never starts.</p>
          : <p className="m-0">Its run is cancelled, and the trial ends unscored as cancelled, so it never counts on the scorecard. Its fixture is removed.</p>}
        <p className="m-0 text-lw-text-2">The eval's other trials go on. To stop them all, run legato eval cancel {trial.eval}.</p>
      </DialogBody>
      <DialogFooter>
        <Button type="button" variant="ghost" size="sm" onClick={onClose}>Keep it</Button>
        <Button type="button" variant="danger-outline" size="sm" disabled={busy} aria-busy={busy} onClick={() => void cancel()}>Cancel trial</Button>
      </DialogFooter>
    </DialogPanel>
  </Dialog>
}
