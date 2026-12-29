import { withShell, withShellOutput, type NativeBackgroundShell } from "./backgroundShells"
import type { ModelSettings, ModelCapabilities, ModelSettingsState } from "./modelSettings"

// reasoning: what the agent thought on its way to a reply or a tool call, as
// far as its model lets that be seen.
export type NativeItemRole = "user" | "assistant" | "tool" | "system" | "bang" | "reasoning"

export interface NativeBangItem {
  key: string
  command: string
  stdout: string
  stderr: string
  exitCode: number
  timedOut: boolean
}

export interface NativeSubagentActivity {
  key: string
  text: string
  callId?: string
  toolName?: string
}

export interface NativeSubagentState {
  subagentId: string
  childSessionId?: string
  purpose: string
  status: "running" | "finished" | "error" | "interrupted"
  reason?: string
  // When it started and ended, in milliseconds since the epoch.
  startedAt?: number
  endedAt?: number
  activities: NativeSubagentActivity[]
}

export interface NativeToolItem {
  key: string
  toolName: string
  args: Record<string, unknown>
  result?: Record<string, unknown>
  error?: string
  summary?: string
  startedAt?: number
  durationMs?: number
  skillName?: string
  skillSource?: "project" | "user" | "claude-compat"
  subagent?: NativeSubagentState
  // Its arguments or result hold only the beginning of something long; the
  // server has the rest (fetchToolCall).
  trimmed?: boolean
}

export type NativePermissionFinding =
  | { kind: "risk"; stageId: string; level: "safe" | "caution" | "danger" | "critical"; score?: number; message: string; factors?: string[] }
  | { kind: "path"; stageId: string; operation: "read" | "write" | "delete"; path: string; resolvedPath?: string; requiredGrant: "read" | "write"; message: string }
  | { kind: "unresolved"; stageId: string; message: string }
  | { kind: "analyzer_error"; stageId: string; message: string }
  | { kind: "blocked"; stageId: string; ruleId: string; message: string }

export interface NativePermissionItem {
  requestId: string
  tool: string
  target: "host"
  command: string
  reason?: string
  policyAnalysis?: {
    version: 1
    outcome: "pass" | "approval_required"
    findings: NativePermissionFinding[]
    stages: Array<{ id: string; status: "pass" | "findings" | "error"; findings: NativePermissionFinding[] }>
  }
  status: "pending" | "submitting" | "allowed" | "denied" | "expired"
  remembered?: boolean
  // A Markdown plan the request asks the person to approve.
  plan?: string
  // The ways the request can be allowed, when the agent offers several. A
  // request that lists none takes a plain allow.
  options?: NativePermissionOption[]
  // Which of them the allow took.
  option?: string
  error?: string
}

export interface NativePermissionOption {
  id: string
  label: string
}

export interface NativeQuestionOption {
  label: string
  description?: string
  // Shown beside the option while it is the one chosen: a mockup, a snippet.
  preview?: string
}

// One thing an agent asks the person. Any agent can ask: nothing here names
// the tool the question came from.
export interface NativeQuestion {
  // Names the question in the answers sent back.
  id: string
  header?: string
  question: string
  options: NativeQuestionOption[]
  multiSelect?: boolean
  // The person may type an answer of their own. Absent means they may.
  allowOther?: boolean
}

export interface NativeQuestionItem {
  requestId: string
  questions: NativeQuestion[]
  // expired: no longer answerable here (answered elsewhere, or its turn ended).
  status: "pending" | "submitting" | "answered" | "dismissed" | "expired"
  // What was answered, per question ID.
  answers?: Record<string, string[]>
  error?: string
}

export interface NativeConversationItem {
  key: string
  role: NativeItemRole
  text: string
  isStreaming?: boolean
  tool?: NativeToolItem
  permission?: NativePermissionItem
  question?: NativeQuestionItem
  bang?: NativeBangItem
  // Its message's place in the whole conversation, from a snapshot that is a
  // window of one. An item without it arrived live, or stands for an earlier
  // call.
  messageIndex?: number
  // The first item of a window that older ones may be put before. A run of
  // steps does not join across it, so loading them leaves the rows below as
  // they were.
  startsWindow?: boolean
}

export interface NativeSnapshotMessage {
  role: string
  content: string | Array<{ type: string; text?: string; toolCallId?: string }>
}

export interface NativeSnapshotToolCall {
  callId: string
  toolCallId?: string
  messageCommitted?: boolean
  pendingMessage?: boolean
  name: string
  args: Record<string, unknown>
  result?: Record<string, unknown>
  error?: string
  startedAt?: number
  endedAt?: number
  display?: { summary?: string }
  subagent?: NativeSnapshotSubagent
  trimmed?: boolean
}

// Which part of the conversation a snapshot holds (chimera.SnapshotWindow).
export interface NativeSnapshotWindow {
  start: number
  total: number
  // The messages follow on from the cursor asked for; otherwise they replace
  // what the panel held.
  continues?: boolean
  before?: string
  after?: string
  earlierCalls?: NativeSnapshotToolCall[]
}

// A subagent as a snapshot carries it: events are the ones subagent_event
// carried live, replayed to rebuild its activity.
export interface NativeSnapshotSubagent {
  subagentId: string
  parentCallId?: string
  childSessionId?: string
  purpose?: string
  status?: NativeSubagentState["status"]
  reason?: string
  startedAt?: number
  endedAt?: number
  events?: Omit<NativeEvent, "eventId">[]
}

export interface NativeSnapshotPermission {
  requestId: string
  tool: string
  target: "host"
  command: string
  reason?: string
  cwd: string
  policyAnalysis?: NativePermissionItem["policyAnalysis"]
  plan?: string
  options?: NativePermissionOption[]
}

export interface NativeSnapshotQuestion {
  requestId: string
  questions: NativeQuestion[]
}

export interface NativeSnapshot {
  id?: string
  // The shells the agent runs in the background, with their newest output;
  // absent from an endpoint that does not report them.
  backgroundShells?: NativeBackgroundShell[]
  // What waits for a stopped session to be started again, in order.
  heldMessages?: string[]
  subagentStates?: Array<NativeSnapshotSubagent & { sessionId: string }>
  mode?: string
  model?: { providerId?: string; modelId?: string; settings?: ModelSettings; settingsDefaults?: ModelSettings; capabilities?: ModelCapabilities }
  modelSettingsOverrides?: Record<string, ModelSettings>
  status?: string
  messages?: NativeSnapshotMessage[]
  toolCalls?: NativeSnapshotToolCall[]
  pendingPermissions?: NativeSnapshotPermission[]
  pendingQuestions?: NativeSnapshotQuestion[]
  contextWindow?: number
  usedContextTokens?: number
  window?: NativeSnapshotWindow
}

export interface NativeEvent {
  // messages_held: every message that waits now.
  messages?: string[]
  append?: boolean
  settingsState?: ModelSettingsState
  eventId: string
  type: string
  id?: string
  content?: string
  text?: string
  delta?: string
  callId?: string
  name?: string
  args?: Record<string, unknown>
  result?: Record<string, unknown>
  display?: { summary?: string }
  requestId?: string
  tool?: string
  target?: "host"
  command?: string
  decision?: "allow" | "deny"
  remembered?: boolean
  plan?: string
  options?: NativePermissionOption[]
  option?: string
  questions?: NativeQuestion[]
  answers?: Record<string, string[]>
  dismissed?: boolean
  policyAnalysis?: NativePermissionItem["policyAnalysis"]
  error?: string
  contextWindow?: number
  usedContextTokens?: number
  skillName?: string
  source?: "project" | "user" | "claude-compat"
  subagentId?: string
  parentCallId?: string
  childSessionId?: string
  purpose?: string
  reason?: string
  startedAt?: number
  endedAt?: number
  from?: string
  to?: string
  mode?: string
  effectiveModel?: string
  event?: Omit<NativeEvent, "eventId">
  // background_shell and background_shell_output
  shell?: NativeBackgroundShell
  shellId?: string
  chunk?: string
  gap?: boolean
  reset?: boolean
  seq?: number
}

const nativeEventHistoryLimit = 1000

export interface NativeSyncState {
  settingsState?: ModelSettingsState
  items: NativeConversationItem[]
  cursor: string
  eventIds: Set<string>
  eventOrder: string[]
  callIds: Set<string>
  streamText: Map<string, string>
  busy: boolean
  error: string | null
  contextUsage: { used: number; window: number } | null
  model: string
  // The shells the agent runs in the background, as its endpoint reports them.
  backgroundShells: NativeBackgroundShell[]
  // Messages a session stopped from its terminal holds until the operator
  // writes to it.
  heldMessages: string[]
  // How far the items reach, once a windowed snapshot was read: the cursor
  // of the messages before them (absent at the conversation's beginning),
  // and the one to go on from.
  history?: { before?: string; after: string }
}

export function createNativeSyncState(items: NativeConversationItem[] = [], callIds: Iterable<string> = []): NativeSyncState {
  return {
    items,
    cursor: "",
    eventIds: new Set(),
    eventOrder: [],
    callIds: new Set(callIds),
    streamText: new Map(),
    busy: false,
    error: null,
    contextUsage: null,
    model: "",
    backgroundShells: [],
    heldMessages: [],
  }
}

const bangResultPattern = /^!(.+) \(exit (-?\d+)(?:, timed out)?\)\n([\s\S]*)$/

function parseBangResult(text: string): { command: string; exitCode: number; timedOut: boolean; stdout: string; stderr: string } | null {
  const m = text.match(bangResultPattern)
  if (!m) return null
  const [, command, exitStr, rest] = m
  // Split rest into stdout/stderr — stderr lines typically go to stderr,
  // but since the server concatenates them, we treat all remaining output as stdout.
  return {
    command,
    exitCode: parseInt(exitStr, 10),
    timedOut: text.includes(", timed out"),
    stdout: rest || "",
    stderr: "",
  }
}

function permissionConversationItem(permission: NativeSnapshotPermission): NativeConversationItem {
  return {
    key: permission.requestId,
    role: "system",
    text: "",
    permission: {
      requestId: permission.requestId,
      tool: permission.tool,
      target: permission.target,
      command: permission.command,
      reason: permission.reason,
      policyAnalysis: permission.policyAnalysis,
      plan: permission.plan,
      options: permission.options,
      status: "pending",
    },
  }
}

function questionConversationItem(question: NativeSnapshotQuestion): NativeConversationItem {
  return {
    key: question.requestId,
    role: "system",
    text: "",
    question: { requestId: question.requestId, questions: question.questions, status: "pending" },
  }
}

function toolConversationItem(call: NativeSnapshotToolCall, key: string): NativeConversationItem {
  return {
    key,
    role: "tool",
    text: "",
    tool: {
      key,
      toolName: call.name,
      args: call.args,
      result: call.result,
      error: call.error,
      summary: call.display?.summary,
      startedAt: call.startedAt,
      durationMs: call.startedAt && call.endedAt ? call.endedAt - call.startedAt : undefined,
      subagent: call.subagent ? subagentFromSnapshot(call.subagent, call.args) : subagentFromResult(call.name, call.args, call.result),
      ...(call.trimmed ? { trimmed: true } : {}),
    },
  }
}

// placeInWindow marks the items that a window's messages made with the place
// of each message, and the first of them when older messages exist.
function placeInWindow(items: NativeConversationItem[], from: number, ends: number[], firstMessage: number) {
  if (firstMessage > 0 && items.length > from) items[from].startsWindow = true
  for (const [offset, end] of ends.entries()) {
    for (const item of items.slice(from, end)) item.messageIndex = firstMessage + offset
    from = end
  }
}

export function stateFromNativeSnapshot(snapshot: NativeSnapshot): NativeSyncState {
  const items: NativeConversationItem[] = []
  const firstMessage = snapshot.window?.start ?? 0
  const calls = snapshot.toolCalls ?? []
  const slots = (snapshot.messages ?? []).flatMap(message => typeof message.content === "string"
    ? [] : message.content.filter(part => part.type === "tool-call"))
  const identifiedCalls = new Map<string, NativeSnapshotToolCall[]>()
  for (const call of calls) {
    if (call.toolCallId && call.messageCommitted === true && !call.pendingMessage) {
      const matches = identifiedCalls.get(call.toolCallId) ?? []
      matches.push(call)
      identifiedCalls.set(call.toolCallId, matches)
    }
  }
  // A provider may reuse its ID. Compaction removes a prefix of occurrences,
  // so join the surviving occurrences, not the last record for each ID.
  const occurrences = new Map<string, number>()
  for (const part of slots) if (part.toolCallId) occurrences.set(part.toolCallId, (occurrences.get(part.toolCallId) ?? 0) + 1)
  const legacyOccurrences = new Map<string, number>()
  let identifiedSlots = 0
  for (const [id, matches] of identifiedCalls) {
    const count = occurrences.get(id) ?? 0
    identifiedCalls.set(id, count ? matches.slice(-count) : [])
    identifiedSlots += Math.min(count, matches.length)
    // After an upgrade, earlier occurrences can still have legacy records.
    if (count > matches.length) legacyOccurrences.set(id, count - matches.length)
  }
  const legacyCalls = calls.filter(call => call.messageCommitted === undefined && call.pendingMessage !== true)
  const legacySlots = slots.length - identifiedSlots
  const canonical = calls.some(call => call.messageCommitted !== undefined || call.pendingMessage !== undefined)
  // Idle history has committed every step. Compaction removes a message prefix,
  // but retains its records. Upgraded hosts also identify their active calls,
  // so the remaining legacy records are committed history, even during a run.
  let legacyIndex = snapshot.status === "idle" || canonical ? Math.max(0, legacyCalls.length - legacySlots) : 0
  const renderedCalls = new Set<string>()
  const callIndices = new Map(calls.map((call, index) => [call, index]))
  function appendCall(call: NativeSnapshotToolCall, index: number) {
    renderedCalls.add(call.callId)
    items.push(toolConversationItem(call, call.callId || `snap-call-${index}`))
  }
  const retainedCalls = new Set([
    ...[...identifiedCalls.values()].flat().map(call => call.callId),
    ...legacyCalls.slice(legacyIndex, legacyIndex + legacySlots).map(call => call.callId),
  ])
  const historicalCalls = new Set(legacyCalls.slice(0, legacyIndex).map(call => call.callId))
  const activeParents = new Set(snapshot.subagentStates?.filter(child => child.sessionId === snapshot.id && child.status === "running").map(child => child.parentCallId))
  // A child can outlive its compacted parent message. Its launch is historical,
  // not a new step after the latest reply, but its exact live identity remains.
  for (const call of calls) {
    if (!retainedCalls.has(call.callId) && activeParents.has(call.callId) && (call.messageCommitted || historicalCalls.has(call.callId))) {
      appendCall(call, callIndices.get(call)!)
    }
  }
  // What the messages added to items, by the place of each.
  const messageEnds: number[] = []
  const messagesFrom = items.length
  for (const [offset, message] of (snapshot.messages ?? []).entries()) {
    if (offset > 0) messageEnds.push(items.length)
    const index = firstMessage + offset
    if (index === 0 && message.role === "user") continue
    if (typeof message.content === "string") {
      // Render user messages that are bang command results as bang items
      if (message.role === "user") {
        const bang = parseBangResult(message.content)
        if (bang) {
          items.push({ key: `snap-msg-${index}`, role: "bang", text: "", bang: { key: `snap-msg-${index}`, ...bang } })
          continue
        }
      }
      if (message.content) items.push({ key: `snap-msg-${index}`, role: message.role as NativeItemRole, text: message.content })
      continue
    }
    const text = message.content.filter((part) => part.type === "text" && part.text).map((part) => part.text).join("")
    // What the agent thought comes before what the same message said and did.
    const reasoning = message.content.filter((part) => part.type === "reasoning" && part.text).map((part) => part.text).join("\n\n")
    if (reasoning) items.push({ key: `snap-reasoning-${index}`, role: "reasoning", text: reasoning })
    // Render assistant messages that are bang command results as bang items
    if (message.role === "assistant") {
      const bang = parseBangResult(text)
      if (bang) {
        items.push({ key: `snap-msg-${index}`, role: "bang", text: "", bang: { key: `snap-msg-${index}`, ...bang } })
        continue
      }
    }
    if (text) items.push({ key: `snap-msg-${index}`, role: message.role as NativeItemRole, text })
    for (const part of message.content.filter(part => part.type === "tool-call")) {
      const legacyRemaining = part.toolCallId ? legacyOccurrences.get(part.toolCallId) ?? 0 : 0
      const call = part.toolCallId && identifiedCalls.has(part.toolCallId) && !legacyRemaining
        ? identifiedCalls.get(part.toolCallId)!.shift()
        : legacyCalls[legacyIndex++]
      if (part.toolCallId && legacyRemaining) legacyOccurrences.set(part.toolCallId, legacyRemaining - 1)
      if (call && !renderedCalls.has(call.callId)) appendCall(call, callIndices.get(call)!)
    }
  }
  messageEnds.push(items.length)
  if (snapshot.window) placeInWindow(items, messagesFrom, messageEnds, firstMessage)
  // Only the active SDK step may legitimately lead committed history. Older
  // busy hosts lack that marker; preserve their existing uncommitted-tool repair.
  const unmatched = canonical ? calls.filter(call => call.pendingMessage) : legacyCalls.slice(legacyIndex)
  for (const call of unmatched) if (!renderedCalls.has(call.callId)) appendCall(call, callIndices.get(call)!)
  applySnapshotSubagents(items, snapshot)
  for (const permission of snapshot.pendingPermissions ?? []) {
    items.push(permissionConversationItem(permission))
  }
  for (const question of snapshot.pendingQuestions ?? []) {
    items.push(questionConversationItem(question))
  }
  const state = createNativeSyncState(items, calls.map((call) => call.callId).filter(Boolean))
  state.busy = snapshot.status === "running" || snapshot.status === "waiting_for_permission" || snapshot.status === "waiting_for_input"
  state.backgroundShells = (snapshot.backgroundShells ?? []).map((shell) => ({ ...shell, output: shell.output ?? { available: true, text: "" } }))
  state.heldMessages = snapshot.heldMessages ?? []
  if (snapshot.contextWindow && snapshot.usedContextTokens != null) {
    state.contextUsage = { used: snapshot.usedContextTokens, window: snapshot.contextWindow }
  }
  if (snapshot.model) {
    state.model = `${snapshot.model.providerId ?? ""}/${snapshot.model.modelId ?? ""}`
    if (snapshot.model.capabilities) state.settingsState = {
      model: state.model, effective: snapshot.model.settings ?? {}, defaults: snapshot.model.settingsDefaults ?? {},
      capabilities: snapshot.model.capabilities, overrides: snapshot.modelSettingsOverrides?.[state.model] ?? {},
    }
  }
  return state
}

export function reconcileNativeSnapshot(
  snapshot: NativeSnapshot,
  previous: NativeSyncState,
  queuedEvents: NativeEvent[],
): NativeSyncState {
  let next = stateFromNativeSnapshot(snapshot)
  const held = new Map(previous.items.flatMap((item) => item.tool ? [[item.tool.key, item.tool] as const] : []))
  next.items = next.items.map((item) => withHeldTool(item, held))
  const freshItems = next.items.length
  if (snapshot.window) next = joinWindow(next, snapshot.window, previous, held)
  applySnapshotSubagents(next.items, snapshot)
  // A snapshot lists only open approvals, so the panel keeps the ones it saw
  // settled, each in its place among the calls and messages around it.
  const settled = (permission: NativePermissionItem) =>
    snapshot.pendingPermissions === undefined || (permission.status !== "pending" && permission.status !== "submitting")
  const open = new Set(snapshot.pendingPermissions?.map((permission) => permission.requestId))
  next.items = withRetainedPermissions(
    next.items.filter((item) => !item.permission || open.has(item.permission.requestId) || settled(item.permission)),
    previous.items, settled)
  // A settled question is on record as the transcript's own tool call, so
  // only open ones are kept, and only when the snapshot cannot say which are.
  if (snapshot.pendingQuestions === undefined) {
    next.items.push(...previous.items.filter((item) =>
      item.question && (item.question.status === "pending" || item.question.status === "submitting")))
  }
  next.cursor = previous.cursor
  next.eventIds = new Set(previous.eventIds)
  next.eventOrder = [...previous.eventOrder]
  // What a queued event may already be part of: the snapshot, and the end of
  // what was held before a window of it.
  const recent = next.items.slice(-(freshItems + 50))
  const snapshotUserTexts = new Set(recent.filter((item) => item.role === "user").map((item) => item.text))
  const snapshotAssistantTexts = new Set(recent.filter((item) => item.role === "assistant").map((item) => item.text))
  // A snapshot joins the thoughts of one message, so a replayed thought is
  // looked for inside its texts.
  const snapshotReasoning = recent.filter((item) => item.role === "reasoning").map((item) => item.text)
  const includedUntil = snapshot.window?.start ? lastEventBefore(snapshot, queuedEvents) : -1
  for (const [index, event] of queuedEvents.entries()) {
    if (index < includedUntil && rendersNew(event, next.callIds)) {
      next = acceptWithoutRendering(next, event)
      continue
    }
    if (event.type === "user_message" && event.content && snapshotUserTexts.delete(event.content)) {
      next = acceptWithoutRendering(next, event)
      continue
    }
    if (event.type === "assistant_text_done" && event.text && snapshotAssistantTexts.delete(event.text)) {
      next = acceptWithoutRendering(next, event)
      continue
    }
    if (event.type === "assistant_text_delta" && event.delta) {
      const delta = event.delta
      if ([...snapshotAssistantTexts].some((text) => text.includes(delta))) {
        next = acceptWithoutRendering(next, event)
        continue
      }
    }
    const thought = event.type === "reasoning_text_done" ? event.text : event.type === "reasoning_text_delta" ? event.delta : undefined
    if (thought && snapshotReasoning.some((text) => text.includes(thought))) {
      next = acceptWithoutRendering(next, event)
      continue
    }
    next = reduceNativeEvent(next, event)
  }
  // Events replayed over a snapshot can ask and settle a question that the
  // snapshot already has on record as a tool call, earlier in the feed.
  next.items = next.items.filter((item) =>
    !item.question || item.question.status === "pending" || item.question.status === "submitting")
  return next
}

// A call of a snapshot, with what the panel knew of it that the snapshot
// does not say.
function withHeldTool(item: NativeConversationItem, held: Map<string, NativeToolItem>): NativeConversationItem {
  const preserved = item.tool && held.get(item.tool.key)
  if (!item.tool || !preserved) return item
  const whole = item.tool.trimmed && !preserved.trimmed && (preserved.result || preserved.error)
  return {
    ...item,
    tool: {
      ...item.tool,
      ...(whole ? { args: preserved.args, result: preserved.result, error: preserved.error, trimmed: undefined } : {}),
      ...(preserved.skillName ? { skillName: preserved.skillName, skillSource: preserved.skillSource } : {}),
      ...(preserved.subagent ? {
        subagent: {
          ...preserved.subagent,
          ...item.tool.subagent,
          ...(preserved.subagent.status !== "running" && item.tool.subagent?.status === "running" ? { status: preserved.subagent.status, reason: preserved.subagent.reason, endedAt: preserved.subagent.endedAt } : {}),
          activities: item.tool.subagent?.activities.length ? item.tool.subagent.activities : preserved.subagent.activities,
          ...subagentCompletionFromResult(item.tool.result),
        },
      } : {}),
    },
  }
}

// joinWindow puts a window of the conversation after the part of it that
// previous holds, when the window goes on from there, with the earlier calls
// it reports brought up to date.
function joinWindow(fresh: NativeSyncState, window: NativeSnapshotWindow, previous: NativeSyncState, held: Map<string, NativeToolItem>): NativeSyncState {
  const continues = Boolean(window.continues && previous.history)
  const inWindow = new Set(fresh.items.map((item) => item.key))
  const kept = continues
    ? previous.items.slice(0, previous.items.findLastIndex((item) => item.messageIndex !== undefined && item.messageIndex < window.start) + 1)
      .filter((item) => !item.question && !(item.permission && inWindow.has(item.key)))
    : []
  const replaced = continues ? withHeldKeys(fresh.items, previous.items.slice(kept.length), window.start) : fresh.items
  const earlier = new Map((window.earlierCalls ?? []).map((call) => [call.callId, withHeldTool(toolConversationItem(call, call.callId), held)]))
  const before = kept.map((item) => {
    const update = item.tool && earlier.get(item.key)
    if (!update) return item
    earlier.delete(item.key)
    return { ...item, tool: update.tool }
  })
  for (const item of replaced) earlier.delete(item.key)
  const items = [...earlier.values(), ...before, ...replaced]
  return {
    ...fresh,
    items,
    callIds: new Set([...fresh.callIds, ...items.flatMap((item) => item.tool ? [item.tool.key] : [])]),
    history: { before: continues ? previous.history?.before : window.before, after: window.after ?? "" },
  }
}

function pushTo<K, V>(lists: Map<K, V[]>, key: K, value: V) {
  const list = lists.get(key)
  if (list) list.push(value)
  else lists.set(key, [value])
}

// The items of a window keep the keys the panel already drew them under,
// live or from an earlier window, so their rows stay as they are.
function withHeldKeys(items: NativeConversationItem[], replaced: NativeConversationItem[], start: number): NativeConversationItem[] {
  const byPlace = new Map<string, NativeConversationItem>()
  const live = new Map<string, NativeConversationItem[]>()
  for (const item of replaced) {
    if (item.tool || item.permission || item.question) continue
    if (item.messageIndex !== undefined) byPlace.set(`${item.messageIndex} ${item.role}`, item)
    else if (item.text) pushTo(live, `${item.role} ${item.text}`, item)
  }
  const startsWindow = replaced.some((item) => item.startsWindow && item.messageIndex === start)
  return items.map((item, index) => {
    const same = item.tool || item.permission || item.question ? undefined
      : byPlace.get(`${item.messageIndex} ${item.role}`) ?? live.get(`${item.role} ${item.text}`)?.shift()
    return { ...item, key: same?.key ?? item.key, startsWindow: index === 0 && startsWindow ? true : undefined }
  })
}

// The newest calls before the window whose end the panel has not seen, for
// the server to report beside the next window.
export function unsettledCalls(state: NativeSyncState, limit = 50): string[] {
  const after = Number.parseInt(state.history?.after ?? "", 10)
  return state.items.flatMap(({ tool, messageIndex }) => {
    if (!tool) return []
    const inNextWindow = messageIndex !== undefined && messageIndex >= after
    const answered = Boolean(tool.result || tool.error)
    const runs = tool.subagent?.status === "running"
    return !inNextWindow && (runs || !answered) ? [tool.key] : []
  }).slice(-limit)
}

// prependOlderMessages puts a window of older messages before those the
// panel holds. A call it holds already, because its subagent ran, stays
// where it is drawn.
export function prependOlderMessages(state: NativeSyncState, page: NativeSnapshot): NativeSyncState {
  if (!page.window || !state.history) return state
  const held = new Set(state.items.map((item) => item.key))
  const older = stateFromNativeSnapshot({ id: page.id, messages: page.messages, toolCalls: page.toolCalls, window: page.window })
    .items.filter((item) => !held.has(item.key))
  return {
    ...state,
    items: [...older, ...state.items],
    callIds: new Set([...state.callIds, ...older.flatMap((item) => item.tool ? [item.tool.key] : [])]),
    history: { ...state.history, before: page.window.before },
  }
}

// lastEventBefore is the last queued event that a window of the conversation
// is known to include: one about a call it holds. Every event before that is
// included too, though what it tells of may lie before the window.
function lastEventBefore(snapshot: NativeSnapshot, events: NativeEvent[]): number {
  const calls = new Set((snapshot.toolCalls ?? []).map((call) => call.callId))
  return events.findLastIndex((event) => event.type === "tool_call_start" && event.callId !== undefined && calls.has(event.callId))
}

function rendersNew(event: NativeEvent, callIds: Set<string>): boolean {
  if (event.type === "tool_call_start") return !callIds.has(event.callId ?? "")
  return ["user_message", "assistant_text_delta", "assistant_text_done", "reasoning_text_delta", "reasoning_text_done", "skill_activated"].includes(event.type)
}

// withRetainedPermissions puts the approval cards of previous that keep says
// to keep into items, a list rebuilt from a snapshot. Each goes after the
// nearest item before it in previous that items also has (a tool call's key
// is the same in both), else before the nearest such item after it, else at
// the end. Appending them all would move every approval of a turn under its
// final reply.
function withRetainedPermissions(
  items: NativeConversationItem[],
  previous: NativeConversationItem[],
  keep: (permission: NativePermissionItem) => boolean,
): NativeConversationItem[] {
  const present = new Set(items.map((item) => item.key))
  const after = new Map<string, NativeConversationItem[]>()
  // Cards before the first item both lists have, and that item.
  const leading: NativeConversationItem[] = []
  let first: string | undefined
  let nearest: string | undefined
  for (const item of previous) {
    if (present.has(item.key)) {
      nearest = item.key
      first ??= item.key
    } else if (item.permission && keep(item.permission)) {
      if (nearest === undefined) leading.push(item)
      else pushTo(after, nearest, item)
    }
  }
  if (leading.length === 0 && after.size === 0) return items
  const result = items.flatMap((item) => [
    ...(item.key === first ? leading : []),
    item,
    ...(after.get(item.key) ?? []),
  ])
  return first === undefined ? [...result, ...leading] : result
}

function acceptWithoutRendering(state: NativeSyncState, event: NativeEvent): NativeSyncState {
  if (!event.eventId) return state
  const { eventIds, eventOrder } = addEventID(state, event.eventId)
  return { ...state, eventIds, eventOrder, cursor: event.eventId }
}

export function reduceNativeEvent(state: NativeSyncState, event: NativeEvent): NativeSyncState {
  if (event.eventId && state.eventIds.has(event.eventId)) return state

  const accepted = event.eventId ? addEventID(state, event.eventId) : {
    eventIds: new Set(state.eventIds),
    eventOrder: [...state.eventOrder],
  }
  const next: NativeSyncState = {
    ...state,
    items: [...state.items],
    eventIds: accepted.eventIds,
    eventOrder: accepted.eventOrder,
    callIds: new Set(state.callIds),
    streamText: new Map(state.streamText),
    cursor: event.eventId || state.cursor,
  }

  switch (event.type) {
    case "session_started":
      next.busy = true
      break
    case "user_message":
      if (!event.append) next.busy = true
      if (event.content) next.items.push({ key: event.eventId, role: "user", text: event.content })
      break
    case "assistant_text_delta": {
      const streamID = event.id || event.eventId
      if (!event.delta) break
      const text = (next.streamText.get(streamID) ?? "") + event.delta
      next.streamText.set(streamID, text)
      upsertStream(next.items, "assistant", streamID, text, true)
      break
    }
    case "assistant_text_done": {
      const streamID = event.id || event.eventId
      const text = event.text ?? next.streamText.get(streamID) ?? ""
      next.streamText.delete(streamID)
      if (text) upsertStream(next.items, "assistant", streamID, text, false)
      break
    }
    case "reasoning_text_delta": {
      // A thought and a reply may carry the same ID, so each has its own.
      const streamID = `reasoning-${event.id || event.eventId}`
      if (!event.delta) break
      const text = (next.streamText.get(streamID) ?? "") + event.delta
      next.streamText.set(streamID, text)
      upsertStream(next.items, "reasoning", streamID, text, true)
      break
    }
    case "reasoning_text_done": {
      const streamID = `reasoning-${event.id || event.eventId}`
      const text = event.text ?? next.streamText.get(streamID) ?? ""
      next.streamText.delete(streamID)
      if (text) upsertStream(next.items, "reasoning", streamID, text, false)
      // A thought that ends with nothing to show leaves no item behind.
      else next.items = next.items.filter((item) => item.key !== `stream-${streamID}`)
      break
    }
    case "tool_call_start": {
      const callID = event.callId || event.eventId
      if (next.callIds.has(callID)) break
      next.callIds.add(callID)
      if (event.name) {
        next.items.push({
          key: callID,
          role: "tool",
          text: "",
          tool: { key: callID, toolName: event.name, args: event.args ?? {}, summary: event.display?.summary },
        })
      }
      break
    }
    case "skill_activated": {
      if (!event.skillName) break
      const index = next.items.findLastIndex((item) => item.tool != null)
      const tool = index >= 0 ? next.items[index].tool : undefined
      if (tool?.toolName === "read") {
        next.items[index] = {
          ...next.items[index],
          tool: { ...tool, skillName: event.skillName, skillSource: event.source },
        }
      }
      break
    }
    case "tool_call_result":
      if (event.callId) {
        next.items = next.items.map((item) => {
          if (!item.tool || item.tool.key !== event.callId) return item
          return {
            ...item,
            tool: { ...item.tool, result: event.result, summary: event.display?.summary || item.tool.summary,
              subagent: subagentFromResult(item.tool.toolName, item.tool.args, event.result, item.tool.subagent) },
          }
        })
      }
      break
    case "tool_call_error":
      if (event.callId) updateTool(next.items, event.callId, tool => ({
        ...tool,
        error: event.error,
        subagent: tool.subagent?.status === "running" ? { ...tool.subagent, status: "error", reason: "error", endedAt: Date.now() } : tool.subagent,
      }))
      break
    case "subagent_spawned":
      if (event.parentCallId && event.subagentId) {
        updateTool(next.items, event.parentCallId, (tool) => ({
          ...tool,
          subagent: {
            subagentId: event.subagentId!,
            childSessionId: event.childSessionId,
            purpose: event.purpose || String(tool.args.purpose || "Subagent"),
            status: "running",
            ...tool.subagent,
            startedAt: tool.subagent?.startedAt ?? event.startedAt ?? Date.now(),
            activities: tool.subagent?.activities ?? [],
          },
        }))
      }
      break
    case "subagent_event":
      if (event.subagentId && event.event) {
        updateSubagent(next.items, event.subagentId, (subagent) => applySubagentEvent(subagent, event.event!))
      }
      break
    case "subagent_finished":
      if (event.subagentId) {
        updateSubagent(next.items, event.subagentId, (subagent) => ({
          ...subagent,
          status: completionStatus(event.reason),
          reason: event.reason,
          endedAt: event.endedAt ?? Date.now(),
        }))
      }
      break
    case "permission_request":
      next.busy = false
      if (event.requestId && event.tool && event.target && event.command) {
        const permissionItem = permissionConversationItem({
          requestId: event.requestId,
          tool: event.tool,
          target: event.target,
          command: event.command,
          reason: event.reason,
          cwd: "",
          policyAnalysis: event.policyAnalysis,
          plan: event.plan,
          options: event.options,
        })
        const existingIndex = next.items.findIndex((item) => item.permission?.requestId === event.requestId)
        if (existingIndex >= 0) next.items[existingIndex] = permissionItem
        else next.items.push(permissionItem)
      }
      break
    case "permission_resolved":
      if (event.requestId && event.decision) {
        updatePermission(next.items, event.requestId, (permission) => ({
          ...permission,
          status: event.decision === "allow" ? "allowed" : "denied",
          remembered: event.remembered,
          option: event.option,
          error: undefined,
        }))
      }
      break
    case "permission_timeout":
      if (event.requestId) {
        updatePermission(next.items, event.requestId, (permission) => ({ ...permission, status: "expired", error: undefined }))
      }
      break
    case "question_request":
      next.busy = false
      if (event.requestId && event.questions?.length) {
        const questionItem = questionConversationItem({ requestId: event.requestId, questions: event.questions })
        const existingIndex = next.items.findIndex((item) => item.question?.requestId === event.requestId)
        if (existingIndex >= 0) next.items[existingIndex] = questionItem
        else next.items.push(questionItem)
      }
      break
    case "question_resolved":
      if (event.requestId) {
        updateQuestion(next.items, event.requestId, (question) => ({
          ...question,
          status: event.dismissed ? "dismissed" : "answered",
          answers: event.answers,
          error: undefined,
        }))
      }
      break
    case "question_timeout":
      if (event.requestId) {
        updateQuestion(next.items, event.requestId, (question) => ({ ...question, status: "expired", error: undefined }))
      }
      break
    case "run_finished":
      next.busy = false
      break
    case "mode_changed":
      next.model = event.effectiveModel || next.model
      if (next.settingsState?.model !== next.model) next.settingsState = undefined
      break
    case "model_changed":
      next.model = event.to || next.model
      if (next.settingsState?.model !== next.model) next.settingsState = undefined
      break
    case "model_settings_changed":
      if (event.settingsState?.model === next.model) next.settingsState = event.settingsState
      break
    case "usage_updated":
      if (event.contextWindow && event.usedContextTokens != null) {
        next.contextUsage = { used: event.usedContextTokens, window: event.contextWindow }
      }
      break
    case "error":
      if (event.error) next.error = event.error
      break
    case "messages_held":
      next.heldMessages = event.messages ?? []
      break
    case "background_shell":
      if (event.shell?.shellId) next.backgroundShells = withShell(next.backgroundShells, event.shell)
      break
    case "background_shell_output":
      next.backgroundShells = withShellOutput(next.backgroundShells, event)
      break
  }

  return next
}

export function updatePermissionState(
  state: NativeSyncState,
  requestId: string,
  update: (permission: NativePermissionItem) => NativePermissionItem,
): NativeSyncState {
  const items = [...state.items]
  updatePermission(items, requestId, update)
  return { ...state, items }
}

function updatePermission(
  items: NativeConversationItem[],
  requestId: string,
  update: (permission: NativePermissionItem) => NativePermissionItem,
) {
  const index = items.findIndex((item) => item.permission?.requestId === requestId)
  if (index < 0 || !items[index].permission) return
  items[index] = { ...items[index], permission: update(items[index].permission!) }
}

export function updateQuestionState(
  state: NativeSyncState,
  requestId: string,
  update: (question: NativeQuestionItem) => NativeQuestionItem,
): NativeSyncState {
  const items = [...state.items]
  updateQuestion(items, requestId, update)
  return { ...state, items }
}

function updateQuestion(
  items: NativeConversationItem[],
  requestId: string,
  update: (question: NativeQuestionItem) => NativeQuestionItem,
) {
  const index = items.findIndex((item) => item.question?.requestId === requestId)
  if (index < 0 || !items[index].question) return
  items[index] = { ...items[index], question: update(items[index].question!) }
}

function updateTool(items: NativeConversationItem[], callId: string, update: (tool: NativeToolItem) => NativeToolItem) {
  const index = items.findIndex((item) => item.tool?.key === callId)
  if (index < 0 || !items[index].tool) return
  items[index] = { ...items[index], tool: update(items[index].tool!) }
}

function updateSubagent(
  items: NativeConversationItem[],
  subagentId: string,
  update: (subagent: NativeSubagentState) => NativeSubagentState,
) {
  const index = items.findIndex((item) => item.tool?.subagent?.subagentId === subagentId)
  if (index < 0 || !items[index].tool?.subagent) return
  items[index] = {
    ...items[index],
    tool: {
      ...items[index].tool,
      subagent: update(items[index].tool.subagent),
    },
  }
}

type SnapshotChild = NonNullable<NativeSnapshot["subagentStates"]>[number]

// snapshotChildren finds the first subagent a snapshot lists for a call: by
// the subagent's ID, or by the call that spawned it.
function snapshotChildren(snapshot: NativeSnapshot): ((tool: NativeToolItem) => SnapshotChild | undefined) | null {
  const own = (snapshot.subagentStates ?? []).filter((child) => child.sessionId === snapshot.id)
  if (own.length === 0) return null
  // Read backwards, so the first listed of a key is the one that stays.
  const last = own.length - 1
  const byID = new Map<unknown, number>(own.toReversed().map((child, index) => [child.subagentId, last - index]))
  const byParent = new Map<unknown, number>(own.toReversed().map((child, index) => [child.parentCallId, last - index]))
  return (tool) => {
    const id = tool.subagent?.subagentId ?? tool.result?.subagent_id
    return own[Math.min(byID.get(id) ?? Infinity, byParent.get(tool.key) ?? Infinity)]
  }
}

// Brings the subagents among items up to date with those the snapshot lists.
function applySnapshotSubagents(items: NativeConversationItem[], snapshot: NativeSnapshot) {
  const childOf = snapshotChildren(snapshot)
  if (!childOf) return
  for (const [index, item] of items.entries()) {
    const child = item.tool && childOf(item.tool)
    if (item.tool && child) items[index] = { ...item, tool: withSnapshotChild(item.tool, child) }
  }
}

function withSnapshotChild(tool: NativeToolItem, child: SnapshotChild): NativeToolItem {
  const known = tool.subagent
  // One known to have ended does not run again.
  if (child.status === "running" && known && known.status !== "running") return tool
  return {
    ...tool,
    subagent: {
      ...subagentFromSnapshot(child, tool.args),
      childSessionId: child.childSessionId ?? known?.childSessionId,
      startedAt: child.startedAt ?? known?.startedAt,
      activities: known?.activities ?? [],
    },
  }
}

function completionStatus(reason?: string): NativeSubagentState["status"] {
  return reason === "stop" ? "finished" : reason === "interrupted" ? "interrupted" : "error"
}

export function subagentStatus(tool: NativeToolItem): NativeSubagentState["status"] | "spawning" {
  if (tool.subagent && tool.subagent.status !== "running") return tool.subagent.status
  if (tool.error) return "error"
  if (tool.subagent) return tool.subagent.status
  if (typeof tool.result?.reason === "string") return completionStatus(tool.result.reason)
  if (tool.result?.status === "running" || tool.startedAt) return "running"
  return "spawning"
}

function subagentCompletionFromResult(result?: Record<string, unknown>): Pick<NativeSubagentState, "status" | "reason"> | Record<string, never> {
  const reason = typeof result?.reason === "string" ? result.reason : undefined
  if (!reason) return {}
  return { status: completionStatus(reason), reason }
}

function subagentFromResult(name: string, args: Record<string, unknown>, result?: Record<string, unknown>, previous?: NativeSubagentState): NativeSubagentState | undefined {
  if (name !== "spawn_agent") return previous
  const id = typeof result?.subagent_id === "string" ? result.subagent_id : previous?.subagentId
  if (!id) return previous
  const child: NativeSubagentState = previous ?? {
    subagentId: id,
    purpose: String(args.purpose || "Subagent"),
    childSessionId: typeof result?.session_id === "string" ? result.session_id : undefined,
    status: "running",
    activities: [],
  }
  return { ...child, ...subagentCompletionFromResult(result) }
}

function subagentFromSnapshot(snapshot: NativeSnapshotSubagent, args: Record<string, unknown>): NativeSubagentState {
  let subagent: NativeSubagentState = {
    subagentId: snapshot.subagentId,
    childSessionId: snapshot.childSessionId,
    purpose: snapshot.purpose || String(args.purpose || "Subagent"),
    status: snapshot.status ?? "running",
    reason: snapshot.reason,
    startedAt: snapshot.startedAt,
    endedAt: snapshot.endedAt,
    activities: [],
  }
  for (const event of snapshot.events ?? []) subagent = applySubagentEvent(subagent, event)
  return subagent
}

function applySubagentEvent(subagent: NativeSubagentState, event: Omit<NativeEvent, "eventId">): NativeSubagentState {
  const activities = [...subagent.activities]
  // Events replayed over a snapshot that already holds them change nothing.
  if (event.type === "tool_call_start" && event.callId && activities.some((activity) => activity.callId === event.callId)) return subagent
  const said = (event.type === "assistant_text_done" || event.type === "reasoning_text_done") ? event.text : undefined
  if (said && activities.some((activity) => !activity.toolName && activity.text === said)) return subagent
  if (said) {
    activities.push({ key: `${subagent.subagentId}-${activities.length}`, text: said })
  } else if (event.type === "tool_call_start" && event.name) {
    const summary = event.display?.summary
    activities.push({
      key: `${subagent.subagentId}-${event.callId || activities.length}`,
      callId: event.callId,
      toolName: event.name,
      text: summary ? `${event.name}: ${summary}` : event.name,
    })
  } else if (event.type === "tool_call_result" && event.callId && event.display?.summary) {
    const index = activities.findIndex((activity) => activity.callId === event.callId)
    if (index >= 0) {
      const activity = activities[index]
      activities[index] = {
        ...activity,
        text: activity.toolName ? `${activity.toolName}: ${event.display.summary}` : event.display.summary,
      }
    }
  } else if (event.type === "tool_call_error" && event.error) {
    activities.push({ key: `${subagent.subagentId}-${activities.length}`, text: `Tool error: ${event.error}` })
  } else if (event.type === "run_finished" && event.reason && event.reason !== "stop") {
    activities.push({ key: `${subagent.subagentId}-${activities.length}`, text: event.error || `Run ${event.reason}` })
  }
  return { ...subagent, activities }
}

function addEventID(state: NativeSyncState, eventID: string) {
  const eventIds = new Set(state.eventIds)
  const eventOrder = [...state.eventOrder, eventID]
  eventIds.add(eventID)
  if (eventOrder.length > nativeEventHistoryLimit) {
    eventIds.delete(eventOrder.shift()!)
  }
  return { eventIds, eventOrder }
}

// upsertStream sets the text of the item a stream is writing, adding the item
// when the stream has none yet.
function upsertStream(items: NativeConversationItem[], role: "assistant" | "reasoning", streamID: string, text: string, streaming: boolean) {
  const key = `stream-${streamID}`
  const index = items.findLastIndex((item) => item.key === key)
  if (index >= 0) {
    items[index] = { ...items[index], text, isStreaming: streaming }
  } else {
    items.push({ key, role, text, isStreaming: streaming })
  }
}
