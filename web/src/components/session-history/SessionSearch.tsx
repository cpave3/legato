import { Search, X } from "lucide-react"
import type { SessionSearchValues } from "./useSessionSearch"

// Each menu's options, the first ("") for any.
const TOOLS: [string, string][] = [["", "Any tool"], ["claude-code", "Claude Code"], ["codex", "Codex"], ["chimera", "Chimera"]]
const STATES: [string, string][] = [["", "Any state"], ["running", "Running"], ["interrupted", "Interrupted"], ["ended", "Ended"], ["away", "Away"]]

// SessionSearch is the search field and filters, and the task the address
// narrows the history to, as a chip that clears it.
export function SessionSearch({ values, onChange, task, onClearTask }: {
  values: SessionSearchValues
  onChange: (key: keyof SessionSearchValues, value: string) => void
  task: string
  onClearTask: () => void
}) {
  return <div role="search" className="flex flex-wrap items-center gap-2">
    <label className="flex min-w-0 flex-1 basis-60 items-center gap-2 rounded-md border border-lw-line bg-lw-surface px-2">
      <Search size={14} aria-hidden="true" className="text-lw-faint" />
      <input type="search" aria-label="Search sessions" placeholder="Search titles, folders and messages" value={values.q}
        onChange={(event) => onChange("q", event.target.value)}
        className="min-h-9 min-w-0 flex-1 bg-transparent text-sm outline-none" />
    </label>
    <FilterSelect label="Tool" value={values.agent_kind} options={TOOLS} onChange={(value) => onChange("agent_kind", value)} />
    <FilterSelect label="State" value={values.state} options={STATES} onChange={(value) => onChange("state", value)} />
    <input aria-label="Repository" placeholder="owner/name" value={values.repo} onChange={(event) => onChange("repo", event.target.value)}
      className="min-h-9 w-36 rounded-md border border-lw-line bg-lw-surface px-2 text-sm" />
    {task && <span className="flex items-center gap-1 rounded-full bg-lw-raised px-2 py-1 text-xs">
      Task {task}
      <button type="button" aria-label="Show every task" onClick={onClearTask} className="text-lw-text-2 hover:text-lw-text"><X size={12} aria-hidden="true" /></button>
    </span>}
  </div>
}

function FilterSelect({ label, value, options, onChange }: { label: string; value: string; options: [string, string][]; onChange: (value: string) => void }) {
  return <select aria-label={label} value={value} onChange={(event) => onChange(event.target.value)} className="min-h-9 rounded-md border border-lw-line bg-lw-surface px-2 text-sm">
    {options.map(([option, text]) => <option key={option} value={option}>{text}</option>)}
  </select>
}
