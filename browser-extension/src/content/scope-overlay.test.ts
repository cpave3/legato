// @vitest-environment jsdom
// @vitest-environment-options {"url":"http://localhost:5173/settings"}
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { createDraftStore, memoryArea } from "../scope-drafts"
import type { PinTarget, ScopeDraft } from "../scope-types"
import { createScopeOverlay, type CapturedPin, type ScopeOverlay, type ScopeOverlayDeps } from "./scope-overlay"

const origin = "http://localhost:5173"
let overlay: ScopeOverlay | undefined

function draft(id: string, comment: string, path = "/settings", selectors = ["#save"]): ScopeDraft {
  return {
    id,
    createdAt: "2026-11-19T10:00:00Z",
    hasScreenshot: false,
    pin: {
      comment,
      page: { url: `${origin}${path}`, title: "Settings", viewport: { width: 1280, height: 800 }, scroll: { x: 0, y: 0 }, dpr: 1 },
      target: { selectors, text: "Save", box: { x: 100, y: 400, width: 80, height: 30 } },
      styles: { computed: {}, classes: [], inline: "", parent: {} },
    },
  }
}

function setup(stored: ScopeDraft[] = []) {
  const area = memoryArea({ [`scopeDrafts:${origin}`]: stored })
  const store = createDraftStore(area, origin)
  let ids = 0
  const deps = {
    store,
    capture: vi.fn(async (element: Element): Promise<CapturedPin> => ({
      pin: {
        page: { url: location.href, title: document.title, viewport: { width: 1280, height: 800 }, scroll: { x: 0, y: 0 }, dpr: 1 },
        target: { selectors: [`#${element.id}`], text: element.textContent ?? "", box: { x: 1, y: 2, width: 3, height: 4 } },
        styles: { computed: {}, classes: [], inline: "", parent: {} },
      },
      screenshot: "data:image/jpeg;base64,AAAA",
    })),
    locate: vi.fn((target: PinTarget) => document.querySelector(target.selectors[0])),
    newId: () => `d${++ids}`,
    now: () => "2026-11-19T12:00:00Z",
    onPinMode: vi.fn(),
  } satisfies ScopeOverlayDeps
  overlay = createScopeOverlay(document, window, deps)
  return { deps, store, overlay, root: overlay.root }
}

const flush = () => new Promise((resolve) => setTimeout(resolve, 0))

beforeEach(() => {
  document.body.innerHTML = `<main><button id="save">Save</button><p id="intro">Hello</p></main>`
})
afterEach(() => {
  overlay?.destroy()
  overlay = undefined
})

describe("pin mode", () => {
  // The sidebar shows whether it is on, however it was turned.
  it("says when it turns on or off, and not when it stays", () => {
    const { overlay, deps } = setup()
    overlay.setPinMode(true)
    overlay.setPinMode(true)
    overlay.setPinMode()
    expect(deps.onPinMode.mock.calls).toEqual([[true], [false]])
  })

  it("keeps the page's own handlers from hearing presses and clicks", async () => {
    const { overlay } = setup()
    const page = vi.fn()
    for (const type of ["pointerdown", "mousedown", "mouseup", "click"]) document.querySelector("#save")!.addEventListener(type, page)
    document.addEventListener("click", page, { capture: true })
    overlay.setPinMode(true)
    for (const type of ["pointerdown", "mousedown", "mouseup", "click"]) {
      const event = new MouseEvent(type, { bubbles: true, cancelable: true, composed: true })
      document.querySelector("#save")!.dispatchEvent(event)
      expect(event.defaultPrevented).toBe(true)
    }
    expect(page).not.toHaveBeenCalled()
    await flush()
  })

  it("places a numbered marker on the clicked element and stores the draft when the comment is saved", async () => {
    const { overlay, root, store, deps } = setup()
    overlay.setPinMode(true)
    document.querySelector("#save")!.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }))
    await vi.waitFor(() => expect(root.querySelector(".popover textarea")).not.toBeNull())
    expect(deps.capture).toHaveBeenCalledWith(document.querySelector("#save"))
    expect(root.querySelector(".marker")?.textContent).toBe("1")
    const text = root.querySelector<HTMLTextAreaElement>(".popover textarea")!
    text.value = "Too much padding"
    text.dispatchEvent(new Event("input"))
    root.querySelector<HTMLButtonElement>(".popover [data-action='save']")!.click()
    await vi.waitFor(async () => expect(await store.list()).toHaveLength(1))
    const [saved] = await store.list()
    expect(saved).toMatchObject({ id: "d1", createdAt: "2026-11-19T12:00:00Z", hasScreenshot: true, pin: { comment: "Too much padding", target: { selectors: ["#save"] } } })
    expect(await store.screenshot("d1")).toBe("data:image/jpeg;base64,AAAA")
    expect(root.querySelector(".popover")).toBeNull()
  })

  it("will not save a pin without a comment, and Cancel drops it", async () => {
    const { overlay, root, store } = setup()
    overlay.setPinMode(true)
    document.querySelector("#save")!.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }))
    await vi.waitFor(() => expect(root.querySelector(".popover")).not.toBeNull())
    expect(root.querySelector<HTMLButtonElement>(".popover [data-action='save']")!.disabled).toBe(true)
    root.querySelector<HTMLButtonElement>(".popover [data-action='cancel']")!.click()
    await flush()
    expect(root.querySelector(".popover")).toBeNull()
    expect(root.querySelector(".marker")).toBeNull()
    expect(await store.list()).toEqual([])
  })

  it("hides the overlay while the pin's context is captured", async () => {
    const { overlay, deps } = setup()
    let visibility = ""
    deps.capture.mockImplementationOnce(async () => {
      visibility = overlay.host.style.visibility
      return { pin: draft("x", "").pin, screenshot: "" }
    })
    overlay.setPinMode(true)
    document.querySelector("#intro")!.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }))
    await vi.waitFor(() => expect(deps.capture).toHaveBeenCalled())
    await flush()
    expect(visibility).toBe("hidden")
    expect(overlay.host.style.visibility).toBe("")
  })

  it("outlines the element under the pointer", () => {
    const { overlay, root } = setup()
    overlay.setPinMode(true)
    document.querySelector("#intro")!.dispatchEvent(new MouseEvent("pointermove", { bubbles: true, composed: true }))
    expect(root.querySelector<HTMLElement>(".outline")!.style.display).toBe("block")
  })

  it("leaves on Escape, after which the page hears clicks again", () => {
    const { overlay } = setup()
    const page = vi.fn()
    document.querySelector("#save")!.addEventListener("click", page)
    overlay.setPinMode(true)
    window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }))
    expect(overlay.pinMode()).toBe(false)
    document.querySelector<HTMLButtonElement>("#save")!.click()
    expect(page).toHaveBeenCalledOnce()
  })

  it("toggles, and lets clicks on its own tray through", async () => {
    const { overlay, root } = setup()
    expect(overlay.setPinMode()).toBe(true)
    await flush()
    const pin = root.querySelector<HTMLButtonElement>(".tray [data-action='pin-mode']")!
    pin.click()
    expect(overlay.pinMode()).toBe(false)
    expect(overlay.setPinMode()).toBe(true)
    expect(overlay.setPinMode(true)).toBe(true)
  })
})

describe("drafts on the page", () => {
  it("shows a marker for each draft of this page, and lists every draft of the site in the tray", async () => {
    const { root, overlay } = setup([draft("a", "Too much padding"), draft("b", "Wrong colour", "/billing"), draft("c", "Bigger", "/settings", ["#intro"])])
    await overlay.refresh()
    expect([...root.querySelectorAll(".marker")].map((m) => m.textContent)).toEqual(["1", "3"])
    const rows = [...root.querySelectorAll(".tray .draft")]
    expect(rows.map((row) => row.querySelector(".page")?.textContent)).toEqual(["/settings", "/billing", "/settings"])
    expect(root.querySelector(".tray")?.textContent).toContain("3 drafts")
  })

  it("edits and deletes drafts from the tray", async () => {
    const { root, overlay, store } = setup([draft("a", "Too much padding"), draft("b", "Wrong colour", "/billing")])
    await overlay.refresh()
    const text = root.querySelector<HTMLTextAreaElement>(".tray .draft textarea")!
    text.value = "Less padding"
    text.dispatchEvent(new Event("change"))
    await vi.waitFor(async () => expect((await store.list())[0].pin.comment).toBe("Less padding"))
    root.querySelectorAll<HTMLButtonElement>(".tray .draft [data-action='delete']")[1].click()
    await vi.waitFor(async () => expect((await store.list()).map((d) => d.id)).toEqual(["a"]))
    await vi.waitFor(() => expect(root.querySelectorAll(".tray .draft")).toHaveLength(1))
  })

  it("collapses the tray", async () => {
    const { root, overlay } = setup([draft("a", "Too much padding")])
    await overlay.refresh()
    root.querySelector<HTMLButtonElement>(".tray [data-action='collapse']")!.click()
    expect(root.querySelector<HTMLElement>(".tray")!.dataset.collapsed).toBe("true")
  })

  it("opens a draft's marker to edit or delete it", async () => {
    const { root, overlay, store } = setup([draft("a", "Too much padding")])
    await overlay.refresh()
    root.querySelector<HTMLButtonElement>(".marker")!.click()
    expect(root.querySelector<HTMLTextAreaElement>(".popover textarea")!.value).toBe("Too much padding")
    root.querySelector<HTMLButtonElement>(".popover [data-action='delete']")!.click()
    await vi.waitFor(async () => expect(await store.list()).toEqual([]))
  })

  it("keeps a marker on its element as the page scrolls, and at its saved place, marked lost, when the element is gone", async () => {
    const { root, overlay } = setup([draft("a", "On save"), draft("b", "Gone", "/settings", ["#missing"])])
    let top = 300
    document.querySelector("#save")!.getBoundingClientRect = () => ({ left: 50, top, width: 80, height: 30, right: 130, bottom: top + 30, x: 50, y: top, toJSON: () => ({}) })
    await overlay.refresh()
    const [onSave, gone] = [...root.querySelectorAll<HTMLElement>(".marker")]
    expect(onSave.style.top).toBe("290px")
    expect(onSave.style.left).toBe("40px")
    expect(gone.dataset.lost).toBe("true")
    expect(gone.style.top).toBe("390px")
    top = 100
    window.dispatchEvent(new Event("scroll"))
    await vi.waitFor(() => expect(onSave.style.top).toBe("90px"))
  })
})

describe("a page that changes", () => {
  it("finds a lost marker's element when it appears", async () => {
    document.querySelector("#save")!.remove()
    const { root, overlay } = setup([draft("a", "On save")])
    await overlay.refresh()
    expect(root.querySelector<HTMLElement>(".marker")!.dataset.lost).toBe("true")
    document.body.insertAdjacentHTML("beforeend", `<button id="save">Save</button>`)
    overlay.relocate()
    expect(root.querySelector<HTMLElement>(".marker")!.dataset.lost).toBe("false")
  })
})

describe("the pin popover", () => {
  const pinSave = async (root: ShadowRoot) => {
    document.querySelector("#save")!.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }))
    await vi.waitFor(() => expect(root.querySelector(".popover textarea")).not.toBeNull())
    return root.querySelector<HTMLTextAreaElement>(".popover textarea")!
  }

  it("saves with Ctrl+Enter and cancels with Escape, which leaves pin mode on", async () => {
    const { overlay, root, store } = setup()
    overlay.setPinMode(true)
    let text = await pinSave(root)
    text.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true, composed: true }))
    expect(root.querySelector(".popover")).toBeNull()
    expect(root.querySelector(".marker")).toBeNull()
    expect(overlay.pinMode()).toBe(true)
    text = await pinSave(root)
    text.value = "Bolder"
    text.dispatchEvent(new Event("input"))
    text.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", ctrlKey: true }))
    await vi.waitFor(async () => expect((await store.list()).map((d) => d.pin.comment)).toEqual(["Bolder"]))
  })

  it("closes on the page's Escape before leaving pin mode", async () => {
    const { overlay, root } = setup()
    overlay.setPinMode(true)
    await pinSave(root)
    window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }))
    expect(root.querySelector(".popover")).toBeNull()
    expect(overlay.pinMode()).toBe(true)
    window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }))
    expect(overlay.pinMode()).toBe(false)
  })

  it("says why there is no screenshot, and keeps the pin", async () => {
    const { overlay, root, deps } = setup()
    deps.capture.mockImplementationOnce(async () => ({ pin: draft("x", "").pin, screenshotError: "the tab is not visible" }))
    overlay.setPinMode(true)
    await pinSave(root)
    expect(root.querySelector(".tray .status")!.textContent).toBe("No screenshot: the tab is not visible")
    expect(root.querySelector(".marker")).not.toBeNull()
  })

  it("shows a capture that failed as an error, with no marker", async () => {
    const { overlay, root, deps } = setup()
    deps.capture.mockRejectedValueOnce(new Error("Chrome refused"))
    overlay.setPinMode(true)
    document.querySelector("#save")!.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }))
    await vi.waitFor(() => expect(root.querySelector(".tray .status")!.textContent).toBe("Chrome refused"))
    expect(root.querySelector<HTMLElement>(".tray .status")!.dataset.kind).toBe("error")
    expect(root.querySelector(".marker")).toBeNull()
    expect(overlay.host.style.visibility).toBe("")
  })

  it("edits a draft from its marker", async () => {
    const { root, overlay, store } = setup([draft("a", "Too much padding")])
    await overlay.refresh()
    root.querySelector<HTMLButtonElement>(".marker")!.click()
    expect(root.querySelector(".popover .meta")!.textContent).toBe("#save")
    const text = root.querySelector<HTMLTextAreaElement>(".popover textarea")!
    text.value = "Less padding"
    text.dispatchEvent(new Event("input"))
    root.querySelector<HTMLButtonElement>(".popover [data-action='save']")!.click()
    await vi.waitFor(async () => expect((await store.list())[0].pin.comment).toBe("Less padding"))
    await vi.waitFor(() => expect(root.querySelector(".popover")).toBeNull())
    expect(root.querySelector(".marker")!.getAttribute("aria-label")).toBe("Pin 1: Less padding")
  })
})

describe("the tray", () => {
  it("is hidden with nothing to show, and invites a click while pinning", async () => {
    const { overlay, root } = setup()
    const tray = root.querySelector<HTMLElement>(".tray")!
    expect(tray.dataset.visible).toBe("false")
    overlay.setPinMode(true)
    expect(tray.dataset.visible).toBe("true")
    expect(tray.querySelector(".empty")!.textContent).toBe("Click an element on the page to pin it.")
    expect(tray.querySelector("[data-action='pin-mode']")!.textContent).toBe("Pinning")
    overlay.setPinMode(false)
    expect(tray.querySelector(".empty")!.textContent).toBe("No drafts.")
  })

  it("has no Send without a way to send, and says 1 draft", async () => {
    const { overlay, root } = setup([draft("a", "Too much padding")])
    await overlay.refresh()
    expect(root.querySelector<HTMLElement>(".tray .send")!.style.display).toBe("none")
    expect(root.querySelector(".tray .title")!.textContent).toBe("Scope · 1 draft")
  })

  it("leaves a comment being typed alone when it redraws", async () => {
    const { overlay, root } = setup([draft("a", "Too much padding")])
    await overlay.refresh()
    const text = root.querySelector<HTMLTextAreaElement>(".tray .draft textarea")!
    text.focus()
    text.value = "Half typ"
    await overlay.refresh()
    expect(root.querySelector<HTMLTextAreaElement>(".tray .draft textarea")).toBe(text)
    expect(text.value).toBe("Half typ")
  })

  it("expands again after collapsing", async () => {
    const { root, overlay } = setup([draft("a", "Too much padding")])
    await overlay.refresh()
    const collapse = root.querySelector<HTMLButtonElement>(".tray [data-action='collapse']")!
    collapse.click()
    expect(collapse.getAttribute("aria-label")).toBe("Expand")
    collapse.click()
    expect(root.querySelector<HTMLElement>(".tray")!.dataset.collapsed).toBe("false")
    expect(collapse.getAttribute("aria-label")).toBe("Collapse")
  })

  it("keeps its own presses from the page", () => {
    const { root } = setup()
    const page = vi.fn()
    document.addEventListener("pointerdown", page)
    root.querySelector(".tray")!.dispatchEvent(new MouseEvent("pointerdown", { bubbles: true, composed: true }))
    expect(page).not.toHaveBeenCalled()
    document.removeEventListener("pointerdown", page)
  })
})

describe("destroy", () => {
  it("takes the overlay off the page and gives the page its clicks back", () => {
    const { overlay } = setup()
    const page = vi.fn()
    document.querySelector("#save")!.addEventListener("click", page)
    overlay.setPinMode(true)
    overlay.destroy()
    expect(overlay.host.isConnected).toBe(false)
    document.querySelector<HTMLButtonElement>("#save")!.click()
    expect(page).toHaveBeenCalledOnce()
  })
})
