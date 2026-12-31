import type { AdapterModelCapabilities } from "./adapters"
import { apiFetch } from "./api"
import { jsonOrNull } from "./responseBody"
import { getToken } from "./auth"
import { shellWorkers } from "./mobileShell"

// Handoff between Legatos: this server as a main instance pairs with workers
// (Settings › Connections › Workers), and as a worker lists the mains paired with it
// (Settings › Connections › Main instances). See docs/ai/integrations.md § Main instances
// and workers.

export interface Worker {
  instance_id: string
  address: string
  name: string
  // This main's name on the worker.
  main_name: string
  sandbox: boolean
  handoff_version: number
  paired_at: string
  // When this main last heard from the worker on its connection.
  last_pull_at?: string
  // When it went down, once down past the grace; when it stopped
  // accepting this main (pair again).
  unreachable_since?: string
  refused_at?: string
  // How many of this main's tasks it holds, which Remove warns of.
  away?: number
  // What the worker last advertised it can do for a handoff, read at
  // pairing and on each connection; absent for a worker too old to say.
  advert?: WorkerAdvert
  advert_at?: string
  // Why it refuses every handoff (no sandbox, no columns), with what to
  // do; absent when it can take them.
  cannot_take_handoffs?: string
  // It runs an older release than this main.
  older?: boolean
}

// workerVersion is a worker's version as Settings › Connections › Workers shows it:
// "Legato v0.15.0", or "Legato dev (1a2b3c4d5e6f)" for a build from source.
export function workerVersion(w: Worker): string {
  if (!w.advert) return "Legato version unknown"
  return w.advert.commit ? `Legato ${w.advert.version} (${w.advert.commit})` : `Legato ${w.advert.version}`
}

// pairedText is what Add a worker says once paired.
export function pairedText(w: Worker): string {
  if (w.cannot_take_handoffs) return `Paired with ${w.name}, but it ${w.cannot_take_handoffs}.`
  return `Paired with ${w.name}. Tasks can now be handed off to it.`
}

// WorkerAdvert is what a worker can do for a handoff: its version, the
// handoff features it supports, the agent tools it has, whether its agents
// get Legato's tools, its MCP connections and skills that are on, and the
// repositories its GitHub credentials list (owner/name, owner/*).
export interface WorkerAdvert {
  version: string
  commit?: string
  features: string[]
  sandbox: boolean
  agents: WorkerAdvertAgent[]
  default_agent?: string
  mcp_tools: boolean
  mcp_connections: string[]
  skills: string[]
  // null when the worker cannot say, which is not second-guessed.
  repositories: string[] | null
  // Why it would refuse every handoff now; absent when it can take them.
  refuses?: string[]
  // Its handoff workflows (LEG-722); absent from an older worker.
  workflows?: WorkerAdvertWorkflow[]
  // The managed hooks its agents get, each with the agent tools it runs
  // in (LEG-727); absent from an older worker.
  managed_hooks?: WorkerAdvertHook[]
}

// WorkerAdvertHook is a worker's managed hook, which a handoff may turn
// off for its agent.
export interface WorkerAdvertHook {
  name: string
  description?: string
  agent_tools: string[]
}

// WorkerAdvertWorkflow is a workflow a worker runs a handed-off task
// through, in place of its built-in process.
export interface WorkerAdvertWorkflow {
  name: string
  title: string
  description?: string
  // The purposes it takes; empty for every handoff.
  purposes: string[]
  inputs: string[]
  default: boolean
}

export interface WorkerAdvertAgent {
  name: string
  installed: boolean
  tiers: string[]
  prompts_off: boolean
  models?: AdapterModelCapabilities
}

// RemovedWorker is what removing a worker did: the tasks recalled with
// their results, those taken back without them, and whether the worker
// was told to unpair this main (else it is told when next reached).
export interface RemovedWorker {
  worker: string
  recalled: { task_id: string }[]
  taken_back: { task_id: string }[]
  left: boolean
}

export interface WorkerList {
  workers: Worker[]
  // This main's instance ID, and the name it offers for itself.
  instance_id: string
  main_name: string
}

export interface PairedMain {
  name: string
  instance_id: string
  paired_at: string
  last_pull_at?: string
  open_handoffs: number
  // Whether its Reeve may message this one's.
  reeve?: boolean
}

async function failure(res: Response): Promise<Error> {
  if (res.status === 404) return new Error("This server's Legato cannot pair with other Legatos. Update it.")
  const body = await res.json().catch(() => ({}))
  return new Error(body.error ?? `The server answered ${res.status}.`)
}

export async function listWorkers(baseUrl: string): Promise<WorkerList> {
  const res = await apiFetch(baseUrl, "/api/settings/workers")
  if (!res.ok) throw await failure(res)
  return res.json()
}

export async function pairWorker(baseUrl: string, request: { address: string; phrase: string; name: string }): Promise<Worker> {
  const res = await apiFetch(baseUrl, "/api/settings/workers", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(request),
  })
  if (!res.ok) throw await failure(res)
  return res.json()
}

// removeWorker recalls what it can of the worker's away tasks, takes back
// the rest, forgets the worker and tells it to unpair this main.
export async function removeWorker(baseUrl: string, instanceId: string): Promise<RemovedWorker> {
  const res = await apiFetch(baseUrl, `/api/settings/workers/${encodeURIComponent(instanceId)}`, { method: "DELETE" })
  if (!res.ok) throw await failure(res)
  return (await res.json()).removed
}

// removedText says what removing a worker did.
export function removedText(removed: RemovedWorker): string {
  const parts = []
  if (removed.recalled.length > 0) parts.push(`${removed.recalled.length} recalled`)
  if (removed.taken_back.length > 0) parts.push(`${removed.taken_back.length} taken back`)
  let text = `Removed ${removed.worker}` + (parts.length > 0 ? `: ${parts.join(", ")}` : "")
  if (!removed.left) text += `. It is told to unpair this main when it can be reached.`
  return text
}

export async function listMains(baseUrl: string): Promise<PairedMain[]> {
  const res = await apiFetch(baseUrl, "/api/settings/mains")
  if (!res.ok) throw await failure(res)
  return (await res.json()).mains ?? []
}

export async function setMainReeve(baseUrl: string, instanceId: string, enabled: boolean): Promise<void> {
  const res = await apiFetch(baseUrl, `/api/settings/mains/${encodeURIComponent(instanceId)}/reeve`, {
    method: "PUT",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ enabled }),
  })
  if (!res.ok) throw await failure(res)
}

export async function unpairMain(baseUrl: string, instanceId: string): Promise<void> {
  const res = await apiFetch(baseUrl, `/api/settings/mains/${encodeURIComponent(instanceId)}`, { method: "DELETE" })
  if (!res.ok) throw await failure(res)
}

// removeWarning says what removing a worker does to the tasks it holds.
export function removeWarning(name: string, held: number): string {
  const after = `${name} is told to unpair this main, now or when it can next be reached.`
  if (held === 0) return `${name} holds no away tasks. Removing it forgets it here. ${after}`
  return `${name} holds ${held} away ${held === 1 ? "task" : "tasks"}. Removing it recalls what it can, with its results, and takes back the rest without them. ${after}`
}

// Add a worker from a server this app already knows: the Legato app's other
// servers (only the app holds their tokens, so it opens the request and
// confirms natively), or in a browser the web UI's own server list. Either
// way the result is the worker's address and a phrase for a main, which
// Add a worker then takes as if they had been typed.

export interface WorkerCandidate {
  // The app's ID for the server, or in a browser its address.
  key: string
  name: string
  url: string
}

export interface WorkerCandidates {
  from: "app" | "browser"
  list: () => Promise<WorkerCandidate[]>
  // null when the person said no.
  open: (candidate: WorkerCandidate, main: string) => Promise<{ address: string; phrase: string } | null>
}

// A question for the page's own confirm dialog (ui/useConfirm), which a
// browser's Add a worker asks before it opens a request on another server.
export interface WorkerQuestion {
  title: string
  message: string
  confirmLabel: string
}

export type AskWorker = (question: WorkerQuestion) => Promise<boolean>

// workerQuestion is that confirm, in the words the Android app's own uses.
export function workerQuestion(server: string, main: string): WorkerQuestion {
  return {
    title: `Make ${server} a worker?`,
    message: `${main} will be able to hand tasks to ${server}, which runs their agents there.`,
    confirmLabel: "Make it a worker",
  }
}

function sameServer(a: string, b: string): boolean {
  return a.replace(/\/+$/, "") === b.replace(/\/+$/, "")
}

function readBrowserServers(): { name: string; url: string }[] {
  try {
    const list = JSON.parse(localStorage.getItem("legato:servers") ?? "[]")
    return Array.isArray(list) ? list.filter((s) => s && typeof s.url === "string" && typeof s.name === "string") : []
  } catch { // codeeval-ignore lost-errors/error-to-success: storage can throw, or hold what is not JSON; the list of other servers is then empty
    return []
  }
}

// openMainRequest opens a main-purpose pairing request on a server with the
// token this browser holds for it. A Legato from before handoff ignores the
// purpose and opens a phone's request, which is withdrawn. The words match
// the desktop and Android apps'.
async function openMainRequest(candidate: WorkerCandidate): Promise<{ address: string; phrase: string }> {
  let res: Response
  try {
    res = await apiFetch(candidate.url, "/api/pairing", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ purpose: "main" }),
    })
  } catch (reason) {
    throw new Error(`Could not reach ${candidate.name}: ${reason instanceof Error ? reason.message : String(reason)}`)
  }
  const body = await jsonOrNull(res)
  if (!res.ok) throw new Error(body?.error ?? `The server answered ${res.status}.`)
  if (body?.purpose !== "main") {
    // codeeval-ignore lost-errors/error-to-success: withdrawing the pairing request is a courtesy to a server too old to pair; the error below says what to do
    await apiFetch(candidate.url, "/api/pairing", { method: "DELETE" }).catch(() => undefined)
    throw new Error("This server is too old to be a worker. Update Legato on it, then try again.")
  }
  const phrase = Array.isArray(body.phrase) ? body.phrase.join(" ") : ""
  if (!phrase) throw new Error("The server opened no pairing request.")
  return { address: candidate.url, phrase }
}

/**
 * Where Add a worker finds servers to offer: the Legato app when it can pair
 * workers, else this browser's server list (entries with a token). Never the
 * server in front, baseUrl ("" is the page's own). In a browser, ask is the
 * page's confirm; the app asks in its own.
 */
export function workerCandidates(baseUrl: string, ask: AskWorker): WorkerCandidates {
  const app = shellWorkers()
  if (app) {
    return {
      from: "app",
      list: () => app.candidates(),
      open: (candidate, main) => app.openPairing(candidate.key, main),
    }
  }
  const front = baseUrl || window.location.origin
  return {
    from: "browser",
    list: async () => readBrowserServers()
      .filter((s) => !sameServer(s.url, front) && getToken(s.url))
      .map((s) => ({ key: s.url, name: s.name, url: s.url })),
    open: async (candidate, main) => {
      if (!await ask(workerQuestion(candidate.name, main))) return null
      return openMainRequest(candidate)
    },
  }
}

// advertCanClone says whether a worker's GitHub credentials list a
// repository (owner/name, or owner/* for every repository of an owner).
// A worker with no advert is not second-guessed: it refuses for itself.
export function advertCanClone(advert: WorkerAdvert | undefined, repo: string): boolean {
  if (!advert || !advert.repositories) return true
  const want = repo.trim().toLowerCase()
  const [owner] = want.split("/")
  return advert.repositories.some((pattern) => {
    const p = pattern.toLowerCase()
    return p === want || p === `${owner}/*`
  })
}

// githubRepo is a GitHub owner/name: what a worker's advert may add to the
// form, never a pattern or anything else it sends.
const githubRepo = /^[A-Za-z0-9-]{1,39}\/[A-Za-z0-9._-]{1,100}$/

// workerOnlyRepositories are the repositories a worker names that this
// Legato does not offer: they can be handed off too.
export function workerOnlyRepositories(advert: WorkerAdvert | undefined, offered: string[]): string[] {
  if (!advert || !advert.repositories) return []
  const here = new Set(offered.map((r) => r.toLowerCase()))
  return advert.repositories.filter((r) => githubRepo.test(r) && !here.has(r.toLowerCase()))
}

// handoffBlock says why a worker can't take handoffs, or null when it can.
export function handoffBlock(w: Worker): string | null {
  if (w.cannot_take_handoffs) return w.cannot_take_handoffs
  if (!(w.advert ? w.advert.sandbox : w.sandbox)) return "sandbox off: it refuses handoffs"
  return null
}

// handoffTools are the agent tools a handoff to a worker can ask for: those
// installed there that run with their prompts off, the worker's default
// first. Without an advert, this Legato's own (theirs is unknown).
export function handoffTools(advert: WorkerAdvert | undefined, local: string[]): string[] {
  if (!advert) return local
  const usable = advert.agents.filter((a) => a.installed && a.prompts_off).map((a) => a.name)
  const first = advert.default_agent && usable.includes(advert.default_agent) ? advert.default_agent : usable[0]
  return first ? [first, ...usable.filter((n) => n !== first)] : usable
}

// missingOnWorker names what this Legato's agents have that a worker's
// would not: skills and MCP connections that are on here. A warning, not a
// refusal: the person decides. A worker without Legato's agent tools is no
// warning: it refuses every handoff (cannot_take_handoffs).
export function missingOnWorker(advert: WorkerAdvert | undefined, here: { skills: string[]; mcpConnections: string[] }): string[] {
  if (!advert) return []
  const out: string[] = []
  for (const s of here.skills) if (!advert.skills.includes(s)) out.push(`skill ${s}`)
  for (const c of here.mcpConnections) if (!advert.mcp_connections.includes(c)) out.push(`MCP connection ${c}`)
  return out
}
