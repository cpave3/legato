import { useAgentManagedHooks } from "../hooks/useAgentManagedHooks"
import { useServer } from "../hooks/useServer"
import { useWebSocket } from "../hooks/useWebSocket"
import { hookRunLine, offReasonsInWords } from "../lib/agentManagedHooks"

// How many of an agent's recent runs the section lists.
const RUNS_SHOWN = 10

function runTime(at: string): string {
  const date = new Date(at)
  return Number.isNaN(date.getTime()) ? "" : date.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" })
}

// ManagedHooksSection is an agent's managed hooks, in its Agent info: the
// hooks it has, each one off with why in words, and its recent runs, so the
// operator can answer "did codeeval run on this agent?". Kept current by
// managed_hook_runs, and read again when refresh changes.
export function ManagedHooksSection({ taskId, refresh }: { taskId: string; refresh?: unknown }) {
  const { baseUrl } = useServer()
  const ws = useWebSocket()
  const { view, loading, error } = useAgentManagedHooks(taskId, baseUrl, ws?.subscribe, refresh, ws?.connectionGeneration)
  return (
    <section aria-label="Managed hooks">
      <h3 className="mb-2 text-[11px] font-semibold uppercase tracking-[1px] text-lw-faint">Managed hooks</h3>
      {loading && <p className="m-0 text-[13px] text-lw-text-2">Loading…</p>}
      {error && <p className="m-0 text-[13px] text-lw-text-2">Could not be read</p>}
      {view && !view.recorded && <p className="m-0 text-[13px] text-lw-text-2">None were recorded for this agent.</p>}
      {view && view.recorded && (
        <ul className="m-0 list-none space-y-1 p-0">
          {view.hooks.map((hook) => (
            <li key={hook.name} aria-label={hook.name} className="flex min-w-0 flex-wrap items-baseline gap-x-2 text-[13px]">
              <span className="font-lw-mono text-lw-text">{hook.name}</span>
              <span className="text-[11px] text-lw-faint">{hook.events.join(", ")}</span>
              {hook.on
                ? <span className="text-lw-live">On</span>
                : <span className="min-w-0 text-lw-text-2">Off: {offReasonsInWords(hook.off)}</span>}
            </li>
          ))}
        </ul>
      )}
      {view && view.runs.length > 0 && (
        <>
          <h4 className="mb-1 mt-3 text-[11px] text-lw-faint">Recent runs</h4>
          <ul aria-label="Recent runs" className="m-0 list-none space-y-0.5 p-0">
            {view.runs.slice(0, RUNS_SHOWN).map((run, index) => (
              <li key={`${run.at}-${run.hook}-${index}`} className="flex min-w-0 gap-2 text-xs">
                <span className="shrink-0 font-lw-mono text-lw-faint">{runTime(run.at)}</span>
                <span className={`min-w-0 truncate ${run.outcome === "pass" || run.outcome === "canary" ? "text-lw-text-2" : "text-lw-needs"}`}>{hookRunLine(run)}</span>
              </li>
            ))}
          </ul>
        </>
      )}
    </section>
  )
}
