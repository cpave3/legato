// An eval's scorecard (LEG-914, DESIGN.md § Measured signals): observed
// variant × scorer, each cell its scored count with the rows that did not
// score beside it, never counted as fails; the cost medians of the same
// rows; the runs shown and not counted; and a table by subject version.
import type { ReactNode } from "react"
import { Link } from "react-router-dom"
import { MIN_N, UNKNOWN_TIER, shortDigest, type EvalScorecard, type ScorecardCell, type ScorecardMedian, type ScorecardRow, type ScorecardScorer, type ScorecardShadowReviews, type ScorecardVersion } from "../../lib/evalScorecard"
import { formatSeconds } from "../../lib/workflowView"
import { cn } from "../../lib/utils"

const tableFrame = "overflow-x-auto rounded-xl border border-lw-line bg-lw-surface"
const table = "w-full border-collapse text-left text-body-dense"
const head = "border-b border-lw-line px-3 py-2 align-bottom text-xs font-medium text-lw-text-2"
const data = "border-b border-lw-line px-3 py-2 align-top last:border-b-0"

const percent = (rate: number) => `${Math.round(rate * 100)}%`

// scoreValue is a cell's headline: its pass rate, else a ratio's or an
// amount's mean, else its most given label.
function scoreValue(cell: ScorecardCell, scorer: ScorecardScorer): ReactNode {
  if (cell.pass_rate !== null) return <>{percent(cell.pass_rate)} <span className="text-xs text-lw-text-2">{cell.passed} of {cell.passed + cell.failed}</span></>
  if (cell.mean !== null) {
    const mean = scorer.type === "ratio" ? percent(cell.mean) : `${Number(cell.mean.toFixed(2))}${scorer.unit ? ` ${scorer.unit}` : ""}`
    return <>{mean} <span className="text-xs text-lw-text-2">mean of {cell.n}</span></>
  }
  const labels = Object.entries(cell.labels ?? {}).sort((a, b) => b[1] - a[1])
  if (labels.length > 0) return labels.map(([label, n]) => `${label} ${n}`).join(", ")
  return cell.n > 0 ? `${cell.n} scored` : "No scores"
}

// Apart are the rows that did not score, each named: never a fail.
function Apart({ cell }: { cell: ScorecardCell }) {
  const parts = ([["pending", cell.pending], ["unknown", cell.unknown], [cell.errors === 1 ? "error" : "errors", cell.errors], ["skipped", cell.skipped]] as const)
    .filter(([, n]) => n > 0)
  if (parts.length === 0) return null
  return <ul className="m-0 flex list-none flex-wrap gap-x-2 p-0 text-xs text-lw-text-2">
    {parts.map(([word, n]) => <li key={word}>{n} {word}</li>)}
  </ul>
}

export function ScoreCell({ cell, scorer }: { cell: ScorecardCell; scorer: ScorecardScorer }) {
  return <td data-testid={`cell-${cell.scorer}`} data-thin={cell.thin ? "true" : undefined}
    title={cell.thin ? `n ${cell.n}: fewer than ${MIN_N} scores` : `n ${cell.n}`}
    className={cn(data, "font-lw-mono tabular-nums", cell.thin ? "text-lw-text-2" : "text-lw-text")}>
    <div>{scoreValue(cell, scorer)}</div>
    {cell.thin && <div className="font-lw text-xs text-lw-text-2">n {cell.n}, fewer than {MIN_N} scores</div>}
    <Apart cell={cell} />
  </td>
}

function ScorerHead({ scorer }: { scorer: ScorecardScorer }) {
  return <th scope="col" className={head}>
    <div className="text-lw-text">{scorer.name}</div>
    <div className="font-normal">{scorer.kind}{scorer.at ? `, ${scorer.at}` : ""}</div>
    <div className="font-lw-mono font-normal" title={scorer.digest}>{shortDigest(scorer.digest)}</div>
  </th>
}

// VariantHead is a row's observed variant, with the names its trials were
// assigned beside it, and what a ? tier means: an agent started before
// Legato recorded tiers (LEG-924).
function VariantHead({ row }: { row: ScorecardRow }) {
  const assigned = row.assigned ?? []
  const tierUnknown = (row.variant.tier ?? "").split("+").includes(UNKNOWN_TIER)
  return <th scope="row" className={cn(data, "min-w-44 font-normal")}>
    <div className={row.variant.observed ? "text-lw-text" : "text-lw-text-2"}>{row.variant.label}</div>
    <div className="text-xs text-lw-text-2">{row.runs} {row.runs === 1 ? "run" : "runs"}{assigned.length > 0 && <>, assigned {assigned.join(", ")}</>}</div>
    {tierUnknown && <div className="text-xs text-lw-text-2" title="Started before Legato recorded each agent's tier">? tier not recorded</div>}
  </th>
}

// ScorecardTable is observed variant × scorer, with every variant together
// at its foot.
export function ScorecardTable({ card }: { card: EvalScorecard }) {
  const rows = [...card.rows, ...(card.rows.length > 1 ? [card.totals] : [])]
  return <div className={tableFrame}>
    <table aria-label="Scorecard" className={table}>
      <thead><tr><th scope="col" className={head}>Observed variant</th>{card.scorers.map(scorer => <ScorerHead key={scorer.name} scorer={scorer} />)}</tr></thead>
      <tbody>
        {rows.map(row => <tr key={row.variant.label} aria-label={row.variant.label}>
          <VariantHead row={row} />
          {card.scorers.map((scorer, i) => <ScoreCell key={scorer.name} scorer={scorer} cell={row.cells[i]} />)}
        </tr>)}
      </tbody>
    </table>
  </div>
}

// Median is one cost: its median over the runs that captured it, or why
// there is none. An unknown is never shown as 0.
function Median({ median, show, id }: { median: ScorecardMedian; show: (value: number) => string; id: string }) {
  if (median.value === null) return <td data-testid={`cost-${id}`} className={cn(data, "text-xs text-lw-text-2")}>Not captured</td>
  const some = median.n < median.of
  return <td className={cn(data, "font-lw-mono tabular-nums")}>
    <div data-testid={`cost-${id}`}>{show(median.value)}</div>
    {some && <div className="font-lw text-xs text-lw-text-2">{median.n} of {median.of} runs{median.partial > 0 ? `, ${median.partial} partial` : ""}</div>}
  </td>
}

const costs: { id: string; label: string; key: keyof ScorecardRow["cost"]; show: (value: number) => string }[] = [
  { id: "wall", label: "Wall time", key: "wall_s", show: formatSeconds },
  { id: "working", label: "Working time", key: "working_s", show: formatSeconds },
  { id: "tokens", label: "Tokens", key: "tokens", show: value => Math.round(value).toLocaleString() },
  { id: "cost", label: "Cost", key: "cost_usd", show: value => `$${value.toFixed(2)}` },
  { id: "tool-calls", label: "Tool calls", key: "tool_calls", show: value => String(Math.round(value)) },
  { id: "retries", label: "Retries", key: "retries", show: value => String(value) },
]

// CostTable is the cost medians of each row's runs, read from their traces.
export function CostTable({ card }: { card: EvalScorecard }) {
  const rows = [...card.rows, ...(card.rows.length > 1 ? [card.totals] : [])]
  return <div className={tableFrame}>
    <table aria-label="Cost medians" className={table}>
      <thead><tr><th scope="col" className={head}>Observed variant</th>{costs.map(c => <th key={c.id} scope="col" className={head}>{c.label}</th>)}</tr></thead>
      <tbody>
        {rows.map(row => <tr key={row.variant.label} aria-label={row.variant.label}>
          <VariantHead row={row} />
          {costs.map(c => <Median key={c.id} id={c.id} median={row.cost[c.key]} show={c.show} />)}
        </tr>)}
      </tbody>
    </table>
  </div>
}

const shadowLabels: [keyof ScorecardShadowReviews["counts"], string][] = [
  ["confirmed_by_reviewer", "confirmed by the reviewer"], ["fixed_by_author", "fixed by the author"],
  ["raised_by_person", "raised by a person"], ["unconfirmed", "unconfirmed"],
]

// Rate is a share with the counts it is of, or why there is none.
function Rate({ rate, n, of, unit, none, id }: { rate: number | null; n: number; of: number; unit: string; none: string; id: string }) {
  if (rate === null) return <td data-testid={id} className={cn(data, "text-xs text-lw-text-2")}>Not applicable: {none}</td>
  return <td data-testid={id} className={cn(data, "font-lw-mono tabular-nums")}>
    <div>{percent(rate)}</div>
    <div className="font-lw text-xs text-lw-text-2">{n} of {of} {unit}</div>
  </td>
}

// ShadowReviewTable is an eval of review-loop's shadow reviews (LEG-1093,
// LEG-1094): a row per variant (each a review preset), what share of its
// findings something confirmed, what share of the real loops' findings it
// matched, and its findings by label. Fewer than MIN_N shadow reviews is
// dimmed and said in words.
export function ShadowReviewTable({ rows }: { rows: ScorecardShadowReviews[] }) {
  return <div className={tableFrame}>
    <table aria-label="Shadow reviews" className={table}>
      <thead><tr>
        <th scope="col" className={head}>Variant</th><th scope="col" className={head}>Confirmed</th>
        <th scope="col" className={head}>Recall</th><th scope="col" className={head}>Shadow findings</th>
      </tr></thead>
      <tbody>
        {rows.map(row => {
          const c = row.counts
          const found = c.confirmed_by_reviewer + c.fixed_by_author + c.raised_by_person + c.unconfirmed
          return <tr key={row.variant} aria-label={row.variant} data-thin={row.thin ? "true" : undefined} className={row.thin ? "text-lw-text-2" : undefined}>
            <th scope="row" className={cn(data, "min-w-44 font-normal")}>
              <div className={row.thin ? "text-lw-text-2" : "text-lw-text"}>{row.variant}</div>
              {row.preset && <div className="text-xs text-lw-text-2">preset {row.preset}</div>}
              <div className="text-xs text-lw-text-2">{row.reviews} {row.reviews === 1 ? "shadow review" : "shadow reviews"}{row.thin ? `, fewer than ${MIN_N}` : ""}</div>
            </th>
            <Rate id="shadow-confirmed" rate={row.confirmed} n={found - c.unconfirmed} of={found} unit="findings" none="no shadow findings" />
            <Rate id="shadow-recall" rate={row.recall} n={c.matched} of={c.matched + c.missed} unit="real findings" none="no real findings" />
            <td data-testid="shadow-labels" className={cn(data, "text-xs")}>
              <ul className="m-0 list-none p-0">
                {shadowLabels.map(([key, words]) => <li key={key}><span className="font-lw-mono tabular-nums">{c[key]}</span> {words}</li>)}
              </ul>
            </td>
          </tr>
        })}
      </tbody>
    </table>
  </div>
}

// NotCounted are the runs shown and not counted: a mixed trial (with the
// steps that started agents outside its variant), an unscored one, or one
// whose observed variant is not the one assigned.
export function NotCounted({ card }: { card: EvalScorecard }) {
  if (card.not_counted.length === 0) return null
  return <section aria-label="Not counted" className="flex flex-col gap-2">
    <h3 className="m-0 text-sm font-semibold">Not counted <span className="font-normal tabular-nums text-lw-text-2">{card.not_counted.length}</span></h3>
    <ul className="m-0 flex list-none flex-col gap-1 p-0 text-body-dense">
      {card.not_counted.map(note => <li key={note.run_id} className="flex flex-wrap items-baseline gap-x-2">
        <Link to={`/workflows/runs/${encodeURIComponent(note.run_id)}`} className="font-lw-mono text-xs text-lw-link hover:underline">{note.run_id}</Link>
        <span className="text-lw-text">{note.reason}</span>
        <span className="text-xs text-lw-text-2">observed {note.observed}{note.assigned ? `, assigned ${note.assigned}` : ""}</span>
      </li>)}
    </ul>
  </section>
}

// VersionTable is the scores by subject version, every variant together,
// the newest first; picking one shows its scorecard.
export function VersionTable({ card, onPick }: { card: EvalScorecard; onPick: (digest: string) => void }) {
  return <div className={tableFrame}>
    <table aria-label="By subject version" className={table}>
      <thead><tr>
        <th scope="col" className={head}>Subject version</th><th scope="col" className={head}>Runs</th><th scope="col" className={head}>Last run</th>
        {card.scorers.map(scorer => <th key={scorer.name} scope="col" className={head}>{scorer.name}</th>)}
      </tr></thead>
      <tbody>
        {card.versions.map((version: ScorecardVersion) => <tr key={version.subject_digest} aria-label={shortDigest(version.subject_digest)}
          className={version.subject_digest === card.subject_digest ? "bg-lw-selected" : undefined}>
          <th scope="row" className={cn(data, "font-normal")}>
            <button type="button" onClick={() => onPick(version.subject_digest)} title={version.subject_digest}
              className="font-lw-mono text-xs text-lw-link hover:underline" aria-current={version.subject_digest === card.subject_digest ? "true" : undefined}>{shortDigest(version.subject_digest)}</button>
          </th>
          <td className={cn(data, "font-lw-mono tabular-nums")}>{version.runs}</td>
          <td className={cn(data, "text-xs text-lw-text-2")} title={`${version.first_at} to ${version.last_at} UTC`}>{version.last_at.slice(0, 10)}</td>
          {card.scorers.map((scorer, i) => <ScoreCell key={scorer.name} scorer={scorer} cell={version.cells[i]} />)}
        </tr>)}
      </tbody>
    </table>
  </div>
}
