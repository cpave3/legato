import { useState } from "react"
import { accountMoveCacheNote, type ClaudeAccountChoice } from "../lib/claudeAccounts"
import type { AccountMoveRequest } from "./useAccountMove"
import { Button } from "./ui/Button"
import { Dialog, DialogBody, DialogFooter, DialogHeader, DialogPanel, DialogTitle } from "./ui/Dialog"

// AccountMoveDialog asks which Claude account a conversation moves to
// (useAccountMove opens it), and shows why a move was refused.
export function AccountMoveDialog({ request, accounts, onClose }: { request: AccountMoveRequest; accounts: ClaudeAccountChoice[]; onClose: () => void }) {
  const [chosen, setChosen] = useState(accounts[0]?.name ?? "")
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  const account = accounts.find((a) => a.name === chosen)

  const submit = async () => {
    if (!account) return
    setBusy(true)
    setError("")
    try {
      await request.move(account.name)
      onClose()
      request.onMoved?.(account.label)
    } catch (reason) {
      setError(reason instanceof Error ? reason.message : String(reason))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Dialog open onClose={busy ? () => {} : onClose}>
      <DialogPanel className="max-w-sm">
        <DialogHeader>
          <DialogTitle>{request.verb} on another account</DialogTitle>
        </DialogHeader>
        <DialogBody>
          <fieldset className="m-0 flex flex-col gap-1 border-0 p-0">
            <legend className="mb-1 text-xs text-zinc-400">Claude account</legend>
            {accounts.map((a) => (
              <label key={a.name} className="flex cursor-pointer items-center gap-2 rounded px-2 py-1.5 text-sm text-zinc-200 hover:bg-zinc-800">
                <input type="radio" name="claude-account" value={a.name} checked={chosen === a.name} onChange={() => setChosen(a.name)} disabled={busy} />
                <span>{a.label}</span>
                {a.label.toLowerCase() !== a.name.toLowerCase() && a.name !== "default" && <span className="text-xs text-zinc-500">{a.name}</span>}
              </label>
            ))}
          </fieldset>
          <p className="m-0 text-xs text-zinc-400">{accountMoveCacheNote}</p>
          {error && <p role="alert" className="m-0 break-words text-xs text-red-400">{error}</p>}
        </DialogBody>
        <DialogFooter>
          <Button type="button" variant="ghost" size="sm" onClick={onClose} disabled={busy}>Cancel</Button>
          <Button type="button" variant="primary" size="sm" onClick={() => void submit()} disabled={busy || !account}>
            {account ? `${request.verb} on ${account.label}` : request.verb}
          </Button>
        </DialogFooter>
      </DialogPanel>
    </Dialog>
  )
}
