import { Dialog, DialogPanel, DialogHeader, DialogTitle, DialogBody, DialogFooter } from "./ui/Dialog"
import type { PendingPlanSubtask } from "../lib/swarm"
import { X, FileText, Users, HardDrive } from "lucide-react"
import { Button } from "./ui/Button"
import { InlineNotice } from "./ui/InlineNotice"
import { usePendingPlan, useVerdictForm } from "./usePlanApproval"

const fieldLabel = "flex items-center gap-1.5 text-xs font-medium text-lw-text-2"

export function PlanApprovalModal() {
  const form = useVerdictForm()
  const { plan, isOpen, isExtension, close, markVerdicted } = usePendingPlan(form.reset)

  if (!isOpen || !plan) return null

  const handleClose = () => {
    close()
    form.reset()
  }

  return (
    <Dialog open={isOpen} onClose={handleClose}>
      <DialogPanel className="w-full max-w-xl rounded-xl border border-lw-line-strong bg-lw-surface font-lw text-lw-text shadow-[var(--shadow-lw-overlay)]">
        <DialogHeader className="flex items-center justify-between border-b border-lw-line px-5 py-3">
          <DialogTitle className="text-base font-semibold text-lw-text">
            {isExtension ? "Extension plan — append to existing swarm" : "Plan proposed"}
          </DialogTitle>
          <Button variant="ghost" size="icon-sm" aria-label="Close" onClick={handleClose}>
            <X size={16} aria-hidden="true" />
          </Button>
        </DialogHeader>

        <DialogBody className="space-y-4 px-5 py-4">
          {form.verdictError && <InlineNotice variant="error">{form.verdictError}</InlineNotice>}

          <div className="space-y-1">
            <div className={fieldLabel}>Parent task</div>
            <div className="font-lw-mono text-sm text-lw-text">{plan.parent_task_id}</div>
          </div>

          {/* What the plan proposes, or why it cannot be shown. */}
          {plan.plan ? (
            <>
              <div className="space-y-1">
                <div className={fieldLabel}><HardDrive size={12} aria-hidden="true" />Working directory</div>
                <div className="font-lw-mono text-sm text-lw-text">{plan.plan.header.working_dir}</div>
              </div>

              {plan.plan.header.summary && (
                <div className="space-y-1">
                  <div className={fieldLabel}><FileText size={12} aria-hidden="true" />Summary</div>
                  <div className="whitespace-pre-wrap text-sm text-lw-text">{plan.plan.header.summary}</div>
                </div>
              )}

              <div className="space-y-2">
                <div className={fieldLabel}><Users size={12} aria-hidden="true" />Sub-tasks ({plan.plan.subtasks.length})</div>
                <div className="space-y-2">
                  {plan.plan.subtasks.map((st, i) => (
                    <SubtaskRow key={i} subtask={st} index={i} />
                  ))}
                </div>
              </div>
            </>
          ) : plan.load_error ? (
            <InlineNotice variant="error">
              Could not load plan: {plan.load_error}
              <div className="mt-1 text-lw-text-2">Path: <span className="font-lw-mono">{plan.plan_path}</span></div>
            </InlineNotice>
          ) : (
            <div className="text-xs text-lw-text-2">
              Plan path: <span className="font-lw-mono text-lw-text">{plan.plan_path}</span>
            </div>
          )}

          {form.rejectMode && (
            <div className="space-y-2">
              <label htmlFor="plan-rejection-notes" className="text-xs font-medium text-lw-text-2">Rejection notes</label>
              <textarea
                id="plan-rejection-notes"
                value={form.notes}
                onChange={(e) => form.setNotes(e.target.value)}
                placeholder="Split the schema change into its own sub-task"
                rows={3}
                className="w-full resize-none rounded-md border border-lw-line-strong bg-lw-ground px-3 py-2 text-sm text-lw-text placeholder:text-lw-faint"
                autoFocus
              />
            </div>
          )}
        </DialogBody>

        <VerdictFooter
          rejectMode={form.rejectMode}
          sending={form.sending}
          onDismiss={handleClose}
          onApprove={() => form.approve(plan, markVerdicted)}
          onReject={() => form.reject(plan, markVerdicted)}
          onBack={form.back}
        />
      </DialogPanel>
    </Dialog>
  )
}

function SubtaskRow({ subtask, index }: { subtask: PendingPlanSubtask; index: number }) {
  return (
    <div className="rounded-lg border border-lw-line bg-lw-ground px-3 py-2.5">
      <div className="flex items-center gap-2">
        <span className="font-lw-mono text-xs text-lw-text-2">{index + 1}.</span>
        <span className="text-sm font-medium text-lw-text">{subtask.title}</span>
      </div>
      <div className="mt-1 flex flex-wrap gap-x-3 gap-y-1 text-xs text-lw-text-2">
        {subtask.role && <span>role: <span className="text-lw-text">{subtask.role}</span></span>}
        {subtask.agent && <span>agent: <span className="text-lw-text">{subtask.agent}</span></span>}
        {subtask.tier && <span>tier: <span className="text-lw-text">{subtask.tier}</span></span>}
        {subtask.scope && subtask.scope.length > 0 && <span>scope: <span className="text-lw-text">{subtask.scope.join(", ")}</span></span>}
      </div>
      {subtask.prompt && (
        <div className="mt-1.5 line-clamp-2 text-xs text-lw-text-2">
          {subtask.prompt}
        </div>
      )}
    </div>
  )
}

interface VerdictFooterProps {
  rejectMode: boolean
  sending: boolean
  onDismiss: () => void
  onApprove: () => void
  onReject: () => void
  onBack: () => void
}

// Dismiss, then the verdict bar (Reject, Approve); or, while writing
// rejection notes, Back and Reject with notes.
function VerdictFooter({ rejectMode, sending, onDismiss, onApprove, onReject, onBack }: VerdictFooterProps) {
  return (
    <DialogFooter className="flex flex-wrap items-center justify-end gap-2 border-t border-lw-line px-5 py-3">
      {!rejectMode ? (
        <>
          <Button variant="ghost" size="sm" onClick={onDismiss}>Dismiss</Button>
          <Button variant="danger-outline" size="sm" onClick={onReject}>Reject</Button>
          <Button variant="primary" size="sm" onClick={onApprove} disabled={sending}>{sending ? "Sending…" : "Approve"}</Button>
        </>
      ) : (
        <>
          <Button variant="ghost" size="sm" onClick={onBack}>Back</Button>
          <Button variant="danger-outline" size="sm" onClick={onReject} disabled={sending}>{sending ? "Sending…" : "Reject with notes"}</Button>
        </>
      )}
    </DialogFooter>
  )
}
