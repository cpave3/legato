// The Legato mod for Claude Code.
//
// A Claude Code session cannot listen for connections, so Legato cannot call
// it the way it calls a Chimera session. Inside a session Legato launched,
// this module spawns `legato agent bridge` for the session's life: it reads
// commands from the bridge's stdout (a prompt to submit, a turn to interrupt)
// and posts the engine's events to it over loopback HTTP. The bridge turns
// those into the native agent protocol Legato's panel and message paths
// already speak. Outside a Legato session the module does nothing.
import type { EngineInterface, Register } from 'claude-code'

type BridgeEvent = { type: string; [field: string]: unknown }

type Command =
  | { type: 'ready'; url: string }
  // With an id, the operator's own words, which the bridge can have typed.
  | { type: 'submit'; text: string; id?: string }
  | { type: 'queue'; text: string; id?: string }
  | { type: 'typed'; id: string }
  | { type: 'append'; text: string }
  | { type: 'interrupt' }
  | { type: 'compact'; instructions?: string }
  | { type: 'viewers'; count: number }
  | { type: 'model'; model: string | null }
  | { type: 'effort'; effort: Effort | null }

type Effort = 'low' | 'medium' | 'high' | 'xhigh' | 'max'

type Block = { type: string; [field: string]: unknown }

// The doors of the rows the panel shows. Not `attachment`, `hook-context`,
// `compaction` or `tool-message` (a Skill's instructions): what the engine
// writes beside the conversation by those is no part of it, and Claude Code
// passes them over this mod on many machines.
const RELAYED_DOORS = ['prompt', 'command', 'response', 'tool-result', 'delivery', 'note', 'notice', 'queue'] as const

const JSON_HEADERS = { 'content-type': 'application/json' }

// What one text reaches the bridge with at most. The model read the whole
// thing; the panel only has to show enough to follow along.
const TEXT_LIMIT = 100_000
const ARGUMENT_LIMIT = 20_000
const RESULT_LIMIT = 64_000

// What the description of a session carries of its transcript so far: the
// newest messages that fit, each cut shorter than a live one. A long session
// described whole would be larger than the bridge accepts in one request.
const SEED_MESSAGES = 1_000
const SEED_BUDGET = 2_000_000
const SEED_TEXT_LIMIT = 20_000
const SEED_DETAIL_LIMIT = 4_000

// How a message folded into a running turn opens. The engine stores such a
// row as one the person did not type, so the frame says where it came from.
const NOTE_FRAME = 'Message received through Legato while you were working:'

const cap = (text: string, limit: number): string =>
  text.length <= limit ? text : `${text.slice(0, limit)}\n… (truncated)`

const capArguments = (input: unknown, limit = ARGUMENT_LIMIT): unknown => {
  if (input === null || typeof input !== 'object' || Array.isArray(input)) {
    return input
  }

  return Object.fromEntries(
    Object.entries(input).map(([key, value]) => [
      key,
      typeof value === 'string' ? cap(value, limit) : value,
    ]),
  )
}

// A tool result's content is a string or a list of blocks; the bridge reads
// its text alone, so media never crosses.
const resultText = (content: unknown): string => {
  if (typeof content === 'string') {
    return content
  }

  if (!Array.isArray(content)) {
    return ''
  }

  return content
    .map(part => (part?.type === 'text' && typeof part.text === 'string' ? part.text : ''))
    .join('')
}

const slimBlock = (block: Block): Block | undefined => {
  if (block.type === 'text' && typeof block.text === 'string') {
    return { type: 'text', text: cap(block.text, TEXT_LIMIT) }
  }

  // What the model lets be read of its thinking, which is often nothing; the
  // block's signature is the model's and stays in the session. An empty block
  // still goes: it is what settles a thought that streamed.
  if (block.type === 'thinking') {
    return { type: 'thinking', thinking: typeof block.thinking === 'string' ? cap(block.thinking, TEXT_LIMIT) : '' }
  }

  if (block.type === 'tool_use') {
    return { type: 'tool_use', id: block.id, name: block.name, input: capArguments(block.input) }
  }

  if (block.type === 'tool_result') {
    return {
      type: 'tool_result',
      tool_use_id: block.tool_use_id,
      is_error: block.is_error === true,
      content: cap(resultText(block.content), RESULT_LIMIT),
    }
  }

  return undefined
}

// The module's state. It is the session's for as long as this copy of the
// module is loaded; a reload starts a new bridge and so starts it over.
//
// `isCollecting` is true from the moment the session starts until its bridge
// is gone: events are queued from then on, so nothing that happens while the
// bridge is still starting is lost. `endpoint` is the bridge's URL once it has
// announced itself, which is when the queue starts to drain.
let isCollecting = false
let isBridgeRunning = false
// Counts the bridges this module has had. A bridge that was told to go is no
// longer the module's: what it still prints, and its exit, change nothing.
let bridgeRun = 0
let transitionRun = 0
let endpoint: string | undefined
let queue: BridgeEvent[] = []
let wake: (() => void) | undefined
let viewers = 0
let turnId: string | undefined
let commandChain: Promise<void> = Promise.resolve()
// Messages sent while a turn runs. They join the turn when one of its tool
// calls ends: the engine waits for that call's hooks before it builds the
// next request, so that request is sure to carry them. The engine says no
// other way which rows a request carries, and a row appended at any other
// moment may or may not be in the request being built. A turn that ends
// while they wait never read them, and they become a prompt of their own.
let heldNotes: string[] = []
// Appended to the conversation, so the main loop's next request carries
// them; the panel shows them from then.
let foldedNotes: string[] = []
// Folding is one at a time, so notes keep the order they were sent in.
let foldChain: Promise<void> = Promise.resolve()
// Once someone stops the session from its terminal, the engine refuses what a
// plugin submits until a person types there (LEG-1122). What agents and Legato
// itself sent waits here meanwhile, in order: a plugin must not override that
// stop. It is in the mod's store too, since a mod that changed is loaded afresh
// in a running session, and a reloaded agent goes on in another process.
let waiting: string[] = []
// The store's key `waiting` is under, once it is.
let waitingKey: string | undefined
let waitingChain: Promise<void> = Promise.resolve()
let isReleasing = false
let isRetrying = false
// The operator's messages the bridge was asked to type and has not answered
// for, and the draft taken out of the message box for them.
const asked = new Map<string, string>()
let savedDraft = ''

// How the engine words that refusal.
const STOPPED = 'the session was stopped'
// And its refusal of a prompt that opens with a slash and names no command the
// session lists (/cost, /tmp/a.png …), stopped or not: only a person's typing
// may be read as a command.
const SLASHED = 'a text beginning with /'
// How often waiting messages are tried again: a command typed into the terminal
// (/cost) ends the stop with no turn, and nothing says so.
const RETRY_DELAY = 5_000
// How much of a waiting message the bridge is told, to show it.
const WAITING_TEXT_LIMIT = 1_000

// The model and effort chosen in Legato for this session. They are applied
// to each request as it leaves; the session's own settings, and the person's
// saved defaults, are never written.
let modelOverride: string | undefined
let effortOverride: Effort | undefined

// What Legato put in the session's environment to say which task it serves.
type Identity = Record<string, string>

// What a session leaves when it ends, and what a background session keeps
// once it has taken one over. `count` and `tail` say which conversation the
// note belongs to: how many messages it had, and the last of them.
type Note = { at: number; cwd?: string; count?: number; tail?: string[]; env: Identity }

// The task this process serves, once a session of it started inside Legato.
let identity: Identity | undefined
let isBackground = false
// The session whose note is in the store under its own name.
let notedSessionId: string | undefined
let notedAt = 0

// A note left by a session that ended is for a session starting right then.
const HANDOVER_WINDOW = 120_000
// A background session's own note is good for this long after it was last
// written, and is written again as the session works.
const NOTE_LIFETIME = 7 * 24 * 3_600_000
const NOTE_REFRESH = 3_600_000
const TAIL_LENGTH = 5

// What is held for a bridge that has not announced itself yet. One that is
// slower than this many events is not coming.
const PENDING_LIMIT = 5_000

// Each event is numbered as it is queued. A batch the bridge refused is sent
// again whole, and the bridge skips the events it already applied: it may
// have applied some before it failed.
let eventSeq = 0
// The newest event sent at least once. Text is never added to one of those:
// the bridge may have it already.
let sentSeq = 0

// How a refused batch is sent again: after a pause, this many times at most.
const RESEND_DELAY = 1_000
const RESEND_LIMIT = 5

const numbered = (event: BridgeEvent): BridgeEvent => {
  eventSeq += 1

  return { ...event, seq: eventSeq }
}

const post = (event: BridgeEvent): void => {
  const isIdentity = event.type === 'hello' || event.type === 'reset' || event.type === 'identity'

  if (!isCollecting || (endpoint === undefined && queue.length >= PENDING_LIMIT && !isIdentity)) {
    return
  }

  const last = queue.at(-1)
  // Pieces of one block that are still waiting to be sent go as one.
  const isSameBlock =
    Number(last?.seq) > sentSeq &&
    (event.type === 'text_delta' || event.type === 'thinking_delta') &&
    last?.type === event.type &&
    last.turnId === event.turnId &&
    last.step === event.step &&
    last.index === event.index &&
    last.agentId === event.agentId

  if (isSameBlock && last !== undefined) {
    last.text = `${String(last.text)}${String(event.text)}`
  } else {
    queue.push(numbered(event))
  }

  wake?.()
}

// Names the session's bridge to the processes this one starts from now on,
// or to none. The legato-state plugin's PermissionRequest and StopFailure
// command hooks reach the bridge through it: Claude Code's security mod
// passes the `classic.*` events over every mod a person installs, this one
// included, so a command hook answers them instead (LEG-684).
const nameBridge = async ($: EngineInterface, url: string | undefined): Promise<void> => {
  try {
    await $.env.set('LEGATO_CLAUDE_BRIDGE_URL', url)
  } catch (error) {
    $.ui.log(`legato: the hooks were not told where the bridge is: ${String(error)}`, { to: 'debug' })
  }
}

// One pump per bridge sends the queue in order, a batch at a time. Hooks
// only queue: no hook waits on the bridge to forward what it saw.
const pump = async ($: EngineInterface, url: string): Promise<void> => {
  let resends = 0

  while (endpoint === url) {
    if (queue.length === 0) {
      await new Promise<void>(resolve => {
        wake = resolve
      })
      wake = undefined
      continue
    }

    const events = queue
    queue = []
    sentSeq = Math.max(sentSeq, Number(events.at(-1)?.seq) || 0)

    try {
      const response = await $.http.fetch(`${url}/mod/events`, {
        method: 'POST',
        headers: JSON_HEADERS,
        body: JSON.stringify({ events }),
      })

      if (response.ok) {
        resends = 0
        continue
      }

      // A batch it could not read (400) it never will; one it failed to
      // apply in full may go through once what failed has passed. 503 is a
      // bridge closing, which the loop's end will notice.
      const isResent = response.status >= 500 && response.status !== 503 && resends < RESEND_LIMIT

      $.ui.log(
        `legato: the bridge refused ${events.length} events (${response.status})${isResent ? '; sending them again' : ''}`,
        { to: 'debug' },
      )

      if (isResent && endpoint === url) {
        resends += 1
        queue = [...events, ...queue]
        await $.clock.sleep(RESEND_DELAY)
      } else {
        resends = 0
      }
    } catch (error) {
      $.ui.log(`legato: the bridge is unreachable: ${String(error)}`, { to: 'debug' })

      if (endpoint === url) {
        isCollecting = false
        endpoint = undefined
        queue = []
        await nameBridge($, undefined)
      }
    }
  }
}

const contextOf = async ($: EngineInterface): Promise<{ tokens?: number; window: number } | undefined> => {
  try {
    const { context } = await $.session.usage()

    return { tokens: context.tokens, window: context.window }
  } catch (error) {
    // Without it the turn is reported with no context fill; a hook must
    // never fail the session over a figure.
    report($, 'reading the context')(error)

    return undefined
  }
}

// The calls of the session's transcript that an earlier run made, as it
// stood when this process took the session up.
let earlierRunCalls = new Set<string>()

// What the session is, and its transcript so far: the first event a bridge
// receives, and what it is sent again when the process goes on under another
// session. At launch it is read inside `session.start`, which the engine
// awaits before the first prompt, so every row that follows is one the
// `session.append` hook sees and the two never overlap.
//
// A session this process takes up (a launch, a resume) brings calls an
// earlier run made: what they left running is not this run's, and their
// ends will never be reported, so each is marked `earlierRun` for the
// bridge (LEG-1036). A replacement bridge is sent the session again with
// only those marked, as the calls since are this process's own.
const describe = async ($: EngineInterface, takesUp: boolean): Promise<BridgeEvent> => {
  const [sessionId, cwd, model, messages, context, commands] = await Promise.all([
    $.session.id(),
    $.session.cwd(),
    $.session.model(),
    $.session.messages(),
    contextOf($),
    $.command.list(),
  ])

  if (takesUp) {
    earlierRunCalls = new Set(messages.flatMap(message => message.toolUses.map(use => use.tool_use_id)))
  }

  // Newest first, until the budget is spent; then back in reading order.
  const seed: unknown[] = []
  let room = SEED_BUDGET

  for (let at = messages.length - 1; at >= 0 && seed.length < SEED_MESSAGES; at -= 1) {
    const message = messages[at]

    if (message === undefined) {
      continue
    }

    const slim = {
      role: message.role,
      text: cap(message.text, SEED_TEXT_LIMIT),
      toolUses: message.toolUses.map(use => ({
        tool_use_id: use.tool_use_id,
        tool: use.tool,
        input: capArguments(use.input, SEED_DETAIL_LIMIT),
        text: use.text === undefined ? undefined : cap(use.text, SEED_DETAIL_LIMIT),
        isError: use.isError === true,
        earlierRun: earlierRunCalls.has(use.tool_use_id),
      })),
    }
    const size = JSON.stringify(slim).length

    if (size > room) {
      break
    }

    room -= size
    seed.push(slim)
  }

  return {
    type: 'hello',
    sessionId,
    cwd,
    model,
    busy: turnId !== undefined,
    context,
    commands: commands.map(command => ({
      name: command.name,
      description: command.description,
      source: command.source,
    })),
    messages: seed.reverse(),
    held: shownWaiting(),
  }
}

// The engine switches identity after `session.end` returns. Clear identifies
// it without erasing rows already posted after the reset; resume seeds history.
const reportTransition = async (
  $: EngineInterface,
  endedSessionId: string,
  reason: 'clear' | 'resume',
  transition: number,
): Promise<void> => {
  const run = bridgeRun

  for (let attempt = 0; attempt < 50; attempt += 1) {
    if (!isCollecting || run !== bridgeRun || transition !== transitionRun) {
      return
    }

    const sessionId = await $.session.id()

    if (sessionId !== endedSessionId) {
      const event = reason === 'clear'
        ? { type: 'identity', sessionId, cwd: await $.session.cwd() }
        : await describe($, true)

      if (transition === transitionRun) {
        post(event)
        await saveWaiting($)
        await keepNote($)
      }

      return
    }

    await $.clock.sleep(100)
  }

  throw new Error(`/${reason} did not expose a replacement session ID within 5 seconds`)
}

// The session ended in this process for good. `/background` is one way: the
// conversation goes on in another Claude process, whose bridge can only bind
// the task once this one has let go of it. The bridge is told directly, since
// the engine gives an ending session little time and the pump may not get
// another turn.
const retire = async ($: EngineInterface): Promise<void> => {
  const url = endpoint

  if (url === undefined) {
    return
  }

  bridgeRun += 1
  isBridgeRunning = false
  isCollecting = false
  endpoint = undefined
  queue = []
  viewers = 0
  wake?.()
  await nameBridge($, undefined)

  try {
    await $.http.fetch(`${url}/mod/events`, {
      method: 'POST',
      headers: JSON_HEADERS,
      body: JSON.stringify({ events: [{ type: 'ended' }] }),
    })
  } catch (error) {
    $.ui.log(`legato: the bridge was not told the session ended: ${String(error)}`, { to: 'debug' })
  }
}

// The variables Legato gives a session, as this process holds them.
const readIdentity = async ($: EngineInterface): Promise<Identity> => {
  const held: [string, string | undefined][] = [
    ['LEGATO_TASK_ID', await $.env.get('LEGATO_TASK_ID')],
    ['LEGATO_EXECUTION_ID', await $.env.get('LEGATO_EXECUTION_ID')],
    ['LEGATO_BIN', await $.env.get('LEGATO_BIN')],
    ['LEGATO_SOCKET', await $.env.get('LEGATO_SOCKET')],
    ['LEGATO_CONFIG', await $.env.get('LEGATO_CONFIG')],
    ['LEGATO_HOME', await $.env.get('LEGATO_HOME')],
    ['LEGATO_TASK_EPHEMERAL', await $.env.get('LEGATO_TASK_EPHEMERAL')],
    ['LEGATO_AGENT_ROLE', await $.env.get('LEGATO_AGENT_ROLE')],
    ['LEGATO_PARENT_TASK_ID', await $.env.get('LEGATO_PARENT_TASK_ID')],
    ['LEGATO_SUBTASK_ID', await $.env.get('LEGATO_SUBTASK_ID')],
    ['LEGATO_ROLE_PROMPT_FILE', await $.env.get('LEGATO_ROLE_PROMPT_FILE')],
    ['LEGATO_BRIEF_FILE', await $.env.get('LEGATO_BRIEF_FILE')],
    ['LEGATO_WORKFLOW_RUN_ID', await $.env.get('LEGATO_WORKFLOW_RUN_ID')],
    ['LEGATO_WORKFLOW_STEP_ID', await $.env.get('LEGATO_WORKFLOW_STEP_ID')],
    ['LEGATO_WORKFLOW_ATTEMPT_ID', await $.env.get('LEGATO_WORKFLOW_ATTEMPT_ID')],
    ['XDG_RUNTIME_DIR', await $.env.get('XDG_RUNTIME_DIR')],
  ]

  return Object.fromEntries(
    held.filter((pair): pair is [string, string] => pair[1] !== undefined && pair[1] !== ''),
  )
}

// Makes this process the session of `env`'s task: the hooks and tools it
// starts from here on read these. A variable the task does not have is
// unset, so nothing of another task's is left behind.
const writeIdentity = async ($: EngineInterface, env: Identity): Promise<void> => {
  await $.env.set('LEGATO_TASK_ID', env.LEGATO_TASK_ID)
  await $.env.set('LEGATO_EXECUTION_ID', env.LEGATO_EXECUTION_ID)
  await $.env.set('LEGATO_SOCKET', env.LEGATO_SOCKET)
  await $.env.set('LEGATO_TASK_EPHEMERAL', env.LEGATO_TASK_EPHEMERAL)
  await $.env.set('LEGATO_AGENT_ROLE', env.LEGATO_AGENT_ROLE)
  await $.env.set('LEGATO_PARENT_TASK_ID', env.LEGATO_PARENT_TASK_ID)
  await $.env.set('LEGATO_SUBTASK_ID', env.LEGATO_SUBTASK_ID)
  await $.env.set('LEGATO_ROLE_PROMPT_FILE', env.LEGATO_ROLE_PROMPT_FILE)
  await $.env.set('LEGATO_BRIEF_FILE', env.LEGATO_BRIEF_FILE)
  await $.env.set('LEGATO_WORKFLOW_RUN_ID', env.LEGATO_WORKFLOW_RUN_ID)
  await $.env.set('LEGATO_WORKFLOW_STEP_ID', env.LEGATO_WORKFLOW_STEP_ID)
  await $.env.set('LEGATO_WORKFLOW_ATTEMPT_ID', env.LEGATO_WORKFLOW_ATTEMPT_ID)

  // Which Legato it is: kept as inherited when the task's note has none.
  if (env.LEGATO_BIN !== undefined) {
    await $.env.set('LEGATO_BIN', env.LEGATO_BIN)
  }

  if (env.LEGATO_CONFIG !== undefined) {
    await $.env.set('LEGATO_CONFIG', env.LEGATO_CONFIG)
  }

  if (env.LEGATO_HOME !== undefined) {
    await $.env.set('LEGATO_HOME', env.LEGATO_HOME)
  }

  if (env.XDG_RUNTIME_DIR !== undefined) {
    await $.env.set('XDG_RUNTIME_DIR', env.XDG_RUNTIME_DIR)
  }
}

const mark = (text: string): string => {
  let hash = 5381

  for (let at = 0; at < text.length; at += 1) {
    hash = ((hash * 33) ^ text.charCodeAt(at)) >>> 0
  }

  return hash.toString(36)
}

// The last messages of a conversation's first `count`, each as its role and
// a mark of its text.
const tailOf = (messages: readonly { role: string; text: string }[], count: number): string[] =>
  messages
    .slice(Math.max(0, count - TAIL_LENGTH), count)
    .map(message => `${message.role}:${mark(message.text)}`)

const isNote = (value: unknown): value is Note =>
  typeof value === 'object' &&
  value !== null &&
  typeof (value as Note).at === 'number' &&
  typeof (value as Note).env === 'object' &&
  (value as Note).env !== null

// Leaves a note of the task this session served, for the session that goes
// on with its conversation. `/background` starts that session in a process
// of Claude Code's daemon, which has the environment of whichever session
// first started the daemon, so it cannot know its task any other way.
const leaveNote = async ($: EngineInterface, endedSessionId: string): Promise<void> => {
  if (identity?.LEGATO_TASK_ID === undefined) {
    return
  }

  const [at, cwd, messages] = await Promise.all([
    $.clock.now(),
    $.session.cwd(),
    $.session.messages(),
  ])
  const note: Note = {
    at,
    cwd,
    count: messages.length,
    tail: tailOf(messages, messages.length),
    env: identity,
  }

  await $.store.set(`handover:${endedSessionId}`, note)

  // A background session that ends no longer holds the task.
  if (isBackground && notedSessionId !== undefined) {
    await $.store.delete(`session:${notedSessionId}`)
    notedSessionId = undefined
  }
}

// Whether a background session holds this launch of the task. The process
// it was sent from can stay on as a viewer of it, with the task's own
// variables; it must not take the task back when its session starts again.
const isHandedOver = async ($: EngineInterface, held: Identity): Promise<boolean> => {
  const now = await $.clock.now()

  for (const key of await $.store.keys()) {
    if (!key.startsWith('session:')) {
      continue
    }

    const note = await $.store.get(key)

    if (
      isNote(note) &&
      now - note.at <= NOTE_LIFETIME &&
      note.env.LEGATO_TASK_ID === held.LEGATO_TASK_ID &&
      note.env.LEGATO_EXECUTION_ID === held.LEGATO_EXECUTION_ID
    ) {
      return true
    }
  }

  return false
}

// The note of the conversation this session goes on with: left moments ago,
// in this directory, by a session whose messages are this one's first.
const claimNote = async ($: EngineInterface, sessionId: string): Promise<Note | undefined> => {
  const [now, cwd, messages, keys] = await Promise.all([
    $.clock.now(),
    $.session.cwd(),
    $.session.messages(),
    $.store.keys(),
  ])
  let found: { key: string; note: Note } | undefined

  for (const key of keys) {
    const isHandover = key.startsWith('handover:')

    if (!isHandover && !key.startsWith('session:')) {
      continue
    }

    const note = await $.store.get(key)

    // Notes nobody will read any more go as they are passed.
    if (!isNote(note) || now - note.at > (isHandover ? HANDOVER_WINDOW : NOTE_LIFETIME)) {
      await $.store.delete(key)
      continue
    }

    const count = note.count ?? 0
    const isThisConversation =
      isHandover &&
      note.cwd === cwd &&
      count > 0 &&
      messages.length >= count &&
      tailOf(messages, count).join('|') === (note.tail ?? []).join('|')

    if (isThisConversation && (found === undefined || note.at > found.note.at)) {
      found = { key, note }
    }
  }

  if (found === undefined) {
    return undefined
  }

  await $.store.set(`session:${sessionId}`, { at: now, env: found.note.env })
  await $.store.delete(found.key)
  await loadWaiting($, found.key.slice('handover:'.length))

  return found.note
}

// Which task a background session serves. Never the one in its environment,
// which is another session's: the note it took over, or none.
const adopt = async ($: EngineInterface): Promise<Identity | undefined> => {
  const sessionId = await $.session.id()
  const own = await $.store.get(`session:${sessionId}`)
  let note = isNote(own) ? own : undefined

  if (
    note === undefined && isBridgeRunning && identity !== undefined && notedSessionId !== undefined
  ) {
    // This process kept its bridge across /clear or /resume; its task did not change.
    await keepNote($)
    note = { at: notedAt, env: identity }
  }

  // The session that ended writes its note as this one starts.
  for (let attempt = 0; note === undefined && attempt < 10; attempt += 1) {
    if (attempt > 0) {
      await $.clock.sleep(200)
    }

    note = await claimNote($, sessionId)
  }

  await writeIdentity($, note?.env ?? {})

  if (note !== undefined) {
    notedSessionId = sessionId
    notedAt = await $.clock.now()
  }

  return note?.env
}

// A background session's note is under its session's name, and a `/clear`
// or a resume gives the session another: the note follows it, so a worker
// the daemon starts again still finds its task. A session that keeps working
// keeps its note from running out.
const keepNote = async ($: EngineInterface): Promise<void> => {
  if (!isBackground || identity === undefined) {
    return
  }

  const [sessionId, now] = await Promise.all([$.session.id(), $.clock.now()])

  if (sessionId === notedSessionId && now - notedAt < NOTE_REFRESH) {
    return
  }

  if (notedSessionId !== undefined && notedSessionId !== sessionId) {
    await $.store.delete(`session:${notedSessionId}`)
  }

  notedSessionId = sessionId
  notedAt = now
  await $.store.set(`session:${sessionId}`, { at: now, env: identity })
}

const report =
  ($: EngineInterface, what: string) =>
  (error: unknown): void => {
    $.ui.log(`legato: ${what} failed: ${String(error)}`, { to: 'debug' })
  }

// A failure logged as report logs it, with the fallback given in its place: a
// hook must never fail the session over what it could not read.
const recover =
  <T>($: EngineInterface, what: string, fallback: T) =>
  (error: unknown): T => {
    report($, what)(error)

    return fallback
  }

// The session would not take these messages: Legato is told, by the words
// sent, so the person sees them as not sent and can send them again.
const notSent =
  ($: EngineInterface, texts: readonly string[], what: string) =>
  (error: unknown): void => {
    report($, what)(error)

    for (const text of texts) {
      post({ type: 'message_failed', text, error: error instanceof Error ? error.message : String(error) })
    }
  }

const shownWaiting = (): string[] => waiting.map(text => cap(text, WAITING_TEXT_LIMIT))

type Waiting = { at: number; texts: string[] }

const isWaiting = (value: unknown): value is Waiting =>
  typeof value === 'object' &&
  value !== null &&
  typeof (value as Waiting).at === 'number' &&
  Array.isArray((value as Waiting).texts) &&
  (value as Waiting).texts.every(text => typeof text === 'string')

// Writes what waits under the session's name, which a /clear changes. One write
// at a time, each of the list as it is by then.
const saveWaiting = ($: EngineInterface): Promise<void> => {
  waitingChain = waitingChain
    .then(async () => {
      const key = `waiting:${await $.session.id()}`
      const former = waitingKey

      if (waiting.length > 0) {
        waitingKey = key
        await $.store.set(key, { at: await $.clock.now(), texts: waiting })
      } else {
        waitingKey = undefined
      }

      if (former !== undefined && former !== waitingKey) {
        await $.store.delete(former)
      }
    })
    // They still wait in this process; only a reload would lose them.
    .catch(report($, 'keeping the waiting messages'))

  return waitingChain
}

// Takes up what a session left waiting in the store: this one before the mod
// was loaded afresh, or the one whose conversation it goes on with.
const loadWaiting = async ($: EngineInterface, sessionId: string): Promise<void> => {
  const now = await $.clock.now()

  for (const key of await $.store.keys()) {
    if (!key.startsWith('waiting:')) {
      continue
    }

    const kept = await $.store.get(key)

    if (!isWaiting(kept) || now - kept.at > NOTE_LIFETIME) {
      await $.store.delete(key)
    } else if (key === `waiting:${sessionId}` && waitingKey !== key) {
      waitingKey = key
      waiting = [...kept.texts, ...waiting]
    }
  }
}

const waitingChanged = async ($: EngineInterface): Promise<void> => {
  post({ type: 'messages_held', held: shownWaiting() })
  await saveWaiting($)
}

// Keeps messages a stopped session refused. Those of a turn that ended were
// sent before any that wait already.
const hold = async ($: EngineInterface, texts: readonly string[], isOlder: boolean): Promise<void> => {
  waiting = isOlder ? [...texts, ...waiting] : [...waiting, ...texts]
  void retryWaiting($)
  await waitingChanged($)
}

const commandOf = async ($: EngineInterface, text: string): Promise<{ name: string; args: string } | undefined> => {
  const slash = /^\/([\w:.-]+)(?:\s+([\s\S]*))?$/.exec(text.trim())

  if (slash === null) {
    return undefined
  }

  const [, name = '', args = ''] = slash
  const commands = await $.command.list()

  return commands.some(command => command.name === name) ? { name, args } : undefined
}

// Gives the session a prompt, read as the person's words, or runs a command as
// typing it would. Answers why it was refused, undefined when it was not. It
// resolves when the prompt's turn starts, which may be a while.
const enter = async (
  $: EngineInterface,
  text: string,
  command?: { name: string; args: string },
): Promise<string | undefined> => {
  try {
    if (command !== undefined) {
      await $.command.run({ command: command.name, args: command.args })

      return undefined
    }

    // A hook may drop it, which is no rejection.
    const { drop } = await $.prompt.submit({ text, asUser: true })

    return drop === undefined ? undefined : `the session dropped it: ${drop}`
  } catch (error) {
    return error instanceof Error ? error.message : String(error)
  }
}

// Gives the session what waits, in order, once it takes messages again. The
// first starts a turn and the rest join it, as any message sent during a turn
// does; a command waits for the turn to end.
const release = async ($: EngineInterface): Promise<void> => {
  if (isReleasing) {
    return
  }

  isReleasing = true

  try {
    while (waiting.length > 0) {
      if (turnId !== undefined) {
        const command = waiting.findIndex(text => text.trim().startsWith('/'))
        const joining = waiting.slice(0, command < 0 ? waiting.length : command)

        if (joining.length > 0) {
          waiting = waiting.slice(joining.length)
          heldNotes.push(...joining)
          await waitingChanged($)
        }

        return
      }

      const [text = ''] = waiting
      const refusal = await enter($, text, await commandOf($, text))

      if (refusal?.includes(STOPPED)) {
        return
      }

      // Those of a turn that ended meanwhile may have gone before it.
      const at = waiting.indexOf(text)
      waiting = waiting.filter((_, index) => index !== at)
      await waitingChanged($)

      if (refusal !== undefined) {
        notSent($, [text], 'submitting a waiting message')(refusal)
      }
    }
  } finally {
    isReleasing = false
  }
}

const retryWaiting = async ($: EngineInterface): Promise<void> => {
  if (isRetrying) {
    return
  }

  isRetrying = true

  try {
    while (waiting.length > 0) {
      await $.clock.sleep(RETRY_DELAY)

      if (turnId === undefined) {
        await release($)
      }
    }
  } catch (error) {
    report($, 'trying the waiting messages again')(error)
  } finally {
    isRetrying = false
  }
}

// What waited for this session when it starts, or its mod is loaded afresh.
const takeUpWaiting = async ($: EngineInterface): Promise<void> => {
  await loadWaiting($, await $.session.id())

  if (waiting.length > 0) {
    void retryWaiting($)
    await saveWaiting($)
  }
}

// Has the bridge type the operator's message into the terminal, which is what
// ends the stop. The message box is emptied for it: a stopped turn can leave
// its prompt there. A dialog over the box would take the message as its answer.
const askToType = async ($: EngineInterface, text: string, id: string): Promise<void> => {
  const isFirst = asked.size === 0
  asked.set(id, text)

  const { text: draft } = await $.prompt.read()
  const { isFilled } = await $.prompt.fill({ text: '', mode: 'replace' })

  if (!isFilled) {
    asked.delete(id)
    notSent($, [text], 'emptying the message box')(
      'the agent\'s terminal shows something else than its message box: finish that there, then send the message again',
    )

    return
  }

  if (isFirst) {
    savedDraft = draft
  }

  post({ type: 'type_message', id, text })
}

// Puts back the draft once every message asked for is typed.
const restoreDraft = async ($: EngineInterface): Promise<void> => {
  const draft = savedDraft

  if (asked.size > 0 || draft === '') {
    return
  }

  savedDraft = ''

  if ((await $.prompt.read()).text === '') {
    await $.prompt.fill({ text: draft, mode: 'replace' })
  }
}

// The messages a prompt stood for were refused. A stopped session's wait, but
// one the operator wrote since goes in as typed; so does the operator's text
// that opens with a slash, unless a turn runs.
const refused = async (
  $: EngineInterface,
  texts: readonly string[],
  what: string,
  reason: string,
  from: { id?: string; isOlder?: boolean },
): Promise<void> => {
  const [text] = texts

  const isStopped = reason.includes(STOPPED)
  const isTypable = isStopped || (reason.includes(SLASHED) && turnId === undefined)

  if (from.id !== undefined && text !== undefined && isTypable) {
    await askToType($, text, from.id)
  } else if (!isStopped) {
    notSent($, texts, what)(reason)
  } else {
    await hold($, texts, from.isOlder === true)
  }
}

// A message of its own. Not awaited past what fixes its order: its turn may
// start much later.
const submit = async ($: EngineInterface, text: string, id: string | undefined): Promise<void> => {
  // Behind those that wait: an agent's messages keep their order.
  if (id === undefined && waiting.length > 0) {
    await hold($, [text], false)
    void release($).catch(report($, 'giving the session the waiting messages'))

    return
  }

  const command = await commandOf($, text)
  const what = command === undefined ? 'submitting a prompt' : `/${command.name}`

  void enter($, text, command)
    .then(reason => (reason === undefined ? undefined : refused($, [text], what, reason, { id })))
    .catch(notSent($, [text], what))
}

// A row the next model request reads, without starting a turn.
const appendRow = async ($: EngineInterface, text: string): Promise<void> => {
  const stored = await $.session.append({
    message: { type: 'user', content: [{ type: 'text', text }] },
  })

  if (stored.deny !== undefined) {
    throw new Error(stored.deny)
  }
}

// Notes the turn has not read become one prompt, read as the person's words.
const submitNotes = ($: EngineInterface, notes: readonly string[]): void => {
  if (notes.length > 0) {
    const what = 'submitting a queued message'

    // The stop came after them, the operator's too, so they wait.
    void enter($, notes.join('\n\n'))
      .then(reason => (reason === undefined ? undefined : refused($, notes, what, reason, { isOlder: true })))
      .catch(notSent($, notes, what))
  }
}

// Appends the held notes, one row each, in the order they were sent. One the
// engine refuses goes back to wait, with those after it, for the next tool
// call to end or the turn to.
const foldNotes = ($: EngineInterface): Promise<void> => {
  foldChain = foldChain.then(async () => {
    const notes = heldNotes
    heldNotes = []

    for (const [at, text] of notes.entries()) {
      try {
        await appendRow($, `${NOTE_FRAME}\n\n${text}`)
        foldedNotes.push(text)
      } catch (error) {
        report($, 'queueing a message')(error)

        const unread = notes.slice(at)

        if (turnId === undefined) {
          submitNotes($, unread)
        } else {
          heldNotes = [...unread, ...heldNotes]
        }

        return
      }
    }
  })

  return foldChain
}

// The engine's local estimate of the context: the breakdown /context
// draws, counted without a request, so it costs nothing.
const estimatedContext = async ($: EngineInterface): Promise<number | undefined> => {
  try {
    const { context } = await $.session.usage({ breakdown: 'summary' })

    return context.breakdown?.totalTokens
  } catch (error) {
    // Without it a compaction is reported without a size.
    report($, 'estimating the context')(error)

    return undefined
  }
}

// The session's own compaction, the one /compact makes, with the focus the
// person gave. It runs between turns only, which the bridge sees to; what
// comes of it is reported, as a skip or a refusal is.
//
// The engine's own count after a compaction is of the conversation alone:
// not the prompt and tools every request carries, nor the files it reads
// back in. So the size before is the last request's, and the size after is
// that less what the engine's estimate lost across the compaction, in which
// the parts that do not change cancel out. Without both estimates there is
// no size after, and the meter keeps its reading until the next request.
const compact = async ($: EngineInterface, instructions: string | undefined): Promise<void> => {
  const before = await contextOf($)
  const estimatedBefore = await estimatedContext($)
  post({ type: 'compaction_started' })

  try {
    const result = await $.session.compact(instructions === undefined ? {} : { instructions })

    if (result.skip !== undefined) {
      post({ type: 'compaction_failed', error: result.skip })

      return
    }

    const estimatedAfter = await estimatedContext($)
    const tokensBefore = before?.tokens ?? result.tokensBefore
    const tokensAfter =
      tokensBefore !== undefined && estimatedBefore !== undefined && estimatedAfter !== undefined
        ? Math.max(0, tokensBefore - Math.max(0, estimatedBefore - estimatedAfter))
        : undefined

    post({
      type: 'compaction_finished',
      tokensBefore,
      tokensAfter,
      context: tokensAfter === undefined || before === undefined ? undefined : { tokens: tokensAfter, window: before.window },
    })
  } catch (error) {
    post({ type: 'compaction_failed', error: error instanceof Error ? error.message : String(error) })
  }
}

const run = async ($: EngineInterface, command: Command): Promise<void> => {
  // Sent while a turn runs, as Legato knew it or as the session has it: it
  // waits to join that turn. A command waits behind the turn, as the engine
  // runs a plugin's prompt only once the session is idle.
  const isPrompt = command.type === 'submit' && !command.text.trim().startsWith('/')
  const isNote = (command.type === 'queue' || isPrompt) && turnId !== undefined
  // An agent's message never passes those that wait for the turn to end.
  const isBehind = waiting.length > 0 && (command.type === 'queue' || isPrompt) && command.id === undefined

  if (isNote && !isBehind) {
    heldNotes.push(command.text)
  } else if (command.type === 'submit' || command.type === 'queue') {
    await submit($, command.text, command.id)
  } else if (command.type === 'append') {
    await appendRow($, command.text)
  } else if (command.type === 'compact') {
    await compact($, command.instructions)
  } else if (command.type === 'typed') {
    asked.delete(command.id)
    await restoreDraft($)
  }
}

let announcedBridge: string | undefined

const startBridgePump = async ($: EngineInterface, url: string): Promise<void> => {
  if (announcedBridge === url) {
    return
  }

  const replacement = announcedBridge !== undefined
  announcedBridge = url
  endpoint = url
  isCollecting = true
  wake?.()
  await nameBridge($, url)

  if (replacement) {
    // The bridge asked to type these is gone, and with it its copy of them.
    // With no turn since, they were not typed.
    const untyped = [...asked.values()]
    asked.clear()
    await restoreDraft($)

    if (untyped.length > 0) {
      await hold($, untyped, false)
    }

    // Reserve the seed's sequence before awaiting the engine. Events queued
    // while it reads history must follow that seed, not precede it.
    queue = []
    eventSeq += 1
    const seq = eventSeq
    const seed = await describe($, false)

    if (endpoint !== url) {
      return
    }

    queue = [{ ...seed, seq }, ...queue]
  }

  await pump($, url)
}

const handle = ($: EngineInterface, line: string): void => {
  let command: Command

  try {
    command = JSON.parse(line) as Command
  } catch (error) {
    // The line is skipped; the bridge's next commands still reach the session.
    report($, 'reading a command from the bridge')(error)

    return
  }

  // The bridge is listening: what was held for it starts to drain.
  if (command.type === 'ready') {
    void startBridgePump($, command.url).catch(report($, 'reconnecting the bridge'))

    return
  }

  // These two never wait behind a message that is still being delivered.
  if (command.type === 'interrupt') {
    if (turnId !== undefined) {
      void $.turn.abort({ turnId }).catch(report($, 'interrupting the turn'))
    }

    return
  }

  if (command.type === 'viewers') {
    viewers = command.count

    return
  }

  if (command.type === 'model') {
    modelOverride = command.model ?? undefined

    return
  }

  if (command.type === 'effort') {
    effortOverride = command.effort ?? undefined

    return
  }

  // The rest run in the order the bridge wrote them: an attachment appended
  // before a prompt must be in the transcript before that prompt enters.
  commandChain = commandChain.then(() => run($, command).catch(report($, command.type)))
}

// The bridge lives exactly as long as this loop: the child is killed when
// the module unloads, and the loop ends when the child exits.
const runBridge = async ($: EngineInterface, taskId: string, env: Identity): Promise<void> => {
  const bin = env.LEGATO_BIN ?? 'legato'
  const executionId = env.LEGATO_EXECUTION_ID
  const argv = [bin, 'agent', 'bridge', taskId]

  if (executionId !== undefined && executionId !== '') {
    argv.push('--execution-id', executionId)
  }

  bridgeRun += 1
  announcedBridge = undefined

  const run = bridgeRun
  let buffered = ''

  try {
    // The task's own variables go to the child by name: in a background
    // session this process started with another task's.
    for await (const piece of $.process.spawn({ argv, env })) {
      if (run !== bridgeRun) {
        continue
      }

      if (piece.stream === 'stderr') {
        $.ui.log(`legato bridge: ${piece.text.trim()}`, { to: 'debug' })
        continue
      }

      // A piece ends wherever the child's write did, not at a line.
      buffered += piece.text

      for (let end = buffered.indexOf('\n'); end >= 0; end = buffered.indexOf('\n')) {
        const line = buffered.slice(0, end).trim()
        buffered = buffered.slice(end + 1)

        if (line !== '') {
          handle($, line)
        }
      }
    }
  } catch (error) {
    $.ui.log(`legato: the bridge did not run: ${String(error)}`, { to: 'debug' })
  }

  if (run !== bridgeRun) {
    return
  }

  isBridgeRunning = false
  isCollecting = false
  endpoint = undefined
  queue = []
  viewers = 0
  wake?.()
  await nameBridge($, undefined)
}

export const register: Register = on => {
  on('session.start', async ($, e, next) => {
    const started = await next(e)

    // A process that runs no bridge of its own forgets one it inherited: a
    // `claude -p` an agent runs gets its parent's variables and plugins, and
    // its hooks must not answer for the parent's session. A /clear or a
    // /resume keeps the bridge this process runs.
    if (!isBridgeRunning && (await $.env.get('LEGATO_CLAUDE_BRIDGE_URL')) !== undefined) {
      await nameBridge($, undefined)
    }

    isBackground = (await $.env.get('CLAUDE_CODE_SESSION_KIND')) === 'bg'

    const held = await readIdentity($)

    // Outside Legato. A background session is asked for its note whatever
    // it holds: its variables are the daemon's, not its own.
    if (!isBackground && held.LEGATO_TASK_ID === undefined) {
      return started
    }

    // A store that cannot be read is taken as no hand-over: the session serves its own task.
    if (!isBackground && (await isHandedOver($, held).catch(recover($, 'reading the hand-over notes', false)))) {
      return started
    }

    // A background session that cannot find its task runs outside Legato, as one with no note does.
    const env = isBackground ? await adopt($).catch(recover($, 'finding the background session\'s task', undefined)) : held
    const taskId = env?.LEGATO_TASK_ID

    if (env === undefined || taskId === undefined) {
      return started
    }

    identity = env

    // A headless run inside a Legato session (a script calling `claude -p`)
    // is not the session Legato launched and must not take its place.
    const isWanted =
      e.isInteractive || (await $.env.get('LEGATO_CLAUDE_BRIDGE_HEADLESS')) === '1'

    if (!isWanted) {
      return started
    }

    await takeUpWaiting($).catch(report($, 'reading the waiting messages'))

    const described = await describe($, true)
    transitionRun += 1

    if (isBridgeRunning) {
      // The process started another session under the bridge it already has.
      post(described)
    } else {
      queue = [numbered(described)]
      isCollecting = true
      isBridgeRunning = true
      void runBridge($, taskId, env)
    }

    return started
  })

  on('session.end', async ($, e, next) => {
    // Every other reason ends the session in this process.
    if (e.reason !== 'clear' && e.reason !== 'resume') {
      await leaveNote($, e.sessionId).catch(report($, 'leaving a hand-over note'))
      await retire($)
    } else {
      transitionRun += 1
      turnId = undefined
      heldNotes = []
      foldedNotes = []
      post({ type: 'reset' })
    }

    const transition = transitionRun
    const ended = await next(e)

    if (e.reason === 'clear' || e.reason === 'resume') {
      if (isCollecting) {
        void reportTransition($, e.sessionId, e.reason, transition).catch(report($, `reporting the /${e.reason} identity`))
      }
    }

    return ended
  })

  // The conversation's own rows, as stored. The hook only relays. What the
  // engine injects beside the conversation (reminders, listings, hook output)
  // is no part of what the panel shows and never leaves the session.
  //
  // Only the doors such rows come by: Claude Code's security mod passes the
  // engine's own doors (attachments, hook context, compaction, a Skill's
  // instructions) over every mod a person installs, and says so in the
  // session (LEG-684).
  on('session.append', { door: RELAYED_DOORS }, async ($, e, next) => {
    const stored = await next(e)
    const message = stored.message
    const isConversation = message?.type === 'user' || message?.type === 'assistant'

    if (isCollecting && message !== undefined && isConversation && message.role !== undefined) {
      post({
        type: 'row',
        uuid: stored.uuid,
        door: e.door,
        origin: e.origin,
        agentId: e.agentId,
        message: {
          type: message.type,
          role: message.role,
          isMeta: message.isMeta === true,
          name: message.name,
          content: (message.content as unknown as Block[])
            .map(slimBlock)
            .filter(block => block !== undefined),
        },
      })
    }

    return stored
  })

  on('turn.start', ($, e, next) => {
    turnId = e.turnId
    asked.clear()
    post({ type: 'turn_start', turnId: e.turnId })
    void release($).catch(report($, 'giving the turn the waiting messages'))

    return next(e)
  })

  on('turn.complete', async ($, e, next) => {
    const completed = await next(e)

    if (e.agentId !== undefined) {
      post({ type: 'turn_complete', turnId: e.turnId, reason: e.reason, agentId: e.agentId })

      return completed
    }

    turnId = undefined

    // The turn ended before any of its tool calls did after these were sent:
    // they are not in the conversation and the model never read them. They
    // become a prompt of their own, as a message typed during a turn does.
    // Notes already folded stay for the next request, which carries them.
    const unread = heldNotes
    heldNotes = []
    submitNotes($, unread)
    void release($).catch(report($, 'giving the session the waiting messages'))

    void keepNote($).catch(report($, 'keeping the session\'s note'))

    if (isCollecting) {
      const [model, context] = await Promise.all([
        $.session.model().catch(recover($, 'reading the model', undefined)),
        contextOf($),
      ])

      post({ type: 'model', model })
      post({ type: 'turn_complete', turnId: e.turnId, reason: e.reason, context })
    }

    return completed
  })

  // One model request of a turn. The session's requests go out with the
  // model and effort chosen in Legato, when one was; the reply and the
  // thinking before it are forwarded as they stream, every chunk passed on
  // exactly as it came.
  on('turn.step', async function* ($, e, next) {
    if (e.agentId !== undefined) {
      return yield* next(e)
    }

    // What the session would use on its own: the default the panel shows.
    post({ type: 'settings', effort: e.effort === undefined ? '' : String(e.effort) })

    const stream = next({
      ...e,
      model: modelOverride ?? e.model,
      effort: effortOverride ?? e.effort,
    })

    // Notes are folded only while a tool call's hooks hold the engine, before
    // it builds the request after them: this request carries every one folded
    // so far, and the panel shows them from here.
    for (const text of foldedNotes) {
      post({ type: 'user_note', text })
    }

    foldedNotes = []

    for await (const chunk of stream) {
      if ((chunk.kind === 'text' || chunk.kind === 'thinking') && chunk.text !== '') {
        post({
          type: chunk.kind === 'text' ? 'text_delta' : 'thinking_delta',
          turnId: e.turnId,
          step: e.index,
          index: chunk.index,
          text: chunk.text,
        })
      }

      yield chunk
    }

    const response = await stream.result

    // Each request moves the context figure; a long turn makes many.
    if (isCollecting) {
      post({ type: 'usage', context: await contextOf($) })
    }

    return response
  })

  // The end of one of the main loop's tool calls: the moment notes join the
  // turn. A subagent's calls end inside one of the main loop's, whose own end
  // comes before the main loop's next request.
  on('tool.call', async ($, e, next) => {
    const called = await next(e)

    if (e.agentId === undefined && heldNotes.length > 0) {
      await foldNotes($)
    }

    return called
  })

  on('agent.spawn', async ($, e, next) => {
    const spawned = await next(e)

    if (spawned.agentId !== undefined && e.parentAgentId === undefined) {
      post({
        type: 'agent_spawn',
        toolUseId: e.tool_use_id,
        agentId: spawned.agentId,
        description: e.description,
      })
    }

    return spawned
  })
}
