import type { FormEvent } from "react"
import { Search } from "lucide-react"
import { FilterBar } from "../shell/FilterBar"
import { Button } from "../ui/Button"
import { learningInputClass } from "./learningStyles"
import type { LearningFilterValues } from "./useLearningList"

const label = "flex flex-col gap-1 text-xs font-medium text-lw-text-2"
const statuses = ["candidate", "validated", "rejected", "action_proposed", "incorporated", "stale"]

interface LearningFiltersProps {
  query: string
  onQueryChange: (query: string) => void
  filters: LearningFilterValues
  searchMode: string
  onFilter: (fields: Partial<LearningFilterValues>) => void
  onSearch: (query: string) => void
}

// LearningFilters searches when the form is sent; a filter applies as soon
// as it changes.
export function LearningFilters({ query, onQueryChange, filters, searchMode, onFilter, onSearch }: LearningFiltersProps) {
  function search(event: FormEvent) {
    event.preventDefault()
    onSearch(query.trim())
  }
  return <form role="search" aria-label="Filter learnings" onSubmit={search}>
    <FilterBar label="Learning filters">
      <label className={`${label} min-w-0 basis-full sm:min-w-48 sm:basis-0 sm:flex-1`}>Search
        <span className="relative">
          <Search size={16} aria-hidden="true" className="absolute left-3 top-1/2 -translate-y-1/2 text-lw-text-2" />
          <input type="search" aria-label="Search learnings" className={`${learningInputClass} w-full pl-9`} value={query} onChange={e => onQueryChange(e.target.value)} placeholder="Claim or rationale, such as table tests" />
        </span>
      </label>
      <label className={label}>Status<select aria-label="Status" className={learningInputClass} value={filters.status} onChange={e => onFilter({ status: e.target.value })}><option value="">Any</option>{statuses.map(v => <option key={v}>{v}</option>)}</select></label>
      <label className={label}>Scope<select aria-label="Scope" className={learningInputClass} value={filters.scope} onChange={e => onFilter({ scope: e.target.value })}><option value="">Any</option><option value="user">user</option><option value="project">project</option></select></label>
      <label className={label}>Project key<input aria-label="Project key filter" className={`${learningInputClass} w-28`} value={filters.projectKey} onChange={e => onFilter({ projectKey: e.target.value })} placeholder="acme/widget" /></label>
      <label className={label}>Category<input aria-label="Category filter" className={`${learningInputClass} w-28`} value={filters.category} onChange={e => onFilter({ category: e.target.value })} placeholder="testing" /></label>
      <label className={label}>Tags<input aria-label="Tag filters" className={`${learningInputClass} w-28`} value={filters.tags} onChange={e => onFilter({ tags: e.target.value })} placeholder="agents, callbacks" /></label>
      <Button type="submit" variant="outline" size="sm" className="min-h-11 sm:min-h-9">Search</Button>
    </FilterBar>
    {searchMode && <p className="mt-2 text-xs text-lw-text-2">{searchMode} search</p>}
  </form>
}
