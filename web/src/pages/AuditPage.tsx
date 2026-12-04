import { useState } from "react"
import { useServer } from "../hooks/useServer"
import type { AuditFilter } from "../lib/audit"
import { AuditFilters } from "../components/audit/AuditFilters"
import { AuditHeader } from "../components/audit/AuditHeader"
import { AuditLog } from "../components/audit/AuditLog"
import { StandingGrants } from "../components/audit/StandingGrants"
import { filtered } from "../components/audit/auditParts"
import { useAuditLog } from "../components/audit/useAuditLog"
import { useAuditMetadata } from "../components/audit/useAuditMetadata"

// AuditPage is the credential audit log: which agent asked for, was given,
// was refused or used which credential, for what, and when. Every channel
// writes to the same log, so GitHub, SSH and every other credential are here.
export function AuditPage() {
  const { baseUrl } = useServer()
  return <AuditServer key={baseUrl} baseUrl={baseUrl} />
}

function AuditServer({ baseUrl }: { baseUrl: string }) {
  const [filter, setFilter] = useState<AuditFilter>({})
  const log = useAuditLog(baseUrl, filter)
  const metadata = useAuditMetadata(baseUrl)
  const setFilterValue = (key: keyof AuditFilter, value: string) => setFilter((current) => ({ ...current, [key]: value || undefined }))

  return (
    <div className="flex h-full flex-col overflow-y-auto bg-lw-ground font-lw text-lw-text">
      <AuditHeader chain={metadata.chain} onRefresh={() => { void log.load(); void metadata.load() }} />

      {metadata.errors.map((message) => <p key={message} role="alert" className="mx-4 text-sm text-lw-danger sm:mx-6">{message}</p>)}

      <StandingGrants baseUrl={baseUrl} onRevoked={() => void log.load()} />

      <AuditFilters filter={filter} credentials={metadata.credentials} onChange={setFilterValue} />

      {log.error && <div role="alert" className="mx-4 rounded-md border border-lw-danger-line bg-lw-error-soft px-3 py-2 text-sm text-lw-danger sm:mx-6">{log.error}</div>}

      <div className="px-4 pb-6 sm:px-6">
        <AuditLog rows={log.rows} error={log.error} filtered={filtered(filter)} />
        {log.more && (
          <button type="button" disabled={log.loadingOlder} onClick={() => void log.loadOlder()} className="mt-3 h-9 w-full rounded-md border border-lw-line-strong text-[13px] text-lw-text-2 hover:text-lw-text disabled:opacity-40">
            {log.loadingOlder ? "Loading…" : "Load older"}
          </button>
        )}
      </div>
    </div>
  )
}

export default AuditPage
