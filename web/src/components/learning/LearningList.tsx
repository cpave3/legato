import type { Learning } from "../../lib/learning"
import { LoadingState } from "../ui/LoadingState"
import { LearningRow } from "./LearningRow"

interface LearningListProps {
  items: Learning[]
  loading: boolean
  // A failed load is told of above the list, with its retry.
  failed: boolean
}

export function LearningList({ items, loading, failed }: LearningListProps) {
  if (loading) return <LoadingState label="Loading learnings…" />
  if (failed) return null
  if (items.length === 0) return <p className="p-6 text-zinc-500">No learnings found.</p>
  return <ul className="divide-y divide-zinc-800">{items.map(item => <LearningRow key={item.id} item={item} />)}</ul>
}
