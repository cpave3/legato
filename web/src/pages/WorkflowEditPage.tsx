import { lazy, Suspense, useEffect, useLayoutEffect, useRef, useState } from "react"
import { fetchIntegrations } from "../lib/integrations"
import { builderBots } from "../lib/chatBots"
import { useLocation, useNavigate, useParams } from "react-router-dom"
import { useQuery } from "@tanstack/react-query"
import { fetchMacroList } from "../lib/macros"
import { fetchAdapters } from "../lib/adapters"
import { fetchBoard } from "../lib/board"
import { listRepositories } from "../lib/repositories"
import { AlertTriangle, Save, Trash2 } from "lucide-react"
import { useServer } from "../hooks/useServer"
import { useWorkflows } from "../hooks/useWorkflow"
import { checkWorkflowFile, fetchWorkflowFile, fixLabel, offsetOf, type WorkflowCheck, type WorkflowDiagnosticFix } from "../lib/workflowFiles"
import { LazyWorkflowYamlEditor } from "../components/workflow-editor/LazyWorkflowYamlEditor"
import { LazyWorkflowOutline } from "../components/workflow-editor/LazyWorkflowOutline"
import type { HeldYaml } from "../components/workflow-editor/WorkflowOutline"
import { fetchWorkflowTemplates } from "../lib/workflow"
import { LazyWorkflowStart } from "../components/workflow-editor/LazyWorkflowStart"
import type { WorkflowGraphModel } from "../lib/workflow"

// Drops held item YAML that no longer belongs to the text, in either mode.
const HeldYamlReconciler = lazy(() => import("../components/workflow-editor/HeldYamlReconciler"))
import { addressOf, selectionOf, type Selection } from "../lib/workflowAddress"
import { Button } from "../components/ui/Button"
import { LoadingState } from "../components/ui/LoadingState"
import { useMediaQuery } from "../hooks/useMediaQuery"
import { triggersState } from "../lib/workflowView"
import { CanvasHeader } from "../components/workflow-canvas/WorkflowCanvas"
import { useKeptDraft, useWorkflowDocument, type WorkflowDocument } from "../components/workflow-editor/useWorkflowDocument"
import { useUpgrade, useWorkflowSave } from "../components/workflow-editor/useWorkflowSave"
import { useSavedNotice } from "../components/workflow-editor/useSavedNotice"
import { DraftOffer } from "../components/workflow-editor/EditorNotices"
import { editorNotices } from "../components/workflow-editor/noticeList"
import { EditFrame, FolderPicker, ModeSwitch, PhoneLayout, ProblemsCard, UndoRedo, YamlLayout, type EditorMode, type EditorSlots } from "../components/workflow-editor/EditorLayouts"

const CHECK_DELAY = 400

// useDebouncedCheck asks the server to check the text once typing pauses:
// its diagnostics and graph, for the text they are of.
function useDebouncedCheck(text: string | null) {
  const { baseUrl } = useServer()
  const [result, setResult] = useState<{ text: string; check: WorkflowCheck } | null>(null)
  const [error, setError] = useState("")
  useEffect(() => {
    if (text === null) return
    const controller = new AbortController()
    const timer = setTimeout(() => {
      checkWorkflowFile(baseUrl, text, controller.signal).then(check => { setResult({ text, check }); setError("") }, reason => {
        if (!controller.signal.aborted) setError(reason instanceof Error ? reason.message : String(reason))
      })
    }, CHECK_DELAY)
    return () => { clearTimeout(timer); controller.abort() }
  }, [baseUrl, text])
  return { result, error }
}

// useBuilderOptions is what the builder's pickers offer: this Legato's
// macros, agent tools with their tiers, board columns and chat bots. Each is left
// empty when it can't be read; a value can still be typed.
function useBuilderOptions(baseUrl: string) {
  const quiet = async <T,>(read: () => Promise<T>, fallback: T) => { try { return await read() } catch { return fallback } }
  const query = useQuery({
    queryKey: [baseUrl, "workflow-builder-options"],
    queryFn: async () => {
      const [macros, adapters, board, repositories, integrations] = await Promise.all([
        quiet(() => fetchMacroList(baseUrl), null),
        quiet(() => fetchAdapters(baseUrl), { adapters: [], default: "" }),
        quiet(() => fetchBoard(baseUrl), null),
        quiet(() => listRepositories(baseUrl), []),
        quiet(() => fetchIntegrations(baseUrl), null),
      ])
      return {
        macros: (macros?.macros ?? []).map(macro => macro.name),
        agents: adapters.adapters,
        tiers: Object.fromEntries(Object.entries(macros?.tiers ?? {}).map(([agent, tiers]) => [agent, tiers.map(tier => tier.name)])),
        columns: (board?.columns ?? []).map(column => column.name),
        repositories: [...new Set(repositories.map(repository => repository.repo).filter(Boolean))],
        bots: builderBots(integrations?.chat_bots),
      }
    },
    staleTime: 60_000,
  })
  return query.data
}

const MODE_KEY = "legato:workflow-editor-mode"

function storedMode(): EditorMode {
  // codeeval-ignore lost-errors/error-to-success: storage can throw (a private window, blocked site data); Visual is the default then
  try { return localStorage.getItem(MODE_KEY) === "yaml" ? "yaml" : "visual" } catch { return "visual" }
}

// useEditorMode is Visual or YAML, remembered in this browser.
function useEditorMode() {
  const [editorMode, setEditorMode] = useState<EditorMode>(storedMode)
  const switchMode = (next: EditorMode) => {
    setEditorMode(next)
    // codeeval-ignore lost-errors/empty-handler: storage can throw; the choice is then only not remembered
    try { localStorage.setItem(MODE_KEY, next) } catch { /* only remembered where storage works */ }
  }
  return [editorMode, switchMode] as const
}

// useSheetSelection: the row the inspector edits is the page's address
// (#steps/review), so a reload and Back keep it. On a phone it is the
// inspector's sheet: a row opened is a new entry, which Back closes.
function useSheetSelection(narrow: boolean) {
  const navigate = useNavigate()
  const location = useLocation()
  const sheetPushed = Boolean((location.state as { sheet?: boolean } | null)?.sheet)
  const select = (next: Selection | null, how?: { open?: boolean }) => {
    const hash = next ? `#${addressOf(next)}` : ""
    if (hash === location.hash) return
    const push = narrow && how?.open && next !== null
    navigate({ pathname: location.pathname, search: location.search, hash }, { replace: !push, state: push ? { sheet: true } : location.state })
  }
  const closeSheet = () => {
    if (sheetPushed) navigate(-1)
    else navigate({ pathname: location.pathname, search: location.search, hash: "" }, { replace: true })
  }
  return { selection: selectionOf(location.hash), select, closeSheet }
}

const typingIn = (target: EventTarget | null): boolean => {
  const element = target as HTMLElement | null
  return Boolean(element && (["INPUT", "TEXTAREA", "SELECT"].includes(element.tagName) || element.isContentEditable))
}

// Mod-s saves anywhere; y switches between Visual and YAML outside text
// fields.
function editorKey(event: KeyboardEvent): "save" | "toggle" | null {
  if ((event.metaKey || event.ctrlKey) && !event.altKey && event.key.toLowerCase() === "s") return "save"
  if (event.metaKey || event.ctrlKey || event.altKey || event.key !== "y" || typingIn(event.target)) return null
  return "toggle"
}

function useEditorKeys(actions: { save: () => void; canSave: boolean; toggle: () => void }) {
  const keys = useRef(actions)
  useLayoutEffect(() => { keys.current = actions })
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      const key = editorKey(event)
      if (key) event.preventDefault()
      if (key === "save" && keys.current.canSave) keys.current.save()
      if (key === "toggle") keys.current.toggle()
    }
    window.addEventListener("keydown", onKey)
    return () => window.removeEventListener("keydown", onKey)
  }, [])
}

// useCheck is the server's check of the text, and the map: the last graph
// the check could make, stale while the text now is not what it was made of.
function useCheck(text: string | null) {
  const { result, error } = useDebouncedCheck(text)
  const [lastGraph, setLastGraph] = useState<{ text: string; model: WorkflowGraphModel } | null>(null)
  useEffect(() => { if (result?.check.graph) setLastGraph({ text: result.text, model: result.check.graph }) }, [result])
  return {
    checked: result && result.text === text ? result.check : null,
    checkError: error,
    graph: lastGraph ? { model: lastGraph.model, stale: lastGraph.text !== text } : null,
  }
}

// The header's problems button: how many errors the check found.
function problemsLabel(checked: boolean, errors: number): string {
  if (!checked) return "Checking…"
  if (errors === 0) return "No problems"
  return `${errors} ${errors === 1 ? "problem" : "problems"}`
}

// What the header says: the workflow's title, its file name, and its folder.
function headerFacts(doc: WorkflowDocument, folders: { id: string; label: string }[], folder: string) {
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

// WorkflowEditPage is a workflow's YAML in the editor: a new one
// (/workflows/new, saved to a folder chosen here) or a file's real text
// (/workflows/:name/edit, saved over the version it was opened at).
export function WorkflowEditPage({ mode }: { mode: "new" | "edit" }) {
  const { name = "" } = useParams()
  const { baseUrl } = useServer()
  const workflows = useWorkflows()
  const narrow = useMediaQuery("(max-width: 767px)")
  const { selection, select, closeSheet } = useSheetSelection(narrow)
  const [showProblems, setShowProblems] = useState(false)
  // Item YAML the outline holds until it reads (LEG-505): kept here so it
  // outlives a switch to the whole file's YAML, and counted as unsaved.
  const [heldYaml, setHeldYaml] = useState<HeldYaml>({})
  // YAML mode's outline beside the editor (LEG-512): the cursor marks a
  // row, and a row (or Show on a broken file) moves the cursor.
  const [cursor, setCursor] = useState<number | undefined>(undefined)
  const [jump, setJump] = useState<{ from: number; to: number; seq: number } | undefined>(undefined)
  const jumpTo = (range: { from: number; to: number }) => setJump(previous => ({ ...range, seq: (previous?.seq ?? 0) + 1 }))
  const [lastGood, setLastGood] = useState<string | null>(null)
  const [error, setError] = useState("")
  const [folder, setFolder] = useState("global")
  const [pendingEdits, setPendingEdits] = useState(false)
  const [editorMode, switchMode] = useEditorMode()
  const doc = useWorkflowDocument(mode, name)
  const { text, history, editable } = doc
  const notice = useSavedNotice(workflows, name, mode === "edit", setError)
  const templates = useQuery({ queryKey: [baseUrl, "workflow-templates"], queryFn: () => fetchWorkflowTemplates(baseUrl), enabled: mode === "new", staleTime: 60_000 })
  const options = useBuilderOptions(baseUrl)
  const { checked, checkError, graph } = useCheck(text)
  const upgrade = useUpgrade(doc, checked, setError)
  const { diagnostics } = upgrade
  const dirty = pendingEdits || Object.keys(heldYaml).length > 0 || doc.changed
  const saving = useWorkflowSave(doc, { folder, forget: useKeptDraft(doc, dirty), onSaved: notice.show, setError })
  const errors = diagnostics.filter(d => d.severity === "error").length
  // A diagnostic's quick fix: "upgrade" is the server's upgrade, which
  // rewrites the deprecated inline review step to call review-loop (and, on
  // a version 1 file, upgrades the file to version 2).
  const fix = editable && !upgrade.upgrading ? (made: WorkflowDiagnosticFix) => { if (made === "upgrade") void upgrade.upgrade(fixLabel(made)) } : undefined
  const canSave = editable && !saving.busy && checked !== null && errors === 0 && (mode === "new" || dirty)
  useEditorKeys({ save: () => void saving.save(), canSave, toggle: () => switchMode(editorMode === "yaml" ? "visual" : "yaml") })
  const back = mode === "new" ? { to: "/workflows?tab=workflows", label: "Workflows" } : { to: `/workflows/${encodeURIComponent(name)}`, label: "Back to the workflow" }
  const folders = workflows.data?.folders ?? []

  if (doc.loadError) return <EditFrame back={back}><div role="alert" className="flex flex-col items-start gap-2 text-sm text-lw-error">
    <p>Could not open the workflow: {doc.loadError}</p>
    <Button size="sm" variant="outline" onClick={doc.retry}>Retry</Button>
  </div></EditFrame>
  const { draft } = doc
  if (text === null && mode === "new") return <EditFrame back={back}>
    <h1 className="text-xl font-semibold">New workflow</h1>
    {draft && <DraftOffer what="a new workflow" notice={false} onRestore={() => doc.startFromDraft(draft)} onDiscard={doc.discardDraft} />}
    <LazyWorkflowStart templates={templates.data?.templates ?? (templates.isError ? [] : null)} yours={(workflows.data?.definitions ?? []).map(d => ({ name: d.name, title: d.title }))} taken={(workflows.data?.definitions ?? []).map(d => d.name)}
      loadYours={async workflow => (await fetchWorkflowFile(baseUrl, workflow)).yaml} onStart={doc.start} narrow={narrow} />
  </EditFrame>
  if (text === null) return <EditFrame back={back}><LoadingState label="Opening the file…" size="inline" /></EditFrame>

  const notices = editorNotices({ doc, upgrade, notice, saving, error, checkError })
  const facts = headerFacts(doc, folders, folder)
  const problemsButton = <Button size="sm" variant="ghost" aria-expanded={editorMode === "visual" ? showProblems : undefined} onClick={() => setShowProblems(!showProblems)} className={errors > 0 ? "text-lw-danger" : "text-lw-text-2"}>
    <AlertTriangle size={13} />{problemsLabel(checked !== null, errors)}
  </Button>
  const saveButton = <Button size="sm" disabled={!canSave} onClick={() => void saving.save()}><Save size={13} />{mode === "new" ? "Create" : "Save"}</Button>
  const jumpToLine = (line?: number) => {
    if (!line) return
    const at = offsetOf(text, line, 1)
    jumpTo({ from: at, to: at })
  }
  const shared = { diagnostics, options, narrow, pausedHere: notice.pausedHere, lastGood, onGood: setLastGood, graph }
  const outlineProps = { ...shared, text, onEdit: (change: { text: string; undo: { label: string } }, how?: { typing?: boolean }) => history.push(change.text, change.undo.label, how?.typing), nameFixed: mode === "edit", onEditYaml: (line?: number) => { switchMode("yaml"); jumpToLine(line) }, schedule: checked?.schedule, onPending: setPendingEdits,
    savedText: mode === "edit" ? doc.saved : null, selection, onSelect: select, sheet: narrow && selection !== null, onCloseSheet: closeSheet, onUndo: history.undo, onRedo: history.redo, held: heldYaml, onHeld: setHeldYaml }
  const undoRedo = editable ? { onUndo: history.undo, onRedo: history.redo } : {}
  const slots: EditorSlots = {
    notices: notices.length > 0 ? <>{notices}</> : null,
    navigator: editable && <LazyWorkflowOutline mode="navigate" {...shared} text={text} cursor={cursor} onJump={jumpTo} onEdit={() => {}} onEditYaml={jumpToLine} selection={null} onSelect={() => {}} />,
    yaml: <LazyWorkflowYamlEditor value={text} onChange={next => history.push(next, "Edit YAML", true)} serverDiagnostics={diagnostics} onFix={fix} readOnly={!editable} {...undoRedo} jumpTo={jump} onCursor={setCursor} />,
    check: { checked: checked !== null, diagnostics, onFix: fix },
  }
  // On a computer Visual is the graph with the outline and the inspector
  // docked over it (LEG-655); its Problems are a card heading the outline.
  const visual = editorMode === "visual" && editable
  let body: React.ReactNode
  if (visual && !narrow) {
    body = <section aria-label="Visual" className="flex min-h-0 flex-1 flex-col">
      <LazyWorkflowOutline {...outlineProps} layout="canvas" notices={slots.notices} cards={showProblems && <ProblemsCard check={slots.check} errors={errors} onFold={() => setShowProblems(false)} />} />
    </section>
  } else if (!narrow) {
    body = <YamlLayout slots={slots} />
  } else {
    body = <PhoneLayout slots={slots} visual={visual ? { outline: <LazyWorkflowOutline {...outlineProps} />, showProblems } : null} />
  }

  return <main className="flex min-h-0 flex-1 flex-col overflow-hidden font-lw text-lw-text">
    <CanvasHeader back={back} title={facts.title}
      subtitle={<><span className="font-lw-mono">{facts.fileName}</span>{facts.folderLabel ? ` · ${facts.folderLabel}` : ""}</>}>
      {mode === "edit" && <span className="shrink-0 text-[13px] text-lw-text-2">{triggersState(notice.triggerStates.map(state => state.enabled))}</span>}
      <div className="flex flex-wrap items-center gap-2">
        {!narrow && problemsButton}
        <ModeSwitch mode={editorMode} onMode={switchMode} />
        {editable && <UndoRedo history={history} />}
        {mode === "new" && <FolderPicker folders={folders} value={folder} onChange={setFolder} />}
        {mode === "edit" && doc.file?.editable && <Button variant="outline" size="sm" disabled={saving.busy} onClick={saving.askDelete}><Trash2 size={13} />Delete</Button>}
        {editable && !narrow && saveButton}
      </div>
    </CanvasHeader>
    {body}
    {Object.keys(heldYaml).length > 0 && <Suspense fallback={null}><HeldYamlReconciler text={text} held={heldYaml} onHeld={setHeldYaml} /></Suspense>}
    {narrow && editable && <div role="toolbar" aria-label="Save" className="fixed inset-x-0 bottom-0 z-50 flex items-center justify-between gap-2 border-t border-lw-line bg-lw-surface px-4 py-2">
      {problemsButton}
      {saveButton}
    </div>}
  </main>
}
