import type { ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import { Library } from "lucide-react"
import { fetchKnowledgeHealth, type KnowledgeHealth as Health } from "../../lib/knowledge"
import { queryKeys } from "../../lib/query"
import { couldNot } from "../../lib/couldNot"
import { agoText } from "../../lib/usage"
import { InlineNotice } from "../ui/InlineNotice"
import { SettingsCard } from "./SettingsUI"

// How often the card reads the health again while it is shown. React
// Query does not poll while the page is hidden.
const pollMs = 30_000

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`

// A recent moment as "3m ago", with the absolute time on hover.
function Ago({ at }: { at: string }) {
  return <time dateTime={at} title={new Date(at).toLocaleString()}>{agoText(at, new Date())}</time>
}

// stateLine is what the state means for the operator, and the next step.
function stateLine(h: Health): ReactNode {
  switch (h.state) {
    case "off": return "No knowledge base. Choose a driver to give agents one."
    case "vault_not_set": return "Set the vault's folder."
    case "vault_missing": return <>The vault folder <code>{h.vault}</code> is missing. Is its disk mounted?</>
    case "root_missing": return <>The folder <code>{h.folder}</code> is not in the vault. Check its name, or wait for Obsidian Sync to bring it.</>
    case "not_writable": return <>Legato cannot write to <code>{h.root}</code>.</>
    case "ok": return h.page_count === null || !h.last_scan_at
      ? "Not scanned yet"
      : <>{plural(h.page_count, "page", "pages")} · scanned <Ago at={h.last_scan_at} /></>
    default: return "Legato cannot use the knowledge base."
  }
}

const variantOf = (state: string) => state === "ok" ? "success" : state === "off" ? "info" : "warning"

// KnowledgeHealth says whether the knowledge base works: the state probed
// now, the last scan's pages and conflicted copies, and since when its
// folder has been unavailable. It sits beside the driver switch.
export function KnowledgeHealth({ baseUrl }: { baseUrl: string }) {
  const health = useQuery({
    queryKey: queryKeys.knowledgeHealth(baseUrl),
    queryFn: () => fetchKnowledgeHealth(baseUrl),
    refetchInterval: pollMs,
  })
  const h = health.data
  return (
    <SettingsCard id="knowledge-health" icon={Library} title="Knowledge base health">
      <div className="flex flex-col gap-2 text-sm">
        {health.isError && <InlineNotice variant="error">{couldNot("read the knowledge base's health", health.error)}</InlineNotice>}
        {h && <InlineNotice variant={variantOf(h.state)}>
          <span data-testid="knowledge-health-state">{stateLine(h)}</span>
          {h.detail && <span className="block text-lw-text-2">{h.detail}</span>}
        </InlineNotice>}
        {h?.unavailable_since && <p data-testid="knowledge-health-unavailable" className="text-lw-text-2">
          Unavailable since <Ago at={h.unavailable_since} />{h.error ? `: ${h.error}` : ""}
        </p>}
        {h && (h.conflicted ?? 0) > 0 && <p className="text-lw-text">
          {h.conflicted === 1 ? "1 conflicted copy: resolve it in Obsidian" : `${h.conflicted} conflicted copies: resolve them in Obsidian`}
        </p>}
      </div>
    </SettingsCard>
  )
}
