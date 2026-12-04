import { Link } from "react-router-dom"
import { LoadingState } from "../ui/LoadingState"
import { grantLasts, type CredentialGrant } from "../../lib/credentials"
import { useStandingGrants } from "./useStandingGrants"

// StandingGrants lists what the operator allowed and an agent may still do
// without asking (for its session, for a while, or once), and ends any of
// them.
export function StandingGrants({ baseUrl, onRevoked }: { baseUrl: string; onRevoked: () => void }) {
  const { grants, error, ending, load, revoke } = useStandingGrants(baseUrl, onRevoked)
  return (
    <section aria-label="Standing grants" className="border-b border-lw-line px-4 py-3 sm:px-6">
      <h2 className="text-sm font-medium">Standing grants</h2>
      <p className="mb-2 text-xs text-lw-text-2">What you allowed that an agent may still do without asking. Revoke one and the agent must ask again.</p>
      {error && <div role="alert" className="mb-2 text-xs text-lw-danger">{error} <button type="button" onClick={() => void load()} className="h-8 rounded-md border border-lw-line-strong px-3 text-lw-text-2 hover:text-lw-text">Retry grants</button></div>}
      <GrantList grants={grants} error={error} ending={ending} onRevoke={(grant) => void revoke(grant)} />
    </section>
  )
}

function GrantList({ grants, error, ending, onRevoke }: { grants: CredentialGrant[] | null; error: string; ending: string; onRevoke: (grant: CredentialGrant) => void }) {
  if (grants === null) return !error && <LoadingState size="inline" label="Loading grants…" />
  if (grants.length === 0) return <p className="text-xs text-lw-faint">No standing grants.</p>
  return (
    <ul className="flex flex-col gap-1.5">
      {grants.map((grant) => <GrantRow key={grant.id} grant={grant} ending={ending === grant.id} onRevoke={() => onRevoke(grant)} />)}
    </ul>
  )
}

function GrantRow({ grant, ending, onRevoke }: { grant: CredentialGrant; ending: boolean; onRevoke: () => void }) {
  return (
    <li className="flex flex-wrap items-center gap-x-3 gap-y-1 rounded-lg border border-lw-line bg-lw-surface px-3 py-2 text-sm">
      <span className="min-w-0">
        <Link to={`/agents?task=${encodeURIComponent(grant.task_id)}`} className="font-lw-mono text-[13px] text-lw-link hover:underline">{grant.task_id}</Link>
        {grant.task_title && <span className="ml-2 text-xs text-lw-text-2">{grant.task_title}</span>}
      </span>
      <span className="min-w-0 flex-1 break-all font-lw-mono text-[13px]">
        {grant.credential}: {grant.operations.join(", ")}
        {grant.resources.length > 0 && <span className="text-lw-text-2"> on {grant.resources.join(", ")}</span>}
      </span>
      <span className="rounded bg-lw-accent/15 px-1.5 py-0.5 text-xs font-medium text-lw-accent">{grantLasts(grant)}</span>
      <button
        type="button"
        disabled={ending}
        onClick={onRevoke}
        className="h-8 rounded-md border border-lw-danger-line px-3 text-[13px] text-lw-danger hover:bg-lw-error-soft disabled:opacity-40"
      >
        Revoke
      </button>
    </li>
  )
}
