import { useState } from "react"
import { useServer } from "../hooks/useServer"
import { ListPage } from "../components/shell/PageFrame"
import { PageHeader } from "../components/shell/PageHeader"
import { InlineNotice } from "../components/ui/InlineNotice"
import { LearningFilters } from "../components/learning/LearningFilters"
import { LearningList } from "../components/learning/LearningList"
import { PromptPreviewForm } from "../components/learning/PromptPreviewForm"
import { noFilters, useLearningList, type LearningFilterValues } from "../components/learning/useLearningList"
import { usePromptPreview } from "../components/learning/usePromptPreview"

export function LearningsPage() {
  const { baseUrl } = useServer()
  return <Learnings key={baseUrl} baseUrl={baseUrl} />
}

// Learnings is the Learning page, a list (DESIGN.md § Page archetypes): the
// filters at the top of the column, the prompt preview under them, then
// every learning that matches.
function Learnings({ baseUrl }: { baseUrl: string }) {
  const [search, setSearch] = useState("")
  const [query, setQuery] = useState("")
  const [filters, setFilters] = useState<LearningFilterValues>(noFilters)
  const list = useLearningList(baseUrl, query, filters)
  const preview = usePromptPreview(baseUrl)
  const filtered = query !== "" || Object.values(filters).some(Boolean)
  function clearFilters() {
    setSearch("")
    setQuery("")
    setFilters(noFilters)
  }

  return <ListPage header={<PageHeader title="Learning" />}>
    <div className="flex flex-col gap-6">
      <LearningFilters query={search} onQueryChange={setSearch} filters={filters} searchMode={list.searchMode} onFilter={fields => setFilters(previous => ({ ...previous, ...fields }))} onSearch={setQuery} />
      <PromptPreviewForm preview={preview} />
      {list.error && <InlineNotice variant="error">{list.error} <button type="button" onClick={() => void list.load()} className="underline">Retry learnings</button></InlineNotice>}
      <LearningList items={list.items} loading={list.loading} failed={!!list.error} filtered={filtered} onClear={clearFilters} />
    </div>
  </ListPage>
}
