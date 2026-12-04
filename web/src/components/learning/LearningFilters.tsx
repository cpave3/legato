import { useState } from "react"
import type { FormEvent } from "react"
import { Search } from "lucide-react"
import { learningInputClass } from "./learningStyles"
import type { LearningFilterValues } from "./useLearningList"

const statuses = ["candidate", "validated", "rejected", "action_proposed", "incorporated", "stale"]

interface LearningFiltersProps {
  filters: LearningFilterValues
  searchMode: string
  onFilter: (fields: Partial<LearningFilterValues>) => void
  onSearch: (query: string) => void
}

// LearningFilters searches when the form is sent; a filter applies as soon
// as it changes.
export function LearningFilters({ filters, searchMode, onFilter, onSearch }: LearningFiltersProps) {
  const [query, setQuery] = useState("")
  function search(event: FormEvent) {
    event.preventDefault()
    onSearch(query.trim())
  }
  return <form onSubmit={search} className="mt-4 flex flex-wrap gap-2">
    <label className="relative min-w-52 flex-1"><span className="sr-only">Search learnings</span><Search size={16} className="absolute left-3 top-3 text-zinc-500" /><input className={`${learningInputClass} w-full pl-9`} value={query} onChange={e => setQuery(e.target.value)} placeholder="Search claims and rationale" /></label>
    <select aria-label="Status" className={learningInputClass} value={filters.status} onChange={e => onFilter({ status: e.target.value })}><option value="">All statuses</option>{statuses.map(v => <option key={v}>{v}</option>)}</select>
    <select aria-label="Scope" className={learningInputClass} value={filters.scope} onChange={e => onFilter({ scope: e.target.value })}><option value="">All scopes</option><option value="user">user</option><option value="project">project</option></select>
    <input aria-label="Project key filter" className={learningInputClass} value={filters.projectKey} onChange={e => onFilter({ projectKey: e.target.value })} placeholder="Project key" />
    <input aria-label="Category filter" className={learningInputClass} value={filters.category} onChange={e => onFilter({ category: e.target.value })} placeholder="Category" />
    <input aria-label="Tag filters" className={learningInputClass} value={filters.tags} onChange={e => onFilter({ tags: e.target.value })} placeholder="Tags (comma-separated)" />
    <button className="min-h-10 rounded-lg bg-indigo-500 px-4 text-sm font-medium">Search</button>
    {searchMode && <span className="self-center text-xs text-zinc-500">{searchMode} search</span>}
  </form>
}
