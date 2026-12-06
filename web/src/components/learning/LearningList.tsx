import { BookOpen } from "lucide-react"

import type { Learning } from "../../lib/learning"
import { ListRows } from "../shell/ListParts"
import { EmptyState } from "../ui/EmptyState"
import { LoadingState } from "../ui/LoadingState"
import { Button } from "../ui/Button"
import { LearningRow } from "./LearningRow"

interface LearningListProps {
  items: Learning[]
  loading: boolean
  // A failed load is told of above the list, with its retry.
  failed: boolean
  // A search or a filter narrows the list.
  filtered: boolean
  onClear: () => void
}

export function LearningList({ items, loading, failed, filtered, onClear }: LearningListProps) {
  if (loading) return <LoadingState label="Loading learnings…" />
  if (failed) return null
  if (items.length === 0) return filtered
    ? <div className="flex flex-wrap items-center gap-3 text-sm text-lw-text-2">No learnings match<Button variant="ghost" size="sm" onClick={onClear}>Clear filters</Button></div>
    : <EmptyState icon={BookOpen} title="No learnings yet" fact="A learning shows here when an agent or a workflow records one." />
  return <ListRows label="Learnings">{items.map(item => <LearningRow key={item.id} item={item} />)}</ListRows>
}
