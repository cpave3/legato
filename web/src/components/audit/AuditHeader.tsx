import { ShieldAlert, ShieldCheck } from "lucide-react"

import type { AuditChain } from "../../lib/audit"
import { PageHeader } from "../shell/PageHeader"
import { Chip } from "../ui/Chip"

// AuditHeader is the Audit page's PageHeader: whether the log's hash chain
// holds, and Refresh.
export function AuditHeader({ chain, onRefresh }: { chain: AuditChain | null; onRefresh: () => void }) {
  return <PageHeader title="Audit" onRefresh={onRefresh} actions={chain && <ChainBadge chain={chain} />} />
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
