import { useQuery } from "@tanstack/react-query"
import { useServer } from "../hooks/useServer"
import { queryKeys } from "../lib/query"
import { fetchReviewShadows, type ReviewShadowComparison, type ReviewShadowFinding, type ReviewShadowPassView, type ReviewShadowSide } from "../lib/workflow"
import { formatSeconds } from "../lib/workflowView"
import { cn } from "../lib/utils"

// Shadow reviews on a real loop's run page (LEG-1094): for each pass, the
// real review beside each shadow review's pass of it (GET
// /api/review-loops/{loop}/shadows), their verdicts, blocking findings and
// costs, then their findings in rows, matched by overlapping lines. A
// skipped shadow pass says why; an unknown cost says so in words, never 0
// (DESIGN.md § Measured signals). See docs/ai/web-ui.md, the run page under
// Workflows.

const tableFrame = "overflow-x-auto rounded-xl border border-lw-line bg-lw-surface"
const head = "border-b border-lw-line px-3 py-2 align-bottom text-xs font-medium text-lw-text-2"
const cell = "border-b border-lw-line px-3 py-2 align-top"
const rowHead = cn(cell, "w-28 text-xs font-medium text-lw-text-2")
const mono = "font-lw-mono tabular-nums text-lw-text"

const verdictWords: Record<string, string> = { clean: "Clean", changes: "Changes requested" }
const stateWords: Record<string, string> = {
  starting: "Starting", reviewing: "Reviewing", captured: "Captured", posting: "Posting", posted: "Posted",
  discarded: "Discarded", unable: "Unable to review", skipped: "Skipped", failed: "Failed",
}

// passed says the side never reviewed: no shadow pass, or one skipped.
function passed(side: ReviewShadowSide): string {
  if (!side.state) return "no shadow pass"
  return side.state === "skipped" ? "skipped" : ""
}

// verdictOf is a side's verdict, or what it is instead: the shadow pass's
// state, with why it was skipped or failed.
function verdictOf(side: ReviewShadowSide): string {
  if (!side.state) return "No shadow pass"
  if (side.verdict) return verdictWords[side.verdict] ?? side.verdict
  const state = stateWords[side.state] ?? side.state
  return side.reason ? `${state}: ${side.reason}` : state
}

// unknown says why a cost has no value.
function unknown(side: ReviewShadowSide): string {
  const never = passed(side)
  if (never) return `Not applicable: ${never}`
  return side.state === "starting" || side.state === "reviewing" ? "Not ended" : "Not captured"
}

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`

const facts: { label: string; show: (side: ReviewShadowSide) => string; measured?: boolean }[] = [
  { label: "Verdict", show: verdictOf },
  { label: "Blocking", show: side => passed(side) ? `Not applicable: ${passed(side)}` : `${side.blocking} of ${plural(side.findings, "finding", "findings")}` },
  { label: "Tokens", measured: true, show: side => side.tokens === null ? unknown(side) : side.tokens.toLocaleString("en-US") },
  { label: "Wall time", measured: true, show: side => side.wall_s === null ? unknown(side) : formatSeconds(side.wall_s) },
  { label: "Prompt", measured: true, show: side => side.prompt_chars === null ? unknown(side) : plural(side.prompt_chars, "character", "characters") },
]

// placeOf is where a finding is: its pull request, path and lines.
function placeOf(f: ReviewShadowFinding): string {
  if (!f.path) return `#${f.pr}`
  const lines = !f.end ? "" : f.start && f.start !== f.end ? `:${f.start}–${f.end}` : `:${f.end}`
  return `#${f.pr} ${f.path}${lines}`
}

const severityWords: Record<string, string> = { blocking: "Blocking", nit: "Nit" }

function Finding({ finding }: { finding: ReviewShadowFinding | null }) {
  if (!finding) return <td className={cn(cell, "text-xs text-lw-text-2")}>Nothing on these lines</td>
  return <td className={cell}>
    <div className="text-lw-text">{finding.title}</div>
    <div className="flex flex-wrap items-baseline gap-x-1.5 text-xs text-lw-text-2">
      <span>{severityWords[finding.severity] ?? finding.severity}</span>
      <span className="font-lw-mono">{placeOf(finding)}</span>
    </div>
  </td>
}

function PassTable({ view, columns }: { view: ReviewShadowPassView; columns: ReviewShadowComparison["shadows"] }) {
  const sides = [view.real, ...view.shadows]
  return <div className={tableFrame}>
    <table aria-label={`Pass ${view.pass}`} className="w-full border-collapse text-left text-body-dense">
      <thead><tr>
        <th scope="col" className={head}>Pass {view.pass}</th>
        <th scope="col" className={head}><div className="text-lw-text">Real review</div></th>
        {columns.map(c => <th key={`${c.eval}/${c.variant}`} scope="col" className={head}>
          <div className="text-lw-text">{c.variant}</div>
          <div className="font-normal">{c.eval}{c.preset ? `, preset ${c.preset}` : ""}</div>
        </th>)}
      </tr></thead>
      <tbody>
        {facts.map(fact => <tr key={fact.label} aria-label={fact.label}>
          <th scope="row" className={rowHead}>{fact.label}</th>
          {sides.map((side, i) => {
            const text = fact.show(side)
            const known = !fact.measured || !/^Not /.test(text)
            return <td key={i} className={cn(cell, fact.measured && known ? mono : known ? "text-lw-text" : "text-xs text-lw-text-2")}>{text}</td>
          })}
        </tr>)}
      </tbody>
      <tbody aria-label="Findings">
        {view.rows.map((row, i) => <tr key={row.real?.id ?? `shadow-${i}`}>
          <th scope="row" className={rowHead}>{i === 0 ? "Findings" : ""}</th>
          <Finding finding={row.real} />
          {row.shadows.map((f, c) => <Finding key={c} finding={f} />)}
        </tr>)}
      </tbody>
    </table>
  </div>
}

// ReviewShadowReviews is the "Shadow reviews" section of a loop that some
// shadow review rides; open says the loop still runs, so it reads again.
export function ReviewShadowReviews({ loopId, open }: { loopId: string; open: boolean }) {
  const { baseUrl } = useServer()
  const { data, error, isPending } = useQuery({ queryKey: queryKeys.reviewShadows(baseUrl, loopId), queryFn: () => fetchReviewShadows(baseUrl, loopId),
    refetchInterval: open ? 15_000 : false })
  return <section aria-label="Shadow reviews" className="space-y-2 pt-1">
    <h4 className="text-sm font-semibold text-lw-text">Shadow reviews</h4>
    {error ? <p role="alert" className="text-lw-error">Could not read the shadow reviews: {error instanceof Error ? error.message : String(error)}</p>
      : isPending || !data ? <p role="status">Reading the shadow reviews…</p>
      : data.passes.length === 0 ? <p>No shadow pass yet.</p>
      : <>
        <p className="text-xs text-lw-text-2">Each pass's real review beside the shadow passes of it; findings on overlapping lines share a row. A shadow pass posts nothing.</p>
        {data.passes.map(view => <PassTable key={view.pass} view={view} columns={data.shadows} />)}
      </>}
  </section>
}
