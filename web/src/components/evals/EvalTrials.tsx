// An eval's recent trials (LEG-914): each trial it started or changed, the
// newest first, with its mode, variant, state, the reason it was skipped
// or not scored, and its run.
import { Link } from "react-router-dom"
import type { EvalTrial } from "../../lib/evalScorecard"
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
    title={<>Variant {trial.variant}</>}
    summary={trial.reason && <span className="text-lw-text-2">{trial.reason}</span>}
    actions={trial.run_id && <Link to={`/workflows/runs/${encodeURIComponent(trial.run_id)}`} className="px-4 font-lw-mono text-xs text-lw-link hover:underline">Run {trial.run_id}</Link>} />
}

export function EvalTrials({ trials, error, now }: { trials: EvalTrial[] | null; error: string | null; now: number }) {
  const list = trials ?? []
  return <ListSection title="Recent trials" count={list.length} aside="Newest first">
    {error && <EmptyLine>Could not read the trials: {error}</EmptyLine>}
    {!error && list.length === 0 && <EmptyLine>No trials yet. A live eval scores its subject's runs without trials; shadow, rotate and pure evals make them.</EmptyLine>}
    {list.length > 0 && <ListRows label="Recent trials">{list.map(trial => <TrialRow key={trial.id} trial={trial} now={now} />)}</ListRows>}
  </ListSection>
}
