// A workflow page's header: the workflow's name, file, whether its
// triggers are on and its tags, with Edit, Copy (a built-in) and Run.
import { Link } from "react-router-dom"
import { Copy, Pencil, Play } from "lucide-react"
import { Button } from "../ui/Button"
import { WorkflowTagLine } from "../workflows/WorkflowTagsDialog"
import { WorkflowItemHeader } from "../workflow-canvas/WorkflowItemHeader"
import type { WorkflowDefinition } from "../../lib/workflow"
import { sourceLabel } from "../../lib/workflowView"

export function WorkflowHeader({ definition, knownTags, triggers, onChanged, copy, onRun }: {
  definition: WorkflowDefinition
  // The tags workflows already have, with how many have each.
  knownTags: Map<string, number>
  // What triggersSummary says of the workflow's triggers.
  triggers: string
  onChanged: () => Promise<void>
  copy: { copying: boolean; copy: () => Promise<void> }
  onRun: () => void
}) {
  const actions = <div className="flex flex-wrap gap-2">
    {definition.editable && <Button asChild variant="outline" size="sm"><Link to={`/workflows/${encodeURIComponent(definition.name)}/edit`}><Pencil size={14} aria-hidden="true" />Edit</Link></Button>}
    {definition.source.startsWith("builtin:") && <Button variant="outline" size="sm" disabled={copy.copying} onClick={() => void copy.copy()}><Copy size={14} aria-hidden="true" />Copy to my workflows</Button>}
    <Button variant="primary" size="sm" aria-label={`Run ${definition.title}`} onClick={onRun}><Play size={14} aria-hidden="true" />Run</Button>
  </div>
  return <WorkflowItemHeader back={{ to: "/workflows?tab=workflows", label: "All workflows" }} title={definition.title} actions={actions} facts={<>
    <span className="font-lw-mono">{definition.name}</span>
    <span className="font-lw-mono" title={definition.source}>{sourceLabel(definition.source)}</span>
    <span>{triggers}</span>
    <WorkflowTagLine definition={definition} known={knownTags} onChanged={onChanged} className="shrink-0" />
  </>} />
}
