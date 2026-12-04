import type { ReactNode } from "react"
import { CheckFailed, ConfirmDelete, ConfirmTriggers, ConflictNotice, DraftOffer, ReadOnlyNote, SavedPaused, UpgradeBanner } from "./EditorNotices"
import type { SavedNotice } from "./useSavedNotice"
import type { WorkflowDocument } from "./useWorkflowDocument"
import type { WorkflowSave } from "./useWorkflowSave"

type NoticeSources = {
  doc: WorkflowDocument
  upgrade: { versionOne: boolean; upgrading: boolean; upgrade: () => Promise<void> }
  notice: SavedNotice
  saving: WorkflowSave
  error: string
  checkError: string
}

// editorNotices are the editor's notices and questions, in their order,
// those that apply now only.
export function editorNotices({ doc, upgrade, notice, saving, error, checkError }: NoticeSources): ReactNode[] {
  const { file, draft } = doc
  const { conflict, triggers } = saving
  return [
    doc.mode === "edit" && file && !file.editable && <ReadOnlyNote key="read-only" reason={file.reason} />,
    upgrade.versionOne && doc.editable && <UpgradeBanner key="v1" disabled={upgrade.upgrading} onUpgrade={() => void upgrade.upgrade()} />,
    notice.shown && <SavedPaused key="saved" notice={notice} />,
    draft && <DraftOffer key="draft" what="this workflow" notice onRestore={() => doc.restoreDraft(draft)} onDiscard={doc.discardDraft} />,
    error && <p key="error" role="alert" className="break-words rounded-lg border border-lw-danger-line bg-lw-error-soft p-3 text-sm text-lw-danger shadow-[var(--shadow-lw-panel)]">{error}</p>,
    checkError && <CheckFailed key="check" error={checkError} />,
    conflict && <ConflictNotice key="conflict" conflict={conflict} saving={saving} />,
    triggers && <ConfirmTriggers key="triggers" triggers={triggers} saving={saving} />,
    saving.deleting && <ConfirmDelete key="delete" path={file?.path} saving={saving} />,
  ].filter(Boolean)
}
