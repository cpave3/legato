// The Evals card on a workflow's page (LEG-914), folded at first: the evals
// that measure the workflow, each a link to its page with its scorers'
// pass rates over the newest version's last 30 days, every variant
// together. Read only while the card is open, and again whenever any
// process scores the eval (eval_scores_changed).
import { Link } from "react-router-dom"
import { useNow } from "../../hooks/useNow"
import { useEvalScorecard } from "../../hooks/useEvalPage"
import type { EvalSummary } from "../../lib/evals"
import type { ScorecardCell } from "../../lib/evalScorecard"
import { cn } from "../../lib/utils"

function since(now: number): string {
  const day = new Date(now)
  day.setDate(day.getDate() - 30)
  return `${day.getFullYear()}-${String(day.getMonth() + 1).padStart(2, "0")}-${String(day.getDate()).padStart(2, "0")}`
}

function headline(cell: ScorecardCell): string {
  if (cell.pass_rate !== null) return `${Math.round(cell.pass_rate * 100)}% of ${cell.passed + cell.failed}`
  if (cell.n > 0) return `${cell.n} scored`
  const apart = cell.unknown + cell.errors + cell.pending + cell.skipped
  return apart > 0 ? `${apart} not scored` : "no scores"
}

function EvalScores({ item }: { item: EvalSummary }) {
  const now = useNow(60 * 60_000)
  const card = useEvalScorecard(item.name, { subject_digest: "newest", since: since(now) })
  if (card.error) return <p className="m-0 text-xs text-lw-error">Could not read its scores: {card.error}</p>
  if (!card.data) return <p className="m-0 text-xs text-lw-text-2">Reading its scores…</p>
  const { totals, scorers } = card.data
  if (totals.runs === 0) return <p className="m-0 text-xs text-lw-text-2">No scored runs in the last 30 days</p>
  return <ul aria-label={`Scores of ${item.name}`} className="m-0 flex list-none flex-col gap-0.5 p-0 text-xs">
    {scorers.map((scorer, i) => {
      const cell = totals.cells[i]
      return <li key={scorer.name} className="flex items-baseline gap-2">
        <span className="min-w-0 flex-1 truncate text-lw-text-2">{scorer.name}</span>
        <span className={cn("font-lw-mono tabular-nums", cell.thin ? "text-lw-text-2" : "text-lw-text")}>{headline(cell)}</span>
      </li>
    })}
  </ul>
}

export function WorkflowEvals({ evals }: { evals: EvalSummary[] }) {
  return <ul aria-label="Evals of this workflow" className="m-0 flex list-none flex-col gap-2 px-4 pb-3 pt-0">
    {evals.map(item => <li key={item.name} className="flex flex-col gap-1">
      <Link to={`/workflows/evals/${encodeURIComponent(item.name)}`} className="text-body-dense text-lw-link hover:underline">{item.name}</Link>
      {item.valid ? <EvalScores item={item} /> : <p className="m-0 text-xs text-lw-needs">Does not load</p>}
    </li>)}
  </ul>
}
