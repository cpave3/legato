// What a workflow's page shows instead of the workflow, and the notices
// over its graph.
import type { ReactNode } from "react"
import { Workflow } from "lucide-react"
import { EmptyState } from "../ui/EmptyState"
import { InlineNotice } from "../ui/InlineNotice"
import { LoadingState } from "../ui/LoadingState"
import { WorkflowItemHeader } from "../workflow-canvas/WorkflowItemHeader"
import type { WorkflowDefinition } from "../../lib/workflow"
import { cn } from "../../lib/utils"
import type { Unavailable } from "./workflowPageParts"

const back = { to: "/workflows?tab=workflows", label: "All workflows" }

function Frame({ title, facts, children }: { title?: string; facts?: ReactNode; children: ReactNode }) {
  return <main className="flex min-h-0 flex-1 flex-col overflow-hidden font-lw text-lw-text">
    <WorkflowItemHeader back={back} title={title} facts={facts} />
    <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-4 py-4 sm:px-6">{children}</div>
  </main>
}

// WorkflowUnavailable is the page while it has no workflow to draw.
export function WorkflowUnavailable({ name, state }: { name: string; state: Unavailable }) {
  switch (state.kind) {
    case "loading": return <Frame title={name}><LoadingState label="Loading the workflow…" size="inline" /></Frame>
    case "error": return <Frame><InlineNotice variant="error">Could not load workflows: {state.error}</InlineNotice></Frame>
    case "unparsed": return <Frame title={name} facts={<span className="font-lw-mono">{state.path}</span>}>
      <InlineNotice variant="error">This workflow's file can't be parsed, so there is no graph: {state.error}</InlineNotice>
    </Frame>
    case "missing": return <Frame><EmptyState icon={Workflow} title={`No workflow named ${name}`} fact="It may have been renamed or removed." /></Frame>
  }
}

const box = "rounded-lg border border-lw-line bg-lw-surface p-3 text-body-dense shadow-[var(--shadow-lw-panel)]"

// WorkflowNotices are a failed copy and the file's warnings.
export function WorkflowNotices({ copyError, warnings }: { copyError: string; warnings: NonNullable<WorkflowDefinition["warnings"]> }) {
  return <>
    {copyError && <p role="alert" className={cn(box, "text-lw-error")}>{copyError}</p>}
    {warnings.length > 0 && <ul aria-label="Warnings" className={cn(box, "flex flex-col gap-1 text-lw-needs")}>
      {warnings.map((warning, i) => <li key={i}><span className="font-lw-mono text-xs text-lw-faint">{warning.line}:{warning.column}</span> {warning.message}</li>)}
    </ul>}
  </>
}
