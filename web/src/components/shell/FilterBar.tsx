import type { ReactNode } from "react"

import { cn } from "../../lib/utils"
import { fieldFocus } from "../ui/fieldFocus"

// A list's filters (DESIGN.md § Page archetypes, List): one bar at the top
// of the list's column, the search first and widest, then the selects, each
// with a visible label above it. Fields are 44px on a phone and 36px from sm.

export function FilterBar({ label, children, className }: { label: string; children: ReactNode; className?: string }) {
  return <div role="group" aria-label={label} className={cn("flex flex-wrap items-end gap-3", className)}>{children}</div>
}

const field = "min-h-11 rounded-md border border-lw-line-strong bg-lw-ground px-3 text-sm font-normal text-lw-text placeholder:text-lw-faint sm:min-h-9"
const labelClass = "flex flex-col gap-1 text-xs font-medium text-lw-text-2"

interface SearchFieldProps {
  label: string
  // What is searched, for the field's accessible name: "Search designs".
  name: string
  value: string
  onChange: (value: string) => void
  placeholder?: string
}

export function SearchField({ label, name, value, onChange, placeholder }: SearchFieldProps) {
  return <label className={cn(labelClass, "min-w-0 basis-full sm:basis-0 sm:flex-1")}>{label}
    <input type="search" aria-label={`${label} ${name}`} placeholder={placeholder} value={value} onChange={event => onChange(event.target.value)} className={cn(field, fieldFocus)} />
  </label>
}

interface FilterSelectProps {
  label: string
  value: string
  onChange: (value: string) => void
  options: { value: string; label: string }[]
  // The empty choice's words: "Any" unless given.
  any?: string
}

export function FilterSelect({ label, value, onChange, options, any = "Any" }: FilterSelectProps) {
  return <label className={labelClass}>{label}
    <select value={value} onChange={event => onChange(event.target.value)} className={cn(field, fieldFocus, "px-2")}>
      <option value="">{any}</option>
      {options.map(option => <option key={option.value} value={option.value}>{option.label}</option>)}
    </select>
  </label>
}
