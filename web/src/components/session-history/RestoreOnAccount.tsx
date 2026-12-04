import { Button } from "../ui/Button"
import { useAccountMove } from "../useAccountMove"
import { useServer } from "../../hooks/useServer"
import { restoreSession, type SessionEntry } from "../../lib/sessionHistory"

// RestoreOnAccount restores a Claude Code conversation in its task on another
// Claude account, for when the one it ran on is out of usage; the picker
// shows a refusal. Nothing for another tool, the Reeve, or with no account to
// move to.
export function RestoreOnAccount({ entry, busy, onRestored }: { entry: SessionEntry; busy: boolean; onRestored: (taskId: string) => Promise<void> }) {
  const { baseUrl } = useServer()
  const accountMove = useAccountMove()
  if (entry.reeve || entry.agent_kind !== "claude-code" || accountMove.accountsFor(undefined).length === 0) return null
  const ask = () => accountMove.ask({
    verb: "Restore",
    current: undefined,
    move: async (account) => {
      await onRestored((await restoreSession(baseUrl, entry.id, "task", undefined, account)) || entry.task_id)
    },
  })
  return <>
    <Button variant="outline" size="sm" disabled={busy} title="Restore it on another Claude account, for when this one is out of usage" onClick={ask}>Restore on account…</Button>
    {accountMove.dialog}
  </>
}
