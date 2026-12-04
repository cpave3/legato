import { useMemo, useState } from "react"
import { useNavigate } from "react-router-dom"
import { useQueryClient } from "@tanstack/react-query"
import { useServer } from "../../hooks/useServer"
import { queryKeys } from "../../lib/query"
import { createWorkflowFile, deleteWorkflowFile, saveWorkflowFile, upgradeWorkflowFile, WorkflowFileError, type WorkflowCheck, type WorkflowDiagnostic } from "../../lib/workflowFiles"
import { reasonText } from "../../lib/nativeAgentView"
import type { WorkflowDocument } from "./useWorkflowDocument"

export type Conflict = { yaml: string; digest: string }

// Where a new workflow goes once created: one saved with a paused trigger
// stays in the editor, which says so and offers to turn it on; any other
// opens its page.
function afterCreate(name: string, text: string): { to: string; state?: { saved: true } } {
  const page = `/workflows/${encodeURIComponent(name)}`
  return /^\s+enabled:\s*false\b/m.test(text) ? { to: `${page}/edit`, state: { saved: true } } : { to: page }
}

// What a refused save asks: to settle a file changed on disk, or to
// confirm the triggers it switches on. Anything else is an error.
function saveRefusal(reason: unknown): { conflict?: Conflict; triggers?: string[] } {
  if (!(reason instanceof WorkflowFileError)) return {}
  if (reason.code === "stale") return { conflict: { yaml: String(reason.body.yaml ?? ""), digest: String(reason.body.digest ?? "") } }
  if (reason.code === "confirm_triggers") return { triggers: reason.triggers }
  return {}
}

function deleteRefusal(reason: unknown): string {
  if (reason instanceof WorkflowFileError && reason.code === "stale") return "The file changed on disk since you opened it: reload the page before deleting it."
  return reasonText(reason)
}

type SaveOptions = {
  folder: string
  // Stops keeping the draft and asking before leaving.
  forget: () => void
  // A file was saved over (not a new one created).
  onSaved: () => void
  setError: (message: string) => void
}

export type WorkflowSave = ReturnType<typeof useWorkflowSave>

// useWorkflowSave creates or saves the file, and deletes it, with what each
// can stop to ask: a file changed on disk, triggers a save switches on, and
// whether to delete at all.
export function useWorkflowSave(doc: WorkflowDocument, { folder, forget, onSaved, setError }: SaveOptions) {
  const { baseUrl } = useServer()
  const navigate = useNavigate()
  const client = useQueryClient()
  const [busy, setBusy] = useState(false)
  const [conflict, setConflict] = useState<Conflict | null>(null)
  const [triggers, setTriggers] = useState<string[] | null>(null)
  const [deleting, setDeleting] = useState(false)
  const refresh = () => client.invalidateQueries({ queryKey: queryKeys.workflowDefinitions(baseUrl) })

  const create = async (text: string, confirmTriggers: boolean) => {
    const created = await createWorkflowFile(baseUrl, text, folder, confirmTriggers)
    forget()
    await refresh()
    const next = afterCreate(created.name, text)
    navigate(next.to, { state: next.state })
  }
  const overwrite = async (text: string, confirmTriggers: boolean) => {
    const result = await saveWorkflowFile(baseUrl, doc.name, text, doc.digest, confirmTriggers)
    doc.markSaved(text, result.digest)
    setTriggers(null)
    onSaved()
    await refresh()
  }
  const refused = (reason: unknown) => {
    const { conflict, triggers } = saveRefusal(reason)
    if (conflict) setConflict(conflict)
    else if (triggers) setTriggers(triggers)
    else setError(reasonText(reason))
  }

  const save = async (confirmTriggers = false) => {
    const { text } = doc
    if (text === null) return
    setBusy(true)
    setError("")
    try {
      await (doc.mode === "new" ? create : overwrite)(text, confirmTriggers)
    } catch (reason) {
      refused(reason)
    } finally {
      setBusy(false)
    }
  }

  const remove = async () => {
    setBusy(true)
    try {
      await deleteWorkflowFile(baseUrl, doc.name, doc.digest)
      forget()
      await refresh()
      navigate("/workflows?tab=workflows")
    } catch (reason) {
      setError(deleteRefusal(reason))
      setDeleting(false)
    } finally {
      setBusy(false)
    }
  }

  return {
    busy,
    save,
    conflict,
    reloadConflict: (seen: Conflict) => { doc.reload(seen.yaml, seen.digest); setConflict(null) },
    keepEdits: (seen: Conflict) => { doc.adopt(seen.digest); setConflict(null) },
    triggers,
    cancelTriggers: () => setTriggers(null),
    deleting,
    askDelete: () => setDeleting(true),
    cancelDelete: () => setDeleting(false),
    remove,
  }
}

type UpgradeNotes = { text: string; notes: WorkflowDiagnostic[] }

// useUpgrade offers a file of schema_version 1 Upgrade to v2: the server
// rewrites the text as legato workflow upgrade does, keeping comments, and
// it goes into the editor as one change, which Undo takes back.
export function useUpgrade(doc: WorkflowDocument, checked: WorkflowCheck | null, setError: (message: string) => void) {
  const { baseUrl } = useServer()
  const { text, history: { push } } = doc
  // What Upgrade to v2 left to do by hand, for the text it made.
  const [upgraded, setUpgraded] = useState<UpgradeNotes | null>(null)
  const [upgrading, setUpgrading] = useState(false)
  // The check's diagnostics, then what the upgrade left to do by hand, while
  // the text is the one it made.
  const diagnostics = useMemo(() => [...(checked?.diagnostics ?? []), ...(upgraded && upgraded.text === text ? upgraded.notes : [])], [checked, upgraded, text])
  const upgrade = async (label = "Upgrade to v2") => {
    if (text === null) return
    setUpgrading(true)
    try {
      const result = await upgradeWorkflowFile(baseUrl, text)
      if (result.changed) push(result.yaml, label)
      setUpgraded(result.notes.length > 0 ? { text: result.yaml, notes: result.notes } : null)
    } catch (err) {
      setError(`Could not upgrade the file: ${reasonText(err)}`)
    } finally {
      setUpgrading(false)
    }
  }
  return {
    diagnostics,
    versionOne: text !== null && /^schema_version:[ \t]*1[ \t]*(#.*)?$/m.test(text),
    upgrading,
    upgrade,
  }
}
