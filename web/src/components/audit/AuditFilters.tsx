import { AUDIT_EVENTS, type AuditFilter } from "../../lib/audit"
import { FilterBar, FilterSelect } from "../shell/FilterBar"
import { fieldFocus } from "../ui/fieldFocus"

type FilterKey = "credential" | "event" | "task"

// AuditFilters narrows the log by credential, event and the agent's task.
// The task is applied on Enter or when the field loses focus, not on every
// key.
export function AuditFilters({ filter, credentials, onChange }: { filter: AuditFilter; credentials: string[]; onChange: (key: FilterKey, value: string) => void }) {
  const setTask = (value: string) => onChange("task", value.trim())
  return (
    <FilterBar label="Filter the log">
      <FilterSelect label="Credential" value={filter.credential ?? ""} onChange={(value) => onChange("credential", value)} options={credentials.map(option => ({ value: option, label: option }))} />
      <FilterSelect label="Event" value={filter.event ?? ""} onChange={(value) => onChange("event", value)} options={AUDIT_EVENTS.map(option => ({ value: option, label: option }))} />
      <label className="flex flex-col gap-1 text-xs font-medium text-lw-text-2">Agent's task ID
        <input
          aria-label="Agent's task ID"
          placeholder="LEG-778"
          defaultValue=""
          onKeyDown={(event) => { if (event.key === "Enter") setTask(event.currentTarget.value) }}
          onBlur={(event) => setTask(event.target.value)}
          className={`min-h-11 w-44 rounded-md border border-lw-line-strong bg-lw-ground px-3 font-lw-mono text-sm font-normal text-lw-text placeholder:font-lw placeholder:text-lw-faint sm:min-h-9 ${fieldFocus}`}
        />
      </label>
    </FilterBar>
  )
}

