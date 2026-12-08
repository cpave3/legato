// An eval's recent trials (LEG-914): each trial it started or changed, the
// newest first, with its mode, variant, state, the reason it was skipped
// or not scored, and its run.
import { Link } from "react-router-dom"
import type { EvalTrial } from "../../lib/evalScorecard"
import { trialReason } from "../../lib/evalTrials"
import { Chip, type ChipTone } from "../ui/Chip"
import { EmptyLine, ListRow, ListRows, ListSection } from "../shell/ListParts"

const states: Record<string, { label: string; tone: ChipTone }> = {
  pending: { label: "Pending", tone: "idle" },
  applied: { label: "Applied", tone: "done" },
  mixed: { label: "Mixed", tone: "needs" },
  skipped: { label: "Skipped", tone: "needs" },
  unscored: { label: "Unscored", tone: "error" },
}

function TrialRow({ trial, now }: { trial: EvalTrial; now: number }) {
  const state = states[trial.status] ?? { label: trial.status, tone: "idle" as ChipTone }
  const minutes = Math.max(0, Math.round((now - trial.created_ms) / 60_000))
  const when = minutes < 1 ? "just now" : minutes < 60 ? `${minutes}m ago` : minutes < 1440 ? `${Math.floor(minutes / 60)}h ago` : `${Math.floor(minutes / 1440)}d ago`
  return <ListRow label={trial.id}
    meta={<><Chip>{trial.mode}</Chip><Chip tone={state.tone}>{state.label}</Chip><span title={new Date(trial.created_ms).toLocaleString()}>{when}</span></>}
    title={trial.case ? <>{trial.case} · {trial.variant || "no variant"} · repeat {trial.repeat}</> : <>Variant {trial.variant}</>}
    summary={trial.reason && <ReasonLine reason={trial.reason} />}
    actions={trial.run_id && <Link to={`/workflows/runs/${encodeURIComponent(trial.run_id)}`} className="px-4 font-lw-mono text-xs text-lw-link hover:underline">Run {trial.run_id}</Link>}
    footer={trial.primary_run_id && <p className="m-0 px-4 pb-3 text-xs text-lw-text-2">Beside <Link to={`/workflows/runs/${encodeURIComponent(trial.primary_run_id)}`} className="font-lw-mono text-lw-link hover:underline">{trial.primary_run_id}</Link></p>} />
}

// ReasonLine says why a trial was skipped, waits or was not scored, in
// words, with its code and details after them (LEG-923).
function ReasonLine({ reason }: { reason: string }) {
  const { words, code, details } = trialReason(reason)
  if (!words) return <span className="font-lw-mono text-xs">{reason}</span>
  return <span>{words}{details && <>: {details}</>} <span className="font-lw-mono text-xs text-lw-faint">{code}</span></span>
}

export function EvalTrials({ trials, error, now }: { trials: EvalTrial[] | null; error: string | null; now: number }) {
  const list = trials ?? []
  return <ListSection title="Recent trials" count={list.length} aside="Newest first">
    {error && <EmptyLine>Could not read the trials: {error}</EmptyLine>}
    {!error && list.length === 0 && <EmptyLine>No trials yet. A live eval scores its subject's runs without trials; shadow, rotate and pure evals make them.</EmptyLine>}
    {list.length > 0 && <ListRows label="Recent trials">{list.map(trial => <TrialRow key={trial.id} trial={trial} now={now} />)}</ListRows>}
  </ListSection>
}
