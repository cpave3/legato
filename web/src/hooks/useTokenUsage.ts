import { useEffect, useState } from "react"
import { useServer } from "./useServer"
import { fetchUsageReport, type UsageReport, type UsageRow } from "../lib/tokenUsage"

// useTokenUsage reads one usage report, or nothing without a query. Beside
// other content, so a report that cannot be read shows nothing.
export function useTokenUsage(query: Record<string, string> | null): UsageReport | null {
  const { baseUrl } = useServer()
  const [report, setReport] = useState<{ key: string; report: UsageReport } | null>(null)
  const key = query ? JSON.stringify([baseUrl, query]) : ""
  useEffect(() => {
    if (!key) return
    const controller = new AbortController()
    const [url, params] = JSON.parse(key) as [string, Record<string, string>]
    fetchUsageReport(url, params, controller.signal).then(got => {
      if (!controller.signal.aborted) setReport({ key, report: got })
    }).catch(cause => {
      if (!controller.signal.aborted) console.warn("Could not read token usage:", cause)
    })
    return () => controller.abort()
  }, [key])
  return report && report.key === key ? report.report : null
}

// useLoopUsage is what each of some review loops used, by loop ID.
export function useLoopUsage(loopIds: string[]): Record<string, UsageRow> {
  const ids = [...new Set(loopIds)].sort().join(",")
  const report = useTokenUsage(ids ? { group_by: "loop", loop: ids } : null)
  return Object.fromEntries((report?.rows ?? []).map(row => [row.key, row]))
}
