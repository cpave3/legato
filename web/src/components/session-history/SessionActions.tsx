import { useState } from "react"
import { Button } from "../ui/Button"
import { ConfirmDialog } from "../ui/ConfirmDialog"
import type { SessionDetail } from "../../lib/sessionHistory"
import { RestoreOnAccount } from "./RestoreOnAccount"
import { StartFresh } from "./StartFresh"
import { forgetBlocked, freshTarget, restoreOffers } from "./sessionParts"
import { useSessionActions } from "./useSessionActions"

// SessionActions restores a session (in its task, on another account, or
// in a new task), starts fresh in its place, or forgets it, asking first.
export function SessionActions({ entry, onClose }: { entry: SessionDetail; onClose: () => void }) {
  const { busy, error, restore, forget, opened } = useSessionActions(entry, onClose)
  const [forgetting, setForgetting] = useState(false)
  const offers = restoreOffers(entry)
  const held = forgetBlocked(entry)
  return <>
    {error && <p role="alert" className="m-0 whitespace-pre-line break-words text-xs text-lw-error">{error}</p>}
    <div className="flex flex-wrap gap-2">
      {offers.task && <Button size="sm" disabled={busy} onClick={() => void restore("task")}>{busy ? "Restoring…" : "Restore"}</Button>}
      {offers.task && <RestoreOnAccount entry={entry} busy={busy} onRestored={opened} />}
      {offers.newTask && <Button variant={offers.task ? "outline" : "primary"} size="sm" disabled={busy}
        title="Make a new task like this one's and start the conversation there"
        onClick={() => void restore("new_task")}>Restore into a new task</Button>}
      <Button variant="outline" size="sm" disabled={busy || held}
        title={held ? "Stop or dismiss its agent first" : undefined}
        onClick={() => setForgetting(true)}>Forget</Button>
    </div>
    {entry.can_start_fresh && <StartFresh entry={entry} busy={busy} onStart={(workingDir) => void restore(freshTarget(entry), { workingDir })} />}
    {forgetting && <ConfirmDialog title="Forget this session?" destructive confirmLabel="Forget"
      message="It leaves Session history for good. The tool's own transcript, and the task's Resume, are left as they are."
      onConfirm={() => { setForgetting(false); void forget() }} onCancel={() => setForgetting(false)} />}
  </>
}
