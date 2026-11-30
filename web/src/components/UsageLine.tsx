import { Link } from "react-router-dom"
import { useTokenUsage } from "../hooks/useTokenUsage"
import { usageLink, usageWords, type UsageGroup } from "../lib/tokenUsage"
import { cn } from "../lib/utils"

// UsageLine is what a run, an agent's execution or a review loop used, as a
// link to its breakdown. Nothing is shown before it used any.
export function UsageLine({ filter, value, group, prefix, className }: { filter: UsageGroup; value: string; group: UsageGroup; prefix?: string; className?: string }) {
  const report = useTokenUsage(value ? { group_by: group, [filter]: value } : null)
  if (!report || report.totals.requests === 0) return null
  return <Link to={usageLink({ [filter]: value }, group)} className={cn("text-lw-link underline-offset-2 hover:underline", className)}>
    {prefix}{usageWords(report.totals)}
  </Link>
}
