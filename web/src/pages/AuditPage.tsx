import { useState } from "react"
import { useServer } from "../hooks/useServer"
import { PageFrame } from "../components/shell/PageFrame"
import { Button } from "../components/ui/Button"
import { InlineNotice } from "../components/ui/InlineNotice"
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
  const [cleared, setCleared] = useState(0)
  const log = useAuditLog(baseUrl, filter)
  const metadata = useAuditMetadata(baseUrl)
  const setFilterValue = (key: keyof AuditFilter, value: string) => setFilter((current) => ({ ...current, [key]: value || undefined }))

  const clearFilters = () => { setFilter({}); setCleared((n) => n + 1) }

  return (
    <PageFrame width="wide" header={<AuditHeader chain={metadata.chain} updatedAt={log.readAt || undefined} onRefresh={() => { void log.load(); void metadata.load() }} />}>
      <div className="flex flex-col gap-6">
        <p className="m-0 text-sm text-lw-text-2">Every request, decision and use of a credential by an agent.</p>
        {metadata.errors.map((message) => <InlineNotice key={message} variant="error">{message}</InlineNotice>)}
        <StandingGrants baseUrl={baseUrl} onRevoked={() => void log.load()} />
        <section aria-label="Log" className="flex flex-col gap-3">
          <h2 className="m-0 text-base font-semibold">Log</h2>
          <AuditFilters key={cleared} filter={filter} credentials={metadata.credentials} onChange={setFilterValue} />
          {log.error && <InlineNotice variant="error">Could not load the audit log: {log.error}</InlineNotice>}
          <AuditLog rows={log.rows} error={log.error} onClearFilters={filtered(filter) ? clearFilters : undefined} />
          {log.more && (
            <Button variant="outline" size="sm" disabled={log.loadingOlder} onClick={() => void log.loadOlder()} className="w-full">
              {log.loadingOlder ? "Loading…" : "Load older"}
            </Button>
          )}
        </section>
      </div>
    </PageFrame>
  )
}

export default AuditPage
