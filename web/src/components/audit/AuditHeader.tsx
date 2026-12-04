import type { AuditChain } from "../../lib/audit"

export function AuditHeader({ chain, onRefresh }: { chain: AuditChain | null; onRefresh: () => void }) {
  return (
    <header className="flex flex-wrap items-center gap-3 border-b border-lw-line px-4 py-4 sm:px-6">
      <div className="min-w-0 flex-1">
        <h1 className="text-lg font-semibold">Audit log</h1>
        <p className="text-sm text-lw-text-2">Every request, decision and use of a credential by an agent.</p>
      </div>
      {chain && <ChainBadge chain={chain} />}
      <button type="button" onClick={onRefresh} className="h-8 rounded-md border border-lw-line-strong px-3 text-[13px] text-lw-text-2 hover:text-lw-text">
        Refresh
      </button>
    </header>
  )
}

function ChainBadge({ chain }: { chain: AuditChain }) {
  return (
    <span
      title="Each row holds the hash of the row before it, so a row changed or removed afterwards breaks the chain."
      className={`rounded-md px-2 py-1 text-xs font-medium ${chain.intact ? "bg-lw-live-soft text-lw-live" : "bg-lw-error-soft text-lw-error"}`}
    >
      {chain.intact ? "✓ Chain intact" : `✕ Chain broken at #${chain.broken_at}`}
    </span>
  )
}
