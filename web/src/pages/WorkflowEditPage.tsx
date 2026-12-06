import { lazy, Suspense, useState } from "react"
import { useParams } from "react-router-dom"
import { LoadingState } from "../components/ui/LoadingState"
import { useMediaQuery } from "../hooks/useMediaQuery"
import { EditFrame } from "../components/workflow-editor/EditorLayouts"
import { EditorBody } from "../components/workflow-editor/EditorBody"
import { EditorHeader, PhoneSaveBar } from "../components/workflow-editor/EditorHeader"
import { LoadFailed, NewWorkflowStart } from "../components/workflow-editor/EditorStart"
import { backLink, type EditorPage } from "../components/workflow-editor/editorPage"
import { useEditorKeys } from "../components/workflow-editor/useEditorKeys"
import { useEditorMode } from "../components/workflow-editor/useEditorMode"
import { useSheetSelection } from "../components/workflow-editor/useSheetSelection"
import { useWorkflowEditor } from "../components/workflow-editor/useWorkflowEditor"
import { useYamlCursor } from "../components/workflow-editor/useYamlCursor"

// Drops held item YAML that no longer belongs to the text, in either mode.
const HeldYamlReconciler = lazy(() => import("../components/workflow-editor/HeldYamlReconciler"))

// WorkflowEditPage is a workflow's YAML in the editor: a new one
// (/workflows/new, saved to a folder chosen here) or a file's real text
// (/workflows/:name/edit, saved over the version it was opened at).
export function WorkflowEditPage({ mode }: { mode: "new" | "edit" }) {
  const { name = "" } = useParams()
  const narrow = useMediaQuery("(max-width: 767px)")
  const sheet = useSheetSelection(narrow)
  const [showProblems, setShowProblems] = useState(false)
  const yaml = useYamlCursor()
  const { editorMode, switchMode, toggleMode } = useEditorMode()
  const editor = useWorkflowEditor(mode, name)
  const { doc, saving } = editor
  useEditorKeys({ save: () => void saving.save(), canSave: editor.canSave, toggle: toggleMode })
  const back = backLink(mode, name)

  if (doc.loadError) return <LoadFailed back={back} error={doc.loadError} onRetry={doc.retry} />
  if (doc.text === null && mode === "new") return <NewWorkflowStart doc={doc} back={back} narrow={narrow} />
  if (doc.text === null) return <EditFrame back={back} title={name}><LoadingState label="Opening the file…" size="inline" /></EditFrame>

  const page: EditorPage = { mode, text: doc.text, editor, narrow, sheet, yaml, editorMode, switchMode, showProblems, setShowProblems }
  return <main className="flex min-h-0 flex-1 flex-col overflow-hidden font-lw text-lw-text">
    <EditorHeader page={page} back={back} />
    <EditorBody page={page} />
    {editor.holding && <Suspense fallback={null}><HeldYamlReconciler text={doc.text} held={editor.held} onHeld={editor.setHeld} /></Suspense>}
    {narrow && doc.editable && <PhoneSaveBar page={page} />}
    {editor.leaveDialog}
  </main>
}
