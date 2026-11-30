import { useApprovals } from "../../hooks/useApprovals"
import { useClaimFocusNotice } from "../../hooks/useFocusNotice"
import { useServer } from "../../hooks/useServer"
import { useToast } from "../../hooks/useToast"
import { decideApproval } from "../../lib/approvals"
import { useFocusMode } from "../../lib/focusMode"
import { AgentEnsemble, type AgentEnsembleProps } from "../AgentEnsemble"
import { FocusNotice } from "../FocusNotice"

// EnsembleWithApprovals is the ensemble with the approvals waiting for the
// operator, so a card in a stage band can allow or deny its agent's. It
// reads them only while the ensemble is shown.
export function EnsembleWithApprovals(props: Omit<AgentEnsembleProps, "approvals" | "onDecide">) {
  const { baseUrl } = useServer()
  const { addToast } = useToast()
  const { data: approvals, refresh } = useApprovals()
  // The "Focus is on" notice docks in the ensemble's header, not above it.
  useClaimFocusNotice()
  const focusMode = useFocusMode()
  return (
    <AgentEnsemble
      {...props}
      focusNotice={focusMode && approvals.length === 0 ? <FocusNotice compact /> : undefined}
      approvals={approvals}
      onDecide={(approval, decision) => {
        decideApproval(baseUrl, approval.id, decision)
          .then(refresh)
          .catch((error: unknown) => addToast(error instanceof Error ? error.message : "Could not answer the approval", "error"))
      }}
    />
  )
}
