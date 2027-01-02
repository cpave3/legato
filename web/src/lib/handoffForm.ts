import type { AdapterModelCapabilities } from "./adapters"
import type { HandOffRequest, ReviewOverride, ReviewPassesAdvert } from "./away"
import { advertCanClone, type Worker, type WorkerAdvert, type WorkerAdvertHook } from "./workers"

// The Hand off form's derivations, kept apart from its markup so each can be
// tested alone. See components/board/HandOffModal.tsx.

// localToolOrder lists the agent tools this Legato drives, its default
// first. A handed-off agent runs unattended, which a plain shell cannot, so
// the shell is never offered.
export function localToolOrder(data: { adapters?: string[]; default?: string }): string[] {
  const adapters = (data.adapters ?? []).filter((adapter) => adapter && adapter !== "shell")
  const first = data.default && data.default !== "shell" ? data.default : adapters[0] ?? ""
  if (!first) return adapters
  return [first, ...adapters.filter((adapter) => adapter !== first)]
}

// chosenWorkerView is what the form shows of the chosen worker: its advert,
// its name, and whether it can clone the repository typed or chosen.
export function chosenWorkerView(workers: Worker[] | null, worker: string, repo: string): { advert: WorkerAdvert | undefined; name: string; repoBlocked: boolean } {
  const chosen = workers?.find((w) => w.instance_id === worker)
  const advert = chosen?.advert
  return { advert, name: chosen?.name ?? "the worker", repoBlocked: repo.trim() !== "" && !advertCanClone(advert, repo) }
}

export interface HandOffDraft {
  worker: string
  purpose: HandOffRequest["purpose"]
  kind: HandOffRequest["kind"]
  repo: string
  branch: string
  tool: string
  // Optional launch-scoped model override for the handed-off author agent.
  model?: string
  // The worker's review passes, when it has them, and this handoff's
  // changes to them.
  advert: ReviewPassesAdvert | null
  review: ReviewOverride
  // The worker's handoff workflow chosen; "" for its default.
  workflow?: string
  // The worker's managed hooks unticked.
  hooksOff?: string[]
}

// handOffReady says whether the form can be sent: a worker, an
// owner/name repository the worker can clone, and a branch's name when the
// work starts from a pushed branch.
export function handOffReady(draft: Pick<HandOffDraft, "worker" | "repo" | "kind" | "branch">, repoBlocked: boolean): boolean {
  if (draft.worker === "" || repoBlocked) return false
  if (!draft.repo.trim().includes("/")) return false
  return draft.kind !== "pushed-branch" || draft.branch.trim() !== ""
}

// handOffRequest is what the form sends. Review changes go only with a
// handoff that makes a change, to a worker that has review passes, and only
// when the person changed something.
export function handOffRequest(draft: HandOffDraft): HandOffRequest {
  const request: HandOffRequest = { worker: draft.worker, purpose: draft.purpose, kind: draft.kind, repo: draft.repo.trim(), agent_kind: draft.tool }
  const model = (draft.model ?? "").trim()
  if (model) request.model = model
  if (draft.advert && draft.purpose === "make-change" && Object.keys(draft.review).length > 0) request.review = draft.review
  if (draft.kind === "pushed-branch") request.branch = draft.branch.trim()
  if (draft.workflow) request.workflow = draft.workflow
  if (draft.purpose === "make-change" && draft.hooksOff?.length) request.hooks_off = draft.hooksOff
  return request
}

// handoffModelCaps returns the worker's advertised launch model capabilities
// for tool when the worker supports the model handoff feature.
export function handoffModelCaps(advert: Pick<WorkerAdvert, "features" | "agents"> | undefined, tool: string): AdapterModelCapabilities | undefined {
  if (!tool || !advert?.features.includes("model")) return undefined
  return advert.agents.find((a) => a.name === tool)?.models
}

// handoffHooks are the worker's managed hooks the handed-off agent would
// get: none for a find-out, or from a worker too old to be told of them.
export function handoffHooks(advert: Pick<WorkerAdvert, "features" | "managed_hooks"> | undefined, purpose: string, tool: string): WorkerAdvertHook[] {
  if (purpose !== "make-change" || !advert?.features.includes("managed_hooks")) return []
  return (advert.managed_hooks ?? []).filter((hook) => hook.agent_tools.includes(tool))
}

export interface HandoffProcess {
  // The workflow's name; "" for the worker's default, or its built-in
  // process when it has none for the purpose.
  value: string
  label: string
  description: string
}

// handoffProcesses are the processes a handoff to a worker can run: first
// what a handoff that names none gets (the worker's default workflow when
// it takes the purpose, else the built-in process), then the worker's other
// handoff workflows that take the purpose. None for a worker that
// advertises no workflows or is too old to be asked for one.
export function handoffProcesses(advert: Pick<WorkerAdvert, "features" | "workflows"> | undefined, purpose: string): HandoffProcess[] {
  const workflows = advert?.workflows ?? []
  if (!advert?.features.includes("workflow") || workflows.length === 0) return []
  const takes = (w: { purposes: string[] }) => w.purposes.length === 0 || w.purposes.includes(purpose)
  const fallback = workflows.find((w) => w.default && takes(w))
  const first: HandoffProcess = fallback
    ? { value: "", label: `${fallback.title} (default)`, description: fallback.description ?? "" }
    : { value: "", label: "Built-in process", description: "The worker's own: its agent works on the brief and moves the card to Done." }
  const rest = workflows.filter((w) => w !== fallback && takes(w)).map((w) => ({ value: w.name, label: w.title, description: w.description ?? "" }))
  return [first, ...rest]
}

// repositoryOptionLabel names a repository by its name and GitHub name, or
// once when they are the same.
export function repositoryOptionLabel(name: string, repo: string): string {
  return name === repo ? repo : `${name} · ${repo}`
}

export interface ReviewFieldValues {
  enabled: boolean
  agent: string
  tiers: string[]
  tier: string
  model: string
  skill: string
  maxPasses: number
  // The review preset: the handoff's, else the worker's default; "" when
  // the worker names none it can use.
  preset: string
}

// reviewFieldValues is what each review-pass field shows: the handoff's
// change, else the worker's own setting. The default tier and model belong
// to the default reviewer, so another reviewer starts with neither.
export function reviewFieldValues(advert: ReviewPassesAdvert, review: ReviewOverride): ReviewFieldValues {
  const d = advert.defaults
  return {
    enabled: review.enabled ?? d.enabled,
    ...reviewerValues(advert, review),
    skill: review.skill ?? d.skill ?? "",
    maxPasses: review.max_passes ?? d.max_passes,
    preset: review.preset ?? advert.default_preset ?? "",
  }
}

// reviewerValues is the reviewer's tool, the tiers it offers, and its tier
// and model.
function reviewerValues(advert: ReviewPassesAdvert, review: ReviewOverride): Pick<ReviewFieldValues, "agent" | "tiers" | "tier" | "model"> {
  const d = advert.defaults
  const agent = review.agent ?? d.agent
  const own: { tier?: string; model?: string } = agent === d.agent ? d : {}
  return {
    agent,
    tiers: advert.adapters.find((a) => a.name === agent)?.tiers ?? [],
    tier: review.tier ?? own.tier ?? "",
    model: review.model ?? own.model ?? "",
  }
}
