import type { ReactNode } from "react"
import { Link } from "react-router-dom"
import type { PlanGate } from "../../lib/plan"
import { ago } from "../../lib/workflowView"

// What the Plans and Designs lists draw alike.

// updatedText says when a row last changed, from ago's "now" or "5m".
export function updatedText(updatedAt: string) {
  const since = updatedAt ? ago(updatedAt) : ""
  if (!since) return ""
  return since === "now" ? "Updated just now" : `Updated ${since} ago`
}

// GateFrame is the band under a row where a workflow gate waits on it: what
// it asks, the run, and its choices when they can be made here.
export function GateFrame({ gate, error, children }: { gate: Pick<PlanGate, "title" | "run_id" | "run_title">; error?: string; children?: ReactNode }) {
  return <div className="flex flex-col gap-2 border-t border-lw-line px-4 py-3 sm:flex-row sm:items-center sm:justify-between">
    <div className="min-w-0 text-sm">
      <p className="m-0 break-words text-lw-text">{gate.title}</p>
      <p className="m-0 flex flex-wrap gap-x-2 text-xs text-lw-text-2"><span>{gate.run_title}</span><Link className="text-lw-link underline" to={`/workflows/runs/${encodeURIComponent(gate.run_id)}`}>Open run</Link></p>
      {error && <p role="alert" className="m-0 mt-1 text-xs text-lw-error">{error}</p>}
    </div>
    {children && <div className="flex flex-wrap gap-2">{children}</div>}
  </div>
}
