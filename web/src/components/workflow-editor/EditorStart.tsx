import { useQuery } from "@tanstack/react-query"
import { useServer } from "../../hooks/useServer"
import { useWorkflows } from "../../hooks/useWorkflow"
import { fetchWorkflowTemplates } from "../../lib/workflow"
import { fetchWorkflowFile } from "../../lib/workflowFiles"
import { Button } from "../ui/Button"
import { EditFrame } from "./EditorLayouts"
import { DraftOffer } from "./EditorNotices"
import type { BackLink } from "./editorPage"
import { LazyWorkflowStart } from "./LazyWorkflowStart"
import type { WorkflowDocument } from "./useWorkflowDocument"

export function LoadFailed({ back, error, onRetry }: { back: BackLink; error: string; onRetry: () => void }) {
  return <EditFrame back={back}><div role="alert" className="flex flex-col items-start gap-2 text-sm text-lw-error">
    <p>Could not open the workflow: {error}</p>
    <Button size="sm" variant="outline" onClick={onRetry}>Retry</Button>
  </div></EditFrame>
}

// NewWorkflowStart is a new workflow's start page (LEG-514): a template,
// one of yours, or blank, and the draft of a new workflow left unsaved.
export function NewWorkflowStart({ doc, back, narrow }: { doc: WorkflowDocument; back: BackLink; narrow: boolean }) {
  const { baseUrl } = useServer()
  const workflows = useWorkflows()
  const templates = useQuery({ queryKey: [baseUrl, "workflow-templates"], queryFn: () => fetchWorkflowTemplates(baseUrl), staleTime: 60_000 })
  const definitions = workflows.data?.definitions ?? []
  const { draft } = doc
  return <EditFrame back={back}>
    <h1 className="text-xl font-semibold">New workflow</h1>
    {draft && <DraftOffer what="a new workflow" notice={false} onRestore={() => doc.startFromDraft(draft)} onDiscard={doc.discardDraft} />}
    <LazyWorkflowStart templates={templates.data?.templates ?? (templates.isError ? [] : null)} yours={definitions.map(d => ({ name: d.name, title: d.title }))} taken={definitions.map(d => d.name)}
      loadYours={async workflow => (await fetchWorkflowFile(baseUrl, workflow)).yaml} onStart={doc.start} narrow={narrow} />
  </EditFrame>
}
