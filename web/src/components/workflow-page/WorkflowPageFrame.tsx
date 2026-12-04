// What a workflow's page shows instead of the workflow, and the notices
// over its graph.
import type { ReactNode } from "react"
import { Link } from "react-router-dom"
import { ArrowLeft } from "lucide-react"
import { LoadingState } from "../ui/LoadingState"
import type { WorkflowDefinition } from "../../lib/workflow"
import { cn } from "../../lib/utils"
import type { Unavailable } from "./workflowPageParts"

function Frame({ children }: { children: ReactNode }) {
  return <main className="flex min-h-0 flex-1 flex-col overflow-y-auto px-4 py-4 font-lw text-lw-text sm:px-6 md:py-6">
    <div className="mx-auto flex w-full max-w-6xl flex-col gap-4">
      <Link to="/workflows?tab=workflows" className="inline-flex items-center gap-1.5 self-start text-sm text-lw-text-2 hover:text-lw-text"><ArrowLeft size={14} />Workflows</Link>
      {children}
    </div>
  </main>
}

function unavailableBody(name: string, state: Unavailable): ReactNode {
  switch (state.kind) {
    case "loading": return <LoadingState label="Loading the workflow…" size="inline" />
    case "error": return <p role="alert" className="text-sm text-lw-error">Could not load workflows: {state.error}</p>
    case "unparsed": return <>
      <h1 className="text-xl font-semibold">{name}</h1>
      <p className="font-lw-mono text-xs text-lw-faint">{state.path}</p>
      <p role="alert" className="break-words rounded-lg border border-lw-danger-line bg-lw-error-soft p-3 text-sm text-lw-danger">This workflow's file can't be parsed, so there is no graph: {state.error}</p>
    </>
    case "missing": return <p className="text-sm text-lw-text-2">No workflow of that name</p>
  }
}

// WorkflowUnavailable is the page while it has no workflow to draw.
export function WorkflowUnavailable({ name, state }: { name: string; state: Unavailable }) {
  return <Frame>{unavailableBody(name, state)}</Frame>
}

const box = "rounded-lg border border-lw-line bg-lw-surface p-3 text-[13px] shadow-[var(--shadow-lw-panel)]"

// WorkflowNotices are a failed copy and the file's warnings.
export function WorkflowNotices({ copyError, warnings }: { copyError: string; warnings: NonNullable<WorkflowDefinition["warnings"]> }) {
  return <>
    {copyError && <p role="alert" className={cn(box, "text-lw-error")}>{copyError}</p>}
    {warnings.length > 0 && <ul aria-label="Warnings" className={cn(box, "flex flex-col gap-1 text-lw-needs")}>
      {warnings.map((warning, i) => <li key={i}><span className="font-lw-mono text-xs text-lw-faint">{warning.line}:{warning.column}</span> {warning.message}</li>)}
    </ul>}
  </>
}
