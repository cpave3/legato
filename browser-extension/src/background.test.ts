import { describe, expect, it, vi } from "vitest"
import { applyBadge, createMessageHandler, createPanelTracker, openPanelFromGesture, readsBadge } from "./background"

function dependencies() {
  return {
    syncTicketSites: vi.fn().mockResolvedValue({ sites: [] }),
    applyBadge: vi.fn().mockResolvedValue(undefined),
  }
}

describe("openPanelFromGesture", () => {
  it("opens the side panel before the draft is kept, while the click lasts", async () => {
    const calls: string[] = []
    let resolvePersist!: () => void
    const effects = {
      open: vi.fn(async () => { calls.push("open") }),
      persist: vi.fn(() => new Promise<void>((resolve) => { resolvePersist = resolve; calls.push("persist") })),
      notify: vi.fn(() => calls.push("notify")),
    }
    const result = openPanelFromGesture(4, effects)
    expect(calls).toEqual(["open", "persist"])
    resolvePersist()
    await result
    expect(calls).toEqual(["open", "persist", "notify"])
  })

  it("does not open an open panel again, which would close it, and still tells it", async () => {
    const effects = { persist: vi.fn().mockResolvedValue(undefined), open: vi.fn().mockResolvedValue(undefined), notify: vi.fn() }

    await openPanelFromGesture(4, effects, { alreadyOpen: true })

    expect(effects.open).not.toHaveBeenCalled()
    expect(effects.notify).toHaveBeenCalledWith(4)
  })
})

describe("createPanelTracker", () => {
  it("knows which windows have the side panel open", () => {
    const panels = createPanelTracker()
    expect(panels.isOpen(1)).toBe(false)

    const closeFirst = panels.opened(1)
    panels.opened(1)
    closeFirst()

    expect(panels.isOpen(1)).toBe(true)
    expect(panels.isOpen(2)).toBe(false)
  })
})

describe("the badge", () => {
  it("shows the sidebar's badge on its tab", async () => {
    const deps = dependencies()
    const handle = createMessageHandler(deps)
    const badge = { text: "1", tone: "needs", title: "Legato · 1 run needs you on a/b #1" }

    await expect(handle({ type: "pageBadge", tabId: 7, badge })).resolves.toEqual({ ok: true })
    expect(deps.applyBadge).toHaveBeenCalledWith(7, badge)
  })

  it("refuses a badge that is not one", async () => {
    const handle = createMessageHandler(dependencies())
    await expect(handle({ type: "pageBadge", tabId: 7, badge: { text: "12345", tone: "needs", title: "" } })).resolves.toMatchObject({ ok: false })
    await expect(handle({ type: "pageBadge", tabId: "7", badge: { text: "", tone: null, title: "Legato" } })).resolves.toMatchObject({ ok: false })
  })

  it("is coloured for the operator's attention, and cleared with its colour left alone", async () => {
    const action = { setBadgeText: vi.fn(), setBadgeBackgroundColor: vi.fn(), setBadgeTextColor: vi.fn(), setTitle: vi.fn() }
    await applyBadge(action, 3, { text: "2", tone: "live", title: "Legato · 2 runs going on a/b #1" })
    expect(action.setBadgeText).toHaveBeenCalledWith({ tabId: 3, text: "2" })
    expect(action.setBadgeBackgroundColor).toHaveBeenCalledWith({ tabId: 3, color: "#3ecf8e" })
    expect(action.setTitle).toHaveBeenCalledWith({ tabId: 3, title: "Legato · 2 runs going on a/b #1" })

    action.setBadgeBackgroundColor.mockClear()
    await applyBadge(action, 3, { text: "", tone: null, title: "Legato" })
    expect(action.setBadgeText).toHaveBeenLastCalledWith({ tabId: 3, text: "" })
    expect(action.setBadgeBackgroundColor).not.toHaveBeenCalled()
  })

  it("is asked of Legato by itself only on GitHub and the ticket sites", () => {
    const origins = ["https://acme.atlassian.net"]
    expect(readsBadge("https://github.com/cpave3/legato/pull/1", origins)).toBe(true)
    expect(readsBadge("https://acme.atlassian.net/browse/AG-1", origins)).toBe(true)
    expect(readsBadge("https://news.example.com/", origins)).toBe(false)
    expect(readsBadge("chrome://extensions", origins)).toBe(false)
    expect(readsBadge(undefined, origins)).toBe(false)
  })
})

describe("messages", () => {
  it("syncs the ticket sites when an extension page asks, with no tab", async () => {
    const deps = dependencies()
    await expect(createMessageHandler(deps)({ type: "syncTicketSites" })).resolves.toEqual({ ok: true, sites: [] })
    expect(deps.syncTicketSites).toHaveBeenCalled()
  })

  // The bubbles' messages are gone with them (LEG-795).
  it.each(["prepareGitHubWorkflow", "startPreparedWorkflow", "importTicket", "getReviewModel"])("no longer answers %s", async (type) => {
    await expect(createMessageHandler(dependencies())({ type })).resolves.toEqual({ ok: false, error: "Unsupported extension message" })
  })
})
