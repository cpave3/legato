import type { ReactNode } from "react"
import { Search, X } from "lucide-react"
import { fieldFocus, fieldFocusWithin } from "../ui/fieldFocus"
import { cn } from "../../lib/utils"
import type { SessionSearchValues } from "./useSessionSearch"

// Each menu's options, the first ("") for any.
const TOOLS: [string, string][] = [["", "Any tool"], ["claude-code", "Claude Code"], ["codex", "Codex"], ["chimera", "Chimera"], ["antigravity", "Antigravity"], ["pi", "Pi"], ["quaver", "Quaver"]]
const STATES: [string, string][] = [["", "Any state"], ["running", "Running"], ["interrupted", "Interrupted"], ["ended", "Ended"], ["away", "Away"]]

const control = "min-h-9 rounded-md border border-lw-line-strong bg-lw-ground px-2 text-sm text-lw-text"

// SessionSearch is the search field and filters, each with its label, and
// the task the address narrows the history to, as a chip that clears it.
export function SessionSearch({ values, onChange, task, onClearTask }: {
  values: SessionSearchValues
  onChange: (key: keyof SessionSearchValues, value: string) => void
  task: string
  onClearTask: () => void
}) {
  return <div role="search" className="flex flex-wrap items-end gap-3">
    <Field label="Search" className="min-w-0 flex-1 basis-60">
      <span className={cn("flex min-w-0 items-center gap-2 rounded-md border border-lw-line-strong bg-lw-ground px-2", fieldFocusWithin)}>
        <Search size={14} aria-hidden="true" className="text-lw-text-2" />
        <input type="search" aria-label="Search sessions" placeholder="Titles, folders and messages" value={values.q}
          onChange={(event) => onChange("q", event.target.value)}
          className="min-h-9 min-w-0 flex-1 bg-transparent text-sm text-lw-text outline-none placeholder:text-lw-faint" />
      </span>
    </Field>
    <Field label="Tool">
      <FilterSelect value={values.agent_kind} options={TOOLS} onChange={(value) => onChange("agent_kind", value)} />
    </Field>
    <Field label="State">
      <FilterSelect value={values.state} options={STATES} onChange={(value) => onChange("state", value)} />
    </Field>
    <Field label="Repository">
      <input placeholder="owner/name" value={values.repo} onChange={(event) => onChange("repo", event.target.value)}
        className={cn(control, "w-40 outline-none placeholder:text-lw-faint", fieldFocus)} />
    </Field>
    {task && <span className="flex min-h-9 items-center gap-1 rounded-md bg-lw-raised pl-2 text-xs">
      Task {task}
      <button type="button" aria-label="Show every task" onClick={onClearTask} className="flex size-9 items-center justify-center rounded-md text-lw-text-2 hover:text-lw-text"><X size={14} aria-hidden="true" /></button>
    </span>}
  </div>
}

// Field is a filter with its label above it.
function Field({ label, className, children }: { label: string; className?: string; children: ReactNode }) {
  return <label className={cn("flex flex-col gap-1", className)}>
    <span className="text-xs font-medium text-lw-text-2">{label}</span>
    {children}
  </label>
}

function FilterSelect({ value, options, onChange }: { value: string; options: [string, string][]; onChange: (value: string) => void }) {
  return <select value={value} onChange={(event) => onChange(event.target.value)} className={cn(control, "outline-none", fieldFocus)}>
    {options.map(([option, text]) => <option key={option} value={option}>{text}</option>)}
  </select>
}
