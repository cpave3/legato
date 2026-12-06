import { AlertTriangle, Save, Trash2 } from "lucide-react"
import { triggersState } from "../../lib/workflowView"
import { Button } from "../ui/Button"
import { WorkflowItemHeader } from "../workflow-canvas/WorkflowItemHeader"
import { FolderPicker, ModeSwitch, UndoRedo } from "./EditorLayouts"
import { headerFacts, problemsLabel, type BackLink, type EditorPage } from "./editorPage"

// ProblemsButton says how many errors the check found, and shows or folds
// the Problems.
function ProblemsButton({ page }: { page: EditorPage }) {
  const { checked, errors } = page.editor
  return <Button size="sm" variant="ghost" aria-expanded={page.editorMode === "visual" ? page.showProblems : undefined} onClick={() => page.setShowProblems(!page.showProblems)} className={errors > 0 ? "text-lw-danger" : "text-lw-text-2"}>
    <AlertTriangle size={14} aria-hidden="true" />{problemsLabel(checked !== null, errors)}
  </Button>
}

function SaveButton({ page }: { page: EditorPage }) {
  const { canSave, saving } = page.editor
  return <Button size="sm" disabled={!canSave} onClick={() => void saving.save()}><Save size={14} aria-hidden="true" />{page.mode === "new" ? "Create" : "Save"}</Button>
}

// EditorHeader is the row over the editor: the workflow, its triggers'
// state, and the editor's actions. On a phone Problems and Save are in the
// save bar instead.
export function EditorHeader({ page, back }: { page: EditorPage; back: BackLink }) {
  const { mode, narrow, editor } = page
  const { doc, saving } = editor
  const facts = headerFacts(doc, editor.folders, editor.folder)
  return <WorkflowItemHeader back={back} title={facts.title} facts={<>
    <span className="font-lw-mono">{facts.fileName}</span>
    {facts.folderLabel && <span>{facts.folderLabel}</span>}
    {mode === "edit" && <span>{triggersState(editor.notice.triggerStates.map(state => state.enabled))}</span>}
  </>} actions={<div className="flex flex-wrap items-center gap-2">
    {!narrow && <ProblemsButton page={page} />}
    <ModeSwitch mode={page.editorMode} onMode={page.switchMode} />
    {doc.editable && <UndoRedo history={doc.history} />}
    {mode === "new" && <FolderPicker folders={editor.folders} value={editor.folder} onChange={editor.setFolder} />}
    {mode === "edit" && doc.file?.editable && <Button variant="danger-outline" size="sm" disabled={saving.busy} onClick={saving.askDelete}><Trash2 size={14} aria-hidden="true" />Delete</Button>}
    {doc.editable && !narrow && <SaveButton page={page} />}
  </div>} />
}

// PhoneSaveBar holds Problems and Save at the foot of a phone's screen.
export function PhoneSaveBar({ page }: { page: EditorPage }) {
  return <div role="toolbar" aria-label="Save" className="fixed inset-x-0 bottom-0 z-50 flex items-center justify-between gap-2 border-t border-lw-line bg-lw-surface px-4 py-2">
    <ProblemsButton page={page} />
    <SaveButton page={page} />
  </div>
}
