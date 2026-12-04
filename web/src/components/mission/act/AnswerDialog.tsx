import { useEffect, useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { useApprovals } from "../../../hooks/useApprovals"
import { useAttention } from "../../../hooks/useAttention"
import { useServer } from "../../../hooks/useServer"
import { executeAttentionAction, type AttentionItem } from "../../../lib/attention"
import { readWorkAgain } from "../../../lib/query"
import { showApproval } from "../../../lib/railState"
import { ApprovalCard } from "../../approvals/ApprovalTray"
import { NeedsYouRow } from "../../needsYou/NeedsYouRow"
import { Dialog, DialogBody, DialogClose, DialogHeader, DialogPanel, DialogTitle } from "../../ui/Dialog"
import { InlineNotice } from "../../ui/InlineNotice"
import { DialogNotices, type DecisionDialogProps } from "./parts"

// useAsked is what a decision answers: the request, or the note an agent
// posted; else why there is none.
function useAsked(id?: string) {
  const approvals = useApprovals()
  const attention = useAttention()
  const approval = approvals.data.find((each) => each.id === id)
  const note = attention.data?.find((each) => each.producer === "operator_items" && each.source_key === id)
  const failed = approvals.error ?? attention.error
  const none = failed ?? (attention.loading ? "Reading it…" : "It waits for no answer any more, or not here.")
  return { approval, note, none, refresh: approvals.refresh }
}

// AnswerDialog takes an agent's question, or an approval, with the card the
// tray has for it. One that needs a signature is signed in the tray.
export function AnswerDialog(props: DecisionDialogProps) {
  const { item, decision, off, gone, onClose } = props
  const { baseUrl } = useServer()
  const client = useQueryClient()
  const asked = useAsked(decision.on?.id)
  const signed = asked.approval?.signed ? asked.approval.id : ""
  useEffect(() => {
    if (!signed) return
    onClose()
    showApproval(signed)
    // eslint-disable-next-line react-hooks/exhaustive-deps -- once, when it is known to need a signature; a new onClose is not a reason to close again
  }, [signed])
  const done = async () => {
    await Promise.all([asked.refresh(), readWorkAgain(client, baseUrl)])
    onClose()
  }
  if (signed) return null
  return (
    <Dialog open onClose={onClose}>
      <DialogPanel>
        <DialogHeader><DialogTitle>{item.key}: {decision.verb}</DialogTitle><DialogClose /></DialogHeader>
        <DialogBody className="flex flex-col gap-3">
          <fieldset disabled={off} className="m-0 flex min-w-0 flex-col gap-2 border-0 p-0"><Asked {...asked} onDone={done} /></fieldset>
          <DialogNotices {...props} gone={gone && !!(asked.approval ?? asked.note)} />
        </DialogBody>
      </DialogPanel>
    </Dialog>
  )
}

function Asked({ approval, note, none, onDone }: ReturnType<typeof useAsked> & { onDone: () => Promise<void> }) {
  if (approval) return <ApprovalCard approval={approval} focused={false} onDone={onDone} />
  return note ? <OperatorItem item={note} onDone={onDone} /> : <InlineNotice>{none}</InlineNotice>
}

// OperatorItem is a note an agent posted for the operator, with its answers.
function OperatorItem({ item, onDone }: { item: AttentionItem; onDone: () => Promise<void> }) {
  const { baseUrl } = useServer()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState("")
  const act = async (action: string, text?: string) => {
    setBusy(true)
    setError("")
    try {
      await executeAttentionAction(baseUrl, item.id, action, item.source_revision, text === undefined ? {} : { text })
      await onDone()
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : String(cause))
      setBusy(false)
    }
  }
  return <>
    <NeedsYouRow item={item} pending={busy} onAction={(_, action, text) => { void act(action, text) }} />
    {error && <InlineNotice variant="error">{error}</InlineNotice>}
  </>
}
