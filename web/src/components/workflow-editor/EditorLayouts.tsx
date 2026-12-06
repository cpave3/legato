import type { ReactNode } from "react"
import { Redo2, Undo2 } from "lucide-react"
import { fixLabel, type WorkflowDiagnostic, type WorkflowDiagnosticFix } from "../../lib/workflowFiles"
import { Button } from "../ui/Button"
import { fieldFocus } from "../ui/fieldFocus"
import { cn } from "../../lib/utils"
import { DockCard } from "../workflow-canvas/DockCard"
import { WorkflowItemHeader, type BackLink } from "../workflow-canvas/WorkflowItemHeader"
import { cardTitle } from "../workflow-canvas/canvasStyles"
import type { EditHistory } from "./useEditHistory"

export type EditorMode = "visual" | "yaml"

type Fix = ((fix: WorkflowDiagnosticFix) => void) | undefined

// Problems lists the diagnostics; one Legato can fix offers its quick fix
// (onFix), such as the deprecated inline review step's rewrite (LEG-599).
export function Problems({ diagnostics, onFix }: { diagnostics: WorkflowDiagnostic[]; onFix?: Fix }) {
  if (diagnostics.length === 0) return <p className="text-sm text-lw-text-2">No problems</p>
  return <ul aria-label="Problems" className="flex flex-col gap-1 text-body-dense">
    {diagnostics.map((d, i) => <li key={i} className={d.severity === "error" ? "text-lw-danger" : "text-lw-needs"}>
      <span className="font-lw-mono text-xs text-lw-faint">{d.line}:{d.column}</span> {d.severity === "warning" ? "Warning: " : ""}{d.message}
      {d.fix && onFix && <> <button type="button" className="text-lw-link hover:underline" onClick={() => onFix(d.fix!)}>{fixLabel(d.fix)}</button></>}
    </li>)}
  </ul>
}

export type CheckView = { checked: boolean; diagnostics: WorkflowDiagnostic[]; onFix: Fix }

// CheckSection is the Problems under the YAML.
function CheckSection({ check, className }: { check: CheckView; className: string }) {
  return <section aria-label="Check" className={className}>
    <h2 className="mb-2 text-sm font-semibold">{check.checked ? "Problems" : "Checking…"}</h2>
    {check.checked && <Problems diagnostics={check.diagnostics} onFix={check.onFix} />}
  </section>
}

// ProblemsCard is the Problems as a card heading the canvas's outline.
export function ProblemsCard({ check, errors, onFold }: { check: CheckView; errors: number; onFold: () => void }) {
  return <DockCard label="Problems" folded={false} onFold={onFold}
    heading={<h2 className={cardTitle}>{check.checked ? "Problems" : "Checking…"}<span className="font-normal tabular-nums text-lw-text-2">{errors}</span></h2>}>
    <div className="max-h-60 overflow-y-auto px-4 pb-3"><Problems diagnostics={check.diagnostics} onFix={check.onFix} /></div>
  </DockCard>
}

// What a layout places: the notices, and the editors made for it. The
// navigator is null where the text can't be edited.
export type EditorSlots = { notices: ReactNode; navigator: ReactNode; yaml: ReactNode; check: CheckView }

// YamlLayout fills the page under the header: the navigator beside the
// editor, the Problems under it.
export function YamlLayout({ slots }: { slots: EditorSlots }) {
  const grid = slots.navigator
    ? "grid min-h-0 flex-1 gap-4 md:grid-cols-[minmax(0,18rem)_minmax(0,1fr)] lg:grid-cols-[minmax(0,22rem)_minmax(0,1fr)]"
    : "flex min-h-0 flex-1 flex-col"
  return <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-hidden p-4">
    {slots.notices && <div className="max-h-[40%] shrink-0 space-y-2 overflow-y-auto">{slots.notices}</div>}
    <div className={grid}>
      {slots.navigator && <section aria-label="Navigator" className="min-h-0 overflow-y-auto rounded-xl border border-lw-line bg-lw-surface p-2">{slots.navigator}</section>}
      <section aria-label="YAML" className="min-h-0 flex-1 overflow-hidden rounded-xl border border-lw-line">{slots.yaml}</section>
    </div>
    <CheckSection check={slots.check} className="max-h-40 shrink-0 overflow-y-auto rounded-xl border border-lw-line bg-lw-surface p-3" />
  </div>
}

// PhoneLayout keeps the page's flow: the notices, then the outline (or the
// YAML) as the screen.
export function PhoneLayout({ slots, visual }: { slots: EditorSlots; visual: { outline: ReactNode; showProblems: boolean } | null }) {
  return <div className="min-h-0 flex-1 overflow-y-auto px-4 py-3">
    {slots.notices && <div className="mb-3 space-y-2">{slots.notices}</div>}
    {visual
      ? <>
        {visual.showProblems && <section aria-label="Check" className="mb-3 rounded-xl border border-lw-line bg-lw-surface p-3"><Problems diagnostics={slots.check.diagnostics} onFix={slots.check.onFix} /></section>}
        <section aria-label="Visual" className="pb-16">{visual.outline}</section>
      </>
      : <div className="flex flex-col gap-4">
        <div className="flex flex-col gap-2">
          {slots.navigator && <section aria-label="Navigator">{slots.navigator}</section>}
          <section aria-label="YAML" className="h-[70vh] overflow-hidden rounded-xl border border-lw-line">{slots.yaml}</section>
        </div>
        <CheckSection check={slots.check} className="rounded-xl border border-lw-line bg-lw-surface p-3" />
      </div>}
  </div>
}

// EditFrame is the page around what is not the editor: the start page, a
// file that could not be read, the file opening.
export function EditFrame({ back, title, children }: { back: BackLink; title?: string; children: ReactNode }) {
  return <main className="flex min-h-0 flex-1 flex-col overflow-hidden font-lw text-lw-text">
    <WorkflowItemHeader back={back} title={title} />
    <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-4 py-4 sm:px-6">{children}</div>
  </main>
}

export function ModeSwitch({ mode, onMode }: { mode: EditorMode; onMode: (mode: EditorMode) => void }) {
  return <div role="radiogroup" aria-label="Editor" className="inline-flex rounded-md border border-lw-line p-0.5">
    {(["visual", "yaml"] as const).map(option => <button key={option} type="button" role="radio" aria-checked={mode === option}
      className={`min-h-8 rounded px-3 text-xs ${mode === option ? "bg-lw-raised text-lw-text" : "text-lw-text-2 hover:text-lw-text"}`}
      onClick={() => onMode(option)}>{option === "visual" ? "Visual" : "YAML"}</button>)}
  </div>
}

export function UndoRedo({ history }: { history: EditHistory }) {
  return <div className="flex gap-1">
    <Button size="sm" variant="ghost" disabled={!history.canUndo} title={history.undoLabel ? `Undo ${history.undoLabel}` : "Undo"} onClick={history.undo}><Undo2 size={14} aria-hidden="true" />Undo</Button>
    <Button size="sm" variant="ghost" disabled={!history.canRedo} title={history.redoLabel ? `Redo ${history.redoLabel}` : "Redo"} onClick={history.redo}><Redo2 size={14} aria-hidden="true" />Redo</Button>
  </div>
}

const field = cn("min-h-9 rounded-md border border-lw-line-strong bg-lw-ground px-2 text-sm text-lw-text", fieldFocus)
const defaultFolders = [{ id: "global", label: "Your workflows", path: "" }]

// FolderPicker chooses where a new workflow is saved.
export function FolderPicker({ folders, value, onChange }: { folders: { id: string; label: string }[]; value: string; onChange: (folder: string) => void }) {
  return <label className="flex items-center gap-2 text-xs text-lw-text-2">Folder
    <select aria-label="Folder" className={field} value={value} onChange={event => onChange(event.target.value)}>
      {(folders.length > 0 ? folders : defaultFolders).map(f => <option key={f.id} value={f.id}>{f.label}</option>)}
    </select>
  </label>
}
