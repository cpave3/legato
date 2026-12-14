// A precision scorer's findings on the run page's Scores card (LEG-1090):
// each review finding the trial captured, for the operator to mark real or
// false. Once every finding in the scorer's scope is marked, the scorer
// scores real ÷ marked; the scores event then brings the score.
import { useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { useServer } from "../../hooks/useServer"
import { markFinding, type EvalScore, type FindingMarkValue, type ReviewFinding, type RunScores } from "../../lib/evalScores"
import { queryKeys } from "../../lib/query"
import { cn } from "../../lib/utils"

const markChoices: { mark: FindingMarkValue; word: string }[] = [{ mark: "real", word: "Real" }, { mark: "false", word: "False" }]

const findingKey = (f: Pick<ReviewFinding, "step_path" | "effect" | "index">) => `${f.step_path}\u0000${f.effect}\u0000${f.index}`

const findingName = (f: ReviewFinding) => f.title || `Finding ${f.index + 1}`

function place(f: ReviewFinding): string {
  if (!f.path) return ""
  if (!f.line) return f.path
  return f.start_line && f.start_line !== f.line ? `${f.path}:${f.start_line}-${f.line}` : `${f.path}:${f.line}`
}

// useFindingMarks marks a finding and shows the mark at once.
function useFindingMarks(runId: string) {
  const { baseUrl } = useServer()
  const client = useQueryClient()
  const [busy, setBusy] = useState<string | null>(null)
  const [errors, setErrors] = useState<Record<string, string>>({})
  const mark = async (finding: ReviewFinding, value: FindingMarkValue) => {
    const key = findingKey(finding)
    setBusy(key)
    setErrors(current => ({ ...current, [key]: "" }))
    try {
      await markFinding(baseUrl, runId, { step_path: finding.step_path, effect: finding.effect, index: finding.index, digest: finding.digest, mark: value })
      client.setQueryData<RunScores>(queryKeys.workflowRunScores(baseUrl, runId), current => current && {
        ...current,
        scores: current.scores.map(s => s.findings ? { ...s, findings: s.findings.map(f => findingKey(f) === key ? { ...f, mark: value } : f) } : s),
      })
    } catch (err) {
      setErrors(current => ({ ...current, [key]: `Could not mark the finding: ${err instanceof Error ? err.message : String(err)}.` }))
    } finally {
      setBusy(null)
    }
  }
  return { busy, errors, mark }
}

function MarkControl({ finding, busy, onMark }: { finding: ReviewFinding; busy: boolean; onMark: (mark: FindingMarkValue) => void }) {
  return <div role="group" aria-label={`Your mark for ${findingName(finding)}`} className="inline-flex shrink-0 rounded-lg border border-lw-line bg-lw-ground p-0.5">
    {markChoices.map(({ mark, word }) => {
      const pressed = finding.mark === mark
      return <button key={mark} type="button" aria-pressed={pressed} disabled={busy} onClick={() => { if (!pressed) onMark(mark) }}
        className={cn("h-8 rounded-md px-3 text-xs transition-colors disabled:opacity-60", pressed ? "bg-lw-selected font-medium text-lw-text shadow-[var(--shadow-lw-control)]" : "text-lw-text-2 hover:text-lw-text")}>
        {word}
      </button>
    })}
  </div>
}

// FindingMarks lists a precision scorer's findings, each with its mark.
export function FindingMarks({ score, runId }: { score: EvalScore; runId: string }) {
  const marks = useFindingMarks(runId)
  const findings = score.findings ?? []
  if (findings.length === 0) return <p className="m-0 text-lw-text-2">No review findings were captured.</p>
  const marked = findings.filter(f => f.mark === "real" || f.mark === "false").length
  return <div className="space-y-1.5">
    <p className="m-0 text-lw-text-2"><span className="tabular-nums">{marked} of {findings.length}</span> findings marked</p>
    <ol aria-label={`Findings for ${score.scorer}`} className="m-0 list-none divide-y divide-lw-line rounded-lg border border-lw-line p-0">
      {findings.map(f => {
        const key = findingKey(f)
        return <li key={key} aria-label={findingName(f)} className="space-y-1 px-3 py-2">
          <div className="flex flex-wrap items-start gap-2">
            <div className="min-w-0 flex-1">
              <p className="m-0 break-words font-medium text-lw-text">{findingName(f)}</p>
              <p className="m-0 text-lw-text-2">{f.pr ? <>PR <span className="font-lw-mono">#{f.pr}</span> </> : null}{place(f) && <span className="font-lw-mono">{place(f)}</span>}</p>
              {f.body && <p className="m-0 line-clamp-2 break-words text-lw-text-2">{f.body}</p>}
            </div>
            <MarkControl finding={f} busy={marks.busy === key} onMark={mark => { void marks.mark(f, mark) }} />
          </div>
          {marks.errors[key] && <p role="alert" className="m-0 text-lw-error">{marks.errors[key]}</p>}
        </li>
      })}
    </ol>
  </div>
}
