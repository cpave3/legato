import type { ReactNode } from "react"
import { Link } from "react-router-dom"
import { useCallback, useEffect, useRef, useState } from "react"
import { SettingsCard } from "./settings/SettingsUI"
import { Button } from "./ui/Button"
import { Chip } from "./ui/Chip"
import { SectionLabel } from "./ui/SectionLabel"
import { KeyRound } from "lucide-react"
import { couldNot } from "../lib/couldNot"
import { InlineNotice } from "./ui/InlineNotice"
import { endCredentialGrant, grantLasts, listCredentialAudit, listCredentialGrants, listCredentials, type Credential, type CredentialAuditEntry, type CredentialGrant } from "../lib/credentials"

// CredentialsSettings shows the credentials Legato holds for agents (named
// in config.yaml), what each agent session may do with them now, and the
// latest of what was asked and done. A grant can be ended early here.
// editors are the credentials' and sources' lists and the channels'
// settings, drawn inside this one card when Settings gives them.
export function CredentialsSettings({ baseUrl, editors }: { baseUrl: string; editors?: ReactNode }) {
  const [credentials, setCredentials] = useState<Credential[] | null>(null)
  const [grants, setGrants] = useState<CredentialGrant[]>([])
  const [audit, setAudit] = useState<CredentialAuditEntry[]>([])
  const [error, setError] = useState<string | null>(null)

  const request = useRef(0)
  const [loading, setLoading] = useState(true)
  const load = useCallback(async () => {
    const id = ++request.current
    setLoading(true)
    setError(null)
    try {
      const [c, g, a] = await Promise.all([listCredentials(baseUrl), listCredentialGrants(baseUrl), listCredentialAudit(baseUrl)])
      if (request.current !== id) return
      setCredentials(c)
      setGrants(g)
      setAudit(a)
    } catch (reason) {
      if (request.current !== id) return
      setError(couldNot("load credentials", reason))
    } finally { if (request.current === id) setLoading(false) }
  }, [baseUrl])

  useEffect(() => {
    const requests = request
    void load()
    return () => { requests.current++ }
  }, [load])

  const end = async (id: string) => {
    setError(null)
    try {
      await endCredentialGrant(baseUrl, id)
      await load()
    } catch (reason) {
      setError(couldNot("end the grant", reason))
    }
  }

  return (
    <SettingsCard id="credentials" label="Credentials" icon={KeyRound} title="Credentials" description="Secrets Legato holds for agents, their access rules, and current grants.">
      <div className="flex flex-col gap-3">
        {loading && <p role="status" className="text-sm text-lw-text-2">Loading credentials…</p>}
        {error && <div><InlineNotice variant="error">{error}{credentials ? " Showing the credentials and grants last loaded." : ""}</InlineNotice><Button variant="outline" size="sm" className="mt-2" onClick={() => void load()}>Retry credentials</Button></div>}
        {credentials && credentials.length === 0 && !error && (
          <p className="text-xs text-lw-text-2">No credentials yet. Add one below; store its secret with legato secret add.</p>
        )}
        {credentials && credentials.length > 0 && (
          <ul className="divide-y divide-lw-line rounded-lg border border-lw-line">
            {credentials.map((c) => (
              <li key={c.name} className="flex flex-col gap-0.5 px-3 py-2">
                <div className="flex items-center gap-2">
                  <span className="text-sm text-lw-text">{c.name}</span>
                  <Chip>{c.profile}</Chip>
                </div>
                <span className="truncate font-lw-mono text-xs text-lw-text-2" title={c.secret}>{c.secret}</span>
                <span className="text-xs text-lw-text-2">{c.rules.map((r) => `${(r.operation ?? ["any"]).join("/")}${r.resource ? " " + r.resource : ""}: ${r.approve}`).join("; ")}</span>
              </li>
            ))}
          </ul>
        )}

        {grants.length > 0 && (
          <div>
            <SectionLabel as="h3" className="mb-1">Granted now</SectionLabel>
            <ul className="divide-y divide-lw-line rounded-lg border border-lw-line">
              {grants.map((g) => (
                <li key={g.id} className="flex items-center gap-2 px-3 py-2 text-xs">
                  <span className="min-w-0 flex-1">
                    <span className="text-lw-text">{g.credential}</span>
                    <span className="text-lw-text-2">: {g.operations.join(", ")}{g.resources.length > 0 ? " on " + g.resources.join(", ") : ""}, for {g.task_id}</span>
                    <span className="block text-lw-text-2">{grantLasts(g)}</span>
                  </span>
                  <Button variant="danger-outline" size="sm" aria-label={`End grant of ${g.credential} for ${g.task_id}`} onClick={() => void end(g.id)}>End</Button>
                </li>
              ))}
            </ul>
          </div>
        )}

        {audit.length > 0 && (
          <details>
            <summary className="cursor-pointer text-xs font-medium text-lw-text-2">Latest uses and decisions</summary>
            <ul className="mt-1 space-y-0.5 font-lw-mono text-xs text-lw-text-2">
              {audit.map((e) => (
                <li key={e.seq} className="flex gap-2">
                  <span className="shrink-0 text-lw-faint">{new Date(e.at).toLocaleTimeString()}</span>
                  <span className="shrink-0 text-lw-text">{e.event}</span>
                  <span className="flex min-w-0 gap-2 truncate">{[e.credential, e.operation, e.resource, e.task_id, e.approval_id].filter(Boolean).map((part, i) => <span key={i}>{part}</span>)}</span>
                </li>
              ))}
            </ul>
          </details>
        )}
        {editors ?? <Button asChild variant="outline" size="sm" className="w-fit"><Link to="/settings#list-credentials">Edit credentials</Link></Button>}
        <Link to="/audit" className="text-xs text-lw-link hover:underline">Open the audit log</Link>
      </div>
    </SettingsCard>
  )
}
