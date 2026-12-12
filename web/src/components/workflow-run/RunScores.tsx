// The run page's Scores card (LEG-915): every score the run's evals gave it,
// each with its reason, the coverage of what it read and its evidence, and
// the operator's human score as a segmented control of the scorer's labels.
// An unknown, an error or a skip is said in words and never shown as a fail.
// The card reads the scores again when any process writes them
// (eval_scores_changed, LEG-934).
import { useState, type ReactNode } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { AlertTriangle, CheckCircle2, Clock, HelpCircle, MinusCircle, XCircle, type LucideIcon } from "lucide-react"
import { useRunScores } from "../../hooks/useRunScores"
import { useServer } from "../../hooks/useServer"
import { setHumanScore, type EvalScore, type HumanScoreEntry, type RunScores } from "../../lib/evalScores"
import { coverageText } from "../../lib/evalTrace"
import { queryKeys } from "../../lib/query"
import { cn } from "../../lib/utils"
import { ago } from "../../lib/workflowView"
import { Chip, type ChipTone } from "../ui/Chip"
import { DockCard } from "../workflow-canvas/DockCard"
import { FindingMarks } from "./FindingMarks"
import { cardTitle } from "../workflow-canvas/canvasStyles"

// reasonWords are the reasons a score gives in a code, in words.
const reasonWords: Record<string, string> = {
  awaiting_human: "Waiting for your score",
  awaiting_token_capture: "Waiting for the token count",
  awaiting_model: "Waiting for its judge",
  awaiting_skill_check: "Waiting for its check script",
  step_not_run: "The step did not run",
  no_findings: "No review findings were captured",
  "set by the operator": "Set by you",
}

const statusLook: Record<string, { tone: ChipTone; icon: LucideIcon; word: string }> = {
  pending: { tone: "idle", icon: Clock, word: "Pending" },
  unknown: { tone: "idle", icon: HelpCircle, word: "Unknown" },
  skipped: { tone: "idle", icon: MinusCircle, word: "Skipped" },
  error: { tone: "error", icon: AlertTriangle, word: "Error" },
}

// valueText is a scored score's value: a label, a share, an amount with its
// unit; "" for a pass, whose chip says it.
function valueText(score: EvalScore): string {
  if (score.type === "label") return score.label ?? ""
  if (score.value === null) return ""
  if (score.type === "ratio") return `${Math.round(score.value * 100)}%`
  if (score.type === "amount") return `${score.value.toLocaleString()}${score.unit ? ` ${score.unit}` : ""}`
  return ""
}

function StatusChip({ score }: { score: EvalScore }) {
  if (score.status === "scored") {
    const value = valueText(score)
    if (score.pass === true) return <><Chip tone="done" icon={CheckCircle2}>Pass</Chip>{value && <span className="font-lw-mono tabular-nums">{value}</span>}</>
    if (score.pass === false) return <><Chip tone="error" icon={XCircle}>Fail</Chip>{value && <span className="font-lw-mono tabular-nums">{value}</span>}</>
    return <Chip>{value || "Scored"}</Chip>
  }
  const look = statusLook[score.status] ?? statusLook.unknown
  return <Chip tone={look.tone} icon={look.icon}>{look.word}{score.error_code ? `: ${score.error_code.replaceAll("_", " ")}` : ""}</Chip>
}

const agoWords = (ms: number, now: number) => {
  const text = ago(new Date(ms).toISOString(), now)
  return text === "now" ? "just now" : `${text} ago`
}

function Earlier({ history, now }: { history: HumanScoreEntry[]; now: number }) {
  if (history.length === 0) return null
  return <p className="m-0 text-lw-text-2">
    Earlier: {history.map((entry, i) => <span key={entry.superseded_at_ms + ":" + i}>{i > 0 && ", "}<span className="text-lw-text">{entry.choice || (entry.value != null ? `${Math.round(entry.value * 100)}%` : "")}</span> <span title={new Date(entry.scored_ms).toLocaleString()}>{agoWords(entry.scored_ms, now)}</span></span>)}
  </p>
}

// HumanControl is a human scorer's labels as a segmented control: the
// operator's choice is pressed; choosing another changes it, the earlier
// one kept.
function HumanControl({ score, busy, onChoose }: { score: EvalScore; busy: boolean; onChoose: (label: string) => void }) {
  const choices = score.choices ?? []
  if (choices.length === 0) return <p className="m-0 text-lw-text-2">Its eval no longer declares this scorer.</p>
  return <div role="group" aria-label={`Your score for ${score.scorer}`} className="inline-flex flex-wrap rounded-lg border border-lw-line bg-lw-ground p-0.5">
    {choices.map(choice => {
      const pressed = score.status === "scored" && score.choice === choice
      return <button key={choice} type="button" aria-pressed={pressed} disabled={busy} onClick={() => { if (!pressed) onChoose(choice) }}
        className={cn("h-8 rounded-md px-3 text-xs transition-colors disabled:opacity-60", pressed ? "bg-lw-selected font-medium text-lw-text shadow-[var(--shadow-lw-control)]" : "text-lw-text-2 hover:text-lw-text")}>
        {choice}
      </button>
    })}
  </div>
}

function evidenceText(evidence: Record<string, unknown>): [string, string][] {
  return Object.entries(evidence).filter(([key, value]) => key !== "run" && value !== null && value !== "").map(([key, value]) => [key, String(value)])
}

// reasonText is a score's reason in words; a precision scorer waits for
// marks, not a choice.
function reasonText(score: EvalScore): string {
  if (score.marks_findings && score.reason === "awaiting_human") return "Waiting for your marks"
  return reasonWords[score.reason] ?? score.reason
}

function ScoreRow({ score, now, busy, error, onChoose }: { score: EvalScore; now: number; busy: boolean; error: string | null; onChoose: (label: string) => void }) {
  const human = score.kind === "human"
  const coverage = Object.entries(score.coverage ?? {})
  const evidence = evidenceText(score.evidence ?? {})
  const reason = reasonText(score)
  return <li aria-label={score.scorer} className="space-y-1.5 px-3 py-2.5 text-body-dense">
    <div className="flex flex-wrap items-center gap-2">
      <span className="font-medium text-lw-text">{score.scorer}</span>
      {score.step_path && <span className="text-lw-text-2">Step <span className="font-lw-mono">{score.step_path}</span></span>}
      <span className="ml-auto inline-flex items-center gap-2"><StatusChip score={score} /></span>
    </div>
    {human && score.stale && <p className="m-0 text-lw-text-2">Stale: “{score.choice}” is no longer one of this scorer’s labels.</p>}
    {reason && <p className="m-0 break-words text-lw-text-2">{reason}</p>}
    {coverage.length > 0 && <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-0.5">
      {coverage.map(([path, c]) => <Pair key={path} label={path} mono>{coverageText(c) || "Captured"}</Pair>)}
    </dl>}
    {evidence.length > 0 && <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-0.5">
      {evidence.map(([key, value]) => <Pair key={key} label={`Evidence: ${key}`}>{key === "url" ? <a className="text-lw-link underline" href={value} target="_blank" rel="noreferrer">{value}</a> : <span className="font-lw-mono">{value}</span>}</Pair>)}
    </dl>}
    {human && (score.marks_findings ? score.status !== "unknown" && <FindingMarks score={score} runId={score.run_id} /> : <HumanControl score={score} busy={busy} onChoose={onChoose} />)}
    {human && <Earlier history={score.history ?? []} now={now} />}
    {error && <p role="alert" className="m-0 text-lw-error">{error}</p>}
  </li>
}

function Pair({ label, mono, children }: { label: string; mono?: boolean; children: ReactNode }) {
  return <><dt className={cn("text-lw-text-2", mono && "font-lw-mono")}>{label}</dt><dd className="min-w-0 break-words text-lw-text-2">{children}</dd></>
}

const keyOf = (s: { eval: string; scorer: string; step_path?: string }) => `${s.eval}\u0000${s.scorer}\u0000${s.step_path ?? ""}`

// useHumanScores sets a human score and shows it at once; the scores event
// then brings the scores as kept, with the earlier one.
function useHumanScores(runId: string) {
  const { baseUrl } = useServer()
  const client = useQueryClient()
  const [busy, setBusy] = useState<string | null>(null)
  const [errors, setErrors] = useState<Record<string, string>>({})
  const choose = async (score: EvalScore, label: string) => {
    const key = keyOf(score)
    setBusy(key)
    setErrors(current => ({ ...current, [key]: "" }))
    try {
      const set = await setHumanScore(baseUrl, runId, { eval: score.eval, scorer: score.scorer, ...(score.step_path ? { step_path: score.step_path } : {}), label })
      client.setQueryData<RunScores>(queryKeys.workflowRunScores(baseUrl, runId), current => current && {
        ...current,
        scores: current.scores.map(s => s.kind === "human" && keyOf(s) === key ? { ...s, ...set, choices: s.choices, choice: label, stale: false, history: s.history } : s),
      })
    } catch (err) {
      setErrors(current => ({ ...current, [key]: `Could not set the score: ${err instanceof Error ? err.message : String(err)}.` }))
    } finally {
      setBusy(null)
    }
  }
  return { busy, errors, choose }
}

// RunScoresCard is the run's scores, grouped by eval; nothing for a run no
// eval scores. With card, it is one of the cards over the run's graph.
export function RunScoresCard({ runId, now, card }: { runId: string; now: number; card?: { folded: boolean; onFold: () => void } }) {
  const { scores, error } = useRunScores(runId)
  const human = useHumanScores(runId)
  const list = scores?.scores ?? []
  if (!error && list.length === 0) return null
  const evals = [...new Set(list.map(s => s.eval))]
  const body = <div className="space-y-3">
    {error && <p role="alert" className="m-0 text-body-dense text-lw-error">Could not load the scores: {error}.</p>}
    {evals.map(name => <section key={name} aria-label={`Eval ${name}`}>
      <h3 className="mb-1 text-xs font-medium text-lw-text-2">Eval <span className="text-lw-text">{name}</span></h3>
      <ul className="divide-y divide-lw-line overflow-hidden rounded-lg border border-lw-line">
        {list.filter(s => s.eval === name).map(score => <ScoreRow key={score.id} score={score} now={now} busy={human.busy === keyOf(score)}
          error={human.errors[keyOf(score)] || null} onChoose={label => { void human.choose(score, label) }} />)}
      </ul>
    </section>)}
  </div>
  const count = <span className="font-normal tabular-nums text-lw-text-2">{list.length}</span>
  if (card) return <DockCard label="Scores" folded={card.folded} onFold={card.onFold} heading={<h2 className={cardTitle}>Scores{count}</h2>}>
    <div className="px-3 pb-3">{body}</div>
  </DockCard>
  return <section aria-label="Scores" className="mt-7">
    <h2 className="mb-2 flex items-baseline gap-2 text-base font-semibold">Scores{count}</h2>
    {body}
  </section>
}
