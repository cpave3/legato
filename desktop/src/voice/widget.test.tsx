import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import "@testing-library/jest-dom/vitest"
import { act, cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { CAP, capped, initialModel, keyCaps, reduce, shown, surface, tail, type VoiceEvent, type WidgetModel } from "./model"
import { DRAG_FROM, useWidgetDrag } from "./drag"

// The app's events, as Rust emits them, and what the page asks of Rust.
const handlers = new Map<string, (e: { payload: unknown }) => void>()
const invoked: { cmd: string; args?: unknown }[] = []
let savedTheme = "legato"
let status = { ready: true, reason: "", setting: "", main: "tessitura" }
// Commands Rust refuses, with what it says.
const refused = new Map<string, string>()

vi.mock("@tauri-apps/api/event", () => ({
  listen: (name: string, handler: (e: { payload: unknown }) => void) => {
    handlers.set(name, handler)
    return Promise.resolve(() => handlers.delete(name))
  },
}))
vi.mock("@tauri-apps/api/core", () => ({
  invoke: (cmd: string, args?: unknown) => {
    invoked.push({ cmd, args })
    if (refused.has(cmd)) return Promise.reject(refused.get(cmd))
    if (cmd === "app_theme") return Promise.resolve(savedTheme)
    if (cmd === "voice_status") return Promise.resolve(status)
    if (cmd === "voice_key_info") return Promise.resolve({ key: "Meta+Alt+Space" })
    if (cmd === "voice_widget_layout") return Promise.resolve({ width: 480, height: 600, anchor: "top-right" })
    return Promise.resolve(null)
  },
}))

const { Widget } = await import("./Widget")

function emit(name: string, payload: unknown) {
  act(() => handlers.get(name)?.({ payload }))
}

const run = (...events: VoiceEvent[]): WidgetModel => events.reduce(reduce, initialModel)
const state = (s: string, reason?: string, setting?: string): VoiceEvent => ({ name: "voice-state", payload: { state: s, reason, setting } })

describe("what the widget draws", () => {
  it("is the capsule at rest and the card in a conversation", () => {
    expect(surface(initialModel)).toBe("capsule")
    expect(surface(run(state("connecting", "tessitura")))).toBe("capsule")
    for (const s of ["listening", "thinking", "speaking"]) expect(surface(run(state(s)))).toBe("card")
    expect(surface(run(state("not_ready", "Whisper isn't answering on tessitura", "voice.whisper_url")))).toBe("capsule")
  })

  it("says how a conversation ended, and nothing when the person ended it", () => {
    const heardNothing = run(state("listening"), state("idle", "no_speech"))
    expect(heardNothing.phase).toBe("ended")
    expect(surface(heardNothing)).toBe("card")
    expect(heardNothing.view.reason).toBe("no_speech")

    const takenOver = run(state("listening"), state("idle", "taken over by Pixel 9"))
    expect(takenOver.view.ended).toBe("taken over by Pixel 9")
    expect(surface(takenOver)).toBe("card")

    expect(surface(run(state("listening"), state("idle", "bye")))).toBe("capsule")
    expect(surface(run(state("speaking"), state("idle", "cancelled")))).toBe("capsule")
    // Answered in writing.
    expect(surface(run(state("thinking"), { name: "voice-caption", payload: { kind: "written", text: "" } }, state("idle", "done")))).toBe("card")
    expect(surface(run(state("speaking"), state("idle", "done")))).toBe("capsule")
  })

  it("keeps the card after the person stops the Reeve, ready to talk again", () => {
    // The app keeps the conversation and says idle with no reason.
    const stopped = run(state("speaking"), state("thinking"), state("idle"))
    expect(stopped.phase).toBe("talking")
    expect(stopped.view.state).toBe("idle")
    expect(surface(stopped)).toBe("card")
    expect(surface(run(state("speaking"), state("idle"), state("listening")))).toBe("card")
  })

  it("keeps the lines in order, the one playing lit", () => {
    const line = (id: string, status: "queued" | "playing" | "played" | "dropped"): VoiceEvent => ({ name: "voice-line", payload: { id, text: `Line ${id}.`, status } })
    let m = run(state("speaking"), line("a", "queued"), line("b", "queued"), line("a", "playing"))
    expect(m.view.lines.map((l) => l.id)).toEqual(["a", "b"])
    expect(m.view.speaking).toBe("a")
    m = reduce(m, line("a", "played"))
    expect(m.view.lines.map((l) => l.id)).toEqual(["b"])
    expect(m.view.speaking).toBe("")
  })

  it("follows the words, the pause bar and the level", () => {
    const m = run(
      state("listening"),
      { name: "voice-caption", payload: { kind: "partial", text: "turn the" } },
      { name: "voice-pause", payload: { ms: 500, of: 1000 } },
      { name: "voice-level", payload: { level: 0.4 } },
    )
    expect(m.view.partial).toBe("turn the")
    expect(m.view.pause).toBe(0.5)
    expect(m.view.level).toBe(0.4)
    const t = reduce(reduce(m, state("thinking")), { name: "voice-caption", payload: { kind: "heard", text: "turn the lights off" } })
    expect(t.view.heard).toBe("turn the lights off")
  })

  it("reads the key as key caps", () => {
    expect(keyCaps("Meta+Alt+Space")).toEqual(["Meta", "Alt", "Space"])
    expect(keyCaps("⌃⇧Space")).toEqual(["⌃⇧Space"])
    expect(keyCaps("")).toEqual([])
  })
})

// A line the Reeve says unprompted plays on the main's speakers, outside any
// conversation; the app tells the widget (voice-host-line, LEG-161).
describe("a line playing on the main's speakers", () => {
  const host = (id: string, status: "playing" | "ended", text = ""): VoiceEvent => ({ name: "voice-host-line", payload: { id, text, status } })

  it("shows the speaking card while it plays, then the capsule again", () => {
    const playing = run(host("3", "playing", "The build passed."))
    expect(surface(playing)).toBe("card")
    const view = shown(playing).view
    expect(view.state).toBe("speaking")
    expect(view.lines.map((l) => l.text)).toEqual(["The build passed."])
    expect(view.speaking).toBe(view.lines[0].id)
    expect(shown(playing).host).toBe(true)
    // Another line's end is not this one's.
    expect(surface(reduce(playing, host("2", "ended")))).toBe("card")
    const after = reduce(playing, host("3", "ended"))
    expect(surface(after)).toBe("capsule")
    expect(shown(after).host).toBe(false)
  })

  it("shows over the not-ready capsule, a kept conversation and an ended card, and gives each back", () => {
    for (const before of [
      run(state("not_ready", "Whisper isn't answering on tessitura", "voice.whisper_url")),
      run(state("speaking"), state("idle")),
      run(state("listening"), state("idle", "no_speech")),
    ]) {
      const during = reduce(before, host("1", "playing", "Done."))
      expect(shown(during).view.state).toBe("speaking")
      const after = reduce(during, host("1", "ended"))
      expect(after.phase).toBe(before.phase)
      expect(surface(after)).toBe(surface(before))
      expect(shown(after).view).toEqual(shown(before).view)
    }
  })

  it("leaves a turn as it is: listening, thinking and the Reeve's answer win", () => {
    for (const turn of [state("connecting", "tessitura"), state("listening"), state("thinking"), state("speaking")]) {
      const before = run(turn)
      const during = reduce(before, host("1", "playing", "Agent finished."))
      expect(surface(during)).toBe(surface(before))
      expect(shown(during).view).toEqual(shown(before).view)
      expect(shown(during).host).toBe(false)
    }
  })

  it("shows when the turn ends while the line still plays", () => {
    const m = run(state("listening"), host("1", "playing", "Agent finished."), state("idle", "bye"))
    expect(shown(m).view.state).toBe("speaking")
    expect(surface(m)).toBe("card")
  })
})

describe("a long transcript", () => {
  const words = (n: number) => Array.from({ length: n }, (_, i) => `word${i}`).join(" ")

  it("keeps only its end, after an ellipsis, from the start of a word", () => {
    expect(tail("turn the lights off", 40)).toBe("turn the lights off")
    const long = words(100)
    const t = tail(long, 60)
    expect(t.startsWith("…")).toBe(true)
    expect(long.endsWith(t.slice(1))).toBe(true)
    expect(t.length).toBeLessThanOrEqual(61)
    expect(t.slice(1)).toMatch(/^word\d+ /)
  })

  it("is cut to the latest words in every part the card shows", () => {
    const long = words(200)
    const view = capped({ ...initialModel.view, partial: long, heard: long, activity: long, ended: long })
    expect(view.partial.length).toBeLessThanOrEqual(CAP.partial + 1)
    expect(view.heard.length).toBeLessThanOrEqual(CAP.heard + 1)
    expect(view.activity.length).toBeLessThanOrEqual(CAP.activity + 1)
    expect(view.ended.length).toBeLessThanOrEqual(CAP.heard + 1)
    expect(view.partial.endsWith("word199")).toBe(true)
  })

  it("speaks the line playing, and leaves the lines to come that do not fit for later", () => {
    const lines = [
      { id: "a", text: words(80), url: "" },
      { id: "b", text: "Done.", url: "" },
      { id: "c", text: words(30), url: "" },
    ]
    const view = capped({ ...initialModel.view, state: "speaking", lines, speaking: "a" })
    expect(view.lines.map((l) => l.id)).toEqual(["a"])
    expect(view.lines[0].text.length).toBeLessThanOrEqual(CAP.lines + 1)
    const short = capped({ ...initialModel.view, state: "speaking", lines: [{ id: "a", text: "Yes.", url: "" }, { id: "b", text: "Done.", url: "" }], speaking: "a" })
    expect(short.lines.map((l) => l.text)).toEqual(["Yes.", "Done."])
  })
})

describe("the widget page", () => {
  beforeEach(() => {
    handlers.clear()
    invoked.length = 0
    refused.clear()
    status = { ready: true, reason: "", setting: "", main: "tessitura" }
  })
  afterEach(cleanup)

  const actions = () => invoked.filter((i) => i.cmd === "voice_action").map((i) => (i.args as { action: string }).action)

  it("restores the widget theme, follows changes while open, and restores it on reload", async () => {
    savedTheme = "ocular-light"
    const first = render(<Widget />)
    await waitFor(() => expect(document.documentElement.dataset.theme).toBe("ocular-light"))
    expect(document.documentElement.style.getPropertyValue("--theme-surface")).toBe(document.documentElement.style.getPropertyValue("--panel"))
    expect(document.documentElement.style.getPropertyValue("--theme-text")).toBe("#252B33")
    const style = document.documentElement.style
    expect(style.getPropertyValue("--theme-voice-start")).toBe(style.getPropertyValue("--theme-keyword"))
    expect(style.getPropertyValue("--theme-identity")).toBe(style.getPropertyValue("--theme-keyword"))
    expect(style.getPropertyValue("--material-identitySurface")).toMatch(/^#[0-9A-F]{6}$/)
    expect(style.getPropertyValue("--material-noticeSurface")).toMatch(/^#[0-9A-F]{6}$/)
    expect(document.documentElement.style.colorScheme).toBe("light")
    expect(screen.getByTestId("voice-capsule")).toBeInTheDocument()
    emit("voice-state", { state: "listening" })
    emit("app-theme-changed", "dracula")
    expect(screen.getByTestId("voice-card")).toBeInTheDocument()
    expect(document.documentElement.style.getPropertyValue("--theme-canvas")).toBe("#282A36")
    expect(style.getPropertyValue("--theme-voice-start")).toBe(style.getPropertyValue("--theme-success"))
    expect(style.getPropertyValue("--theme-identity")).toBe(style.getPropertyValue("--theme-link"))
    first.unmount()
    await act(async () => {})
    expect(handlers.has("app-theme-changed")).toBe(false)
    savedTheme = "ocular-dark"
    const reloaded = render(<Widget />)
    await waitFor(() => expect(document.documentElement.dataset.theme).toBe("ocular-dark"))
    emit("app-theme-changed", "legato")
    expect(document.documentElement.style.getPropertyValue("--theme-surface")).toBe("")
    for (const role of ["theme-voice-start", "theme-identity", "material-identitySurface", "material-noticeSurface"]) {
      expect(style.getPropertyValue(`--${role}`)).toBe("")
    }
    expect(document.documentElement.style.colorScheme).toBe("dark")
    reloaded.unmount()
    savedTheme = "legato"
  })

  it("shows the ready capsule with the main and the key, and a click talks", async () => {
    render(<Widget />)
    expect(await screen.findByText(/tessitura · ready/)).toBeInTheDocument()
    expect(screen.getByLabelText("Key: Meta, Alt, Space")).toBeInTheDocument()
    fireEvent.click(screen.getByTestId("voice-capsule"))
    expect(actions()).toEqual(["talk"])
  })

  it("says when a press fails, until the same press works", async () => {
    refused.set("voice_action", "the main is gone")
    render(<Widget />)
    await screen.findByText(/tessitura · ready/)
    fireEvent.click(screen.getByTestId("voice-capsule"))
    expect(await screen.findByRole("alert")).toHaveTextContent("Could not start talking: the main is gone")
    refused.delete("voice_action")
    fireEvent.click(screen.getByTestId("voice-capsule"))
    await waitFor(() => expect(screen.queryByRole("alert")).not.toBeInTheDocument())
  })

  it("says when it cannot ask whether the main can listen", async () => {
    refused.set("voice_status", "no main is chosen")
    render(<Widget />)
    expect(await screen.findByRole("alert")).toHaveTextContent("Could not ask whether the main can listen: no main is chosen")
  })

  it("shows why it is not ready, and Open settings opens the main's setting", async () => {
    status = { ready: false, reason: "The Reeve's voice is off on tessitura", setting: "reeve.voice.enabled", main: "tessitura" }
    render(<Widget />)
    expect(await screen.findByText("The Reeve's voice is off on tessitura")).toBeInTheDocument()
    fireEvent.click(screen.getByText("Open settings"))
    expect(invoked).toContainEqual({ cmd: "voice_open_settings", args: { setting: "reeve.voice.enabled" } })
  })

  it("draws the card as the app's events come, with the bound key to send", async () => {
    render(<Widget />)
    await screen.findByText(/tessitura · ready/)
    emit("voice-state", { state: "listening" })
    expect(screen.getByTestId("voice-card")).toHaveAttribute("data-state", "listening")
    expect(screen.getByText("Meta+Alt+Space to send")).toBeInTheDocument()
    fireEvent.click(screen.getByText("Send now"))
    emit("voice-state", { state: "speaking" })
    emit("voice-line", { id: "a", text: "The lights are off.", status: "queued" })
    emit("voice-line", { id: "a", text: "The lights are off.", status: "playing" })
    expect(screen.getByTestId("voice-caption")).toHaveTextContent("The lights are off.")
    fireEvent.click(screen.getByText("Reply"))
    fireEvent.click(screen.getByText("Stop"))
    expect(actions()).toEqual(["send", "reply", "stop"])
    emit("voice-state", { state: "idle", reason: "bye" })
    expect(screen.getByTestId("voice-capsule")).toBeInTheDocument()
  })

  it("shows the speaking card while a line plays on the main's speakers, with no buttons, then the capsule", async () => {
    render(<Widget />)
    await screen.findByText(/tessitura · ready/)
    emit("voice-host-line", { id: "7", text: "The build on LEG-160 passed.", status: "playing" })
    expect(screen.getByTestId("voice-card")).toHaveAttribute("data-state", "speaking")
    expect(screen.getByTestId("voice-caption")).toHaveTextContent("The build on LEG-160 passed.")
    expect(screen.queryByText("Stop")).not.toBeInTheDocument()
    expect(screen.queryByText("Reply")).not.toBeInTheDocument()
    emit("voice-host-line", { id: "7", text: "", status: "ended" })
    expect(screen.getByTestId("voice-capsule")).toBeInTheDocument()
  })

  it("shows the end of a long dictation, not the start", async () => {
    render(<Widget />)
    await screen.findByText(/tessitura · ready/)
    emit("voice-state", { state: "listening" })
    const said = Array.from({ length: 120 }, (_, i) => `w${i}`).join(" ")
    emit("voice-caption", { kind: "partial", text: said })
    const card = screen.getByTestId("voice-card")
    expect(card).toHaveTextContent("w119")
    expect(card).toHaveTextContent("…")
    expect(card).not.toHaveTextContent(/\bw0\b/)
  })

  it("is dragged from the capsule, and a drag is not a click", async () => {
    render(<Widget />)
    await screen.findByText(/tessitura · ready/)
    const capsule = screen.getByTestId("voice-capsule")
    fireEvent.pointerDown(capsule, { pointerId: 1, button: 0, clientX: 10, clientY: 10 })
    fireEvent.pointerMove(capsule, { pointerId: 1, clientX: 40, clientY: 25 })
    await act(async () => {})
    fireEvent.pointerUp(capsule, { pointerId: 1, clientX: 40, clientY: 25 })
    fireEvent.click(capsule)
    await act(async () => {})
    const drags = invoked.filter((i) => i.cmd.startsWith("voice_widget_drag"))
    expect(drags).toEqual([
      { cmd: "voice_widget_drag_start", args: undefined },
      { cmd: "voice_widget_drag_move", args: { dx: 30, dy: 15 } },
      { cmd: "voice_widget_drag_end", args: undefined },
    ])
    expect(actions()).toEqual([])
    // The next click talks again.
    fireEvent.click(capsule)
    expect(actions()).toEqual(["talk"])
  })

  it("keeps to the most Rust says fits on the screen, aligned to its anchor's side", async () => {
    const { container } = render(<Widget />)
    await screen.findByText(/tessitura · ready/)
    const root = container.querySelector(".voice-widget") as HTMLElement
    expect(root).toHaveAttribute("data-anchor", "top-right")
    expect(root.style.getPropertyValue("--widget-max-h")).toBe("600px")
    expect(root.style.getPropertyValue("--widget-max-w")).toBe("480px")
    // Dropped at the bottom of a smaller screen.
    emit("voice-widget-layout", { width: 400, height: 380, anchor: "bottom" })
    expect(root).toHaveAttribute("data-anchor", "bottom")
    expect(root.style.getPropertyValue("--widget-max-h")).toBe("380px")
  })

  it("has a close button on the capsule that hides the widget, and does not talk", async () => {
    render(<Widget />)
    await screen.findByText(/tessitura · ready/)
    const close = screen.getByRole("button", { name: "Hide the voice widget" })
    // A real button, not inside the capsule's own.
    expect(close.tagName).toBe("BUTTON")
    expect(screen.getByTestId("voice-capsule")).not.toContainElement(close)
    fireEvent.pointerDown(close, { pointerId: 1, button: 0, clientX: 10, clientY: 10 })
    fireEvent.pointerMove(close, { pointerId: 1, clientX: 40, clientY: 25 })
    fireEvent.pointerUp(close, { pointerId: 1, clientX: 40, clientY: 25 })
    fireEvent.click(close)
    await act(async () => {})
    expect(invoked.map((i) => i.cmd)).toContain("voice_widget_hide")
    // Pressing it neither drags the widget nor talks.
    expect(invoked.filter((i) => i.cmd.startsWith("voice_widget_drag"))).toEqual([])
    expect(actions()).toEqual([])
  })

  it("has the close button when voice is not ready too", async () => {
    status = { ready: false, reason: "The Reeve's voice is off on tessitura", setting: "reeve.voice.enabled", main: "tessitura" }
    render(<Widget />)
    await screen.findByText("The Reeve's voice is off on tessitura")
    fireEvent.click(screen.getByRole("button", { name: "Hide the voice widget" }))
    expect(invoked.map((i) => i.cmd)).toContain("voice_widget_hide")
  })

  it("has no close button on the card, whose own close ends the conversation", async () => {
    render(<Widget />)
    await screen.findByText(/tessitura · ready/)
    emit("voice-state", { state: "listening" })
    expect(screen.queryByRole("button", { name: "Hide the voice widget" })).not.toBeInTheDocument()
  })

  it("asks Rust for its menu on a right click", async () => {
    render(<Widget />)
    await screen.findByText(/tessitura · ready/)
    fireEvent.contextMenu(screen.getByTestId("voice-capsule"))
    expect(invoked.map((i) => i.cmd)).toContain("voice_widget_menu")
  })

  it("shows approvals as they arrive, in the feed under the capsule, with no conversation", async () => {
    render(<Widget />)
    await screen.findByText(/tessitura · ready/)
    expect(screen.queryByTestId("widget-feed")).not.toBeInTheDocument()
    emit("voice-approvals", [{
      server: "s1",
      server_name: "tessitura",
      approval: { id: "ap-1", source: "reeve_change_set", title: "Run a command on the host", signed: true, options: [{ id: "allow", label: "Approve", kind: "allow" }], details: {} },
    }])
    const feed = screen.getByTestId("widget-feed")
    expect(feed).toHaveTextContent("Reeve: Run a command on the host")
    expect(feed.className).toContain("border-[var(--theme-warning,rgba(232,181,58,0.4))]")
    fireEvent.click(screen.getByRole("button", { name: /Reeve: Run a command/ }))
    expect(screen.getByText("Reeve:")).toHaveClass("text-[var(--voice-dim)]")
    expect(screen.getByRole("button", { name: /Reeve: Run a command/ })).toHaveClass("text-[var(--voice-text)]")
    expect(screen.getByRole("button", { name: "◈ Approve" })).toHaveClass("voice-primary")
    // Voice on top, the feed under it.
    const capsule = screen.getByTestId("voice-capsule")
    expect(capsule.compareDocumentPosition(feed) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })
})

describe("dragging", () => {
  beforeEach(() => { invoked.length = 0 })
  afterEach(cleanup)

  function Box() {
    const drag = useWidgetDrag()
    return (
      <div data-testid="box" {...drag}>
        <button type="button" onClick={() => invoked.push({ cmd: "clicked" })}>Talk</button>
        <div data-no-drag><button type="button" onClick={() => invoked.push({ cmd: "approved" })}>Approve</button></div>
      </div>
    )
  }
  const cmds = () => invoked.map((i) => i.cmd)

  it("is a click when the pointer moves less than the drag distance", () => {
    render(<Box />)
    const talk = screen.getByText("Talk")
    fireEvent.pointerDown(talk, { pointerId: 1, button: 0, clientX: 10, clientY: 10 })
    fireEvent.pointerMove(talk, { pointerId: 1, clientX: 10 + DRAG_FROM - 1, clientY: 10 })
    fireEvent.pointerUp(talk, { pointerId: 1 })
    fireEvent.click(talk)
    expect(cmds()).toEqual(["clicked"])
  })

  it("never starts from inside [data-no-drag]", () => {
    render(<Box />)
    const approve = screen.getByText("Approve")
    fireEvent.pointerDown(approve, { pointerId: 1, button: 0, clientX: 10, clientY: 10 })
    fireEvent.pointerMove(approve, { pointerId: 1, clientX: 80, clientY: 60 })
    fireEvent.pointerUp(approve, { pointerId: 1 })
    fireEvent.click(approve)
    expect(cmds()).toEqual(["approved"])
  })

  it("ignores the right button, which opens the menu", () => {
    render(<Box />)
    const talk = screen.getByText("Talk")
    fireEvent.pointerDown(talk, { pointerId: 1, button: 2, clientX: 10, clientY: 10 })
    fireEvent.pointerMove(talk, { pointerId: 1, clientX: 80, clientY: 60 })
    expect(cmds()).toEqual([])
  })

  it("sends one move at a time, each from where the widget took hold", async () => {
    render(<Box />)
    const box = screen.getByTestId("box")
    fireEvent.pointerDown(box, { pointerId: 1, button: 0, clientX: 10, clientY: 10 })
    fireEvent.pointerMove(box, { pointerId: 1, clientX: 30, clientY: 10 })
    // Still moving the window: this one is stale, and dropped.
    fireEvent.pointerMove(box, { pointerId: 1, clientX: 50, clientY: 10 })
    await act(async () => {})
    // The window has moved 20: the pointer is 5 past where it took hold.
    fireEvent.pointerMove(box, { pointerId: 1, clientX: 15, clientY: 12 })
    await act(async () => {})
    fireEvent.pointerUp(box, { pointerId: 1 })
    await act(async () => {})
    expect(invoked.filter((i) => i.cmd === "voice_widget_drag_move").map((i) => i.args)).toEqual([{ dx: 20, dy: 0 }, { dx: 5, dy: 2 }])
    expect(cmds().at(-1)).toBe("voice_widget_drag_end")
  })
})
