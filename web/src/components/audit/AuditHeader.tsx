import { ShieldAlert, ShieldCheck } from "lucide-react"

import type { AuditChain } from "../../lib/audit"
import { PageHeader } from "../shell/PageHeader"
import { Chip } from "../ui/Chip"

// AuditHeader is the Audit page's band: when the log was last read, whether
// its hash chain holds, and Refresh.
export function AuditHeader({ chain, updatedAt, onRefresh }: { chain: AuditChain | null; updatedAt?: number; onRefresh: () => void }) {
  return <PageHeader title="Audit" updatedAt={updatedAt} onRefresh={onRefresh} actions={chain && <ChainBadge chain={chain} />} />
}

function ChainBadge({ chain }: { chain: AuditChain }) {
  return (
    <span title="Each row holds the hash of the row before it, so a row changed or removed afterwards breaks the chain.">
      {chain.intact
        ? <Chip tone="live" icon={ShieldCheck}>Chain intact</Chip>
        : <Chip tone="error" icon={ShieldAlert}>Chain broken at #{chain.broken_at}</Chip>}
    </span>
  )
}
