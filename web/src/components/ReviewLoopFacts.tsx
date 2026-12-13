import type { ReviewAuthorAway, ReviewLoopFix, ReviewRunDetails, ReviewRunLayer, ReviewStewardView } from "../lib/workflow"
import { ago } from "../lib/workflowView"
import { authorAwayWords, fixWords } from "../lib/shipping"
import { layerStatus } from "../lib/pullStatus"
import { PullState } from "./PullState"
import { PresetLine, ReviewPassesGiven } from "./ReviewPassesGiven"
import { ReviewScopeDisclosure } from "./ReviewScopePreview"
import { ReviewShadowReviews } from "./ReviewShadowReviews"

// What the run page says of a review loop (spec LEG-559 stories 11, 12, 20;
// LEG-594): its pass and findings, the reviewer, each pull request's state
// (and, while open, where it stands), the steward while it watches,
// that legato-reviews' approval still stands, the review preset with what
// each pass was given (LEG-1076), and, while the loop is open, the scope
// preview of its next pass (LEG-1078), and the shadow reviews riding it
// beside its passes (LEG-1094). See docs/ai/web-ui.md, the
// run page under Workflows.

const stateWords: Record<string, string> = { merged: "Merged", closed: "Closed, not merged" }

const wakeWords: Record<string, string> = {
  pushed: "a push",
  disputed: "a disputed finding",
  merged: "a merge",
  closed: "a close",
  idle: "idleness",
  ended: "End",
}

function plural(n: number, one: string, many: string): string {
  return `${n} ${n === 1 ? one : many}`
}

// untilWords says how long until a time: "in 7 days", "in 5h", "now".
function untilWords(time: string, now: number): string {
  const seconds = (Date.parse(time) - now) / 1000
  if (!Number.isFinite(seconds) || seconds < 60) return "now"
  const minutes = Math.round(seconds / 60)
  if (minutes < 60) return `in ${minutes}m`
  const hours = Math.round(minutes / 60)
  if (hours < 48) return `in ${hours}h`
  return `in ${Math.round(hours / 24)} days`
}

// openStateWords says an open layer's state; a draft Legato keeps until
// approved says so (LEG-712).
function openStateWords(layer: ReviewRunLayer): string {
  if (!layer.draft) return "Open"
  return layer.drafted_by_legato ? "Draft until approved" : "Draft"
}

// DraftProblem says why Legato could not turn a layer into a draft.
function DraftProblem({ problem }: { problem?: string }) {
  if (!problem) return null
  return <><span aria-hidden="true">·</span><span className="text-lw-needs">Not a draft: {problem}</span></>
}

function Layer({ layer }: { layer: ReviewRunLayer }) {
  const open = !layer.state || layer.state === "open"
  const state = open ? openStateWords(layer) : stateWords[layer.state ?? ""] ?? layer.state
  const label = `#${layer.number}`
  return <li className="flex flex-wrap items-baseline gap-x-1.5">
    {layer.url ? <a className="font-lw-mono text-xs text-lw-link underline" href={layer.url} target="_blank" rel="noreferrer">{label}</a> : <span className="font-lw-mono text-xs">{label}</span>}
    {layer.title && <span className="min-w-0 truncate text-lw-text">{layer.title}</span>}
    <span aria-hidden="true">·</span><span>{state}</span>
    {open && <><span aria-hidden="true">·</span><PullState status={layerStatus(layer)} /></>}
    {open && <DraftProblem problem={layer.draft_problem} />}
  </li>
}

function Steward({ steward, now }: { steward: ReviewStewardView; now: number }) {
  const wake = steward.last_wake ? wakeWords[steward.last_wake] ?? steward.last_wake : ""
  const when = steward.last_wake_at ? ago(steward.last_wake_at, now) : ""
  return <div aria-label="Steward" className="space-y-0.5">
    <p className="text-lw-text">{steward.held ? "Held: nothing is sent and nothing is reviewed until Watch again; a merge, a close or idleness still ends it." : "Watching the approved pull requests until they merge."}</p>
    <p>
      {wake && <>Last woke: {wake}{when && ` · ${when === "now" ? "just now" : `${when} ago`}`} · </>}
      Re-entries: {steward.reentries} of {steward.max_reentries}
      {steward.idle_deadline && <> · Ends idle {untilWords(steward.idle_deadline, now)}</>}
    </p>
  </div>
}

// ReconcileNotes says a loop waits for its author to come back, and what
// Legato put right (LEG-732).
export function ReconcileNotes({ away, fixes = [], now }: { away?: ReviewAuthorAway; fixes?: ReviewLoopFix[]; now: number }) {
  return <>
    {away && <p>{authorAwayWords(away, now)}</p>}
    {fixes.length > 0 && <ul aria-label="What Legato put right" className="space-y-0.5">{fixes.map(fix => <li key={fix.at + fix.text}>{fixWords(fix, now)}</li>)}</ul>}
  </>
}

export function ReviewLoopFacts({ details, now }: { details: ReviewRunDetails; now: number }) {
  const findings = details.findings
  const layers = details.layers ?? []
  return <div className="mt-1 space-y-1.5">
    <p>
      Pass {details.pass}
      {findings && <> · {plural(findings.total, "finding", "findings")}, {findings.blocking} blocking, {findings.open} open</>}
      {details.reviewer && <> · Reviewer: {details.reviewer}{details.reviewer_model && ` (${details.reviewer_model})`}</>}
    </p>
    <PresetLine preset={details.preset} digest={details.preset_digest} />
    <ReconcileNotes away={details.author_away} fixes={details.fixes} now={now} />
    {details.steward && <Steward steward={details.steward} now={now} />}
    {details.approval_stands && <p role="note" className="text-lw-text">{details.approval_stands}</p>}
    {layers.length > 0 && <ul aria-label="Pull requests" className="space-y-0.5">{layers.map(layer => <Layer key={layer.number} layer={layer} />)}</ul>}
    {details.loop_id && <LoopSections loopId={details.loop_id} details={details} />}
  </div>
}

// What a loop with an ID shows below its facts: what each pass was given,
// the next pass's scope while it is open, and its shadow reviews.
function LoopSections({ loopId, details }: { loopId: string; details: ReviewRunDetails }) {
  return <>
    <ReviewPassesGiven loopId={loopId} passes={details.passes} />
    {!details.outcome && <ReviewScopeDisclosure loopId={loopId} />}
    {(details.shadow_reviews ?? 0) > 0 && <ReviewShadowReviews loopId={loopId} open={!details.outcome} />}
  </>
}
