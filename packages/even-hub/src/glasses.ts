import {
  CreateStartUpPageContainer,
  DeviceModel,
  RebuildPageContainer,
  StartUpPageCreateResult,
  TextContainerUpgrade,
  type EvenAppBridge,
} from "@evenrealities/even_hub_sdk"
import type { Page } from "./page"
import type { State } from "./state"

// The parts of the SDK's bridge the app uses.
export type GlassesBridge = Pick<
  EvenAppBridge,
  | "createStartUpPageContainer"
  | "rebuildPageContainer"
  | "textContainerUpgrade"
  | "onEvenHubEvent"
  | "shutDownPageContainer"
  | "audioControl"
  | "getDeviceInfo"
  | "onDeviceStatusChanged"
>

// How long the Even app may take to say which glasses these are.
const DEVICE_TIMEOUT_MS = 2000

// What is on the glasses: the page's layout key and each text's content. A
// page is sent only where it differs.
export class Display {
  readonly #bridge: GlassesBridge
  #key = ""
  #texts = new Map<string, string>()

  constructor(bridge: GlassesBridge) {
    this.#bridge = bridge
  }

  async draw({ key, layout, texts }: Page): Promise<void> {
    if (key !== this.#key) {
      await this.#build(layout)
      this.#key = key
      this.#texts = new Map(layout.textObject.map((t) => [t.containerName!, t.content ?? ""]))
    }
    for (const t of layout.textObject) {
      const name = t.containerName!
      const content = String(texts[name] ?? "")
      if (this.#texts.get(name) === content) continue
      // The glasses ignore an update to empty text and keep the old one, so
      // a box is cleared with a space.
      await this.#bridge.textContainerUpgrade(
        new TextContainerUpgrade({ containerID: t.containerID, containerName: name, content: content || " " }),
      )
      this.#texts.set(name, content)
    }
  }

  async #build(layout: Page["layout"]): Promise<void> {
    const page = { containerTotalNum: layout.textObject.length + layout.listObject.length, ...layout }
    let refused = "the glasses refused the page"
    if (!this.#key) {
      const result = await this.#bridge.createStartUpPageContainer(new CreateStartUpPageContainer(page))
      if (result === StartUpPageCreateResult.success) return
      // The glasses take a first page once a session: after the app's page
      // reloads (the dev server, or the WebView) they refuse another, and
      // the page still up is rebuilt instead.
      refused += ` (result ${result})`
    }
    // Left undrawn when refused, so the next refresh draws it again.
    if (!(await this.#bridge.rebuildPageContainer(new RebuildPageContainer(page)))) throw new Error(refused)
  }
}

// The glasses' serial number and battery, from the Even app: background mode
// shows the battery.
export async function readDevice(bridge: GlassesBridge, glasses: State["glasses"]): Promise<void> {
  // Within a limit: every press waits behind it in the queue.
  const late = new Promise<null>((done) => setTimeout(() => done(null), DEVICE_TIMEOUT_MS))
  // codeeval-ignore lost-errors/error-to-success: the battery is a nicety; no answer is the same as a late one, and the row is drawn without it
  const device = await Promise.race([bridge.getDeviceInfo().catch(() => null), late])
  if (!device || !DeviceModel.isGlasses(device.model)) return
  glasses.sn = device.sn
  glasses.battery = device.status?.batteryLevel
  glasses.charging = device.status?.isCharging
}
