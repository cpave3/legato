// Cancel and Release on an eval page's recent trials: one trial cancelled
// or released, and what came of it kept for the page to show.
import { useState } from "react"
import { cancelEvalTrials, cancelSummary, releaseEvalTrials, releaseSummary, type EvalTrial } from "../lib/evalScorecard"

export type CancelOutcome = { done: string } | { error: string }

// useTrialAction runs one action on one of an eval's trials, keeps what
// came of it (summary) or why it failed for the page to show, and reads
// the trials again.
function useTrialAction<R>(act: (trial: EvalTrial) => Promise<R>, summary: (id: string, result: R) => string, verb: string, refresh: () => unknown) {
  const [outcome, setOutcome] = useState<CancelOutcome | null>(null)
  const run = async (trial: EvalTrial) => {
    try {
      setOutcome({ done: summary(trial.id, await act(trial)) })
    } catch (error) {
      setOutcome({ error: `Could not ${verb} trial ${trial.id}: ${error instanceof Error ? error.message : String(error)}` })
    }
    void refresh()
  }
  return { outcome, run }
}

// useTrialCancel cancels one of an eval's trials.
export function useTrialCancel(baseUrl: string, evalName: string, refresh: () => unknown) {
  const { outcome, run } = useTrialAction(trial => cancelEvalTrials(baseUrl, evalName, [trial.id]), cancelSummary, "cancel", refresh)
  return { outcome, cancel: run }
}

// useTrialRelease releases one of an eval's trials its budget holds.
export function useTrialRelease(baseUrl: string, evalName: string, refresh: () => unknown) {
  const { outcome, run } = useTrialAction(trial => releaseEvalTrials(baseUrl, evalName, [trial.id]), releaseSummary, "release", refresh)
  return { outcome, release: run }
}
