import { useCallback, useEffect, useState } from "react"
import { fetchReport, fetchReportMarkdown, type ReportEnvelope, type ReportPeriodKind } from "../../lib/report"
import { reasonText } from "../../lib/nativeAgentView"

/**
 * The report for a period. The last report stays while the next loads, and a
 * response for a period no longer asked for is dropped.
 */
export function useReport(baseUrl: string, period: ReportPeriodKind, offset: number) {
  const [data, setData] = useState<ReportEnvelope | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [reload, setReload] = useState(0)

  useEffect(() => {
    const controller = new AbortController()
    setLoading(true)
    setError(null)
    fetchReport(baseUrl, { period, offset, signal: controller.signal }).then(result => {
      if (!controller.signal.aborted) setData(result)
    }).catch(cause => {
      if (!controller.signal.aborted) setError(reasonText(cause))
    }).finally(() => {
      if (!controller.signal.aborted) setLoading(false)
    })
    return () => controller.abort()
  }, [baseUrl, period, offset, reload])

  const retry = useCallback(() => setReload(value => value + 1), [])
  return { data, loading, error, retry }
}

export type CopyStatus = "idle" | "success" | "error"

/** Copies the server's Markdown of the period, as the TUI exports it. */
export function useCopyMarkdown(baseUrl: string, period: ReportPeriodKind, offset: number) {
  const [status, setStatus] = useState<CopyStatus>("idle")
  const copy = useCallback(async () => {
    setStatus("idle")
    try {
      const markdown = await fetchReportMarkdown(baseUrl, { period, offset })
      await navigator.clipboard.writeText(markdown)
      setStatus("success")
    } catch {
      setStatus("error")
    }
  }, [baseUrl, offset, period])
  return { status, copy }
}
