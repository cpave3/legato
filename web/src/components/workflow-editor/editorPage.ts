import type { BackLink } from "../workflow-canvas/WorkflowItemHeader"
import type { EditorMode } from "./EditorLayouts"
import type { SheetSelection } from "./useSheetSelection"
import type { WorkflowDocument } from "./useWorkflowDocument"
import type { WorkflowEditor } from "./useWorkflowEditor"
import type { YamlCursor } from "./useYamlCursor"

// EditorPage is what the header, the body and the phone's save bar share
// once the text is open.
export type EditorPage = {
  mode: "new" | "edit"
  text: string
  editor: WorkflowEditor
  narrow: boolean
  sheet: SheetSelection
  yaml: YamlCursor
  editorMode: EditorMode
  switchMode: (mode: EditorMode) => void
  showProblems: boolean
  setShowProblems: (show: boolean) => void
}

export type { BackLink }

// A new workflow goes back to the list; a file to its workflow's page.
export function backLink(mode: "new" | "edit", name: string): BackLink {
  if (mode === "new") return { to: "/workflows?tab=workflows", label: "All workflows" }
  return { to: `/workflows/${encodeURIComponent(name)}`, label: "Back to the workflow" }
}

// The header's problems button: how many errors the check found.
export function problemsLabel(checked: boolean, errors: number): string {
  if (!checked) return "Checking…"
  if (errors === 0) return "No problems"
  return `${errors} ${errors === 1 ? "problem" : "problems"}`
}

// What the header says: the workflow's title, its file name, and its folder.
export function headerFacts(doc: WorkflowDocument, folders: { id: string; label: string }[], folder: string) {
  const isNew = doc.mode === "new"
  const text = doc.text ?? ""
  const title = /^title:[ \t]*(.+?)[ \t]*(#.*)?$/m.exec(text)?.[1]?.replace(/^["']|["']$/g, "")
  const label = folders.find(f => f.id === (isNew ? folder : doc.file?.folder))?.label
  return {
    title: title || (isNew ? "New workflow" : doc.name),
    fileName: isNew ? /^name:[ \t]*(\S+)/m.exec(text)?.[1] ?? "" : doc.name,
    folderLabel: label ?? (isNew ? "Your workflows" : ""),
  }
}
