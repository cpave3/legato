import { readFileSync } from "node:fs"
import { resolve } from "node:path"
import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

// The proof plugin's page (plugins/proof, LEG-1043), run on a stand-in
// window.legato: what it shows of the records the plugin's tool kept.
const page = readFileSync(resolve(__dirname, "../../../../plugins/proof/index.html"), "utf8")

interface ProofRecord {
  id: string
  tool: string
  created_at: string
  head: string
  truncated: string[]
  input: unknown
  files?: { id: string; name: string; size: number; media_type: string }[]
}

const submission: ProofRecord = {
  id: "rec_1", tool: "submit_proof", created_at: "2026-12-09T10:00:00Z", head: "aaaaaaa1111111", truncated: ["/cases/0/evidence/1/output"],
  input: {
    title: "Hide the package total", summary: "The total is gone.",
    cases: [
      { claim: "The total is hidden", verdict: "shown", evidence: [
        { kind: "image", file: "file_1", caption: "The summary page" },
        { kind: "command", command: "go test ./...", output: "ok", exit_code: 0 },
      ] },
      { claim: "Nothing else moved", verdict: "partial", notes: "Checked by eye", evidence: [
        { kind: "note", text: "The layout matches." },
        { kind: "link", url: "https://example.com/pr/1", label: "The pull request" },
      ] },
    ],
  },
}

const manifest = {
  version: 1, durationMs: 90000,
  chapters: [{ title: "The summary page", startMs: 0, endMs: 30000 }, { title: "The total, gone", startMs: 30000, endMs: 90000 }],
  scenes: [
    { id: "a", kind: "card", startMs: 0, durationMs: 30000, cues: [{ startMs: 0, endMs: 2500, text: "Here is the page." }] },
    { id: "b", kind: "code", startMs: 30000, durationMs: 60000, cues: [{ startMs: 30000, endMs: 33000, text: "The total is gone." }] },
  ],
}

const walkThrough: ProofRecord = {
  id: "rec_v", tool: "submit_proof", created_at: "2026-12-09T12:00:00Z", head: "aaaaaaa1111111", truncated: [],
  files: [
    { id: "file_v", name: "walk.mp4", size: 12_400_000, media_type: "video/mp4" },
    { id: "file_p", name: "walk.contact.png", size: 2000, media_type: "image/png" },
    { id: "file_m", name: "walk.manifest.json", size: 900, media_type: "text/plain; charset=utf-8" },
  ],
  input: {
    title: "Walk through the summary", summary: "Watch it.",
    cases: [{ claim: "The total is hidden", verdict: "shown", evidence: [
      { kind: "video", file: "file_v", caption: "The walk-through", poster: "file_p", manifest: "file_m" },
    ] }],
  },
}

function run(records: ProofRecord[], head = "aaaaaaa1111111", context: object = { head }) {
  const listeners: Record<string, () => void> = {}
  const legato = {
    context: vi.fn(async () => context),
    records: { list: vi.fn(async () => records) },
    files: {
      url: vi.fn(async (id: string) => `blob:${id}`),
      blob: vi.fn(async (id: string) => new Blob([id === "file_m" ? JSON.stringify(manifest) : ""], { type: "text/plain" })),
      stream: vi.fn(async (id: string) => ({ url: `https://legato.local/plugin-media/tok-${id}`, media_type: "video/mp4", size: 12_400_000, expires_at: "" })),
    },
    openLink: vi.fn(async () => null),
    on: (name: string, callback: () => void) => { listeners[name] = callback; return () => {} },
  }
  const doc = new DOMParser().parseFromString(page, "text/html")
  const script = doc.querySelector("script")!.textContent!
  doc.querySelector("script")!.remove()
  document.body.innerHTML = doc.body.innerHTML
  new Function("legato", script)(legato)
  return { legato, tell: (name: string) => listeners[name]() }
}

afterEach(() => {
  cleanup()
  document.body.innerHTML = ""
  vi.restoreAllMocks()
})

// jsdom plays nothing; a browser that plays mp4 says so.
const playsMP4 = () => vi.spyOn(HTMLMediaElement.prototype, "canPlayType").mockImplementation((type: string) => (type.startsWith("video/mp4") ? "probably" : ""))

describe("the proof page", () => {
  it("says how proof is submitted when there is none", async () => {
    run([])
    expect(await screen.findByText(/No proof has been submitted for this task/)).toBeTruthy()
    expect(document.body.textContent).toContain("submit_proof")
  })

  it("shows a submission with each kind of evidence", async () => {
    const { legato } = run([submission])
    const detail = await screen.findByRole("region", { name: "Submission" })
    expect(within(detail).getByRole("heading", { name: "Hide the package total" })).toBeTruthy()
    expect(detail.textContent).toContain("The total is gone.")
    const first = within(detail).getByRole("article", { name: "The total is hidden" })
    expect(first.textContent).toContain("Shown")
    await waitFor(() => expect(within(first).getByRole<HTMLImageElement>("img", { name: "The summary page" }).src).toBe("blob:file_1"))
    expect(legato.files.url).toHaveBeenCalledWith("file_1")
    expect(first.textContent).toContain("$ go test ./...")
    expect(first.textContent).toContain("exit 0")
    expect(first.textContent).toContain("this is the first 20,000")
    const second = within(detail).getByRole("article", { name: "Nothing else moved" })
    expect(second.textContent).toContain("Partial")
    expect(second.textContent).toContain("Checked by eye")
    expect(second.textContent).toContain("The layout matches.")
    fireEvent.click(within(second).getByRole("button", { name: "The pull request (https://example.com/pr/1)" }))
    expect(legato.openLink).toHaveBeenCalledWith("https://example.com/pr/1")
    const row = within(screen.getByRole("list", { name: "Submissions" })).getByRole("button")
    expect(row.textContent).toContain("1 shown, 1 partial")
    expect(row.textContent).toContain("aaaaaaa")
    expect(row.textContent).not.toContain("Stale")
  })

  it("enlarges a screenshot, and Escape closes only that", async () => {
    run([submission])
    fireEvent.click(await screen.findByRole("button", { name: "Enlarge The summary page" }))
    const close = screen.getByRole("button", { name: "Close the enlarged image" })
    const escape = new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })
    document.dispatchEvent(escape)
    expect(escape.defaultPrevented).toBe(true)
    expect(close.isConnected).toBe(false)
  })

  it("marks a submission stale once the branch has moved", async () => {
    run([submission], "bbbbbbb2222222")
    const row = await screen.findByRole("list", { name: "Submissions" })
    await waitFor(() => expect(row.textContent).toContain("Stale"))
  })

  it("shows a new submission when the plugin keeps one, newest first", async () => {
    const { legato, tell } = run([submission])
    await screen.findByRole("region", { name: "Submission" })
    const newer = { ...submission, id: "rec_2", created_at: "2026-12-09T11:00:00Z", input: { ...(submission.input as object), title: "Second try" } }
    legato.records.list.mockResolvedValue([newer, submission])
    tell("records")
    const rows = await waitFor(() => {
      const found = within(screen.getByRole("list", { name: "Submissions" })).getAllByRole("button")
      expect(found).toHaveLength(2)
      return found
    })
    expect(rows[0].textContent).toContain("Second try")
    expect(rows[0].textContent).toContain("New")
  })

  it("plays a video from its stream, with its poster, caption, size and chapters", async () => {
    playsMP4()
    vi.spyOn(URL, "createObjectURL").mockReturnValue("blob:captions")
    const { legato } = run([walkThrough])
    const player = await screen.findByLabelText<HTMLVideoElement>("The walk-through", { selector: "video" })
    await waitFor(() => expect(player.src).toBe("https://legato.local/plugin-media/tok-file_v"))
    expect(legato.files.stream).toHaveBeenCalledWith("file_v")
    expect(player.autoplay).toBe(false)
    expect(player.controls).toBe(true)
    expect(player.preload).toBe("metadata")
    await waitFor(() => expect(player.poster).toBe("blob:file_p"))
    const figure = player.closest("figure")!
    expect(figure.textContent).toContain("The walk-through")
    expect(figure.textContent).toContain("12 MB")
    Object.defineProperty(player, "duration", { value: 90, configurable: true })
    fireEvent(player, new Event("loadedmetadata"))
    expect(figure.textContent).toContain("1:30 · 12 MB")
    const chapters = await within(figure).findByRole("list", { name: "Chapters" })
    const second = within(chapters).getByRole("button", { name: /0:30\s*The total, gone/ })
    fireEvent.click(second)
    expect(player.currentTime).toBe(30)
    fireEvent(player, new Event("timeupdate"))
    expect(second.getAttribute("aria-current")).toBe("true")
    const track = player.querySelector("track")!
    expect(track.kind).toBe("captions")
    expect(track.src).toBe("blob:captions")
  })

  it("plays a video in the full window, and Escape brings it back", async () => {
    playsMP4()
    run([walkThrough])
    const player = await screen.findByLabelText<HTMLVideoElement>("The walk-through", { selector: "video" })
    const stage = player.parentElement!
    fireEvent.click(screen.getByRole("button", { name: "Play The walk-through in the full window" }))
    const theater = screen.getByRole("dialog", { name: "The walk-through" })
    expect(theater.contains(player)).toBe(true)
    fireEvent.click(within(theater).getByRole("button", { name: "Close the full window" }))
    expect(theater.isConnected).toBe(false)
    expect(stage.contains(player)).toBe(true)
    fireEvent.click(screen.getByRole("button", { name: "Play The walk-through in the full window" }))
    const escape = new KeyboardEvent("keydown", { key: "Escape", bubbles: true, cancelable: true })
    document.dispatchEvent(escape)
    expect(escape.defaultPrevented).toBe(true)
    expect(screen.queryByRole("dialog")).toBeNull()
    expect(stage.contains(player)).toBe(true)
  })

  it("makes no player for a video the page cannot play", async () => {
    vi.spyOn(HTMLMediaElement.prototype, "canPlayType").mockReturnValue("")
    const { legato } = run([walkThrough])
    expect(await screen.findByText(/cannot play this video here/)).toBeTruthy()
    expect(document.querySelector("video")).toBeNull()
    expect(legato.files.stream).not.toHaveBeenCalled()
  })

  it("says why a video cannot be streamed", async () => {
    playsMP4()
    // The page draws once the records are read, after this.
    const { legato } = run([walkThrough])
    legato.files.stream.mockRejectedValue(new Error("no such file"))
    expect((await screen.findByRole("alert")).textContent).toBe("Could not stream the video: no such file")
    expect(document.querySelector("video")).toBeNull()
  })

  it("says where the proof is for a task away on a worker", async () => {
    run([], "", { changes: { unavailable: { reason: "away", message: "on erebus" } } })
    expect(await screen.findByText(/works on another Legato, a worker/)).toBeTruthy()
  })
})
