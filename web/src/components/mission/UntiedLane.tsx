import { useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { age } from "../../lib/mission"
import { readWorkAgain } from "../../lib/query"
import { tieThread, type UntiedThread } from "../../lib/workItems"
import { useServer } from "../../hooks/useServer"
import { Button } from "../ui/Button"
import { Dialog, DialogBody, DialogClose, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "../ui/Dialog"
import { InlineNotice } from "../ui/InlineNotice"
import { WorkflowTaskInput } from "../WorkflowTaskInput"
import { panel, useFold } from "./look"
import { More, Section } from "./parts"

const kinds: Record<string, string> = { run: "Run", loop: "Review loop", agent: "Agent", pr: "Pull request" }
const threadName = (thread: UntiedThread) => `${kinds[thread.kind] ?? thread.kind} ${thread.thread_id}`

// ChooseCard ties a thread to the card chosen; off, while open, holds it.
export function ChooseCard({ thread, off, onClose }: { thread: UntiedThread; off: boolean; onClose: () => void }) {
  const { baseUrl } = useServer()
  const client = useQueryClient()
  const [task, setTask] = useState("")
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  async function tie() {
    if (off) return
    setBusy(true)
    setError("")
    try {
      await tieThread(baseUrl, thread, task)
      await readWorkAgain(client, baseUrl)
      onClose()
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause))
      setBusy(false)
    }
  }
  return (
    <Dialog open onClose={onClose}>
      <DialogPanel className="overflow-visible">
        <DialogHeader><DialogTitle>Choose a card</DialogTitle><DialogClose /></DialogHeader>
        <DialogBody className="overflow-visible">
          <p className="m-0 break-words text-sm text-lw-text-2">{threadName(thread)}{thread.title && ` · ${thread.title}`}</p>
          <WorkflowTaskInput label="Card" required openOnly value={task} onChange={setTask} />
          {off && <InlineNotice>Tying is off until Legato works out states again.</InlineNotice>}
          {error && <InlineNotice variant="error">{error}</InlineNotice>}
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>Cancel</Button>
          <Button disabled={!task || busy || off} aria-busy={busy} onClick={() => { void tie() }}>Tie to this card</Button>
        </DialogFooter>
      </DialogPanel>
    </Dialog>
  )
}

// UntiedLane is the live threads tied to no work item.
export function UntiedLane({ threads, now, off }: { threads: UntiedThread[]; now: number; off: boolean }) {
  const fold = useFold(threads)
  const [chosen, setChosen] = useState<UntiedThread | null>(null)
  if (!threads.length && !chosen) return null
  return (
    <Section id="mission-untied" title="Not tied to any work" aside={threads.length}>
      <div className={panel}>
        <ul id={fold.id} className="m-0 list-none p-0">
          {fold.shown.map((thread) => (
            <li key={`${thread.kind}:${thread.thread_id}`} className="flex flex-wrap items-center gap-x-3.5 gap-y-2 border-t border-lw-line px-4 py-3 first:border-t-0">
              <span className="w-24 shrink-0 text-lw-text-2">{kinds[thread.kind] ?? thread.kind}</span>
              <span className="min-w-0 flex-[1_1_10rem] break-words"><span className="font-lw-mono text-xs">{thread.thread_id}</span>{thread.title && ` ${thread.title}`}{thread.archived && <span className="text-lw-text-2"> · its card is archived</span>}{thread.since && <span className="text-lw-text-2"> · {age(thread.since, now)}</span>}</span>
              {!thread.archived && <Button variant="outline" size="sm" className="max-md:min-h-11" data-keep={`tie:${thread.kind}:${thread.thread_id}`} disabled={off} aria-label={`Choose a card for ${threadName(thread)}`} onClick={() => setChosen(thread)}>Choose a card</Button>}
            </li>
          ))}
        </ul>
        <More fold={fold.more} />
      </div>
      {chosen && <ChooseCard thread={chosen} off={off} onClose={() => setChosen(null)} />}
    </Section>
  )
}
