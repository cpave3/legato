import { LazyWorkflowOutline } from "./LazyWorkflowOutline"
import { LazyWorkflowYamlEditor } from "./LazyWorkflowYamlEditor"
import { PhoneLayout, ProblemsCard, YamlLayout, type EditorSlots } from "./EditorLayouts"
import type { EditorPage } from "./editorPage"
import { editorNotices } from "./noticeList"

// What every outline on the page is given: the check, the builder's
// options and the graph.
function sharedProps({ editor, narrow }: EditorPage) {
  return { diagnostics: editor.diagnostics, options: editor.options, narrow, pausedHere: editor.notice.pausedHere, lastGood: editor.lastGood, onGood: editor.setLastGood, graph: editor.graph }
}

// The outline that edits: Visual mode's, on the canvas or a phone's page.
function outlineProps(page: EditorPage) {
  const { editor, mode, text, sheet, yaml, narrow } = page
  const { history } = editor.doc
  return {
    ...sharedProps(page), text,
    onEdit: (change: { text: string; undo: { label: string } }, how?: { typing?: boolean }) => history.push(change.text, change.undo.label, how?.typing),
    nameFixed: mode === "edit",
    onEditYaml: (line?: number) => { page.switchMode("yaml"); yaml.jumpToLine(text, line) },
    schedule: editor.checked?.schedule, onPending: editor.setPendingEdits,
    savedText: mode === "edit" ? editor.doc.saved : null,
    selection: sheet.selection, onSelect: sheet.select, sheet: narrow && sheet.selection !== null, onCloseSheet: sheet.closeSheet,
    onUndo: history.undo, onRedo: history.redo, held: editor.held, onHeld: editor.setHeld,
  }
}

// What a layout places: the notices, YAML mode's navigator (the outline
// beside the editor, which only moves its cursor), the YAML and its check.
function editorSlots(page: EditorPage): EditorSlots {
  const { editor, text, yaml } = page
  const { doc, diagnostics, fix } = editor
  const { history, editable } = doc
  const notices = editorNotices(editor)
  const undoRedo = editable ? { onUndo: history.undo, onRedo: history.redo } : {}
  return {
    notices: notices.length > 0 ? <>{notices}</> : null,
    navigator: editable && <LazyWorkflowOutline mode="navigate" {...sharedProps(page)} text={text} cursor={yaml.cursor} onJump={yaml.jumpTo} onEdit={() => {}} onEditYaml={line => yaml.jumpToLine(text, line)} selection={null} onSelect={() => {}} />,
    yaml: <LazyWorkflowYamlEditor value={text} onChange={next => history.push(next, "Edit YAML", true)} serverDiagnostics={diagnostics} onFix={fix} readOnly={!editable} {...undoRedo} jumpTo={yaml.jump} onCursor={yaml.setCursor} />,
    check: { checked: editor.checked !== null, diagnostics, onFix: fix },
  }
}

// EditorBody is the editor under the header. On a computer Visual is the
// graph with the outline and the inspector docked over it (LEG-655); its
// Problems are a card heading the outline.
export function EditorBody({ page }: { page: EditorPage }) {
  const slots = editorSlots(page)
  const visual = page.editorMode === "visual" && page.editor.doc.editable
  if (visual && !page.narrow) return <section aria-label="Visual" className="flex min-h-0 flex-1 flex-col">
    <LazyWorkflowOutline {...outlineProps(page)} layout="canvas" notices={slots.notices}
      cards={page.showProblems && <ProblemsCard check={slots.check} errors={page.editor.errors} onFold={() => page.setShowProblems(false)} />} />
  </section>
  if (!page.narrow) return <YamlLayout slots={slots} />
  return <PhoneLayout slots={slots} visual={visual ? { outline: <LazyWorkflowOutline {...outlineProps(page)} />, showProblems: page.showProblems } : null} />
}
