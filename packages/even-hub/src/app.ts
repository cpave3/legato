import { OsEventTypeList } from "@evenrealities/even_hub_sdk"
import type { LegatoClient } from "./legato"
import type { App } from "./context"
import { Display, readDevice, type GlassesBridge } from "./glasses"
import { Microphone } from "./microphone"
import { pageOf } from "./page"
import { BACKGROUND_POLL_MS, Poll } from "./poll"
import { pressOf, seen } from "./gesture"
import { onPress } from "./press"
import { readInFront } from "./reads"
import { State, listening } from "./state"

export type { GlassesBridge } from "./glasses"
export type { LegatoClient } from "./legato"
export { BACKGROUND_POLL_MS, POLL_MS } from "./poll"

// How often the page in front looks at how old what it shows is: the list
// beside its clock, an agent's pages and the Reeve's chat at the end of their
// title, once that is a minute or more. The glasses are sent it only when it
// changes, so not at all while reads succeed.
const AGE_TICK_MS = 30_000

export type GlanceOptions = {
  // How often to read while the glasses' screen is off (out of the
  // foreground), asked each time; undefined reads nothing then. The phone
  // page sets it (settings.ts). BACKGROUND_POLL_MS when not given.
  screenOffReadMs?: () => number | undefined
}

// Starts the app: reads the Legatos saved in the Legato app, opens the only
// one or draws the picker, reads the chosen Legato now and every POLL_MS
// while the app is in front, and answers the touchpad. Resolves once the
// first page is shown.
export async function startGlance(bridge: GlassesBridge, legato: LegatoClient, options: GlanceOptions = {}): Promise<void> {
  const state = new State()
  const display = new Display(bridge)
  let queue = Promise.resolve()
  const core = {
    state,
    bridge,
    legato,
    show() {
      const page = pageOf(state)
      Object.assign(state.rows, page.rows)
      return display.draw(page)
    },
    enqueue(work: () => Promise<void>) {
      // codeeval-ignore lost-errors/log-and-continue: the queue must go on after a failed piece of work, or every later press waits behind it for ever; each call's own problems are shown on its page, so what reaches here is unexpected and is logged
      queue = queue.then(work).catch((err: unknown) => console.error("[legato-even-hub]", err))
      return queue
    },
    refresh: () =>
      poll.reading(async () => {
        await readInFront(app)
        await core.show()
      }),
  }
  const app: App = { ...core, microphone: new Microphone(core) }
  const poll = new Poll(() => app.enqueue(app.refresh), options.screenOffReadMs ?? (() => BACKGROUND_POLL_MS))

  await app.show()
  followBattery(app)
  listen(app, poll)
  // Every page that says how old it is says it again; only what changed is sent.
  setInterval(() => void app.enqueue(app.show), AGE_TICK_MS)
  await app.enqueue(app.refresh)
  // After the first read, so the agents are not kept waiting for it.
  void app.enqueue(() => readDevice(bridge, state.glasses))
}

// Keeps the glasses' battery. A status of another device (the ring) is not theirs.
function followBattery({ state, bridge, show, enqueue }: App): void {
  const { glasses } = state
  bridge.onDeviceStatusChanged((status) => {
    if (!glasses.sn || status.sn !== glasses.sn) return
    void enqueue(async () => {
      glasses.battery = status.batteryLevel ?? glasses.battery
      glasses.charging = status.isCharging ?? glasses.charging
      if (state.view.kind === "background") await show()
    })
  })
}

// Answers what the glasses send: sound, the screen going off and on, presses.
function listen(app: App, poll: Poll): void {
  const { state, microphone, enqueue } = app
  app.bridge.onEvenHubEvent((event) => {
    // Sound is kept as it comes, outside the queue.
    if (event.audioEvent) {
      if (listening(state.view)) microphone.hear(new Uint8Array(event.audioEvent.audioPcm))
      return
    }
    switch (event.sysEvent?.eventType) {
      case OsEventTypeList.FOREGROUND_EXIT_EVENT:
        poll.screenOff()
        void enqueue(async () => {
          const { view } = state
          if (!listening(view)) return
          await microphone.stop()
          view.dictation = undefined
        })
        return
      case OsEventTypeList.FOREGROUND_ENTER_EVENT:
        poll.screenOn()
        return
    }
    poll.looked()
    const kind = pressOf(event)
    if (!kind) return
    // A release ends whatever recording is going when its turn comes: the
    // hold that started it is ahead of it in the queue.
    if (kind === "release") {
      void enqueue(async () => {
        if (listening(state.view)) await microphone.finish(state.view)
      })
      return
    }
    const at = seen(state)
    void enqueue(() => onPress(app, kind, event, at))
  })
}
