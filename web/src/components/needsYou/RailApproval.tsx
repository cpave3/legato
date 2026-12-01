import type { AttentionItem } from "../../lib/attention"
import type { Approval } from "../../lib/approvals"
import { shortAge } from "../../lib/needsYou"
import { approvalQuestions } from "../../lib/questionDrafts"
import { ApprovalCard } from "../approvals/ApprovalTray"
import { EntryHead } from "./NeedsYouRow"
import { QuestionRow } from "./QuestionRow"

// RailApproval is one pending approval in the rail or the phone's sheet: an
// agent's question as a compact row, anything else as its card.
export function RailApproval({ approval, of, wanted, inView, onDone }: { approval: Approval; of?: AttentionItem; wanted: string | null; inView: string | null; onDone: () => Promise<void> }) {
  if (approvalQuestions(approval).length > 0) {
    return <QuestionRow approval={approval} of={of} focused={approval.id === wanted} here={inView !== null && approval.task_id === inView} onDone={onDone} />
  }
  const head = <EntryHead item={{ signal_kind: "approval", task_id: approval.task_id, task_key: of?.task_key, work_href: of?.work_href }}
    here={inView !== null && approval.task_id === inView} when={<span>· {shortAge(approval.created_at)}</span>} />
  return <ApprovalCard approval={approval} focused={approval.id === wanted} head={head} onDone={onDone} />
}
