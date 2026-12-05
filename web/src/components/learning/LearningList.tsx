import { BookOpen } from "lucide-react"

import type { Learning } from "../../lib/learning"
import { ListRows } from "../shell/ListParts"
import { EmptyState } from "../ui/EmptyState"
import { LoadingState } from "../ui/LoadingState"
import { LearningRow } from "./LearningRow"

interface LearningListProps {
  items: Learning[]
  loading: boolean
  // A failed load is told of above the list, with its retry.
  failed: boolean
  // A search or a filter narrows the list.
  filtered: boolean
}

export function LearningList({ items, loading, failed, filtered }: LearningListProps) {
  if (loading) return <LoadingState label="Loading learnings…" />
  if (failed) return null
  if (items.length === 0) return filtered
    ? <EmptyState icon={BookOpen} title="No learnings match" fact="Clear the search and filters to see every learning." />
    : <EmptyState icon={BookOpen} title="No learnings yet" fact="A learning shows here when an agent or a workflow records one." />
  return <ListRows label="Learnings">{items.map(item => <LearningRow key={item.id} item={item} />)}</ListRows>
}
