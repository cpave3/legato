import type { EvalJudge } from "../../lib/evals"
import { cn } from "../../lib/utils"
import { fieldFocus } from "../ui/fieldFocus"
import { agentKindLabel } from "../../lib/agentKind"
import { AgentSelectFrame } from "../agent-tool-mark/AgentToolMark"

const field = cn("min-h-11 w-full rounded-md border border-lw-line-strong bg-lw-ground px-3 text-sm text-lw-text", fieldFocus)

// reasonWords is a partial judge's reason as words (state_folders_visible
// as "state folders visible").
const reasonWords = (reason?: string) => (reason ?? "").replaceAll("_", " ")

export const judgeBlindness = (judge: EvalJudge) =>
  judge.blind === "full" ? "fully blind" : `partly blind (${reasonWords(judge.reason)})`

// JudgePicker chooses a model scorer's judge tool among those whose
// adapters report the Judge capability (useEvalJudges), each with how blind
// it is (LEG-931). With requireFull, the scorer requires judge: {blind:
// full}, so a partly blind tool is shown but cannot be chosen.
export function JudgePicker({ judges, value, onChange, requireFull = false }: {
  judges: EvalJudge[]
  value: string
  onChange: (agent: string) => void
  requireFull?: boolean
}) {
  if (judges.length === 0) {
    return <p className="text-sm text-lw-text-2">No agent tool can judge: none of Legato's agent tools can run a blind session.</p>
  }
  const chosen = judges.find(judge => judge.agent === value)
  return <label className="block text-sm text-lw-text">
    Judge
    <AgentSelectFrame kind={value} className="mt-1">
      <select aria-label="Judge" value={value} onChange={event => onChange(event.target.value)} className={field}>
        <option value="">Choose a tool</option>
        {judges.map(judge => <option key={judge.agent} value={judge.agent} disabled={requireFull && judge.blind !== "full"}>
          {agentKindLabel(judge.agent)} · {judgeBlindness(judge)}
        </option>)}
      </select>
    </AgentSelectFrame>
    {chosen?.blind === "partial" && <span className="mt-1 block text-xs text-lw-text-2">
      This judge could see {reasonWords(chosen.reason)}, so a score is marked not fully blind when the run it judges used the same tool.
    </span>}
  </label>
}
