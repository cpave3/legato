import type { AttentionAction, AttentionItem } from "../../lib/attention"
import { useConfirm } from "../ui/useConfirm"

// useAskFirst asks before an action that says what it confirms, in the app's
// own dialog: its question, the item it is about, and the action's verb.
// asked is true at once for any other action. Render dialog once.
export function useAskFirst(item: Pick<AttentionItem, "title">) {
  const { confirm, dialog } = useConfirm()
  const asked = (action: AttentionAction): boolean | Promise<boolean> =>
    !action.confirmation || confirm({ title: action.confirmation, message: item.title, confirmLabel: action.label, destructive: action.kind === "execute" })
  return { asked, dialog }
}
