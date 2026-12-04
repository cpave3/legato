// What a workflow's page reads from the definitions: pure, so the page,
// its cards and its panels read them the same way.
import type { GraphNode, WorkflowDefinition, WorkflowDiscovery, WorkflowTriggerState } from "../../lib/workflow"
import type { GraphNodeExtra } from "../../lib/workflowGraph"
import { fileWorkflowName, triggersState } from "../../lib/workflowView"

// Why the page has no workflow to draw.
export type Unavailable =
  | { kind: "loading" }
  | { kind: "error"; error: string }
  | { kind: "unparsed"; path: string; error: string }
  | { kind: "missing" }

// findWorkflow is the workflow of a name, or why there is none. Workflows
// already loaded stay while a refresh loads or fails.
export function findWorkflow(definitions: { data: WorkflowDiscovery | null; loading: boolean; error: string | null }, name: string): { definition: WorkflowDefinition } | { unavailable: Unavailable } {
  const { data } = definitions
  if (!data) {
    if (definitions.loading) return { unavailable: { kind: "loading" } }
    if (definitions.error) return { unavailable: { kind: "error", error: definitions.error } }
  }
  const definition = (data?.definitions ?? []).find(item => item.name === name)
  if (definition) return { definition }
  const failure = (data?.errors ?? []).find(error => fileWorkflowName(error.path) === name)
  if (failure) return { unavailable: { kind: "unparsed", path: failure.path, error: failure.error } }
  return { unavailable: { kind: "missing" } }
}

// triggerStateOf is a trigger node's state here, when Legato keeps one.
export function triggerStateOf(states: WorkflowTriggerState[], node: GraphNode): WorkflowTriggerState | undefined {
  return states.find(item => `trigger:${item.trigger}` === node.id)
}

// triggerExtras marks each trigger node on or off here.
export function triggerExtras(states: WorkflowTriggerState[]): Record<string, GraphNodeExtra> {
  const out: Record<string, GraphNodeExtra> = {}
  for (const state of states) out[`trigger:${state.trigger}`] = { enabledHere: state.enabled }
  return out
}

// triggersSummary says whether the workflow's own triggers (manual is not
// one) are on: here if Legato keeps a state, else as the file says.
export function triggersSummary(triggers: GraphNode[], states: WorkflowTriggerState[]): string {
  const own = triggers.filter(node => node.trigger!.kind !== "manual")
  return triggersState(own.map(node => triggerStateOf(states, node)?.enabled ?? node.trigger!.enabled))
}

// graphParts are the graph's trigger and step nodes.
export function graphParts(definition: WorkflowDefinition): { nodes: GraphNode[]; triggers: GraphNode[]; steps: GraphNode[] } {
  const nodes = definition.graph?.nodes ?? []
  return {
    nodes,
    triggers: nodes.filter(node => node.kind === "trigger" && node.trigger),
    steps: nodes.filter(node => node.kind === "step" && node.step),
  }
}

// hasDetails says a node has a panel of details: a trigger or a step.
export function hasDetails(node: GraphNode | undefined): node is GraphNode {
  return node?.kind === "step" || node?.kind === "trigger"
}

// nodeTitle names a node's panel: a step's title or a trigger's summary.
export function nodeTitle(node: GraphNode | undefined): string {
  return node?.step?.title ?? node?.trigger?.summary ?? ""
}
