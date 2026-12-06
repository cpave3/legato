import { useState } from "react"
import { useWorkflows } from "../../hooks/useWorkflow"
import { fixLabel, type WorkflowDiagnosticFix } from "../../lib/workflowFiles"
import { useBuilderOptions } from "./useBuilderOptions"
import { useSavedNotice } from "./useSavedNotice"
import { useWorkflowCheck } from "./useWorkflowCheck"
import { useKeptDraft, useWorkflowDocument } from "./useWorkflowDocument"
import { useUpgrade, useWorkflowSave } from "./useWorkflowSave"
import type { HeldYaml } from "./WorkflowOutline"

export type WorkflowEditor = ReturnType<typeof useWorkflowEditor>

// useWorkflowEditor is what the editor works on, whichever way it is shown:
// the document, the server's check of it, its save, and what may be saved.
export function useWorkflowEditor(mode: "new" | "edit", name: string) {
  const workflows = useWorkflows()
  // Item YAML the outline holds until it reads (LEG-505): kept here so it
  // outlives a switch to the whole file's YAML, and counted as unsaved.
  const [heldYaml, setHeldYaml] = useState<HeldYaml>({})
  const [lastGood, setLastGood] = useState<string | null>(null)
  const [error, setError] = useState("")
  const [folder, setFolder] = useState("global")
  const [pendingEdits, setPendingEdits] = useState(false)
  const doc = useWorkflowDocument(mode, name)
  const notice = useSavedNotice(workflows, name, mode === "edit", setError)
  const options = useBuilderOptions()
  const { checked, checkError, graph } = useWorkflowCheck(doc.text)
  const upgrade = useUpgrade(doc, checked, setError)
  const { diagnostics } = upgrade
  const holding = Object.keys(heldYaml).length > 0
  const dirty = pendingEdits || holding || doc.changed
  const kept = useKeptDraft(doc, dirty)
  const saving = useWorkflowSave(doc, { folder, forget: kept.forget, onSaved: notice.show, setError })
  const errors = diagnostics.filter(d => d.severity === "error").length
  // A diagnostic's quick fix: "upgrade" is the server's upgrade, which
  // rewrites the deprecated inline review step to call review-loop (and, on
  // a version 1 file, upgrades the file to version 2).
  const quickFix = (made: WorkflowDiagnosticFix) => { if (made === "upgrade") void upgrade.upgrade(fixLabel(made)) }
  return {
    doc,
    notice,
    options,
    checked,
    checkError,
    graph,
    upgrade,
    diagnostics,
    errors,
    saving,
    error,
    folders: workflows.data?.folders ?? [],
    folder,
    setFolder,
    held: heldYaml,
    holding,
    setHeld: setHeldYaml,
    lastGood,
    setLastGood,
    setPendingEdits,
    fix: doc.editable && !upgrade.upgrading ? quickFix : undefined,
    // The dialog that asks before a link leaves unsaved changes.
    leaveDialog: kept.dialog,
    canSave: doc.editable && !saving.busy && checked !== null && errors === 0 && (mode === "new" || dirty),
  }
}
