import { useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { age } from "../../lib/mission"
import { readWorkAgain } from "../../lib/query"
import { tieThread, type UntiedThread } from "../../lib/workItems"
import { useServer } from "../../hooks/useServer"
import { cn } from "../../lib/utils"
import { Button } from "../ui/Button"
import { Chip } from "../ui/Chip"
import { Dialog, DialogBody, DialogClose, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "../ui/Dialog"
import { InlineNotice } from "../ui/InlineNotice"
import { WorkflowTaskInput } from "../WorkflowTaskInput"
import { panel, useFold } from "./look"
import { More } from "./parts"

const kinds: Record<string, string> = { run: "Run", loop: "Review loop", agent: "Agent", pr: "Pull request" }
const pluralKinds: Record<string, string> = { pr: "Pull requests", run: "Runs", loop: "Review loops", agent: "Agents" }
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
          <p className="m-0 break-words text-sm text-lw-text-2">{threadName(thread)}{thread.title && ` — ${thread.title}`}</p>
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

// UntiedLane is the dedicated housekeeping tab for live threads tied to no work item.
export function UntiedLane({ threads, now, off }: { threads: UntiedThread[]; now: number; off: boolean }) {
  const [kindFilter, setKindFilter] = useState<string>("all")
  const [chosen, setChosen] = useState<UntiedThread | null>(null)
  const presentKinds = [...new Set(threads.map((thread) => thread.kind))]
  const activeFilter = kindFilter !== "all" && !presentKinds.includes(kindFilter) ? "all" : kindFilter
  const filtered = activeFilter === "all" ? threads : threads.filter((thread) => thread.kind === activeFilter)
  const fold = useFold(filtered, 15)

  return (
    <section id="mission-untied" aria-labelledby="mission-untied-title" className="flex min-w-0 scroll-mt-4 flex-col gap-3">
      <h2 id="mission-untied-title" className="sr-only">Not tied to any work</h2>
      {presentKinds.length > 1 && (
        <div role="group" aria-label="Filter untied threads by kind" className="flex flex-wrap items-center gap-1.5">
          <button
            type="button"
            aria-pressed={activeFilter === "all"}
            onClick={() => setKindFilter("all")}
            className={cn(
              "inline-flex min-h-8 items-center gap-1.5 rounded-md border px-2.5 text-xs font-medium transition-colors",
              activeFilter === "all" ? "border-lw-line bg-lw-selected text-lw-text" : "border-transparent text-lw-text-2 hover:bg-lw-raised hover:text-lw-text",
            )}
          >
            All <span className="font-lw-mono tabular-nums text-lw-text-2">{threads.length}</span>
          </button>
          {presentKinds.map((kind) => {
            const count = threads.filter((thread) => thread.kind === kind).length
            return (
              <button
                key={kind}
                type="button"
                aria-pressed={activeFilter === kind}
                onClick={() => setKindFilter(kind)}
                className={cn(
                  "inline-flex min-h-8 items-center gap-1.5 rounded-md border px-2.5 text-xs font-medium transition-colors",
                  activeFilter === kind ? "border-lw-line bg-lw-selected text-lw-text" : "border-transparent text-lw-text-2 hover:bg-lw-raised hover:text-lw-text",
                )}
              >
                {pluralKinds[kind] ?? kinds[kind] ?? kind}
                <span className="font-lw-mono tabular-nums text-lw-text-2">{count}</span>
              </button>
            )
          })}
        </div>
      )}

      {filtered.length === 0 ? (
        <div className={cn(panel, "px-5 py-6 text-sm text-lw-text-2")}>Everything live is tied to a work item.</div>
      ) : (
        <div className={panel}>
          <ul id={fold.id} className="m-0 list-none p-0">
            {fold.shown.map((thread) => (
              <li key={`${thread.kind}:${thread.thread_id}`} className="flex flex-wrap items-center gap-x-3 gap-y-2 border-t border-lw-line px-4 py-2.5 transition-colors first:border-t-0 hover:bg-lw-raised">
                <Chip tone="neutral">{kinds[thread.kind] ?? thread.kind}</Chip>
                <span className="min-w-0 flex-[1_1_12rem] break-words text-body-dense">
                  <span className="font-lw-mono text-xs text-lw-text-2">{thread.thread_id}</span>
                  {thread.title && <span className="ml-2 text-lw-text">{thread.title}</span>}
                  {thread.archived && <span className="ml-2 text-xs text-lw-text-2">its card is archived</span>}
                </span>
                {thread.since && <span className="shrink-0 font-lw-mono text-xs text-lw-text-2 tabular-nums">{age(thread.since, now)}</span>}
                {!thread.archived && (
                  <Button variant="outline" size="sm" className="max-md:min-h-11" data-keep={`tie:${thread.kind}:${thread.thread_id}`} disabled={off} aria-label={`Choose a card for ${threadName(thread)}`} onClick={() => setChosen(thread)}>
                    Choose a card
                  </Button>
                )}
              </li>
            ))}
          </ul>
          <More fold={fold.more} />
        </div>
      )}
      {chosen && <ChooseCard thread={chosen} off={off} onClose={() => setChosen(null)} />}
    </section>
  )
}
