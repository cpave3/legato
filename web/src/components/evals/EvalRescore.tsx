// Re-score on an eval's page (LEG-914): the count first, from the preview
// route, then the re-score on confirming. It scores the runs of the
// period shown, with the eval's current scorers; a scored row of the same
// digest is never replaced.
import { useState } from "react"
import { RotateCcw } from "lucide-react"
import { useServer } from "../../hooks/useServer"
import { previewEvalRescore, runEvalRescore, type EvalRescorePlan, type EvalRescoreResult } from "../../lib/evalScorecard"
import { Button } from "../ui/Button"
import { Dialog, DialogBody, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "../ui/Dialog"

const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? "" : "s"}`

export type RescoreOutcome = { result: EvalRescoreResult } | { error: string }

export function EvalRescore({ name, since, onDone }: { name: string; since?: string; onDone: (outcome: RescoreOutcome) => void }) {
  const { baseUrl } = useServer()
  const [plan, setPlan] = useState<EvalRescorePlan | null>(null)
  const [busy, setBusy] = useState(false)

  const count = async () => {
    setBusy(true)
    try {
      setPlan(await previewEvalRescore(baseUrl, name, since))
    } catch (error) {
      onDone({ error: `Could not count the re-score: ${error instanceof Error ? error.message : String(error)}` })
    } finally {
      setBusy(false)
    }
  }
  const run = async () => {
    setBusy(true)
    try {
      onDone({ result: await runEvalRescore(baseUrl, name, since) })
      setPlan(null)
    } catch (error) {
      onDone({ error: `Could not re-score: ${error instanceof Error ? error.message : String(error)}` })
    } finally {
      setBusy(false)
    }
  }

  return <>
    <Button variant="primary" size="sm" type="button" disabled={busy} aria-busy={busy && !plan} onClick={() => void count()}>
      <RotateCcw size={14} aria-hidden="true" />Re-score
    </Button>
    {plan && <Dialog open onClose={() => setPlan(null)}>
      <DialogPanel className="max-w-sm">
        <DialogHeader><DialogTitle>Re-score {name}</DialogTitle></DialogHeader>
        <DialogBody className="flex flex-col gap-2 text-sm text-lw-text">
          <p className="m-0">{plan.runs === 0 ? "No run of the period needs a score." : <>It reads {plural(plan.runs, "run")} and writes {plural(plan.scores, "score")}{plan.judgements > 0 ? <>, {plural(plan.judgements, "judgement")} of them by a model scorer</> : null}.</>}</p>
          {plan.kept > 0 && <p className="m-0 text-lw-text-2">{plan.kept} kept as they are: a scored row is never replaced.</p>}
          {since && <p className="m-0 text-xs text-lw-text-2">Runs that ended since {since}, local time.</p>}
        </DialogBody>
        <DialogFooter>
          <Button type="button" variant="ghost" size="sm" onClick={() => setPlan(null)}>Cancel</Button>
          <Button type="button" variant="primary" size="sm" disabled={busy || plan.runs === 0} onClick={() => void run()}>Re-score {plural(plan.runs, "run")}</Button>
        </DialogFooter>
      </DialogPanel>
    </Dialog>}
  </>
}
