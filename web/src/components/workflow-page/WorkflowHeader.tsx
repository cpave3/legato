// A workflow page's header: the workflow's name, file, tags and whether
// its triggers are on, with Edit, Copy (a built-in) and Run.
import { Link } from "react-router-dom"
import { Copy, Pencil, Play } from "lucide-react"
import { Button } from "../ui/Button"
import { WorkflowTagLine } from "../workflows/WorkflowTagsDialog"
import { CanvasHeader } from "../workflow-canvas/WorkflowCanvas"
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
  return <CanvasHeader back={{ to: "/workflows?tab=workflows", label: "Workflows" }} title={definition.title}
    subtitle={<span className="font-lw-mono text-[11px] text-lw-faint">{definition.name} · <span title={definition.source}>{sourceLabel(definition.source)}</span></span>}>
    <WorkflowTagLine definition={definition} known={knownTags} onChanged={onChanged} className="shrink-0" />
    <span className="shrink-0 text-[13px] text-lw-text-2">{triggers}</span>
    <div className="flex flex-wrap gap-2">
      {definition.editable && <Button asChild variant="outline" size="sm"><Link to={`/workflows/${encodeURIComponent(definition.name)}/edit`}><Pencil size={13} />Edit</Link></Button>}
      {definition.source.startsWith("builtin:") && <Button variant="outline" size="sm" disabled={copy.copying} onClick={() => void copy.copy()}><Copy size={13} />Copy to my workflows</Button>}
      <Button variant="primary" size="sm" aria-label={`Run ${definition.title}`} onClick={onRun}><Play size={13} />Run</Button>
    </div>
  </CanvasHeader>
}
