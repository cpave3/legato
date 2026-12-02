import { useCallback, useEffect, useState, type ReactNode } from "react"
import { useServer } from "../hooks/useServer"
import { fetchAdapters } from "../lib/adapters"
import { accountsToMoveTo, type ClaudeAccountChoice } from "../lib/claudeAccounts"
import { AccountMoveDialog } from "./AccountMoveDialog"

// A move of a Claude Code conversation to another Claude account, as the
// dialog asks for it.
export interface AccountMoveRequest {
  // "Resume" or "Restore": what the dialog's button does.
  verb: string
  // The account the conversation is on ("" for the default), undefined
  // when not known.
  current: string | undefined
  // Moves it, or throws why it could not.
  move: (account: string) => Promise<void>
  // Told once it moved, with the account's label.
  onMoved?: (label: string) => void
}

// useAccountMove asks which Claude account a conversation moves to. Render
// dialog once; accountsFor says which accounts a conversation on current
// can move to, so a caller offers the move only when there are some.
export function useAccountMove(): {
  accountsFor: (current: string | undefined) => ClaudeAccountChoice[]
  ask: (request: AccountMoveRequest) => void
  dialog: ReactNode
} {
  const { baseUrl } = useServer()
  const [configured, setConfigured] = useState<Array<{ name: string; label: string }>>()
  useEffect(() => {
    let live = true
    fetchAdapters(baseUrl)
      .then((adapters) => { if (live) setConfigured(adapters.accounts ?? []) })
      .catch(() => { if (live) setConfigured([]) })
    return () => { live = false }
  }, [baseUrl])
  const accountsFor = useCallback((current: string | undefined) => accountsToMoveTo(configured ?? [], current), [configured])
  const [request, setRequest] = useState<AccountMoveRequest | null>(null)
  const dialog = request && (
    <AccountMoveDialog request={request} accounts={accountsFor(request.current)} onClose={() => setRequest(null)} />
  )
  return { accountsFor, ask: setRequest, dialog }
}

