import { useState } from "react"
import { BookOpen } from "lucide-react"
import { useServer } from "../hooks/useServer"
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

function Learnings({ baseUrl }: { baseUrl: string }) {
  const [query, setQuery] = useState("")
  const [filters, setFilters] = useState<LearningFilterValues>(noFilters)
  const list = useLearningList(baseUrl, query, filters)
  const preview = usePromptPreview(baseUrl)

  return <div className="flex flex-1 flex-col overflow-hidden">
    <header className="border-b border-zinc-800 px-4 py-4 sm:px-6">
      <h1 className="flex items-center gap-2 text-lg font-semibold"><BookOpen size={20} className="text-indigo-400" />Learning</h1>
      <LearningFilters filters={filters} searchMode={list.searchMode} onFilter={fields => setFilters(previous => ({ ...previous, ...fields }))} onSearch={setQuery} />
      <PromptPreviewForm preview={preview} />
      {list.error && <InlineNotice variant="error" className="mt-2">{list.error} <button type="button" onClick={() => void list.load()} className="underline">Retry learnings</button></InlineNotice>}
    </header>
    <div className="flex-1 overflow-y-auto">
      <LearningList items={list.items} loading={list.loading} failed={!!list.error} />
    </div>
  </div>
}
