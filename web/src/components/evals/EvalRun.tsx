// Run eval on a pure eval's page (LEG-927): how many trials it makes
// first, then every case × variant × repeat as a pending trial, which
// Legato starts one per eval and evals.max_concurrent in all.
import { useState } from "react"
import { Play } from "lucide-react"
import { useServer } from "../../hooks/useServer"
import { runEval, type EvalRun as EvalRunResult } from "../../lib/evalScorecard"
import { Button } from "../ui/Button"
import { Dialog, DialogBody, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "../ui/Dialog"

const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? "" : "s"}`

export type RunOutcome = { run: EvalRunResult } | { error: string }

export function EvalRun({ name, cells, onDone }: { name: string; cells: number; onDone: (outcome: RunOutcome) => void }) {
  const { baseUrl } = useServer()
  const [asking, setAsking] = useState(false)
  const [busy, setBusy] = useState(false)

  const run = async () => {
    setBusy(true)
    try {
      onDone({ run: await runEval(baseUrl, name) })
      setAsking(false)
    } catch (error) {
      onDone({ error: `Could not run ${name}: ${error instanceof Error ? error.message : String(error)}` })
    } finally {
      setBusy(false)
    }
  }

  return <>
    <Button variant="primary" size="sm" type="button" onClick={() => setAsking(true)}>
      <Play size={14} aria-hidden="true" />Run eval
    </Button>
    {asking && <Dialog open onClose={() => setAsking(false)}>
      <DialogPanel className="max-w-sm">
        <DialogHeader><DialogTitle>Run {name}</DialogTitle></DialogHeader>
        <DialogBody className="flex flex-col gap-2 text-sm text-lw-text">
          <p className="m-0">It makes {plural(cells, "trial")}, one for each case, variant and repeat, interleaved by repeat.</p>
          <p className="m-0 text-lw-text-2">Legato starts them one at a time for this eval, and no more than evals.max_concurrent across every eval. A spent budget leaves the rest pending.</p>
        </DialogBody>
        <DialogFooter>
          <Button type="button" variant="ghost" size="sm" onClick={() => setAsking(false)}>Cancel</Button>
          <Button type="button" variant="primary" size="sm" disabled={busy} aria-busy={busy} onClick={() => void run()}>Run {plural(cells, "trial")}</Button>
        </DialogFooter>
      </DialogPanel>
    </Dialog>}
  </>
}

// runSummary says what Run eval made.
export function runSummary(run: EvalRunResult): string {
  if (run.cells.length === 0) return `${run.eval} already has these trials.`
  return `Made ${plural(run.cells.length, "trial")} of ${run.eval}. They start one at a time and show under Recent trials.`
}
