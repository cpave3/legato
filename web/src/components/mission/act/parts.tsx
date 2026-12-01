import type { WorkDecision, WorkItem } from "../../../lib/workItems"
import { InlineNotice } from "../../ui/InlineNotice"
import { Notices } from "./Notices"
import { useActs } from "./useActs"

// What every dialog of a decision is given. gone says the decision ended
// since it was opened.
export interface DecisionDialogProps { item: WorkItem; decision: WorkDecision; gone: boolean; off: boolean; onClose: () => void }

// DialogNotices says why a dialog's buttons are off, or what failed.
export function DialogNotices({ item, decision, gone, off }: Omit<DecisionDialogProps, "onClose">) {
  const { error, moved } = useActs().said(item, decision)
  return <>
    {gone && <InlineNotice>{moved ?? "This no longer waits for you."}</InlineNotice>}
    <Notices off={off} error={error ?? ""} />
  </>
}

// ReadFailed says what a dialog asks about could not be read.
export function ReadFailed({ error }: { error: Error }) {
  return <p role="alert" className="m-0 text-sm text-lw-error">{error.message}</p>
}
