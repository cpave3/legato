import { reeveUnanswered } from "./agentStage"
import { layerStatus } from "./pullStatus"
import type { PullStatus } from "./pullStatus"
import { stateText } from "./mission"
import { isActive, openLayers, outcomeWord, phaseWords, type ShippingLayer, type ShippingLoop, type ShippingPass } from "./shipping"

// What a row of the Shipping page says (LEG-788): which section it is in, a
// look of its own for each state (never hue alone: a glyph and words go with
// it), the one line of why it is not ready, who acts next, the steps left
// before ready, its passes and their history, and a stack's layers. Whether
// a loop needs the operator or is ready is its work item's (LEG-747), as the
// server sent it; the rest is said from the loop's own facts.

// The looks of the states, each from the app's tokens: amber is only for
// the operator, green ready, the accent an agent at work, red a failure,
// neutral a wait on CI, the Reeve or GitHub, blue merged.
export type ShippingTone = "needs" | "ready" | "agent" | "fail" | "wait" | "merged"

export type ShippingSection = "you" | "ready" | "progress" | "ended"

export interface ShippingStatus {
  tone: ShippingTone
  glyph: string
  // The chip's words, and the row's one line of why.
  label: string
  why: string
  // Who acts next, and what they do: "The agent" "pushes, then pass 4 runs."
  who?: string
  next?: string
  // Something is under way that a spinner says better than a glyph.
  busy?: boolean
}

export type StepState = "done" | "now" | "bad" | "you" | ""
export interface ReadyStep { label: string; state: StepState }

export type PassBox = { kind: "ok" | "off" | "unable" } | { kind: "find" | "now"; count: number }

export interface HistoryEntry {
  at?: string
  head?: string
  text: string
  because?: string
  kind: "ok" | "find" | "back" | "now"
}

export interface StackLayer {
  number: number
  url?: string
  title?: string
  tone: ShippingTone
  label: string
  note: string
}

const approvedPhases = new Set(["approved", "watching", "held", "waiting_for_merge"])
const short = (head?: string) => (head ?? "").slice(0, 7)
const sameHead = (a?: string, b?: string) => !!a && !!b && (a.startsWith(b) || b.startsWith(a))
const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? "" : "s"}`

export function shippingSection(loop: ShippingLoop): ShippingSection {
  if (!isActive(loop)) return "ended"
  if (loop.ready) return "ready"
  if (loop.needs_you) return "you"
  return "progress"
}

// briefLeads says the loop's brief is what leads it: the brief card, not
// another decision's row.
export const briefLeads = (loop: ShippingLoop) => !!loop.brief && (!loop.work?.decision || loop.work.decision.kind === "brief")

// shippingSections are the loops by section: in Waiting for you, briefs
// first, then the longest waiting; elsewhere as the server listed them.
export function shippingSections(loops: ShippingLoop[]): Record<ShippingSection, ShippingLoop[]> {
  const out: Record<ShippingSection, ShippingLoop[]> = { you: [], ready: [], progress: [], ended: [] }
  for (const loop of loops) out[shippingSection(loop)].push(loop)
  const since = (loop: ShippingLoop) => loop.work?.decision?.since ?? "~"
  out.you = out.you.map((loop, i) => ({ loop, i })).sort((a, b) =>
    Number(briefLeads(b.loop)) - Number(briefLeads(a.loop)) || (briefLeads(a.loop) ? 0 : since(a.loop).localeCompare(since(b.loop))) || a.i - b.i).map(({ loop }) => loop)
  return out
}

const decisionNouns: Record<string, string> = {
  brief: "brief", gate: "gate", plan: "plan", design: "design", question: "question", agent_asks: "question", approval: "approval",
  stuck_review: "review stopped", manual_step: "step", merge: "merge", review: "review",
}

// layerFailure is what fails a pull request: a failing check or a conflict,
// whether it is the verdict's headline or a reason behind Draft.
function layerFailure(status: PullStatus): { kind: string; text: string } | undefined {
  const failure = (kind: string) => kind === "failing" || kind === "conflicts"
  if (failure(status.state)) return { kind: status.state, text: status.label }
  return status.reasons?.find(reason => failure(reason.kind))
}

// failingLayers are the open layers whose merge a failure holds, each with
// that failure.
function failingLayers(loop: ShippingLoop): { layer: ShippingLayer; failure: { kind: string; text: string } }[] {
  return openLayers(loop).flatMap(layer => {
    const failure = layerFailure(layerStatus(layer))
    return failure ? [{ layer, failure }] : []
  })
}

const hasReason = (loop: ShippingLoop, kind: string) => openLayers(loop).some(layer => (layerStatus(layer).reasons ?? []).some(reason => reason.kind === kind) || layerStatus(layer).state === kind)
const anyDraft = (loop: ShippingLoop) => openLayers(loop).some(layer => layer.draft)

function authorWho(loop: ShippingLoop): { who: string; next: string } {
  if (loop.author?.state === "stopped") return { who: "The steward", next: "wakes the agent to fix it." }
  if (loop.author) return { who: "The agent", next: "is fixing it." }
  return { who: "The author", next: "fixes it." }
}

function passesLeft(loop: ShippingLoop): string {
  if (!loop.max_passes) return ""
  const left = loop.max_passes - loop.pass
  return left > 0 ? ` ${left === 1 ? "1 pass is" : `${left} passes are`} left.` : " It is the last pass."
}

// A rule says a loop's status when it applies, else null; the first that
// applies is the row's.
type Rule = (loop: ShippingLoop) => ShippingStatus | null

// An ended loop says how it ended as the server sums it up (what became of
// each pull request: merged, closed, or each of a mix; LEG-787), else its
// outcome's word.
const ended: Rule = loop => {
  if (isActive(loop)) return null
  const label = loop.summary || outcomeWord(loop.outcome)
  return { tone: loop.outcome === "merged" || label === "Merged" ? "merged" : "wait", glyph: "■", label, why: label }
}

const ready: Rule = loop => {
  if (!loop.ready) return null
  const clean = [...(loop.passes ?? [])].reverse().find(pass => pass.verdict === "clean")
  const why = [clean ? `Approved on pass ${clean.pass}` : "Approved", loop.checks === "passing" ? "CI passed" : "", "merges cleanly"].filter(Boolean).join(" · ")
  return { tone: "ready", glyph: "✓", label: "Ready to merge", why, next: "Nothing is left but the merge." }
}

const needsYou: Rule = loop => {
  if (!loop.needs_you) return null
  const decision = loop.work?.decision
  if (loop.brief && briefLeads(loop)) {
    const label = `Waiting for you: brief, ${plural(loop.brief.pending, "thing")}`
    return { tone: "needs", glyph: "◆", label, why: decision?.reason || label }
  }
  const noun = decision ? decisionNouns[decision.kind] : ""
  return { tone: "needs", glyph: "◆", label: noun ? `Waiting for you: ${noun}` : "Waiting for you", why: decision?.reason || loop.work?.reason || phaseWords(loop) }
}

const untied: Rule = loop => loop.untied ? { tone: "wait", glyph: "○", label: "Not tied to any work", why: phaseWords(loop) } : null

// An author's question the Reeve has not answered in time is the
// operator's (LEG-1026): it says how long it has waited, ahead of the
// decision's own words.
const reeveQuestion: Rule = loop => loop.author?.state !== "reeve" || loop.author.reeve_wait !== "unanswered" ? null : {
  tone: "needs", glyph: "◆", label: `${reeveUnanswered(loop.author.reeve_since)}: a question`,
  why: "The agent asked the Reeve a question, and it has not answered", who: "You", next: "answer the agent, or tell the Reeve to.",
}

const onReeve: Rule = loop => loop.author?.state !== "reeve" ? null
  : { tone: "wait", glyph: "◇", label: "Waiting on the Reeve", why: "Waiting on the Reeve: the agent asked it and has no answer yet", who: "The Reeve", next: "answers, then the agent goes on." }

const stalled: Rule = loop => loop.work?.lane === "stalled" ? { tone: "fail", glyph: "⚠", label: stateText(loop.work), why: loop.work.reason || phaseWords(loop) } : null

const failing: Rule = loop => {
  const held = failingLayers(loop)
  if (held.length === 0) return null
  const label = held[0].failure.kind === "conflicts" ? "Conflicts" : "CI failing"
  const why = loop.layers.length > 1 ? `The stack can't merge: ${held.map(({ layer, failure }) => `#${layer.number} ${failure.text}`).join(" · ")}` : held[0].failure.text
  return { tone: "fail", glyph: "✕", label, why, ...authorWho(loop) }
}

// What each phase of a loop in progress says.
const phases: Partial<Record<ShippingLoop["phase"], (loop: ShippingLoop) => ShippingStatus>> = {
  changes_requested: loop => {
    const open = loop.findings?.open ?? 0
    return { tone: "agent", glyph: "▸", label: "Agent fixing", why: open ? `Agent fixing ${plural(open, "review finding")}` : "Agent fixing the review's findings",
      who: loop.author ? "The agent" : "The author", next: `pushes, then pass ${loop.pass + 1} runs.${passesLeft(loop)}` }
  },
  reviewing: loop => ({ tone: "agent", glyph: "▸", label: "Reviewing", why: phaseWords(loop), who: "The reviewer", next: "posts what it finds." }),
  authoring: () => ({ tone: "agent", glyph: "▸", label: "Agent writing", why: "The agent is writing the change", who: "The agent", next: "opens it for review." }),
  author_away: () => ({ tone: "wait", glyph: "◇", label: "Author away", why: "Waiting for the author to come back", who: "Legato", next: "resumes the author when it can." }),
  stuck: loop => ({ tone: "wait", glyph: "◇", label: "Stuck", why: loop.reason || phaseWords(loop) }),
  held: () => ({ tone: "wait", glyph: "◇", label: "Steward held", why: "Approved; the steward no longer watches it" }),
}

const phase: Rule = loop => phases[loop.phase]?.(loop) ?? null

const blocked: Rule = loop => loop.work?.lane === "blocked" ? { tone: "wait", glyph: "⊘", label: "Blocked", why: loop.work.reason || phaseWords(loop) } : null

// What an approved loop waits for: new commits, CI, GitHub's merge state,
// the draft, or what else GitHub holds it on.
const approvedRules: Rule[] = [
  loop => loop.head_moved ? { tone: "agent", glyph: "▸", label: "New commits", why: "New commits since the approval", who: "The reviewer", next: `reviews them in pass ${loop.pass + 1}.` } : null,
  loop => {
    if (!hasReason(loop, "running")) return null
    const names = [...new Set(openLayers(loop).flatMap(layer => layerStatus(layer).pending ?? []))]
    return { tone: "wait", glyph: "◌", busy: true, label: "CI running", why: names.length ? `CI running (${names.join(", ")})` : "CI running",
      who: "CI", next: anyDraft(loop) ? "passes, then Legato takes it out of draft." : "passes, then it is ready to merge." }
  },
  loop => hasReason(loop, "unknown") ? { tone: "wait", glyph: "↻", busy: true, label: "Rechecking merge state", why: "Rechecking merge state", who: "GitHub", next: "is working out whether it merges cleanly." } : null,
  loop => anyDraft(loop) && openLayers(loop).every(layer => (layerStatus(layer).reasons ?? []).every(reason => reason.kind === "draft"))
    ? { tone: "wait", glyph: "◇", label: "Draft", why: "Approved, still a draft", who: "Legato", next: "takes it out of draft." } : null,
  loop => {
    const held = openLayers(loop).map(layer => layerStatus(layer)).find(status => status.state !== "ready")
    return held ? { tone: "wait", glyph: "◇", label: held.label, why: held.label } : null
  },
]

const approved: Rule = loop => approvedPhases.has(loop.phase) ? first(approvedRules, loop) : null

const first = (rules: Rule[], loop: ShippingLoop) => rules.reduce<ShippingStatus | null>((found, rule) => found ?? rule(loop), null)

const rules: Rule[] = [ended, ready, reeveQuestion, needsYou, untied, onReeve, stalled, failing, phase, blocked, approved]

// shippingStatus is what a row says of its loop: the first rule that
// applies, else its phase.
export function shippingStatus(loop: ShippingLoop): ShippingStatus {
  return first(rules, loop) ?? { tone: "wait", glyph: "◇", label: phaseWords(loop), why: loop.work?.reason || phaseWords(loop) }
}

// reviewSteps are the review's part of the steps.
function reviewSteps(loop: ShippingLoop, reviewed: boolean): ReadyStep[] {
  switch (loop.phase) {
    case "changes_requested": return [{ label: `Pass ${loop.pass}`, state: "done" }, { label: "Fixes", state: "now" }, { label: `Pass ${loop.pass + 1}`, state: "" }]
    case "reviewing": return [{ label: "Review", state: "now" }]
    case "authoring": return [{ label: "Writing", state: "now" }, { label: "Review", state: "" }]
    case "stuck": return [{ label: "Review", state: "bad" }]
  }
  return [{ label: "Review", state: reviewed ? "done" : "" }]
}

// ciStep is where CI stands: failing (which layers, of a stack), running,
// passed, or not read.
function ciStep(loop: ShippingLoop): ReadyStep {
  const held = failingLayers(loop).filter(({ failure }) => failure.kind === "failing")
  if (held.length > 0) return { label: loop.layers.length > 1 ? `CI: ${held.map(({ layer }) => `#${layer.number}`).join(", ")} failing` : "CI: failing", state: "bad" }
  if (hasReason(loop, "running")) return { label: "CI", state: "now" }
  return { label: "CI", state: loop.checks === "passing" ? "done" : "" }
}

// mergeStateStep is whether GitHub says it merges, once it is reviewed.
function mergeStateStep(loop: ShippingLoop, ciDone: boolean): ReadyStep {
  if (hasReason(loop, "conflicts")) return { label: "Merge state", state: "bad" }
  if (hasReason(loop, "unknown")) return { label: "Merge state", state: "now" }
  return { label: "Merge state", state: !anyDraft(loop) && ciDone ? "done" : "" }
}

// draftState is the Out of draft step's: done when no layer is a draft,
// else now once checks pass and review is done.
function draftState(loop: ShippingLoop, due: boolean): StepState {
  if (!anyDraft(loop)) return "done"
  return due ? "now" : ""
}

// readySteps are what is left between now and ready, each done, under way,
// failing, the operator's, or still to come.
export function readySteps(loop: ShippingLoop): ReadyStep[] {
  const reviewed = loop.ready || approvedPhases.has(loop.phase)
  const ci = ciStep(loop)
  const ciDone = ci.state === "done"
  return [
    ...reviewSteps(loop, reviewed),
    ci,
    { label: "Out of draft", state: draftState(loop, ciDone && reviewed) },
    ...(reviewed ? [mergeStateStep(loop, ciDone)] : []),
    ...(loop.author?.state === "reeve" ? [{ label: "Reeve", state: "now" as const }] : []),
    ...(loop.needs_you ? [{ label: "You", state: "you" as const }] : []),
    { label: "Ready", state: loop.ready ? "done" : "" },
  ]
}

const inFlight = new Set(["reviewing", "submitted", "posting"])

// passBoxes are a box per pass, the one under way marked, then one for each
// pass the loop may still run.
export function passBoxes(loop: ShippingLoop): PassBox[] {
  const boxes: PassBox[] = (loop.passes ?? []).map(pass => {
    if (inFlight.has(pass.state)) return { kind: "now", count: pass.findings ?? 0 }
    if (pass.state === "unable") return { kind: "unable" }
    return pass.verdict === "clean" ? { kind: "ok" } : { kind: "find", count: pass.findings ?? 0 }
  })
  const last = boxes[boxes.length - 1]
  if (isActive(loop) && loop.phase === "changes_requested" && last?.kind === "find") boxes[boxes.length - 1] = { kind: "now", count: last.count }
  if (isActive(loop) && loop.phase === "reviewing" && last?.kind !== "now") boxes.push({ kind: "now", count: 0 })
  while (boxes.length < loop.max_passes) boxes.push({ kind: "off" })
  return boxes
}

// passLabel heads the boxes: the pass, the head it is on, and draft.
export function passLabel(loop: ShippingLoop): string {
  const head = openLayers(loop).map(layer => layerStatus(layer).head).find(Boolean) ?? loop.passes?.[loop.passes.length - 1]?.head
  return [loop.max_passes ? `Pass ${Math.max(loop.pass, 1)} of ${loop.max_passes}` : `Pass ${Math.max(loop.pass, 1)}`, head ? `head ${short(head)}` : "", anyDraft(loop) ? "draft" : ""].filter(Boolean).join(" · ")
}

// passEntry is what a pass did; approvedBefore says an earlier pass
// approved, moved that the head moved since the pass before.
function passEntry(pass: ShippingPass, approvedBefore: boolean, moved: boolean): HistoryEntry {
  const at = pass.started_at, head = short(pass.head)
  if (inFlight.has(pass.state)) return { at, head, kind: "now", text: `Pass ${pass.pass} under way` }
  if (pass.state === "unable") return { at, head, kind: "back", text: `Pass ${pass.pass} could not finish` }
  if (pass.verdict !== "clean") return { at, head, kind: "find", text: `Pass ${pass.pass}: ${plural(pass.findings ?? 0, "finding")}, ${pass.blocking ?? 0} blocking` }
  return { at, head, kind: "ok", text: `Pass ${pass.pass}: approved${approvedBefore ? " again" : ""}`,
    because: approvedBefore && moved ? "Same review, new head: GitHub shows an approval for each." : undefined }
}

// headsMoved says a pull request's head differs between two passes: each
// compared with its own pin, else (a server that pinned none) the
// checkouts' heads.
function headsMoved(prev: ShippingPass, pass: ShippingPass): boolean {
  if (prev.heads && pass.heads) return Object.entries(pass.heads).some(([number, head]) => prev.heads![number] !== undefined && !sameHead(head, prev.heads![number]))
  return !!pass.head && !!prev.head && !sameHead(pass.head, prev.head)
}

// passEntries are the passes, with the new commits between two of them.
function passEntries(passes: ShippingPass[]): HistoryEntry[] {
  return passes.flatMap((pass, i) => {
    const prev = passes[i - 1]
    const moved = !!prev && headsMoved(prev, pass)
    const approvedBefore = passes.slice(0, i).some(each => each.verdict === "clean")
    const commits: HistoryEntry[] = moved ? [{ at: pass.started_at, head: short(pass.head), kind: "back", text: "New commits",
      because: prev.verdict === "clean" ? `The approval was for ${short(prev.head)}, so the change is reviewed again.` : undefined }] : []
    return [...commits, passEntry(pass, approvedBefore, moved)]
  })
}

// movedSince is the first open pull request whose head is not the one the
// pass pinned for it; of a pass with no pins, a lone pull request's head
// against the checkout's.
function movedSince(loop: ShippingLoop, pass: ShippingPass): PullStatus | undefined {
  const open = openLayers(loop).map(layer => ({ number: layer.number, status: layerStatus(layer) }))
  if (pass.heads) return open.find(({ number, status }) => status.head && pass.heads![number] && !sameHead(status.head, pass.heads![number]))?.status
  return open.length === 1 && open[0].status.head && pass.head && !sameHead(open[0].status.head, pass.head) ? open[0].status : undefined
}

// sinceLastPass is the new commits since the last pass, while the loop is open.
function sinceLastPass(loop: ShippingLoop): HistoryEntry[] {
  const last = loop.passes?.[loop.passes.length - 1]
  const moved = isActive(loop) && last ? movedSince(loop, last) : undefined
  if (!last || !moved) return []
  return [{ at: moved.read_at, head: short(moved.head), kind: "back", text: `New commits since pass ${last.pass}`,
    because: last.verdict === "clean" ? "The approval does not cover them; the next pass reviews them." : undefined }]
}

// loopHistory is the loop's passes and what moved between them, oldest
// first, each a new approval or a step back to draft explained.
export function loopHistory(loop: ShippingLoop): HistoryEntry[] {
  const drafts: HistoryEntry[] = loop.layers.filter(layer => layer.drafted_by_legato).map(layer =>
    ({ at: layer.drafted_by_legato, kind: "back", text: loop.layers.length > 1 ? `Legato made #${layer.number} a draft for review` : "Legato made it a draft for review" }))
  const out = [...passEntries(loop.passes ?? []), ...drafts, ...sinceLastPass(loop)]
  return out.map((entry, i) => ({ entry, i })).sort((a, b) => (a.entry.at ?? "~").localeCompare(b.entry.at ?? "~") || a.i - b.i).map(({ entry }) => entry)
}

function layerTone(status: PullStatus): ShippingTone {
  if (layerFailure(status)) return "fail"
  switch (status.state) {
    case "merged": return "merged"
    case "ready": return "ready"
    case "failing": case "conflicts": case "changes": return "fail"
  }
  return "wait"
}

// stackLayers are a stack's pull requests in merge order, with what each
// waits on, and whether the stack can merge; null for one pull request.
export function stackLayers(loop: ShippingLoop): { layers: StackLayer[]; verdict: string } | null {
  if (loop.layers.length < 2) return null
  const last = loop.layers.length - 1
  const layers = loop.layers.map((layer, i) => {
    const status = layerStatus(layer)
    return { number: layer.number, url: layer.url, title: layer.title, tone: layerTone(status), label: layerFailure(status)?.text ?? status.label, note: i === 0 ? "Merges first" : i === last ? "Top of the stack" : "" }
  })
  const held = layers.filter(layer => layer.tone !== "ready" && layer.tone !== "merged")
  const verdict = layers.every(layer => layer.tone === "merged") ? "Every layer merged."
    : held.length === 0 ? "The stack can merge, bottom first."
    : `The stack can't merge yet: ${held.map(layer => `#${layer.number} ${layer.label}`).join(" · ")}`
  return { layers, verdict }
}

// afterBrief is what is left once the brief is worked through.
export function afterBrief(loop: ShippingLoop): string {
  const left = readySteps(loop).filter(step => step.state !== "done" && step.state !== "you").map(step => step.label === "Ready" ? "Ready to merge" : step.label)
  return left.join(" → ")
}
