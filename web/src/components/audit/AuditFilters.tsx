import { AUDIT_EVENTS, type AuditFilter } from "../../lib/audit"

type FilterKey = "credential" | "event" | "task"

// AuditFilters narrows the log by credential, event and the agent's task.
// The task is applied on Enter or when the field loses focus, not on every
// key.
export function AuditFilters({ filter, credentials, onChange }: { filter: AuditFilter; credentials: string[]; onChange: (key: FilterKey, value: string) => void }) {
  const setTask = (value: string) => onChange("task", value.trim())
  return (
    <div className="flex flex-wrap gap-2 px-4 py-3 sm:px-6">
      <Select label="Credential" value={filter.credential ?? ""} onChange={(value) => onChange("credential", value)} options={credentials} all="All credentials" />
      <Select label="Event" value={filter.event ?? ""} onChange={(value) => onChange("event", value)} options={[...AUDIT_EVENTS]} all="All events" />
      <input
        aria-label="Agent's task ID"
        placeholder="Agent's task ID"
        defaultValue=""
        onKeyDown={(event) => { if (event.key === "Enter") setTask(event.currentTarget.value) }}
        onBlur={(event) => setTask(event.target.value)}
        className="h-9 w-44 rounded-md border border-lw-line-strong bg-lw-ground px-3 font-lw-mono text-sm text-lw-text outline-none placeholder:font-lw placeholder:text-lw-faint"
      />
    </div>
  )
}

function Select({ label, value, onChange, options, all }: { label: string; value: string; onChange: (value: string) => void; options: string[]; all: string }) {
  return (
    <select
      aria-label={label}
      value={value}
      onChange={(event) => onChange(event.target.value)}
      className="h-9 rounded-md border border-lw-line-strong bg-lw-ground px-2 text-sm text-lw-text"
    >
      <option value="">{all}</option>
      {options.map((option) => <option key={option} value={option}>{option}</option>)}
    </select>
  )
}
