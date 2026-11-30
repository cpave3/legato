import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { OsEventTypeList, StartUpPageCreateResult, type EvenHubEvent } from "@evenrealities/even_hub_sdk"
import { BACKGROUND_POLL_MS, startGlance, type GlassesBridge, type LegatoClient, POLL_MS } from "./app"
import type { Agent, AgentsResult, Approval, Conversation, Instance, InstancesResult } from "./legato"
import { images, twoParts } from "./questions.fixtures"
import { screenOffMs } from "./settings"

const agent = (task_id: string, activity: string, title = ""): Agent => ({
  task_id,
  title,
  activity,
  status: "running",
  sandboxed: false,
  started_at: "2026-11-13T07:00:00Z",
})

type Page = {
  textObject?: { containerName?: string; content?: string }[]
  listObject?: { containerName?: string; itemContainer?: { itemName?: string[] } }[]
}

// A bridge that keeps what the app drew, as the glasses would show it.
function fakeBridge() {
  let shown = new Map<string, string | string[]>()
  let listener: ((e: EvenHubEvent) => void) | undefined
  const draw = (page: Page) => {
    shown = new Map()
    for (const t of page.textObject ?? []) shown.set(t.containerName!, t.content ?? "")
    for (const l of page.listObject ?? []) shown.set(l.containerName!, l.itemContainer?.itemName ?? [])
  }
  const bridge = {
    created: 0,
    rebuilt: 0,
    upgrades: 0,
    upgraded: [] as { name: string; content: string }[],
    exits: [] as number[],
    mic: [] as boolean[],
    createResult: StartUpPageCreateResult.success as StartUpPageCreateResult,
    async createStartUpPageContainer(page: Page) {
      if (bridge.createResult !== StartUpPageCreateResult.success) return bridge.createResult
      bridge.created++
      draw(page)
      return StartUpPageCreateResult.success
    },
    refuseRebuild: false,
    failUpgrades: 0,
    async rebuildPageContainer(page: Page) {
      if (bridge.refuseRebuild) return false
      bridge.rebuilt++
      draw(page)
      return true
    },
    async textContainerUpgrade(u: { containerName?: string; content?: string }) {
      if (bridge.failUpgrades > 0) {
        bridge.failUpgrades--
        throw new Error("bluetooth dropped")
      }
      bridge.upgrades++
      bridge.upgraded.push({ name: u.containerName!, content: u.content ?? "" })
      shown.set(u.containerName!, u.content ?? "")
      return true
    },
    micWorks: true,
    async audioControl(open: boolean) {
      bridge.mic.push(open)
      return open ? bridge.micWorks : true
    },
    device: { model: "g2", sn: "G2-1", status: { sn: "G2-1", batteryLevel: 82 } } as unknown,
    statusListener: undefined as ((s: unknown) => void) | undefined,
    async getDeviceInfo() {
      return bridge.device
    },
    onDeviceStatusChanged(cb: (s: unknown) => void) {
      bridge.statusListener = cb
      return () => (bridge.statusListener = undefined)
    },
    onEvenHubEvent(cb: (e: EvenHubEvent) => void) {
      listener = cb
      return () => (listener = undefined)
    },
    async shutDownPageContainer(mode?: number) {
      bridge.exits.push(mode ?? 0)
      return true
    },
    send(e: EvenHubEvent) {
      listener?.(e)
    },
    text(name: string) {
      return shown.get(name) as string | undefined
    },
    items() {
      return shown.get("agents") as string[] | undefined
    },
    feed() {
      return shown.get("feed") as string[] | undefined
    },
    legatos() {
      return shown.get("legatos") as string[] | undefined
    },
  }
  return bridge
}

const only: Instance = { id: "only", name: "Desk" }

function fakeLegato(...answers: AgentsResult[]) {
  const calls = {
    instances: 0,
    agents: 0,
    at: [] as string[],
    conversation: [] as string[],
    transcribe: [] as number[][],
    send: [] as [string, string][],
    reeve: [] as string[],
    limits: [] as (number | undefined)[],
    decide: [] as [string, string, string | undefined][],
    answer: [] as [string, Record<string, string[]>][],
  }
  let pending: Approval[] = []
  let listed: InstancesResult = { ok: true, instances: [only] }
  const conversation: Conversation = {
    task_id: "",
    status: "running",
    entries: [{ kind: "assistant", text: "Working on it." }],
    permission: null,
    question: null,
    context_used: 0,
    context_window: 0,
  }
  const client: LegatoClient = {
    instances: async () => {
      calls.instances++
      return listed
    },
    agents: async (instance) => {
      calls.at.push(instance)
      return answers[Math.min(calls.agents++, answers.length - 1)]
    },
    conversation: async (_instance, taskId, limit) => {
      calls.conversation.push(taskId)
      calls.limits.push(limit)
      // A copy, as each read over the phone link is: the app must read again to see a change.
      return { ok: true, conversation: structuredClone(taskId === "rv1" ? reeveConversation : conversation) }
    },
    transcribe: async (_instance, pcm) => {
      calls.transcribe.push([...pcm])
      return { ok: true, text: "Run the tests again." }
    },
    send: async (_instance, taskId, text) => {
      calls.send.push([taskId, text])
      return { ok: true }
    },
    reeve: async (_instance, text) => {
      calls.reeve.push(text)
      return { ok: true }
    },
    approvals: async () => ({ ok: true, approvals: pending }),
    decide: async (_instance, id, decision, option) => {
      calls.decide.push([id, decision, option])
      pending = pending.filter((a) => a.id !== id)
      return { ok: true }
    },
    answer: async (_instance, id, answers) => {
      calls.answer.push([id, answers])
      pending = pending.filter((a) => a.id !== id)
      return { ok: true }
    },
  }
  const reeveConversation: Conversation = { ...conversation, task_id: "rv1", entries: [] }
  return {
    client,
    calls,
    conversation,
    reeveConversation,
    list(next: InstancesResult) {
      listed = next
    },
    waiting(next: Approval[]) {
      pending = next
    },
  }
}

const click = { sysEvent: {} } as EvenHubEvent
const doubleClick = { sysEvent: { eventType: OsEventTypeList.DOUBLE_CLICK_EVENT } } as EvenHubEvent
const hold = { sysEvent: { eventType: OsEventTypeList.LONG_PRESS_EVENT } } as EvenHubEvent
const release = { sysEvent: { eventType: OsEventTypeList.LONG_PRESS_RELEASE_EVENT } } as EvenHubEvent
const pick = (index: number, name: string): EvenHubEvent => ({
  listEvent: { containerID: 3, containerName: "feed", currentSelectItemIndex: index, currentSelectItemName: name },
} as EvenHubEvent)
const select = (index: number, name: string): EvenHubEvent => ({
  listEvent: { containerID: 5, containerName: "agents", currentSelectItemIndex: index, currentSelectItemName: name },
} as EvenHubEvent)
const system = (eventType: OsEventTypeList): EvenHubEvent => ({ sysEvent: { eventType } }) as EvenHubEvent
const audio = (...bytes: number[]): EvenHubEvent => ({ audioEvent: { audioPcm: new Uint8Array(bytes) } }) as EvenHubEvent

const settle = () => vi.advanceTimersByTimeAsync(0)

const someAgents: AgentsResult = {
  ok: true,
  agents: [agent("RUN-1", "working", "Build"), agent("ASK-1", "waiting", "Approve"), agent("IDLE-1", "", "Rest")],
}

describe("startGlance", () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date(2026, 10, 13, 9, 5))
  })
  afterEach(() => vi.useRealTimers())

  it("draws the page once, then the active agents with the way to the idle ones", async () => {
    const bridge = fakeBridge()
    await startGlance(bridge as unknown as GlassesBridge, fakeLegato(someAgents).client)

    expect(bridge.created).toBe(1)
    expect(bridge.text("tab-active")).toBe("Active 2")
    expect(bridge.text("tab-idle")).toBe("Idle 1")
    expect(bridge.text("clock")).toMatch(/^ +09:05$/)
    expect(bridge.items()).toEqual(["◆ Reeve  asleep", "● needs you  ASK-1 Approve", "▶ running  RUN-1 Build", "Idle agents (1) →"])
  })

  it("goes to the idle tab from its item, back on a double tap, and asks to exit from the active tab", async () => {
    const bridge = fakeBridge()
    await startGlance(bridge as unknown as GlassesBridge, fakeLegato(someAgents).client)

    bridge.send(select(3, "Idle agents (1) →"))
    await settle()
    expect(bridge.items()).toEqual(["○ IDLE-1 Rest", "← Active agents (2)"])

    bridge.send(doubleClick)
    await settle()
    expect(bridge.items()?.[1]).toBe("● needs you  ASK-1 Approve")
    expect(bridge.exits).toEqual([])

    bridge.send(doubleClick)
    await settle()
    expect(bridge.exits).toEqual([1])
  })

  it("redraws the list only when its items change, and updates the clock in place", async () => {
    const changed: AgentsResult = { ok: true, agents: [agent("RUN-1", "waiting", "Build")] }
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents, someAgents, changed)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    const rebuilt = bridge.rebuilt

    vi.setSystemTime(new Date(2026, 10, 13, 9, 6))
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.rebuilt).toBe(rebuilt)
    expect(bridge.text("clock")?.trim()).toBe("09:06")

    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.rebuilt).toBe(rebuilt + 1)
    expect(bridge.items()).toEqual(["◆ Reeve  asleep", "● needs you  RUN-1 Build"])
  })

  it("shows beside the clock how old the list is once reads have failed for a minute", async () => {
    const bridge = fakeBridge()
    await startGlance(bridge as unknown as GlassesBridge, fakeLegato(someAgents, { ok: false, problem: "Can't reach Legato" }).client)

    await vi.advanceTimersByTimeAsync(55_000)
    expect(bridge.text("clock")?.trim()).toBe("09:05")
    await vi.advanceTimersByTimeAsync(5_000)
    expect(bridge.text("clock")).toMatch(/^ +1m · 09:05$/)
  })

  it("reads at once when switching to background mode and back", async () => {
    const changed: AgentsResult = { ok: true, agents: [agent("RUN-1", "working")] }
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents, changed, someAgents)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)

    bridge.send(hold)
    await settle()
    expect(legato.calls.agents).toBe(2)
    expect(bridge.text("alert")?.trim()).toBe("")

    bridge.send(hold)
    await settle()
    expect(legato.calls.agents).toBe(3)
    expect(bridge.items()?.[1]).toBe("● needs you  ASK-1 Approve")
  })

  it("keeps the last list and says why when a read fails", async () => {
    const bridge = fakeBridge()
    await startGlance(bridge as unknown as GlassesBridge, fakeLegato(someAgents, { ok: false, problem: "Can't reach Legato" }).client)

    await vi.advanceTimersByTimeAsync(POLL_MS)

    expect(bridge.text("status")).toBe("Can't reach Legato")
    expect(bridge.items()?.[1]).toBe("● needs you  ASK-1 Approve")
  })

  it("opens an agent on a tap: its state in a badge, its feed kept fresh, until a double tap goes back", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)

    bridge.send(select(1, "● needs you  ASK-1 Approve"))
    await settle()
    expect(bridge.text("badge")).toBe("● needs you")
    expect(bridge.text("title")).toBe("ASK-1 Approve")
    expect(bridge.feed()).toEqual(["Agent: Working on it."])
    expect(legato.calls.conversation).toEqual(["ASK-1"])

    legato.conversation.entries.push({ kind: "assistant", text: "Done." })
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.feed()).toEqual(["Agent: Done.", "Agent: Working on it."])

    bridge.send(doubleClick)
    await settle()
    expect(bridge.items()?.[1]).toBe("● needs you  ASK-1 Approve")
    expect(bridge.exits).toEqual([])
  })

  it("opens one entry of the feed in full on a tap, and goes back to the feed on a double tap", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    legato.conversation.entries.push({ kind: "tool", text: "Run the tests", tool: "Bash", command: "pnpm test", state: "failed" })
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()

    bridge.send(pick(0, "▲ Bash: Run the tests"))
    await settle()
    expect(bridge.text("body")).toBe("Bash (failed)\n\nRun the tests\n\npnpm test")
    expect(bridge.text("badge")).toBe("▶ running")

    bridge.send(doubleClick)
    await settle()
    expect(bridge.feed()).toEqual(["▲ Bash: Run the tests", "Agent: Working on it."])
  })

  it("dictates from an opened entry too", async () => {
    const bridge = fakeBridge()
    await startGlance(bridge as unknown as GlassesBridge, fakeLegato(someAgents).client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()
    bridge.send(pick(0, "Agent: Working on it."))
    await settle()

    bridge.send(hold)
    await settle()

    expect(bridge.mic).toEqual([true])
    expect(bridge.text("badge")).toBe("● Listening")
  })

  it("takes a dictated message: listens while held, transcribes on release, shows it, and sends it on a tap", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()

    bridge.send(hold)
    await settle()
    expect(bridge.mic).toEqual([true])
    expect(bridge.text("badge")).toBe("● Listening")

    bridge.send(audio(1, 2))
    bridge.send(audio(3))
    await vi.advanceTimersByTimeAsync(2000)
    expect(bridge.text("body")).toContain("0:02")

    bridge.send(release)
    await settle()
    expect(bridge.mic).toEqual([true, false])
    expect(legato.calls.transcribe).toEqual([[1, 2, 3]])
    expect(bridge.text("body")).toBe("“Run the tests again.”")
    expect(legato.calls.send).toEqual([])

    bridge.send(click)
    await settle()
    expect(legato.calls.send).toEqual([["RUN-1", "Run the tests again."]])
    expect(bridge.text("body")).toBe("Sent to RUN-1.")

    await vi.advanceTimersByTimeAsync(1500)
    expect(bridge.feed()).toEqual(["Agent: Working on it."])
  })

  it("keeps a message the agent was too busy for, and sends it again on a tap", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    const answers = [{ ok: false as const, problem: "The agent is busy. Try again when it stops." }, { ok: true as const }]
    legato.client.send = async (_instance, taskId, text) => {
      legato.calls.send.push([taskId, text])
      return answers.shift()!
    }
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()
    bridge.send(hold)
    await settle()
    bridge.send(audio(1))
    bridge.send(release)
    await settle()

    bridge.send(click)
    await settle()
    expect(bridge.text("body")).toBe("The agent is busy. Try again when it stops.\n\n“Run the tests again.”")
    expect(bridge.mic).toEqual([true, false])

    bridge.send(click)
    await settle()
    expect(legato.calls.send).toEqual([
      ["RUN-1", "Run the tests again."],
      ["RUN-1", "Run the tests again."],
    ])
    expect(bridge.text("body")).toBe("Sent to RUN-1.")
  })

  it("cancels a message on a double tap, closing the microphone, and sends nothing", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()

    bridge.send(hold)
    await settle()
    bridge.send(audio(1))
    bridge.send(doubleClick)
    await settle()

    expect(bridge.mic).toEqual([true, false])
    expect(legato.calls.transcribe).toEqual([])
    expect(bridge.feed()).toEqual(["Agent: Working on it."])
  })

  it("says it heard nothing when no sound came, without asking Legato", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()

    bridge.send(hold)
    await settle()
    bridge.send(release)
    await settle()

    expect(legato.calls.transcribe).toEqual([])
    expect(bridge.text("body")).toBe("Heard nothing.")
  })

  it("stops listening on its own after a minute", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()
    bridge.send(hold)
    await settle()
    bridge.send(audio(9))

    await vi.advanceTimersByTimeAsync(60_000)

    expect(bridge.mic).toEqual([true, false])
    expect(legato.calls.transcribe).toEqual([[9]])
  })

  it("keeps no more than a minute of sound, however fast it comes", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()
    bridge.send(hold)
    await settle()
    const chunk = new Uint8Array(3200).fill(1)
    for (let i = 0; i < 700; i++) bridge.send({ audioEvent: { audioPcm: chunk } } as EvenHubEvent)
    bridge.send(release)
    await settle()

    expect(legato.calls.transcribe[0]).toHaveLength(60 * 16_000 * 2)
  })

  it("reads less often while the app is out of the foreground (the screen off), and at once when it is back", async () => {
    const changed: AgentsResult = { ok: true, agents: [agent("RUN-1", "idle")] }
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents, someAgents, changed)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)

    bridge.send(system(OsEventTypeList.FOREGROUND_EXIT_EVENT))
    await vi.advanceTimersByTimeAsync(BACKGROUND_POLL_MS - 1)
    expect(legato.calls.agents).toBe(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(legato.calls.agents).toBe(2)

    bridge.send(system(OsEventTypeList.FOREGROUND_ENTER_EVENT))
    await settle()
    expect(legato.calls.agents).toBe(3)
    expect(bridge.items()).toEqual(["◆ Reeve  asleep", "Nothing running.", "Idle agents (1) →"])
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(legato.calls.agents).toBe(4)
  })

  it("reads while the screen is off as often as the phone page says, or not at all when it is off", async () => {
    let every: number | undefined = 60_000
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    await startGlance(bridge as unknown as GlassesBridge, legato.client, { screenOffReadMs: () => every })

    bridge.send(system(OsEventTypeList.FOREGROUND_EXIT_EVENT))
    await vi.advanceTimersByTimeAsync(59_999)
    expect(legato.calls.agents).toBe(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(legato.calls.agents).toBe(2)

    // Switched off: the read already set still comes, then none.
    every = undefined
    await vi.advanceTimersByTimeAsync(60_000)
    expect(legato.calls.agents).toBe(3)
    await vi.advanceTimersByTimeAsync(10 * 60_000)
    expect(legato.calls.agents).toBe(3)

    bridge.send(system(OsEventTypeList.FOREGROUND_ENTER_EVENT))
    await settle()
    expect(legato.calls.agents).toBe(4)
  })

  // On real glasses waking the screen sends nothing: the first sign the
  // operator is looking again is a press, or a scroll.
  it("takes a press after the screen was off for the operator looking again: reads at once, then every POLL_MS", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()
    const read = legato.calls.conversation.length

    bridge.send(system(OsEventTypeList.FOREGROUND_EXIT_EVENT))
    await vi.advanceTimersByTimeAsync(45_000)
    expect(legato.calls.conversation.length).toBe(read + 1)

    bridge.send({ listEvent: { containerID: 3, containerName: "feed", eventType: OsEventTypeList.SCROLL_BOTTOM_EVENT } } as EvenHubEvent)
    await settle()
    expect(legato.calls.conversation.length).toBe(read + 2)

    legato.conversation.entries.push({ kind: "assistant", text: "Done." })
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(legato.calls.conversation.length).toBe(read + 3)
    expect(bridge.feed()?.[0]).toBe("Agent: Done.")
  })

  it("takes a press for the screen being on even when screen-off reads are off", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    await startGlance(bridge as unknown as GlassesBridge, legato.client, { screenOffReadMs: () => undefined })

    bridge.send(system(OsEventTypeList.FOREGROUND_EXIT_EVENT))
    await vi.advanceTimersByTimeAsync(10 * 60_000)
    expect(legato.calls.agents).toBe(1)

    bridge.send(select(3, "Idle agents (1) →"))
    await settle()
    expect(legato.calls.agents).toBe(2)
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(legato.calls.agents).toBe(3)
  })

  it("reads the agents, the approvals and the open feed at once, so one slow call does not hold back the rest", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()
    const slow = <A extends unknown[], R>(f: (...a: A) => Promise<R>) => async (...a: A) => {
      await new Promise((done) => setTimeout(done, 4000))
      return f(...a)
    }
    legato.client.agents = slow(legato.client.agents)
    legato.client.approvals = slow(legato.client.approvals)
    legato.client.conversation = slow(legato.client.conversation)

    legato.conversation.entries.push({ kind: "assistant", text: "Done." })
    await vi.advanceTimersByTimeAsync(POLL_MS + 4000)
    expect(bridge.feed()?.[0]).toBe("Agent: Done.")
  })

  it("keeps an agent's feed when a read fails, saying why, and how old it is once a minute old", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()
    legato.client.conversation = async () => ({ ok: false, problem: "Can't reach Legato" })

    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.feed()).toEqual(["Agent: Working on it."])
    expect(bridge.text("title")).toBe("RUN-1 ▲ Can't reach Legato")

    await vi.advanceTimersByTimeAsync(60_000)
    expect(bridge.text("title")).toBe("RUN-1 ▲ Can't reach Legato · 1m")
  })

  it("shows on an open entry how old the feed is, even with no read since", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    await startGlance(bridge as unknown as GlassesBridge, legato.client, { screenOffReadMs: () => undefined })
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()
    bridge.send(pick(0, "Agent: Working on it."))
    await settle()

    bridge.send(system(OsEventTypeList.FOREGROUND_EXIT_EVENT))
    await vi.advanceTimersByTimeAsync(2 * 60_000)
    expect(bridge.text("title")).toBe("RUN-1 Build · 2m")
  })

  it("reads the feed again on the way back from an entry", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()
    bridge.send(pick(0, "Agent: Working on it."))
    await settle()

    // A new answer, not the one the feed was drawn from changed under it.
    const done: Conversation = { ...legato.conversation, entries: [...legato.conversation.entries, { kind: "assistant", text: "Done." }] }
    legato.client.conversation = async () => ({ ok: true, conversation: done })
    bridge.send(doubleClick)
    await settle()
    expect(bridge.feed()?.[0]).toBe("Agent: Done.")
  })

  it("does not read again on a press when the last read is recent", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)

    await vi.advanceTimersByTimeAsync(POLL_MS - 1000)
    bridge.send(select(3, "Idle agents (1) →"))
    await settle()
    expect(legato.calls.agents).toBe(1)
  })

  it("closes the microphone and drops the message when the app goes to the background while listening", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()
    bridge.send(hold)
    await settle()
    bridge.send(audio(1))

    bridge.send(system(OsEventTypeList.FOREGROUND_EXIT_EVENT))
    await settle()
    expect(bridge.mic).toEqual([true, false])

    bridge.send(system(OsEventTypeList.FOREGROUND_ENTER_EVENT))
    await settle()
    expect(bridge.feed()).toEqual(["Agent: Working on it."])
    expect(legato.calls.transcribe).toEqual([])
  })

  it("does not take a scroll of an agent's page for a tap", async () => {
    const bridge = fakeBridge()
    await startGlance(bridge as unknown as GlassesBridge, fakeLegato(someAgents).client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()

    bridge.send({ listEvent: { containerID: 3, containerName: "feed", eventType: OsEventTypeList.SCROLL_BOTTOM_EVENT } } as EvenHubEvent)
    bridge.send({ listEvent: { containerID: 3, containerName: "feed", eventType: OsEventTypeList.SCROLL_TOP_EVENT } } as EvenHubEvent)
    await settle()

    expect(bridge.mic).toEqual([])
  })

  it("says so when the microphone does not start, and tries again on a hold", async () => {
    const bridge = fakeBridge()
    bridge.micWorks = false
    await startGlance(bridge as unknown as GlassesBridge, fakeLegato(someAgents).client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()

    bridge.send(hold)
    await settle()
    expect(bridge.text("body")).toBe("The microphone didn't start.")

    bridge.micWorks = true
    bridge.send(hold)
    await settle()
    expect(bridge.text("badge")).toBe("● Listening")
  })

  it("shows why a transcription failed, and records again on a hold", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    legato.client.transcribe = async () => ({ ok: false, problem: "Transcription is off in Legato." })
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()
    bridge.send(hold)
    await settle()
    bridge.send(audio(1))
    bridge.send(release)
    await settle()

    expect(bridge.text("body")).toBe("Transcription is off in Legato.")
    bridge.send(hold)
    await settle()
    expect(bridge.mic).toEqual([true, false, true])
  })

  it("finds the chosen item by its index when the SDK gives no name", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)

    bridge.send(select(2, ""))
    await settle()

    expect(legato.calls.conversation).toEqual(["RUN-1"])
  })

  it("does not send a transcript the operator has not seen: a tap while transcribing is dropped", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    let finish: (r: { ok: true; text: string }) => void = () => {}
    legato.client.transcribe = () => new Promise((done) => (finish = done))
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()
    bridge.send(hold)
    await settle()
    bridge.send(audio(1))
    bridge.send(release)
    await settle()
    expect(bridge.text("body")).toBe("Transcribing…")

    bridge.send(click)
    await settle()
    finish({ ok: true, text: "delete the branch" })
    await settle()

    expect(bridge.text("body")).toBe("“delete the branch”")
    expect(legato.calls.send).toEqual([])
  })

  it("drops a message on a double tap while it is transcribing, at once, and never shows what comes back", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    let finish: (r: { ok: true; text: string }) => void = () => {}
    legato.client.transcribe = () => new Promise((done) => (finish = done))
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()
    bridge.send(hold)
    await settle()
    bridge.send(audio(1))
    bridge.send(release)
    await settle()
    expect(bridge.text("body")).toBe("Transcribing…")

    bridge.send(doubleClick)
    await settle()
    expect(bridge.feed()).toEqual(["Agent: Working on it."])

    finish({ ok: true, text: "delete the branch" })
    await settle()
    expect(bridge.feed()).toEqual(["Agent: Working on it."])
    expect(legato.calls.send).toEqual([])
  })

  it("keeps reading while a message is transcribing", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    legato.client.transcribe = () => new Promise(() => {})
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()
    bridge.send(hold)
    await settle()
    bridge.send(audio(1))
    bridge.send(release)
    await settle()
    const read = legato.calls.agents

    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(legato.calls.agents).toBe(read + 1)
  })

  it("opens the agent the operator chose even when a refresh re-sorted the list meanwhile", async () => {
    const bridge = fakeBridge()
    const before: AgentsResult = { ok: true, agents: [agent("A", "working", "Alpha"), agent("B", "working", "Beta")] }
    const after: AgentsResult = { ok: true, agents: [agent("A", "working", "Alpha"), agent("B", "waiting", "Beta")] }
    const legato = fakeLegato(before)
    let answer: (r: AgentsResult) => void = () => {}
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    legato.client.agents = () => new Promise((done) => (answer = done))

    await vi.advanceTimersByTimeAsync(POLL_MS)
    bridge.send(select(2, "▶ running  B Beta"))
    answer(after)
    await settle()

    expect(legato.calls.conversation).not.toContain("A")
  })

  it("keeps polling after a call to the glasses fails", async () => {
    const changed: AgentsResult = { ok: true, agents: [agent("RUN-1", "waiting", "Build")] }
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents, someAgents, changed)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)

    vi.setSystemTime(new Date(2026, 10, 13, 9, 6))
    bridge.failUpgrades = 1
    await vi.advanceTimersByTimeAsync(POLL_MS)
    await vi.advanceTimersByTimeAsync(POLL_MS)

    expect(legato.calls.agents).toBe(3)
    expect(bridge.items()).toEqual(["◆ Reeve  asleep", "● needs you  RUN-1 Build"])
  })

  it("starts on a redraw when the glasses refuse a first page, as after the app's page reloads", async () => {
    const bridge = fakeBridge()
    bridge.createResult = StartUpPageCreateResult.invalid
    await startGlance(bridge as unknown as GlassesBridge, fakeLegato(someAgents).client)

    expect(bridge.items()?.[1]).toBe("● needs you  ASK-1 Approve")
    bridge.send(hold)
    await settle()
    expect(bridge.text("alert")).toBe("● 1")
  })

  it("draws a page again when the glasses refused it", async () => {
    const changed: AgentsResult = { ok: true, agents: [agent("RUN-1", "waiting", "Build")] }
    const bridge = fakeBridge()
    await startGlance(bridge as unknown as GlassesBridge, fakeLegato(someAgents, changed).client)

    bridge.refuseRebuild = true
    await vi.advanceTimersByTimeAsync(POLL_MS)
    bridge.refuseRebuild = false
    await vi.advanceTimersByTimeAsync(POLL_MS)

    expect(bridge.items()).toEqual(["◆ Reeve  asleep", "● needs you  RUN-1 Build"])
  })
})

const theReeve = (activity: string): Agent => ({ ...agent("rv1", activity, "The Reeve"), reeve: true })
const withReeve = (activity: string): AgentsResult => ({ ok: true, agents: [...(someAgents.ok ? someAgents.agents : []), theReeve(activity)] })

describe("the Reeve on the glasses", () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date(2026, 10, 13, 9, 5))
  })
  afterEach(() => vi.useRealTimers())

  it("pins the Reeve first on the active tab, and opens its chat on a tap", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(withReeve(""))
    legato.reeveConversation.entries.push(
      { kind: "user", text: "[legato glasses] how many are working?" },
      { kind: "assistant", text: "One: RUN-1." },
    )
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    expect(bridge.items()?.[0]).toBe("◆ Reeve  ready")

    bridge.send(select(0, "◆ Reeve  ready"))
    await settle()

    expect(bridge.text("badge")).toBe("○ ready")
    expect(bridge.text("title")).toBe("Reeve · Desk")
    expect(bridge.text("asked")).toBe("You: how many are working?")
    expect(bridge.text("reply")).toBe("One: RUN-1.")
    expect(bridge.text("hint")?.trim()).toBe("Hold: talk · Tap: history · Double tap: back")
    expect(legato.calls.conversation).toEqual(["rv1"])
    expect(legato.calls.limits).toEqual([50])

    legato.reeveConversation.entries.push({ kind: "assistant", text: "Two now." })
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.text("reply")).toBe("One: RUN-1.\n\nTwo now.")

    bridge.send(doubleClick)
    await settle()
    expect(bridge.items()?.[0]).toBe("◆ Reeve  ready")
  })

  it("sends a dictated message to the Reeve, and shows it thinking until it replies", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(withReeve(""), withReeve("working"))
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(0, "◆ Reeve  ready"))
    await settle()

    bridge.send(hold)
    await settle()
    expect(bridge.text("badge")).toBe("● Listening")
    expect(bridge.text("body")).toContain("Speak to the Reeve.")
    bridge.send(audio(1, 2))
    bridge.send(release)
    await settle()
    expect(bridge.text("body")).toBe("“Run the tests again.”")

    bridge.send(click)
    await settle()
    expect(legato.calls.reeve).toEqual(["Run the tests again."])
    expect(legato.calls.send).toEqual([])
    expect(bridge.text("body")).toBe("Sent to the Reeve.")

    await vi.advanceTimersByTimeAsync(1500)
    expect(bridge.text("asked")).toBe("You: Run the tests again.")
    expect(bridge.text("reply")).toBe("Thinking…")

    legato.reeveConversation.entries.push(
      { kind: "user", text: "[legato glasses] Run the tests again." },
      { kind: "assistant", text: "Started them on RUN-1." },
    )
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.text("reply")).toBe("Started them on RUN-1.")
  })

  it("talks to a Reeve that is asleep, which the message wakes", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(0, "◆ Reeve  asleep"))
    await settle()
    expect(bridge.text("badge")).toBe("○ asleep")
    expect(bridge.text("reply")).toBe("The Reeve is asleep. Hold to talk and it wakes.")
    expect(legato.calls.conversation).toEqual([])

    bridge.send(hold)
    await settle()
    bridge.send(audio(1))
    bridge.send(release)
    await settle()
    bridge.send(click)
    await settle()

    expect(legato.calls.reeve).toEqual(["Run the tests again."])
  })

  it("opens the Reeve's whole conversation on a tap, and comes back to the chat on a double tap", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(withReeve(""))
    legato.reeveConversation.entries.push({ kind: "assistant", text: "Ready." })
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(0, "◆ Reeve  ready"))
    await settle()

    bridge.send(click)
    await settle()
    expect(bridge.feed()).toEqual(["Agent: Ready."])

    bridge.send(doubleClick)
    await settle()
    expect(bridge.text("reply")).toBe("Ready.")
  })

  it("keeps a message the Reeve could not take, and sends it again on a tap", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(withReeve(""))
    const answers = [{ ok: false as const, problem: "This Legato has no Reeve." }, { ok: true as const }]
    legato.client.reeve = async (_instance, text) => {
      legato.calls.reeve.push(text)
      return answers.shift()!
    }
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(0, "◆ Reeve  ready"))
    await settle()
    bridge.send(hold)
    await settle()
    bridge.send(audio(1))
    bridge.send(release)
    await settle()
    bridge.send(click)
    await settle()
    expect(bridge.text("badge")).toBe("▲ Not sent")

    bridge.send(click)
    await settle()
    expect(legato.calls.reeve).toEqual(["Run the tests again.", "Run the tests again."])
  })
})

describe("background mode", () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date(2026, 10, 13, 9, 5))
  })
  afterEach(() => vi.useRealTimers())

  it("folds the list into a row of counts across the top on a hold, kept fresh, and unfolds it on another", async () => {
    const changed: AgentsResult = { ok: true, agents: [agent("RUN-1", "waiting"), agent("ASK-1", "waiting")] }
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents, someAgents, changed)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    expect(bridge.text("hint")?.trim()).toBe("Tap: open · Hold: background · Double tap: exit")

    bridge.send(hold)
    await settle()
    expect(bridge.text("alert")).toBe("● 1")
    expect(bridge.text("counts")?.trim()).toBe("▶ 1  ○ 1  ·  G2 82%")
    expect(bridge.items()).toBeUndefined()

    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.text("alert")).toBe("● 2")
    expect(bridge.text("counts")?.trim()).toBe("G2 82%")

    bridge.send(click)
    bridge.send(doubleClick)
    await settle()
    expect(bridge.text("alert")).toBe("● 2")
    expect(bridge.exits).toEqual([])

    bridge.send(hold)
    await settle()
    expect(bridge.items()).toEqual(["◆ Reeve  asleep", "● needs you  RUN-1", "● needs you  ASK-1"])
  })
})

describe("clearing a box on the glasses", () => {
  beforeEach(() => vi.useFakeTimers())
  afterEach(() => vi.useRealTimers())

  it("sends a space, not an empty text, which the glasses ignore", async () => {
    const answered: AgentsResult = { ok: true, agents: [agent("RUN-1", "working"), agent("ASK-1", "working")] }
    const bridge = fakeBridge()
    await startGlance(bridge as unknown as GlassesBridge, fakeLegato(someAgents, someAgents, answered).client)
    bridge.send(hold)
    await settle()
    expect(bridge.text("alert")).toBe("● 1")

    await vi.advanceTimersByTimeAsync(POLL_MS)

    expect(bridge.upgraded.filter((u) => u.name === "alert").at(-1)).toEqual({ name: "alert", content: " " })
    expect(bridge.upgraded.some((u) => u.content === "")).toBe(false)
  })
})

describe("the glasses' battery in background mode", () => {
  beforeEach(() => vi.useFakeTimers())
  afterEach(() => vi.useRealTimers())

  it("shows the glasses' battery, and follows its changes", async () => {
    const bridge = fakeBridge()
    await startGlance(bridge as unknown as GlassesBridge, fakeLegato(someAgents).client)
    bridge.send(hold)
    await settle()
    expect(bridge.text("counts")?.trim()).toBe("▶ 1  ○ 1  ·  G2 82%")

    bridge.statusListener?.({ sn: "G2-1", batteryLevel: 15, isCharging: false })
    await settle()
    expect(bridge.text("alert")).toBe("● 1  ▲ G2 15%")
  })

  it("ignores another device's status, such as the ring's", async () => {
    const bridge = fakeBridge()
    await startGlance(bridge as unknown as GlassesBridge, fakeLegato(someAgents).client)
    bridge.send(hold)
    await settle()

    bridge.statusListener?.({ sn: "RING-1", batteryLevel: 5 })
    await settle()
    expect(bridge.text("counts")?.trim()).toBe("▶ 1  ○ 1  ·  G2 82%")
  })

  it("goes on without the battery when the Even app never answers for the device", async () => {
    const bridge = fakeBridge()
    bridge.getDeviceInfo = () => new Promise(() => {})
    await startGlance(bridge as unknown as GlassesBridge, fakeLegato(someAgents).client)
    await vi.advanceTimersByTimeAsync(5000)

    bridge.send(hold)
    await settle()
    expect(bridge.text("counts")?.trim()).toBe("▶ 1  ○ 1")
  })

  it("shows no battery when the Even app gives no glasses", async () => {
    const bridge = fakeBridge()
    bridge.device = null
    await startGlance(bridge as unknown as GlassesBridge, fakeLegato(someAgents).client)
    bridge.send(hold)
    await settle()
    expect(bridge.text("counts")?.trim()).toBe("▶ 1  ○ 1")
  })
})

const push: Approval = {
  id: "ap-1",
  source: "agent_permission",
  task_id: "ASK-1",
  title: "Bash: git push",
  summary: "git push origin main",
  options: [
    { id: "once", label: "Allow once", kind: "allow" },
    { id: "deny", label: "Deny", kind: "deny" },
  ],
}
const signedToken: Approval = { ...push, id: "ap-2", task_id: "RUN-1", source: "credential", title: "Use the GitHub token", signed: true }
const options = (bridge: ReturnType<typeof fakeBridge>) => bridge.text("options") as unknown as string[] | undefined
const choose = (index: number, name: string): EvenHubEvent =>
  ({ listEvent: { containerID: 4, containerName: "options", currentSelectItemIndex: index, currentSelectItemName: name } }) as EvenHubEvent

describe("approvals on the glasses", () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date(2026, 10, 13, 9, 5))
  })
  afterEach(() => vi.useRealTimers())

  async function openApprovals(waiting: Approval[]) {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    legato.waiting(waiting)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    expect(bridge.items()?.[1]).toBe(`● To approve (${waiting.length}) →`)
    bridge.send(select(1, `● To approve (${waiting.length}) →`))
    await settle()
    return { bridge, legato }
  }

  it("lists the approvals waiting, and allows one after a second tap confirms it", async () => {
    const { bridge, legato } = await openApprovals([push, signedToken])
    expect(bridge.text("badge")).toBe("● to approve")
    expect(bridge.feed()).toEqual(["● ASK-1 Bash: git push", "◇ RUN-1 Use the GitHub token"])

    bridge.send(pick(0, "● ASK-1 Bash: git push"))
    await settle()
    expect(bridge.text("badge")).toBe("● approve?")
    expect(bridge.text("body")).toBe("Bash: git push")
    expect(options(bridge)).toEqual(["Allow once", "Deny"])

    bridge.send(choose(0, "Allow once"))
    await settle()
    expect(bridge.text("badge")).toBe("Allow?")
    expect(legato.calls.decide).toEqual([])

    bridge.send(click)
    await settle()
    expect(legato.calls.decide).toEqual([["ap-1", "allow", "once"]])
    expect(bridge.text("badge")).toBe("Allowed")

    await vi.advanceTimersByTimeAsync(1500)
    expect(bridge.feed()).toEqual(["◇ RUN-1 Use the GitHub token"])
  })

  it("denies, and drops the choice on a double tap before it is confirmed", async () => {
    const { bridge, legato } = await openApprovals([push])
    bridge.send(pick(0, "● ASK-1 Bash: git push"))
    await settle()
    bridge.send(choose(1, "Deny"))
    await settle()
    expect(bridge.text("badge")).toBe("Deny?")

    bridge.send(doubleClick)
    await settle()
    expect(bridge.text("badge")).toBe("● approve?")
    expect(legato.calls.decide).toEqual([])

    bridge.send(choose(1, "Deny"))
    await settle()
    bridge.send(click)
    await settle()
    expect(legato.calls.decide).toEqual([["ap-1", "deny", "deny"]])
  })

  it("offers nothing to decide for one that must be signed", async () => {
    const { bridge, legato } = await openApprovals([signedToken])
    bridge.send(pick(0, "◇ RUN-1 Use the GitHub token"))
    await settle()

    expect(bridge.text("badge")).toBe("◇ signed")
    expect(options(bridge)).toBeUndefined()
    bridge.send(click)
    await settle()
    expect(legato.calls.decide).toEqual([])
  })

  it("does not take a tap made on the choice for a confirmation", async () => {
    const { bridge, legato } = await openApprovals([push])
    bridge.send(pick(0, "● ASK-1 Bash: git push"))
    await settle()

    bridge.send(choose(0, "Allow once"))
    bridge.send(click)
    await settle()

    expect(bridge.text("badge")).toBe("Allow?")
    expect(legato.calls.decide).toEqual([])
  })

  it("opens an agent's approval from the line of what it asks", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    legato.waiting([push])
    legato.conversation.status = "waiting_for_permission"
    legato.conversation.permission = { tool: "Bash", command: "git push" }
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "● needs you  ASK-1 Approve"))
    await settle()

    bridge.send(pick(0, "● Asks: Bash git push"))
    await settle()
    expect(bridge.text("badge")).toBe("● approve?")

    bridge.send(doubleClick)
    await settle()
    expect(bridge.feed()?.[0]).toBe("● Asks: Bash git push")
  })

  it("goes back when the approval is decided somewhere else meanwhile", async () => {
    const { bridge, legato } = await openApprovals([push])
    bridge.send(pick(0, "● ASK-1 Bash: git push"))
    await settle()

    legato.waiting([])
    await vi.advanceTimersByTimeAsync(POLL_MS)

    expect(bridge.feed()).toEqual(["Nothing waits for you."])
  })

  it("goes back from a choice not yet confirmed once the approval is decided somewhere else", async () => {
    const { bridge, legato } = await openApprovals([push])
    bridge.send(pick(0, "● ASK-1 Bash: git push"))
    await settle()
    bridge.send(choose(0, "Allow once"))
    await settle()
    expect(bridge.text("badge")).toBe("Allow?")

    legato.waiting([])
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.feed()).toEqual(["Nothing waits for you."])
  })

  it("leaves a failed decision once Legato no longer lists the approval", async () => {
    const { bridge, legato } = await openApprovals([push])
    legato.client.decide = async () => ({ ok: false, problem: "It was already decided somewhere else." })
    bridge.send(pick(0, "● ASK-1 Bash: git push"))
    await settle()
    bridge.send(choose(0, "Allow once"))
    await settle()
    bridge.send(click)
    await settle()
    expect(bridge.text("badge")).toBe("▲ Not decided")

    legato.waiting([])
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.feed()).toEqual(["Nothing waits for you."])
  })
})

describe("startGlance with several Legatos", () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date(2026, 10, 13, 9, 5))
  })
  afterEach(() => vi.useRealTimers())

  const desk: Instance = { id: "desk", name: "Desk" }
  const laptop: Instance = { id: "laptop", name: "Laptop" }
  const pickFrom = (index: number, name: string): EvenHubEvent =>
    ({ listEvent: { containerID: 5, containerName: "legatos", currentSelectItemIndex: index, currentSelectItemName: name } }) as EvenHubEvent

  async function started(...instances: Instance[]) {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    legato.list({ ok: true, instances })
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    return { bridge, legato }
  }

  it("opens the only Legato straight away, and exits from its active tab", async () => {
    const { bridge, legato } = await started(desk)

    expect(bridge.items()?.[1]).toBe("● needs you  ASK-1 Approve")
    expect(legato.calls.at).toEqual(["desk"])

    bridge.send(doubleClick)
    await settle()
    expect(bridge.exits).toEqual([1])
  })

  it("lists several to pick from, reading none of their agents yet", async () => {
    const { bridge, legato } = await started(desk, laptop)

    expect(bridge.legatos()).toEqual(["Desk", "Laptop"])
    expect(bridge.text("title")).toBe("Legato")
    expect(legato.calls.at).toEqual([])
  })

  it("opens the Legato tapped, and reads that one from then on", async () => {
    const { bridge, legato } = await started(desk, laptop)

    bridge.send(pickFrom(1, "Laptop"))
    await settle()
    expect(bridge.items()?.[1]).toBe("● needs you  ASK-1 Approve")
    expect(legato.calls.at).toEqual(["laptop"])

    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(legato.calls.at).toEqual(["laptop", "laptop"])
  })

  it("tells two Legatos of the same name apart by where they were in the list", async () => {
    const { bridge, legato } = await started({ id: "a", name: "Legato" }, { id: "b", name: "Legato" })

    bridge.send(pickFrom(1, "Legato"))
    await settle()

    expect(legato.calls.at).toEqual(["b"])
  })

  it("goes back to the picker on a double tap from the active tab, and exits from the picker", async () => {
    const { bridge } = await started(desk, laptop)
    bridge.send(pickFrom(0, "Desk"))
    await settle()

    bridge.send(doubleClick)
    await settle()
    expect(bridge.legatos()).toEqual(["Desk", "Laptop"])
    expect(bridge.exits).toEqual([])

    bridge.send(doubleClick)
    await settle()
    expect(bridge.exits).toEqual([1])
  })

  it("reads the list again while the picker is in front", async () => {
    const { bridge, legato } = await started(desk, laptop)
    legato.list({ ok: true, instances: [desk, laptop, { id: "studio", name: "Studio" }] })

    await vi.advanceTimersByTimeAsync(POLL_MS)

    expect(bridge.legatos()).toEqual(["Desk", "Laptop", "Studio"])
  })

  it("says to add a Legato in the Legato app when it has none", async () => {
    const { bridge } = await started()

    expect(bridge.legatos()).toEqual(["Add a Legato in the Legato app."])
  })

  it("shows the Legato app's problem in the picker's header", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    legato.list({ ok: false, problem: "Not paired with the Legato app" })
    await startGlance(bridge as unknown as GlassesBridge, legato.client)

    expect(bridge.text("status")).toBe("Not paired with the Legato app")
    expect(bridge.legatos()).toEqual(["No Legatos to show."])
  })

  it("goes back to the picker, saying why, when the open Legato is removed from the app", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents, { ok: false, problem: "That Legato is no longer in the app", gone: true })
    legato.list({ ok: true, instances: [desk, laptop] })
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(pickFrom(0, "Desk"))
    await settle()
    legato.list({ ok: true, instances: [laptop] })

    await vi.advanceTimersByTimeAsync(POLL_MS)

    expect(bridge.legatos()).toEqual(["Laptop"])
    expect(bridge.text("status")).toBe("That Legato is no longer in the app")
  })

  it("goes back to the picker when the open Legato is removed while an agent is open", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    legato.list({ ok: true, instances: [desk, laptop] })
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(pickFrom(0, "Desk"))
    await settle()
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()
    legato.client.agents = async () => ({ ok: false, problem: "That Legato is no longer in the app", gone: true })

    await vi.advanceTimersByTimeAsync(POLL_MS)

    expect(bridge.legatos()).toEqual(["Desk", "Laptop"])
    expect(bridge.text("status")).toBe("That Legato is no longer in the app")
  })

  it("opens the Legato tapped by its name when the list has moved under it", async () => {
    const { bridge, legato } = await started(desk, laptop)
    legato.list({ ok: true, instances: [laptop, desk] })
    const tap = pickFrom(0, "Desk")

    await vi.advanceTimersByTimeAsync(POLL_MS)
    bridge.send(tap)
    await settle()

    expect(legato.calls.at).toEqual(["desk"])
  })

  it("still opens the only Legato straight away when the first read failed, as before pairing", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    legato.list({ ok: false, problem: "Not paired with the Legato app" })
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    expect(bridge.legatos()).toEqual(["No Legatos to show."])

    legato.list({ ok: true, instances: [desk] })
    await vi.advanceTimersByTimeAsync(POLL_MS)

    expect(bridge.items()?.[1]).toBe("● needs you  ASK-1 Approve")
    bridge.send(doubleClick)
    await settle()
    expect(bridge.exits).toEqual([1])
  })
})


// LEG-663: a page left open shows what changes in Legato without a press.
describe("an open page kept live", () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date(2026, 10, 13, 9, 5))
  })
  afterEach(() => vi.useRealTimers())

  // What main.ts passes when the phone page has nothing saved.
  const byDefault = { screenOffReadMs: () => screenOffMs("5") }

  // Waking the screen sends nothing, so someone who only watches never tells
  // the app they are looking again.
  it("shows a new message on an agent's feed after the screen went off and woke, with no press", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    await startGlance(bridge as unknown as GlassesBridge, legato.client, byDefault)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()

    bridge.send(system(OsEventTypeList.FOREGROUND_EXIT_EVENT))
    await settle()
    legato.conversation.entries.push({ kind: "assistant", text: "Done." })
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.feed()?.[0]).toBe("Agent: Done.")
  })

  it("keeps the Reeve's chat and its history live after the screen went off", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(withReeve(""))
    legato.reeveConversation.entries.push({ kind: "assistant", text: "Ready." })
    await startGlance(bridge as unknown as GlassesBridge, legato.client, byDefault)
    bridge.send(select(0, "◆ Reeve  ready"))
    await settle()

    bridge.send(system(OsEventTypeList.FOREGROUND_EXIT_EVENT))
    await settle()
    legato.reeveConversation.entries.push({ kind: "user", text: "[legato glasses] And now?" }, { kind: "assistant", text: "Still ready." })
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.text("reply")).toBe("Still ready.")

    // Its history, opened with a press, then left to watch with the screen off.
    bridge.send(click)
    await settle()
    bridge.send(system(OsEventTypeList.FOREGROUND_EXIT_EVENT))
    await settle()
    legato.reeveConversation.entries.push({ kind: "assistant", text: "Later." })
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.feed()?.[0]).toBe("Agent: Later.")
  })

  it("says an agent that ended has ended, keeping its last feed, and its state again should it come back", async () => {
    const gone: AgentsResult = { ok: true, agents: [agent("ASK-1", "waiting", "Approve")] }
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents, gone, someAgents)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()
    expect(bridge.text("badge")).toBe("▶ running")
    const read = legato.client.conversation
    legato.client.conversation = async () => ({ ok: false, problem: "The agent is no longer running." })

    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.text("badge")).toBe("○ ended")
    expect(bridge.feed()).toEqual(["Agent: Working on it."])
    expect(bridge.text("title")).toBe("RUN-1 ▲ The agent is no longer running.")

    // Also on an entry opened from the feed.
    bridge.send(pick(0, "Agent: Working on it."))
    await settle()
    expect(bridge.text("badge")).toBe("○ ended")

    legato.client.conversation = read
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.text("badge")).toBe("▶ running")
  })

  it("follows a reply on an entry opened while it was being written, as it grows and once it is whole", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    legato.conversation.live = { reply: "Half a" }
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()
    bridge.send(pick(0, "Writing: Half a"))
    await settle()
    expect(bridge.text("body")).toBe("Agent, still writing\n\nHalf a")
    const rebuilt = bridge.rebuilt

    legato.conversation.live = { reply: "Half a reply" }
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.text("body")).toBe("Agent, still writing\n\nHalf a reply")

    legato.conversation.live = undefined
    legato.conversation.entries.push({ kind: "assistant", text: "Half a reply, now whole." })
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.text("body")).toBe("Agent\n\nHalf a reply, now whole.")
    // Changed in place, not drawn again.
    expect(bridge.rebuilt).toBe(rebuilt)
  })

  it("follows a tool call on an entry opened while it ran, to how it ended", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    const call = { kind: "tool", text: "Run the tests", tool: "Bash", command: "pnpm test", state: "running" }
    legato.conversation.entries.push(call)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()
    bridge.send(pick(0, "▶ Bash: Run the tests"))
    await settle()
    expect(bridge.text("body")).toBe("Bash (running)\n\nRun the tests\n\npnpm test")

    call.state = "done"
    legato.conversation.entries.push({ kind: "assistant", text: "All green." })
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.text("body")).toBe("Bash (done)\n\nRun the tests\n\npnpm test")
  })

  it("takes a gesture queued behind a read that left the opened entry as it was", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()
    bridge.send(pick(0, "Agent: Working on it."))
    await settle()

    // The next read is held, and a double tap made meanwhile waits behind it.
    const read = legato.client.conversation
    let answer: () => void = () => {}
    legato.client.conversation = (...args) => new Promise((done) => (answer = () => done(read(...args))))
    await vi.advanceTimersByTimeAsync(POLL_MS)
    bridge.send(doubleClick)
    await settle()
    answer()
    await settle()
    expect(bridge.feed()).toEqual(["Agent: Working on it."])
  })

  it("takes a gesture queued behind a read that slid the window under the opened entry", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    const reply = (i: number) => ({ kind: "assistant", text: `Reply ${i}.` })
    legato.conversation.entries = Array.from({ length: 20 }, (_, i) => reply(i))
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()
    bridge.send(pick(0, "Agent: Reply 19."))
    await settle()

    const read = legato.client.conversation
    let answer: () => void = () => {}
    legato.client.conversation = (...args) => new Promise((done) => (answer = () => done(read(...args))))
    legato.conversation.entries = Array.from({ length: 20 }, (_, i) => reply(i + 1))
    await vi.advanceTimersByTimeAsync(POLL_MS)
    bridge.send(doubleClick)
    await settle()
    answer()
    await settle()
    expect(bridge.feed()?.[0]).toBe("Agent: Reply 20.")
  })

  it("keeps an opened entry that left the window as it was, on every read after", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    const reply = (i: number) => ({ kind: "assistant", text: `Reply ${i}.` })
    legato.conversation.entries = Array.from({ length: 20 }, (_, i) => reply(i))
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()
    bridge.send(pick(19, "Agent: Reply 0."))
    await settle()

    legato.conversation.entries = Array.from({ length: 20 }, (_, i) => reply(i + 1))
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.text("body")).toBe("Agent\n\nReply 0.")
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.text("body")).toBe("Agent\n\nReply 0.")
  })

  it("follows an opened call as the conversation's window slides past one that reads the same", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    const call = (state: string) => ({ kind: "tool", text: "Run the tests", tool: "Bash", command: "pnpm test", state })
    const others = Array.from({ length: 18 }, (_, i) => ({ kind: "assistant", text: `Step ${i}.` }))
    legato.conversation.entries = [call("done"), ...others, call("running")]
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()
    bridge.send(pick(0, "▶ Bash: Run the tests"))
    await settle()

    legato.conversation.entries = [...others, call("done"), { kind: "assistant", text: "All green." }]
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.text("body")).toBe("Bash (done)\n\nRun the tests\n\npnpm test")
  })

  it("keeps an opened entry as it was once the conversation no longer has it", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    bridge.send(select(2, "▶ running  RUN-1 Build"))
    await settle()
    bridge.send(pick(0, "Agent: Working on it."))
    await settle()

    legato.conversation.entries = [{ kind: "assistant", text: "Something else." }]
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.text("body")).toBe("Agent\n\nWorking on it.")
  })
})

// A swipe on a text box that takes the touchpad and whose text fits it:
// down is SCROLL_BOTTOM, up is SCROLL_TOP (simulator 0.9.5).
const swipe = (way: "up" | "down", name = "option"): EvenHubEvent =>
  ({
    textEvent: {
      containerID: 4,
      containerName: name,
      eventType: way === "down" ? OsEventTypeList.SCROLL_BOTTOM_EVENT : OsEventTypeList.SCROLL_TOP_EVENT,
    },
  }) as EvenHubEvent

describe("questions on the glasses", () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date(2026, 10, 13, 9, 5))
  })
  afterEach(() => vi.useRealTimers())

  async function openQuestions(waiting: Approval[]) {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    legato.waiting(waiting)
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    const row = bridge.items()?.find((i) => i.startsWith("● Questions")) ?? ""
    bridge.send(select(1, row))
    await settle()
    return { bridge, legato }
  }
  const press = async (bridge: ReturnType<typeof fakeBridge>, ...events: EvenHubEvent[]) => {
    for (const e of events) {
      bridge.send(e)
      await settle()
    }
  }
  const option = (bridge: ReturnType<typeof fakeBridge>) => bridge.text("option")?.replace(/\s+/g, " ").trim()

  it("puts the questions in a row of their own above the approvals, which keep the permissions", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    legato.waiting([push, images, twoParts])
    await startGlance(bridge as unknown as GlassesBridge, legato.client)

    expect(bridge.items()?.slice(1, 3)).toEqual(["● Questions (3) →", "● To approve (1) →"])
    bridge.send(select(2, "● To approve (1) →"))
    await settle()
    expect(bridge.feed()).toEqual(["● ASK-1 Bash: git push"])
  })

  it("shows one question per screen, and a swipe moves between them, round from the last to the first", async () => {
    const { bridge } = await openQuestions([images, twoParts])
    expect(bridge.text("badge")).toBe("● question")
    expect(bridge.text("count")?.trim()).toBe("1 of 3")
    expect(bridge.text("question")).toBe("Where should Legato keep its copies of a plan's image files?")
    expect(bridge.text("facts")).toBe("Image files · 3 options or your own")

    await press(bridge, swipe("down", "question"))
    expect(bridge.text("count")?.trim()).toBe("2 of 3")
    expect(bridge.text("facts")).toBe("Polling · part 1 of 2 · 3 options or your own")
    await press(bridge, swipe("down", "question"), swipe("down", "question"))
    expect(bridge.text("count")?.trim()).toBe("1 of 3")
    await press(bridge, swipe("up", "question"))
    expect(bridge.text("count")?.trim()).toBe("3 of 3")
  })

  it("moves between questions and options by updating the text in place, without rebuilding the page", async () => {
    const { bridge } = await openQuestions([images, twoParts])
    const rebuilt = bridge.rebuilt
    await press(bridge, swipe("down", "question"), swipe("up", "question"))
    expect(bridge.rebuilt).toBe(rebuilt)

    await press(bridge, click)
    const options = bridge.rebuilt
    await press(bridge, swipe("down"), swipe("down"))
    expect(bridge.rebuilt).toBe(options)
  })

  it("answers a single choice: one option per screen, a tap chooses, a second tap sends, then the next question", async () => {
    const { bridge, legato } = await openQuestions([images, twoParts])
    await press(bridge, click)
    expect(bridge.text("badge")).toBe("● answer?")
    expect(bridge.text("ask")).toBe("Where should Legato keep its copies of a plan's image files?")
    expect(option(bridge)).toBe("★ Beside the plan 1/4")
    expect(bridge.text("description")).toBe("In the plan's own folder, so the files move and are removed with it.")

    await press(bridge, swipe("down"))
    expect(option(bridge)).toBe("In a shared cache 2/4")
    await press(bridge, swipe("up"), swipe("up"))
    expect(option(bridge)).toBe("Your own answer… 4/4")
    await press(bridge, swipe("down"), swipe("down"))
    expect(option(bridge)).toBe("In a shared cache 2/4")

    await press(bridge, click)
    expect(bridge.text("badge")).toBe("Send?")
    expect(bridge.text("body")).toBe("In a shared cache\n\nWhere should Legato keep its copies of a plan's image files?")
    expect(legato.calls.answer).toEqual([])

    await press(bridge, click)
    expect(legato.calls.answer).toEqual([["ap-q1", { q1: ["In a shared cache"] }]])
    expect(bridge.text("badge")).toBe("Sent")
    expect(bridge.text("body")).toBe("Answered LEG-157.\n\nNext, LEG-163 asks: How often should the glasses read Legato while the screen is on?")

    await vi.advanceTimersByTimeAsync(1500)
    expect(bridge.text("badge")).toBe("● question")
    expect(bridge.text("count")?.trim()).toBe("1 of 2")
    expect(bridge.text("facts")).toBe("Polling · part 1 of 2 · 3 options or your own")
  })

  it("goes back to where it came from once no question is left", async () => {
    const { bridge } = await openQuestions([images])
    await press(bridge, click, click, click)
    expect(bridge.text("badge")).toBe("Sent")
    await vi.advanceTimersByTimeAsync(1500)
    expect(bridge.items()?.[1]).toBe("● needs you  ASK-1 Approve")
  })

  it("answers a request of two parts: each on its own card, ticks for choose any, Done, then both sent together", async () => {
    const { bridge, legato } = await openQuestions([twoParts])
    await press(bridge, click, click)
    // Part 1 chosen: on to part 2's card.
    expect(bridge.text("badge")).toBe("● question")
    expect(bridge.text("facts")).toBe("Background · part 2 of 2 · 4 options or your own · choose any")

    await press(bridge, click)
    expect(bridge.text("badge")).toBe("● choose any")
    expect(option(bridge)).toBe("□ Who needs you 1/6")
    await press(bridge, click)
    expect(option(bridge)).toBe("■ Who needs you 1/6")
    await press(bridge, swipe("down"), click)
    expect(option(bridge)).toBe("■ Agent counts 2/6")

    // Done, the last card, is one swipe up from the first.
    await press(bridge, swipe("up"), swipe("up"))
    expect(option(bridge)).toBe("Done · 2 ticked 6/6")
    expect(bridge.text("description")).toBe("Who needs you, Agent counts")
    await press(bridge, click)
    expect(bridge.text("badge")).toBe("Send?")
    expect(bridge.text("body")).toBe("Polling: Every 5 seconds\nBackground: Who needs you, Agent counts\n\nBoth answers go to LEG-163 together.")

    await press(bridge, click)
    expect(legato.calls.answer).toEqual([["ap-q2", { poll: ["Every 5 seconds"], bg: ["Who needs you", "Agent counts"] }]])
  })

  it("takes no tap on Done while nothing is ticked", async () => {
    const { bridge, legato } = await openQuestions([twoParts])
    await press(bridge, click, click, click, swipe("up"))
    expect(option(bridge)).toBe("Done · none ticked 6/6")
    await press(bridge, click)
    expect(option(bridge)).toBe("Done · none ticked 6/6")
    expect(legato.calls.answer).toEqual([])
  })

  it("keeps an answer while the operator swipes to other questions, and shows it on the card", async () => {
    const { bridge } = await openQuestions([twoParts, images])
    await press(bridge, click, click)
    expect(bridge.text("facts")).toContain("part 2 of 2")
    await press(bridge, swipe("up", "question"))
    expect(bridge.text("facts")).toBe("Polling · part 1 of 2 · your answer: Every 5 seconds")
    await press(bridge, click)
    expect(option(bridge)).toBe("● Every 5 seconds 1/4")
  })

  it("takes the operator's own answer by dictation on the last card, and sends the words in place of an option", async () => {
    const { bridge, legato } = await openQuestions([images])
    await press(bridge, click)
    // A hold on an option does nothing.
    await press(bridge, hold)
    expect(bridge.mic).toEqual([])

    await press(bridge, swipe("up"))
    expect(option(bridge)).toBe("Your own answer… 4/4")
    await press(bridge, hold)
    expect(bridge.text("badge")).toBe("● Listening")
    expect(bridge.text("body")).toContain("Say your answer to:\nWhere should Legato keep")
    bridge.send(audio(1, 2))
    await press(bridge, release)
    expect(bridge.text("badge")).toBe("Your answer")
    expect(bridge.text("body")).toBe("“Run the tests again.”")
    expect(legato.calls.answer).toEqual([])

    await press(bridge, click)
    expect(bridge.text("badge")).toBe("Send?")
    expect(bridge.text("body")).toBe("Run the tests again.\n\nWhere should Legato keep its copies of a plan's image files?")
    await press(bridge, click)
    expect(legato.calls.answer).toEqual([["ap-q1", { q1: ["Run the tests again."] }]])
  })

  it("answers a question whose ID is a name every object has, such as constructor", async () => {
    const odd: Approval = {
      ...images,
      details: { questions: [{ ...(images.details!.questions as Record<string, unknown>[])[0], id: "constructor" }, { ...(twoParts.details!.questions as Record<string, unknown>[])[0], id: "__proto__" }] },
    }
    const { bridge, legato } = await openQuestions([odd])
    expect(bridge.text("facts")).toBe("Image files · part 1 of 2 · 3 options or your own")
    await press(bridge, click)
    expect(option(bridge)).toBe("★ Beside the plan 1/4")
    await press(bridge, click, click)
    expect(option(bridge)).toBe("Every 5 seconds 1/4")
    await press(bridge, swipe("down"), click, click)
    const [[id, answers]] = legato.calls.answer
    expect(id).toBe("ap-q1")
    expect(JSON.parse(JSON.stringify(answers))).toEqual(JSON.parse('{"constructor":["Beside the plan (Recommended)"],"__proto__":["Every 15 seconds"]}'))
  })

  it("drops the operator's own words on a tap of their card, so a choose-any answer can go back to the ticks alone", async () => {
    const { bridge, legato } = await openQuestions([twoParts])
    await press(bridge, click, click, click, click)
    expect(option(bridge)).toBe("■ Who needs you 1/6")
    await press(bridge, swipe("up"), swipe("up"), hold)
    bridge.send(audio(1))
    await press(bridge, release, click)
    expect(bridge.text("body")).toContain("Background: Who needs you, Run the tests again.")

    await press(bridge, doubleClick)
    expect(option(bridge)).toBe("■ Who needs you 1/6")
    await press(bridge, swipe("up"), swipe("up"))
    expect(option(bridge)).toBe("Your own answer… 5/6")
    expect(bridge.text("description")).toBe("Yours: “Run the tests again.”. Tap to drop it, or hold to say it again.")
    await press(bridge, click)
    expect(bridge.text("description")).toBe("Hold the touchpad and say it. You see the words before anything is sent.")
    await press(bridge, swipe("down"), click)
    expect(bridge.text("body")).toContain("Background: Who needs you\n")
    await press(bridge, click)
    expect(legato.calls.answer).toEqual([["ap-q2", { poll: ["Every 5 seconds"], bg: ["Who needs you"] }]])
  })

  it("says why the question an agent's feed asks could not be read, and tries again on a tap", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    legato.conversation.question = { text: "Which?", options: ["A"] }
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    await press(bridge, select(1, "● needs you  ASK-1 Approve"))

    const approvals = legato.client.approvals
    legato.client.approvals = async () => ({ ok: false, problem: "The Legato app took too long to answer" })
    await press(bridge, pick(0, "● Asks: Which?"))
    expect(bridge.text("badge")).toBe("▲ Problem")
    expect(bridge.text("body")).toBe("Can't read the question: The Legato app took too long to answer")

    legato.client.approvals = approvals
    legato.waiting([{ ...images, task_id: "ASK-1" }])
    await press(bridge, click)
    expect(bridge.text("badge")).toBe("● question")
    await press(bridge, doubleClick)
    expect(bridge.feed()?.[0]).toBe("● Asks: Which?")
  })

  it("drops the words on a double tap, and says them again on a hold", async () => {
    const { bridge, legato } = await openQuestions([images])
    await press(bridge, click, swipe("up"), hold)
    bridge.send(audio(1))
    await press(bridge, release, hold)
    expect(bridge.text("badge")).toBe("● Listening")
    bridge.send(audio(2))
    await press(bridge, release, doubleClick)
    expect(option(bridge)).toBe("Your own answer… 4/4")
    expect(bridge.text("description")).toBe("Hold the touchpad and say it. You see the words before anything is sent.")
    expect(legato.calls.answer).toEqual([])
  })

  it("goes back a step on a double tap: from Send? to the options with the choice kept, then the card, then the list", async () => {
    const { bridge, legato } = await openQuestions([images])
    await press(bridge, click, swipe("down"), click)
    expect(bridge.text("badge")).toBe("Send?")
    await press(bridge, doubleClick)
    expect(option(bridge)).toBe("● In a shared cache 2/4")
    await press(bridge, doubleClick)
    expect(bridge.text("badge")).toBe("● question")
    expect(bridge.text("facts")).toBe("Image files · your answer: In a shared cache")
    await press(bridge, doubleClick)
    expect(bridge.items()?.[1]).toBe("● Questions (1) →")
    expect(legato.calls.answer).toEqual([])
  })

  it("takes every swipe of a quick run, on the questions and on the options", async () => {
    const { bridge } = await openQuestions([images, twoParts])
    bridge.send(swipe("down", "question"))
    bridge.send(swipe("down", "question"))
    await settle()
    expect(bridge.text("count")?.trim()).toBe("3 of 3")

    await press(bridge, swipe("down", "question"), click)
    bridge.send(swipe("down"))
    bridge.send(swipe("down"))
    await settle()
    expect(option(bridge)).toBe("Leave them where they are 3/4")
  })

  it("leaves a sending answer be on a double tap, and shows Sent when it went", async () => {
    const { bridge, legato } = await openQuestions([images])
    let answered: (result: { ok: true }) => void = () => {}
    legato.client.answer = (_instance, id, answers) => {
      legato.calls.answer.push([id, answers])
      return new Promise((done) => (answered = done))
    }
    await press(bridge, click, click, click)
    expect(bridge.text("badge")).toBe("Sending")
    bridge.send(doubleClick)
    answered({ ok: true })
    await settle()
    expect(bridge.text("badge")).toBe("Sent")
    expect(legato.calls.answer).toHaveLength(1)
  })

  it("does not take a tap made on one option for a tap on the next one a swipe brought", async () => {
    const { bridge, legato } = await openQuestions([images])
    await press(bridge, click)
    bridge.send(swipe("down"))
    bridge.send(click)
    await settle()
    expect(option(bridge)).toBe("In a shared cache 2/4")
    expect(bridge.text("badge")).toBe("● answer?")
    expect(legato.calls.answer).toEqual([])
  })

  it("says a question is gone when it leaves the list while open, and sends nothing", async () => {
    const { bridge, legato } = await openQuestions([images, twoParts])
    await press(bridge, click)
    legato.waiting([twoParts])
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.text("badge")).toBe("○ gone")
    expect(bridge.text("body")).toBe("No longer waiting.\n\nIt was answered elsewhere, or its agent moved on. Nothing was sent.")

    await press(bridge, click)
    expect(bridge.text("badge")).toBe("● question")
    expect(bridge.text("count")?.trim()).toBe("1 of 2")
    expect(legato.calls.answer).toEqual([])
  })

  it("stops listening when the question goes while the operator speaks", async () => {
    const { bridge, legato } = await openQuestions([images])
    await press(bridge, click, swipe("up"), hold)
    legato.waiting([])
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.mic).toEqual([true, false])
    expect(bridge.text("badge")).toBe("○ gone")
    expect(bridge.text("hint")?.trim()).toBe("Double tap: back")
  })

  it("keeps the answers when they were not sent, and sends them again on a tap", async () => {
    const { bridge, legato } = await openQuestions([images])
    let fails = true
    const answer = legato.client.answer
    legato.client.answer = async (instance, id, answers) => (fails ? { ok: false, problem: "The Legato app took too long to answer" } : answer(instance, id, answers))
    await press(bridge, click, click, click)
    expect(bridge.text("badge")).toBe("▲ Not sent")
    expect(bridge.text("body")).toBe("The Legato app took too long to answer\n\nYour answer is kept: Beside the plan")

    fails = false
    await press(bridge, click)
    expect(legato.calls.answer).toEqual([["ap-q1", { q1: ["Beside the plan (Recommended)"] }]])
    expect(bridge.text("badge")).toBe("Sent")
  })

  it("says so when no question is left while the list is open", async () => {
    const { bridge, legato } = await openQuestions([images])
    legato.client.answer = async () => ({ ok: false, problem: "It is no longer waiting: answered elsewhere, or its agent moved on." })
    legato.waiting([])
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(bridge.text("badge")).toBe("○ gone")
    await press(bridge, doubleClick)
    expect(bridge.items()?.[1]).toBe("● needs you  ASK-1 Approve")
  })

  it("opens the question an agent's feed asks, and goes back to the feed", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    const asks = { ...images, task_id: "ASK-1" }
    legato.waiting([twoParts, asks])
    legato.conversation.question = { text: "Where should Legato keep its copies of a plan's image files?", options: ["Beside the plan"] }
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    await press(bridge, select(3, "● needs you  ASK-1 Approve"))

    const asksLine = bridge.feed()![0]
    expect(asksLine.startsWith("● Asks: Where should Legato")).toBe(true)
    await press(bridge, pick(0, asksLine))
    expect(bridge.text("badge")).toBe("● question")
    expect(bridge.text("title")).toBe("ASK-1 Approve")
    expect(bridge.text("count")?.trim()).toBe("3 of 3")

    await press(bridge, doubleClick)
    expect(bridge.feed()?.[0]).toBe(asksLine)
  })

  it("opens what the feed's line asks: a permission's approval, not the agent's question", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    legato.waiting([{ ...images, task_id: "ASK-1" }, push])
    legato.conversation.permission = { tool: "Bash", command: "git push" }
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    await press(bridge, select(3, "● needs you  ASK-1 Approve"), pick(0, "● Asks: Bash git push"))
    expect(bridge.text("badge")).toBe("● approve?")
  })

  it("reads the question when the feed asks one the approvals read has not caught", async () => {
    const bridge = fakeBridge()
    const legato = fakeLegato(someAgents)
    legato.conversation.question = { text: "Which?", options: ["A"] }
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    await press(bridge, select(1, "● needs you  ASK-1 Approve"))

    legato.waiting([{ ...images, task_id: "ASK-1" }])
    await press(bridge, pick(0, "● Asks: Which?"))
    expect(bridge.text("badge")).toBe("● question")
    expect(bridge.text("question")).toBe("Where should Legato keep its copies of a plan's image files?")
  })
})

// Gestures the app refuses, answers that come late and Legatos that go away:
// what each page does with a press that is not for it.
describe("gestures and answers out of turn", () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date(2026, 10, 13, 9, 5))
  })
  afterEach(() => vi.useRealTimers())

  const reeve: Agent = { ...agent("rv1", "", "Reeve"), reeve: true }
  const runRow = "▶ running  RUN-1 Build"
  type Legato = ReturnType<typeof fakeLegato>

  async function started(legato: Legato = fakeLegato(someAgents)) {
    const bridge = fakeBridge()
    await startGlance(bridge as unknown as GlassesBridge, legato.client)
    const press = async (...events: EvenHubEvent[]) => {
      for (const e of events) {
        bridge.send(e)
        await settle()
      }
    }
    return { bridge, legato, press }
  }
  // With the agent RUN-1 open, its feed read.
  async function agentOpen(legato?: Legato) {
    const on = await started(legato)
    await on.press(select(2, runRow))
    expect(on.bridge.feed()).toEqual(["Agent: Working on it."])
    return on
  }
  async function reeveOpen() {
    const on = await started(fakeLegato({ ok: true, agents: [reeve] }))
    await on.press(select(0, "◆ Reeve  ready"))
    return on
  }
  // With a message dictated and waiting for the tap that sends it.
  async function reviewing() {
    const on = await agentOpen()
    await on.press(hold, audio(1), release)
    expect(on.bridge.text("body")).toBe("“Run the tests again.”")
    return on
  }

  it("takes the first of two taps sent together, the second being for a page no longer there", async () => {
    const { bridge, legato } = await started()
    bridge.send(select(2, runRow))
    bridge.send(select(1, "● needs you  ASK-1 Approve"))
    await settle()
    expect(legato.calls.conversation).toEqual(["RUN-1"])
    expect(bridge.text("title")).toContain("RUN-1")
  })

  it("does not take a tap made on an agent's feed for one that ends the recording a hold started meanwhile", async () => {
    const { bridge, press } = await agentOpen()
    bridge.send(hold)
    bridge.send(click)
    await settle()
    expect(bridge.text("badge")).toBe("● Listening")
    await press(audio(1), click)
    expect(bridge.text("body")).toBe("“Run the tests again.”")
  })

  it("does not take a tap made on the Reeve's chat for one that ends the recording a hold started meanwhile", async () => {
    const { bridge } = await reeveOpen()
    bridge.send(hold)
    bridge.send(click)
    await settle()
    expect(bridge.text("badge")).toBe("● Listening")
  })

  it("ends a recording on a release sent together with the hold", async () => {
    const { bridge, legato } = await agentOpen()
    bridge.send(hold)
    bridge.send(release)
    await settle()
    expect(bridge.mic).toEqual([true, false])
    expect(bridge.text("body")).toBe("Heard nothing.")
    expect(legato.calls.transcribe).toEqual([])
  })

  it("keeps only the sound of the recording that is going", async () => {
    const { legato, press } = await agentOpen()
    await press(audio(7), release, hold, audio(1), release, doubleClick, audio(8), hold, audio(2), release)
    expect(legato.calls.transcribe).toEqual([[1], [2]])
  })

  it("says transcription failed when the call itself fails", async () => {
    const legato = fakeLegato(someAgents)
    legato.client.transcribe = async () => {
      throw new Error("offline")
    }
    const { bridge, press } = await agentOpen(legato)
    await press(hold, audio(1), release)
    expect(bridge.text("body")).toBe("Transcription failed.")
    // Nothing was said that a tap could send.
    await press(click)
    expect(bridge.text("body")).toBe("Transcription failed.")
    expect(legato.calls.send).toEqual([])
  })

  it("takes no hold while a message is listened to, or waits to be sent", async () => {
    const { bridge, press } = await agentOpen()
    await press(hold, hold)
    expect(bridge.mic).toEqual([true])
    await press(audio(1), release, hold)
    expect(bridge.mic).toEqual([true, false])
    expect(bridge.text("body")).toBe("“Run the tests again.”")
  })

  it("leaves the page a double tap went back to alone once Sent would have closed", async () => {
    const { bridge, legato, press } = await reviewing()
    await press(click)
    expect(bridge.text("body")).toBe("Sent to RUN-1.")
    await press(doubleClick)
    expect(bridge.feed()).toEqual(["Agent: Working on it."])
    const reads = legato.calls.conversation.length
    await press(hold)
    await vi.advanceTimersByTimeAsync(1500)
    expect(bridge.text("badge")).toBe("● Listening")
    expect(legato.calls.conversation.length).toBe(reads)
  })

  it("goes back to the feed, not the entry a message was dictated from, once it was sent", async () => {
    const { bridge, press } = await agentOpen()
    await press(pick(0, "Agent: Working on it."))
    expect(bridge.text("body")).toContain("Working on it.")
    await press(hold, audio(1), release, click)
    expect(bridge.text("body")).toBe("Sent to RUN-1.")
    await vi.advanceTimersByTimeAsync(1500)
    expect(bridge.feed()).toEqual(["Agent: Working on it."])
  })

  it("drops a message to the Reeve on a double tap, closing the microphone, then leaves its chat for the list", async () => {
    const { bridge, legato, press } = await reeveOpen()
    const reads = legato.calls.conversation.length
    await press(hold, doubleClick)
    expect(bridge.mic).toEqual([true, false])
    expect(bridge.text("badge")).toContain("ready")
    expect(legato.calls.conversation.length).toBe(reads + 1)
    await press(doubleClick)
    expect(bridge.items()?.[0]).toBe("◆ Reeve  ready")
    expect(bridge.exits).toEqual([])
  })

  it("reads another Reeve's conversation at once when a read names one in the old one's place", async () => {
    const legato = fakeLegato({ ok: true, agents: [reeve] }, { ok: true, agents: [{ ...reeve, task_id: "rv2" }] })
    const { bridge, press } = await started(legato)
    await press(select(0, "◆ Reeve  ready"))
    expect(bridge.text("reply")).not.toBe("Working on it.")
    await vi.advanceTimersByTimeAsync(POLL_MS)
    expect(legato.calls.conversation).toEqual(["rv1", "rv1", "rv2"])
    expect(bridge.text("reply")).toBe("Working on it.")
  })

  it("opens nothing on a tap while the Reeve is asleep", async () => {
    const { bridge, legato, press } = await started()
    await press(select(0, "◆ Reeve  asleep"), click)
    expect(bridge.text("reply")).toBe("The Reeve is asleep. Hold to talk and it wakes.")
    expect(legato.calls.conversation).toEqual([])
  })

  it("does nothing on a tap of an entry already open, or of a line with nothing more to show", async () => {
    const { bridge, press } = await agentOpen()
    await press(pick(0, "Agent: Working on it."))
    const shown = bridge.text("body")
    await press(pick(0, "Agent: Working on it."))
    expect(bridge.text("body")).toBe(shown)
    await press(doubleClick, pick(5, "Nothing of that name"), click)
    expect(bridge.feed()).toEqual(["Agent: Working on it."])
  })

  it("opens a line that asks in full when Legato has no request for it", async () => {
    const legato = fakeLegato(someAgents)
    legato.conversation.permission = { tool: "Bash", command: "git push" }
    const { bridge, press } = await started(legato)
    await press(select(2, runRow), pick(0, "● Asks: Bash git push"))
    expect(bridge.text("body")).toContain("git push")
    expect(bridge.text("badge")).not.toBe("● approve?")
  })

  it("takes only a hold in background mode, and no swipe anywhere but on a question", async () => {
    const { bridge, press } = await started()
    await press(swipe("down", "agents"), hold)
    expect(bridge.text("counts")).toBeDefined()
    await press(click, doubleClick, swipe("up", "counts"))
    expect(bridge.text("counts")).toBeDefined()
    expect(bridge.exits).toEqual([])
    await press(hold)
    expect(bridge.items()?.[0]).toBe("◆ Reeve  asleep")
  })

  it("does nothing on a tap that names no row of the list", async () => {
    const { bridge, legato, press } = await started()
    await press(click, select(9, "No such agent"), select(9, ""))
    expect(bridge.items()?.length).toBe(4)
    expect(legato.calls.conversation).toEqual([])
  })

  it("keeps following the battery while another page is up, for background mode to show", async () => {
    const { bridge, press } = await started()
    await settle()
    const upgrades = bridge.upgrades
    bridge.statusListener?.({ sn: "G2-1", batteryLevel: 41 })
    await settle()
    expect(bridge.upgrades).toBe(upgrades)
    await press(hold)
    expect(bridge.text("counts")).toContain("41%")
  })

  it("fails to start when the glasses refuse the first page and a redraw of it", async () => {
    const bridge = fakeBridge()
    bridge.createResult = StartUpPageCreateResult.invalid
    bridge.refuseRebuild = true
    await expect(startGlance(bridge as unknown as GlassesBridge, fakeLegato(someAgents).client)).rejects.toThrow("the glasses refused the page")
  })

  describe("a Legato removed from the app", () => {
    const gone = { ok: false as const, gone: true as const, problem: "That Legato was removed." }

    it("goes back to the picker when the open agent's conversation says so", async () => {
      const { bridge, legato } = await agentOpen()
      legato.client.conversation = async () => gone
      await vi.advanceTimersByTimeAsync(POLL_MS)
      expect(bridge.legatos()).toBeDefined()
      expect(bridge.text("status")).toContain("removed")
    })

    it("goes back to the picker when the Reeve's conversation says so", async () => {
      const { bridge, legato } = await reeveOpen()
      legato.client.conversation = async () => gone
      await vi.advanceTimersByTimeAsync(POLL_MS)
      expect(bridge.legatos()).toBeDefined()
    })

    it("closes the microphone when it goes while the operator speaks", async () => {
      const { bridge, legato, press } = await agentOpen()
      await press(hold, audio(1))
      legato.client.agents = async () => gone
      await vi.advanceTimersByTimeAsync(POLL_MS)
      expect(bridge.mic).toEqual([true, false])
      expect(bridge.legatos()).toBeDefined()
      expect(legato.calls.transcribe).toEqual([])
    })
  })

  describe("in the picker", () => {
    const two: Instance[] = [{ id: "desk", name: "Desk" }, { id: "laptop", name: "Laptop" }]
    const pickFrom = (index: number, name: string): EvenHubEvent =>
      ({ listEvent: { containerID: 5, containerName: "legatos", currentSelectItemIndex: index, currentSelectItemName: name } }) as EvenHubEvent

    it("takes no hold, and no tap that names no Legato", async () => {
      const legato = fakeLegato(someAgents)
      legato.list({ ok: true, instances: two })
      const { bridge, press } = await started(legato)
      await press(hold, click, pickFrom(9, "Attic"), swipe("down", "legatos"))
      expect(bridge.legatos()).toEqual(["Desk", "Laptop"])
      expect(bridge.exits).toEqual([])
      expect(legato.calls.at).toEqual([])
    })

    it("opens a Legato on its active tab, whatever tab the last one was left on", async () => {
      const legato = fakeLegato(someAgents)
      legato.list({ ok: true, instances: two })
      const { bridge, press } = await started(legato)
      await press(pickFrom(0, "Desk"), select(3, "Idle agents (1) →"), doubleClick, doubleClick)
      expect(bridge.legatos()).toEqual(["Desk", "Laptop"])
      await press(pickFrom(1, "Laptop"))
      expect(bridge.items()?.[1]).toBe("● needs you  ASK-1 Approve")
    })
  })

  describe("on approvals", () => {
    async function approvalsOpen(...waiting: Approval[]) {
      const legato = fakeLegato(someAgents)
      legato.waiting(waiting)
      const on = await started(legato)
      await on.press(select(1, `● To approve (${waiting.length}) →`))
      return on
    }

    it("goes back to the agents on a double tap, and takes no hold or tap that names none", async () => {
      const { bridge, press } = await approvalsOpen(push)
      await press(hold, click, pick(4, "No such line"))
      expect(bridge.feed()).toEqual(["● ASK-1 Bash: git push"])
      await press(doubleClick)
      expect(bridge.items()?.[1]).toBe("● To approve (1) →")
    })

    it("finds an option by its index when the SDK gives no name, and takes none that is not there", async () => {
      const { bridge, press } = await approvalsOpen(push)
      await press(pick(0, ""), choose(7, "Never"), choose(7, ""), hold)
      expect(options(bridge)).toEqual(["Allow once", "Deny"])
      await press(choose(1, ""))
      expect(bridge.text("badge")).toBe("Deny?")
    })

    it("tries a failed decision again on a tap", async () => {
      const { bridge, legato, press } = await approvalsOpen(push)
      const answers = [{ ok: false as const, problem: "Can't reach Legato" }, { ok: true as const }]
      legato.client.decide = async () => answers.shift()!
      await press(pick(0, "● ASK-1 Bash: git push"), choose(0, "Allow once"), click)
      expect(bridge.text("body")).toContain("Can't reach Legato")
      await press(click)
      expect(bridge.text("badge")).toBe("Allowed")
    })

    it("takes no gesture while a decision stands done, then goes back to the agent it was opened from", async () => {
      const legato = fakeLegato(someAgents)
      legato.waiting([push])
      legato.conversation.permission = { tool: "Bash", command: "git push" }
      const { bridge, press } = await started(legato)
      await press(select(2, "● needs you  ASK-1 Approve"), pick(0, "● Asks: Bash git push"), choose(0, "Allow once"), click)
      expect(bridge.text("badge")).toBe("Allowed")
      legato.conversation.permission = null
      await press(doubleClick, click, hold)
      expect(bridge.text("badge")).toBe("Allowed")
      expect(legato.calls.decide).toHaveLength(1)
      await vi.advanceTimersByTimeAsync(1500)
      expect(bridge.feed()).toEqual(["Agent: Working on it."])
    })
  })

  describe("on questions", () => {
    const body = (bridge: ReturnType<typeof fakeBridge>) => bridge.text("body")
    async function questionsOpen(...waiting: Approval[]) {
      const legato = fakeLegato(someAgents)
      legato.waiting(waiting)
      const on = await started(legato)
      await on.press(select(1, on.bridge.items()?.find((i) => i.startsWith("● Questions")) ?? ""))
      return on
    }

    it("takes no hold on a question, and no press on the one that came when its answer is being sent", async () => {
      const { bridge, legato, press } = await questionsOpen(images)
      await press(hold)
      expect(bridge.mic).toEqual([])
      let done: () => void = () => {}
      const answered = new Promise<void>((r) => (done = r))
      legato.client.answer = async () => {
        await answered
        return { ok: true }
      }
      await press(click, click, click)
      expect(bridge.text("badge")).not.toBe("Sent")
      bridge.send(doubleClick)
      done()
      await settle()
      expect(bridge.text("badge")).toBe("Sent")
    })

    it("shows the next question on a tap once the open one has gone, and goes back on a double tap", async () => {
      const { bridge, legato, press } = await questionsOpen(images, twoParts)
      legato.waiting([twoParts])
      await vi.advanceTimersByTimeAsync(POLL_MS)
      await press(hold)
      expect(bridge.text("question")).toBeUndefined()
      await press(click)
      expect(bridge.text("facts")).toContain("Polling · part 1 of 2")
      legato.waiting([])
      await vi.advanceTimersByTimeAsync(POLL_MS)
      // Nothing follows, so a tap leaves it.
      await press(click)
      expect(bridge.text("question")).toBeUndefined()
      await press(doubleClick)
      expect(bridge.items()?.[0]).toBe("◆ Reeve  asleep")
    })

    it("shows the first question that comes once a read ahead of the tap had left none", async () => {
      const legato = fakeLegato(someAgents)
      legato.waiting([images])
      const { bridge, press } = await started(legato)
      legato.waiting([])
      bridge.send(system(OsEventTypeList.FOREGROUND_ENTER_EVENT))
      await press(select(1, "● Questions (1) →"))
      expect(bridge.text("question")).toBeUndefined()
      const shown = body(bridge)
      await press(click, hold, swipe("down", "body"))
      expect(body(bridge)).toBe(shown)

      legato.waiting([twoParts])
      await vi.advanceTimersByTimeAsync(POLL_MS)
      expect(bridge.text("facts")).toContain("Polling · part 1 of 2")
    })

    it("keeps an answer begun when the request is read again, and drops it once the request has left", async () => {
      const { bridge, legato, press } = await questionsOpen(twoParts)
      await press(click, click)
      await vi.advanceTimersByTimeAsync(POLL_MS)
      await press(swipe("up", "question"))
      expect(bridge.text("facts")).toContain("your answer: Every 5 seconds")
      legato.waiting([])
      await vi.advanceTimersByTimeAsync(POLL_MS)
      legato.waiting([twoParts])
      await vi.advanceTimersByTimeAsync(POLL_MS)
      await press(click)
      expect(bridge.text("facts")).not.toContain("your answer")
    })

    it("unticks a choice on a second tap", async () => {
      const { bridge, press } = await questionsOpen(twoParts)
      await press(click, click, click, click)
      expect(bridge.text("option")).toContain("■")
      await press(click)
      expect(bridge.text("option")).toContain("□")
    })

    it("stops listening on a tap, or a double tap that drops the words, and opens the card the answer is on", async () => {
      const { bridge, legato, press } = await questionsOpen(images)
      await press(click, swipe("up"), hold, doubleClick)
      expect(bridge.mic).toEqual([true, false])
      expect(legato.calls.transcribe).toEqual([])
      expect(bridge.text("option")).toContain("Your own answer")

      await press(hold, audio(1), click)
      expect(body(bridge)).toBe("“Run the tests again.”")
      await press(click)
      expect(bridge.text("badge")).toBe("Send?")
      await press(doubleClick)
      expect(bridge.text("option")).toContain("4/4")
    })

    it("takes no tap while the words said are transcribed", async () => {
      const legato = fakeLegato(someAgents)
      legato.waiting([images])
      legato.client.transcribe = () => new Promise(() => {})
      const { bridge, press } = await started(legato)
      await press(select(1, "● Questions (1) →"), click, swipe("up"), hold, audio(1), release)
      const shown = body(bridge)
      await press(click, hold, swipe("down", "body"))
      expect(body(bridge)).toBe(shown)
    })

    it("opens on a tap a question that could not be read, once a later read has caught it", async () => {
      const legato = fakeLegato(someAgents)
      legato.conversation.question = { text: "Which?", options: ["A"] }
      const { bridge, press } = await started(legato)
      await press(select(1, "● needs you  ASK-1 Approve"))
      const approvals = legato.client.approvals
      legato.client.approvals = async () => ({ ok: false, problem: "Can't reach Legato" })
      await press(pick(0, "● Asks: Which?"))
      expect(body(bridge)).toContain("Can't reach Legato")

      legato.client.approvals = approvals
      legato.waiting([{ ...images, task_id: "ASK-1" }])
      await vi.advanceTimersByTimeAsync(POLL_MS)
      expect(body(bridge)).toContain("Can't reach Legato")
      await press(click)
      expect(bridge.text("facts")).toBe("Image files · 3 options or your own")
    })

    it("opens the request's first question still unanswered from the feed", async () => {
      const legato = fakeLegato(someAgents)
      legato.waiting([{ ...twoParts, task_id: "ASK-1" }])
      legato.conversation.question = { text: "How often?", options: ["A"] }
      const { bridge, press } = await started(legato)
      await press(select(2, "● needs you  ASK-1 Approve"), pick(0, "● Asks: How often?"), click, click)
      expect(bridge.text("facts")).toContain("part 2 of 2")
      await press(doubleClick, pick(0, "● Asks: How often?"))
      expect(bridge.text("facts")).toContain("part 2 of 2")
    })

    it("goes back to the feed from a question that could not be read, dropping the entry", async () => {
      const legato = fakeLegato(someAgents)
      legato.conversation.question = { text: "Which?", options: ["A"] }
      const { bridge, press } = await started(legato)
      await press(select(1, "● needs you  ASK-1 Approve"))
      legato.client.approvals = async () => ({ ok: false, problem: "Can't reach Legato" })
      await press(pick(0, "● Asks: Which?"))
      expect(body(bridge)).toContain("Can't reach Legato")
      await press(swipe("down", "body"), hold)
      expect(body(bridge)).toContain("Can't reach Legato")
      await press(doubleClick)
      expect(bridge.feed()?.[0]).toBe("● Asks: Which?")
    })
  })
})
