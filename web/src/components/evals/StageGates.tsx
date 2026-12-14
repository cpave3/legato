// A staged eval's gates (the eval page): for each run of the eval, each
// later stage's gate as decided when the stage before it ended, with every
// variant of that stage, whether it went on, the means the gate read, and
// why a variant was dropped (or why the baseline went on regardless).
import type { GateVerdict, ScorecardGate } from "../../lib/evalScorecard"
import { Chip } from "../ui/Chip"
import { ListSection } from "../shell/ListParts"

const formatMean = (value: number | null | undefined) => value == null ? "none" : String(Math.round(value * 1000) / 1000)

function VerdictRow({ verdict }: { verdict: GateVerdict }) {
  const means = Object.entries(verdict.means ?? {})
  return <li aria-label={verdict.variant} className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
    <span className="font-medium text-lw-text">{verdict.variant || "no variant"}</span>
    {verdict.passed ? <Chip tone="done">Went on</Chip> : <Chip tone="needs">Dropped</Chip>}
    {verdict.baseline && <Chip>Baseline</Chip>}
    {means.map(([scorer, mean]) => <span key={scorer} className="text-xs text-lw-text-2 tabular-nums">{scorer} {formatMean(mean)} (n {verdict.n?.[scorer] ?? 0})</span>)}
    {verdict.reason && <span className="text-xs text-lw-text-2">{verdict.reason}</span>}
  </li>
}

export function StageGates({ gates }: { gates: ScorecardGate[] }) {
  if (gates.length === 0) return null
  return <ListSection title="Stage gates" count={gates.length} aside="Newest first; the baseline always goes on">
    <ul className="m-0 flex list-none flex-col gap-4 p-0 text-body-dense">
      {gates.map(gate => <li key={`${gate.due_at}/${gate.stage}`} aria-label={`Gate of ${gate.stage}`} className="flex flex-col gap-2">
        <p className="m-0 text-sm"><span className="font-semibold">{gate.stage}</span> after {gate.after}
          <span className="text-xs text-lw-text-2" title={gate.due_at}> · decided {new Date(gate.decided_ms).toLocaleString()}</span></p>
        <ul className="m-0 flex list-none flex-col gap-1 p-0 pl-3">
          {gate.verdicts.map(verdict => <VerdictRow key={verdict.variant} verdict={verdict} />)}
        </ul>
      </li>)}
    </ul>
  </ListSection>
}
