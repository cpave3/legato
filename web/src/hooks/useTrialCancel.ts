// Cancel on an eval page's recent trials: one trial cancelled, and what
// came of it kept for the page to show.
import { useState } from "react"
import { cancelEvalTrials, cancelSummary, type EvalTrial } from "../lib/evalScorecard"

export type CancelOutcome = { done: string } | { error: string }

// useTrialCancel cancels one of an eval's trials, keeps what came of it
// for the page to show, and reads the trials again.
export function useTrialCancel(baseUrl: string, evalName: string, refresh: () => unknown) {
  const [outcome, setOutcome] = useState<CancelOutcome | null>(null)
  const cancel = async (trial: EvalTrial) => {
    try {
      setOutcome({ done: cancelSummary(trial.id, await cancelEvalTrials(baseUrl, evalName, [trial.id])) })
    } catch (error) {
      setOutcome({ error: `Could not cancel trial ${trial.id}: ${error instanceof Error ? error.message : String(error)}` })
    }
    void refresh()
  }
  return { outcome, cancel }
}
