import { useMemo, useState } from "react"
import { Link, useParams } from "react-router-dom"
import { AlertTriangle, CircleX } from "lucide-react"
import { useEval, useEvalScorecard, useEvalTrials } from "../hooks/useEvalPage"
import { useNow } from "../hooks/useNow"
import { useServer } from "../hooks/useServer"
import { useTrialCancel, useTrialRelease, type CancelOutcome } from "../hooks/useTrialCancel"
import { MIN_N, pureCells, rescoreSummary, shortDigest, type EvalScorecard, type ScorecardFilter } from "../lib/evalScorecard"
import { CostTable, NotCounted, ScorecardTable, ShadowReviewTable, VersionTable } from "../components/evals/Scorecard"
import { EvalRescore, type RescoreOutcome } from "../components/evals/EvalRescore"
import { EvalRun, runSummary, type RunOutcome } from "../components/evals/EvalRun"
import { EvalTrials } from "../components/evals/EvalTrials"
import { StageGates } from "../components/evals/StageGates"
import { FilterBar, FilterSelect } from "../components/shell/FilterBar"
import { ItemHeading } from "../components/shell/ItemHeading"
import { EmptyLine, ListSection } from "../components/shell/ListParts"
import { DetailPage } from "../components/shell/PageFrame"
import { PageHeader } from "../components/shell/PageHeader"
import { Chip } from "../components/ui/Chip"
import { InlineNotice } from "../components/ui/InlineNotice"
import { LoadingState } from "../components/ui/LoadingState"

const kinds: Record<string, string> = { live: "Live", pure: "Pure" }
const modes: Record<string, string> = { live: "Live runs", rotate: "Rotate", shadow: "Shadow", pure: "Pure" }
const periods = [{ value: "7", label: "Last 7 days" }, { value: "30", label: "Last 30 days" }]

// localDate is the operator's local date some days ago, as the scorecard's
// since reads it.
function localDate(daysAgo: number, now: number): string {
  const day = new Date(now)
  day.setDate(day.getDate() - daysAgo)
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${day.getFullYear()}-${pad(day.getMonth() + 1)}-${pad(day.getDate())}`
}

// CancelNotice says what cancelling or releasing a trial did, or why it
// could not.
function CancelNotice({ outcome }: { outcome: CancelOutcome | null }) {
  if (!outcome) return null
  if ("error" in outcome) return <InlineNotice variant="error">{outcome.error}</InlineNotice>
  return <InlineNotice variant="success">{outcome.done}</InlineNotice>
}

// with keeps a chosen value among a select's options while the scorecard
// read with it no longer lists it.
const with_ = (values: string[], chosen: string) => chosen && !values.includes(chosen) ? [...values, chosen] : values

// EvalPage is one eval's page under Workflows (LEG-914), a detail page:
// its scorecard by observed variant at each scorer's current digest, the
// cost medians beside it, the runs shown and not counted, a table by
// subject version, its recent trials with Cancel and Release, Re-score, and Run
// eval (a pure eval, LEG-927). An eval no folder has
// any more keeps its page, marked definition missing.
export function EvalPage() {
  const { evalName = "" } = useParams()
  const { baseUrl } = useServer()
  const now = useNow(60_000)
  const [subject, setSubject] = useState("newest")
  const [toolVersion, setToolVersion] = useState("")
  const [mode, setMode] = useState("")
  const [stage, setStage] = useState("")
  const [period, setPeriod] = useState("30")
  const since = period ? localDate(Number(period), now) : ""
  const filter: ScorecardFilter = useMemo(() => ({ subject_digest: subject, tool_version: toolVersion, mode, stage, since }), [subject, toolVersion, mode, stage, since])
  const detail = useEval(evalName)
  const scorecard = useEvalScorecard(evalName, filter)
  const trials = useEvalTrials(evalName)
  const [outcome, setOutcome] = useState<RescoreOutcome | null>(null)
  const [ran, setRan] = useState<RunOutcome | null>(null)

  const card = scorecard.data
  const eval_ = detail.data
  const missing = card?.definition_missing ?? false
  const live = !missing && (eval_?.kind ?? "live") === "live" && (card?.valid ?? eval_?.valid ?? false)
  const pure = !missing && eval_?.kind === "pure" && eval_.valid
  const onRan = (result: RunOutcome) => {
    setRan(result)
    if ("run" in result) void trials.refresh()
  }
  const cancelling = useTrialCancel(baseUrl, evalName, trials.refresh)
  const releasing = useTrialRelease(baseUrl, evalName, trials.refresh)
  const workflow = card?.workflow || eval_?.subject.workflow
  const header = <PageHeader title="Workflows" updatedAt={scorecard.updatedAt || undefined} onRefresh={() => void scorecard.refresh()} refreshing={scorecard.refreshing}
    actions={(live || pure) && <>
      {(live || pure) && <EvalRescore name={evalName} since={since || undefined} onDone={setOutcome} />}
      {pure && eval_ && <EvalRun name={evalName} cells={pureCells(eval_)} onDone={onRan} />}
    </>}
    tabs={<ItemHeading back={{ to: "/workflows?tab=evals", label: "All evals" }} title={evalName} meta={<>
      {eval_?.kind && <Chip>{kinds[eval_.kind]}</Chip>}
      {eval_?.mode && <Chip>{modes[eval_.mode]}</Chip>}
      {missing && <Chip tone="error" icon={CircleX}>Definition missing</Chip>}
      {!missing && card && !card.valid && <Chip tone="needs" icon={AlertTriangle}>Does not load</Chip>}
      {workflow && <span>Measures <Link to={`/workflows/${encodeURIComponent(workflow)}`} className="text-lw-link hover:underline">{workflow}</Link>{eval_?.subject.step && <> step <span className="font-lw-mono">{eval_.subject.step}</span></>}</span>}
    </>} />} />

  if (!card) return <DetailPage width="list" header={header}>
    {scorecard.loading && <LoadingState label="Loading the scorecard" />}
    {!scorecard.loading && <InlineNotice variant="error">Could not read the scorecard: {scorecard.error ?? "no answer"}</InlineNotice>}
  </DetailPage>

  return <DetailPage width="list" header={header} notices={<>
    {missing && <InlineNotice variant="warning">Definition missing: no evals folder has {evalName} any more. It starts no trials; its scores are kept and shown, each scorer at its newest digest.</InlineNotice>}
    {!missing && card && !card.valid && <InlineNotice variant="warning">This eval does not load, so it scores no new runs. Its errors are on the Evals tab.</InlineNotice>}
    {card.truncated && <InlineNotice variant="info">Only the newest runs are read. Narrow the period to see the rest.</InlineNotice>}
    {scorecard.error && <InlineNotice variant="error">Could not read the scorecard again: {scorecard.error}</InlineNotice>}
    {outcome && "error" in outcome && <InlineNotice variant="error">{outcome.error}</InlineNotice>}
    {outcome && "result" in outcome && <InlineNotice variant="success">{rescoreSummary(outcome.result)}</InlineNotice>}
    {ran && "error" in ran && <InlineNotice variant="error">{ran.error}</InlineNotice>}
    {ran && "run" in ran && <InlineNotice variant="success">{runSummary(ran.run)}</InlineNotice>}
    <CancelNotice outcome={cancelling.outcome} />
    <CancelNotice outcome={releasing.outcome} />
  </>}>
    <div className="flex flex-col gap-8">
      <FilterBar label="Scorecard filters">
        <FilterSelect label="Subject version" value={subject} onChange={setSubject} any="All versions"
          options={[{ value: "newest", label: "Newest with runs" }, ...card.versions.map(v => ({ value: v.subject_digest, label: shortDigest(v.subject_digest) }))]} />
        <FilterSelect label="Tool version" value={toolVersion} onChange={setToolVersion} options={with_(card.options.tool_versions, toolVersion).map(v => ({ value: v, label: v }))} />
        <FilterSelect label="Mode" value={mode} onChange={setMode} options={with_(card.options.modes, mode).map(m => ({ value: m, label: modes[m] ?? m }))} />
        {(card.options.stages?.length || stage) && <FilterSelect label="Stage" value={stage} onChange={setStage} any="All stages" options={with_(card.options.stages ?? [], stage).map(s => ({ value: s, label: s }))} />}
        <FilterSelect label="Period" value={period} onChange={setPeriod} any="All time" options={periods} />
      </FilterBar>
      <Scores card={card} />
      <ListSection title="By subject version" count={card.versions.length} aside="Newest first; every variant together"
        empty="No version has scored runs in this period.">
        {card.versions.length > 0 && <VersionTable card={card} onPick={setSubject} />}
      </ListSection>
      <StageGates gates={card.gates ?? []} />
      <EvalTrials trials={trials.data} error={trials.error} now={now} onCancel={cancelling.cancel} onRelease={releasing.release} />
    </div>
  </DetailPage>
}

// Scores are the scorecard and its cost medians, for the version shown.
function Scores({ card }: { card: EvalScorecard }) {
  const version = card.subject_digest ? `version ${shortDigest(card.subject_digest)}` : "every version"
  const shadows = card.shadow_reviews ?? []
  return <ListSection title="Scorecard" aside={`By observed variant, ${version}`}>
    {card.rows.length === 0
      ? shadows.length === 0 && <EmptyLine>No counted runs match these filters.</EmptyLine>
      : <div className="flex flex-col gap-3">
        <ScorecardTable card={card} />
        <p className="m-0 text-xs text-lw-text-2">Only scored rows count. Pending, unknown, error and skipped are shown apart and never as fails. Cells with fewer than {MIN_N} scores are dimmed.</p>
        <h3 className="m-0 mt-2 text-sm font-semibold">Cost medians</h3>
        <CostTable card={card} />
      </div>}
    {shadows.length > 0 && <div className="flex flex-col gap-3">
      <h3 className="m-0 mt-2 text-sm font-semibold">Shadow reviews</h3>
      <ShadowReviewTable rows={shadows} />
      <p className="m-0 text-xs text-lw-text-2">Each variant's shadow reviews, scored once their real loop closed. Confirmed: its findings the reviewer, the author or a person confirmed. Recall: the real loops' findings it found on the same lines.</p>
    </div>}
    <NotCounted card={card} />
  </ListSection>
}
