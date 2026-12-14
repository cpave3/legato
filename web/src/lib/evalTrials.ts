// Why an eval trial was skipped, waits, or was not scored (LEG-923), in
// words: a reason is a code, or a code then ": " and its details
// (internal/service eval_shadow.go, eval_budget.go). An unknown code is
// shown as it is, never guessed at.
const reasons: Record<string, string> = {
  sandbox_off: "Legato's sandbox is off, which a trial's agent needs",
  max_concurrent: "evals.max_concurrent trials were already running",
  check_failed: "A check before the start could not tell whether it could run",
  budget: "A budget is spent: the eval's own, or evals.trials_per_day or evals.tokens_per_day",
  budget_expired: "It waited on its budget for 7 days",
  meter_ceiling: "A meter it draws on is at the eval's meter_ceiling",
  usage_rule_latched: "A usage rule on a meter it draws on is latched",
  start_failed: "Its run could not start",
  infra: "Infrastructure failed its run",
  engram_copy_failed: "Its engram could not be copied",
  queued: "Waiting for its turn: one per eval, evals.max_concurrent in all",
  cancelled: "The operator cancelled it",
}

export interface TrialReason {
  // words say it, "" for a code Legato does not know; code is the code as
  // written, details what follows it.
  words: string
  code: string
  details: string
}

export function trialReason(reason: string): TrialReason {
  const at = reason.indexOf(": ")
  const code = (at < 0 ? reason : reason.slice(0, at)).trim()
  const details = at < 0 ? "" : reason.slice(at + 2).trim()
  return { words: reasons[code] ?? "", code, details }
}
