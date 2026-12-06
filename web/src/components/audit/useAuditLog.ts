import { useCallback, useEffect, useRef, useState } from "react"
import { fetchAudit, type AuditFilter, type AuditRow } from "../../lib/audit"
import { reasonText } from "../../lib/nativeAgentView"

const PAGE = 100
export const REFRESH_MS = 15_000

// useAuditLog reads the audit log newest first for a filter, a page at a
// time. A later request supersedes an earlier one, so a slow answer for an
// old filter or an old page never lands.
export function useAuditLog(baseUrl: string, filter: AuditFilter) {
  const [rows, setRows] = useState<AuditRow[] | null>(null)
  const [more, setMore] = useState(false)
  const [error, setError] = useState("")
  const [loadingOlder, setLoadingOlder] = useState(false)
  // When the newest page was last read (epoch ms), 0 before the first.
  const [readAt, setReadAt] = useState(0)
  const pagedBack = useRef(false)
  const request = useRef({ sequence: 0 })

  // read asks for a page, before a row or from the newest, and hands it to
  // land only while no later request was made; it says whether none was.
  const read = useCallback(async (before: number | undefined, land: (page: AuditRow[]) => void) => {
    const id = ++request.current.sequence
    const latest = () => id === request.current.sequence
    try {
      const page = await fetchAudit(baseUrl, { ...filter, limit: PAGE, before })
      if (!latest()) return false
      setError("")
      land(page)
      setMore(page.length === PAGE)
    } catch (reason) {
      if (latest()) setError(reasonText(reason))
    }
    return latest()
  }, [baseUrl, filter])

  const load = useCallback(async () => {
    setLoadingOlder(false)
    setError("")
    await read(undefined, (page) => {
      setRows(page)
      setReadAt(Date.now())
      pagedBack.current = false
    })
  }, [read])

  useEffect(() => {
    const pending = request.current
    setRows(null)
    void load()
    // New rows arrive while an agent works; older pages are left alone.
    const timer = window.setInterval(() => { if (!pagedBack.current) void load() }, REFRESH_MS)
    return () => { window.clearInterval(timer); pending.sequence++ }
  }, [load])

  const loadOlder = async () => {
    if (!rows?.length) return
    pagedBack.current = true
    setLoadingOlder(true)
    if (await read(rows[rows.length - 1].seq, (page) => setRows([...rows, ...page]))) setLoadingOlder(false)
  }

  return { rows, more, error, loadingOlder, readAt, load, loadOlder }
}
