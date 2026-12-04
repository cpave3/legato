import { AlertTriangle, Save, Trash2 } from "lucide-react"
import { triggersState } from "../../lib/workflowView"
import { Button } from "../ui/Button"
import { CanvasHeader } from "../workflow-canvas/WorkflowCanvas"
import { FolderPicker, ModeSwitch, UndoRedo } from "./EditorLayouts"
import { headerFacts, problemsLabel, type BackLink, type EditorPage } from "./editorPage"

// ProblemsButton says how many errors the check found, and shows or folds
// the Problems.
function ProblemsButton({ page }: { page: EditorPage }) {
  const { checked, errors } = page.editor
  return <Button size="sm" variant="ghost" aria-expanded={page.editorMode === "visual" ? page.showProblems : undefined} onClick={() => page.setShowProblems(!page.showProblems)} className={errors > 0 ? "text-lw-danger" : "text-lw-text-2"}>
    <AlertTriangle size={13} />{problemsLabel(checked !== null, errors)}
  </Button>
}

function SaveButton({ page }: { page: EditorPage }) {
  const { canSave, saving } = page.editor
  return <Button size="sm" disabled={!canSave} onClick={() => void saving.save()}><Save size={13} />{page.mode === "new" ? "Create" : "Save"}</Button>
}

// EditorHeader is the row over the editor: the workflow, its triggers'
// state, and the editor's actions. On a phone Problems and Save are in the
// save bar instead.
export function EditorHeader({ page, back }: { page: EditorPage; back: BackLink }) {
  const { mode, narrow, editor } = page
  const { doc, saving } = editor
  const facts = headerFacts(doc, editor.folders, editor.folder)
  return <CanvasHeader back={back} title={facts.title}
    subtitle={<><span className="font-lw-mono">{facts.fileName}</span>{facts.folderLabel ? ` · ${facts.folderLabel}` : ""}</>}>
    {mode === "edit" && <span className="shrink-0 text-[13px] text-lw-text-2">{triggersState(editor.notice.triggerStates.map(state => state.enabled))}</span>}
    <div className="flex flex-wrap items-center gap-2">
      {!narrow && <ProblemsButton page={page} />}
      <ModeSwitch mode={page.editorMode} onMode={page.switchMode} />
      {doc.editable && <UndoRedo history={doc.history} />}
      {mode === "new" && <FolderPicker folders={editor.folders} value={editor.folder} onChange={editor.setFolder} />}
      {mode === "edit" && doc.file?.editable && <Button variant="outline" size="sm" disabled={saving.busy} onClick={saving.askDelete}><Trash2 size={13} />Delete</Button>}
      {doc.editable && !narrow && <SaveButton page={page} />}
    </div>
  </CanvasHeader>
}

// PhoneSaveBar holds Problems and Save at the foot of a phone's screen.
export function PhoneSaveBar({ page }: { page: EditorPage }) {
  return <div role="toolbar" aria-label="Save" className="fixed inset-x-0 bottom-0 z-50 flex items-center justify-between gap-2 border-t border-lw-line bg-lw-surface px-4 py-2">
    <ProblemsButton page={page} />
    <SaveButton page={page} />
  </div>
}
