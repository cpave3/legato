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

function run(records: ProofRecord[], head = "aaaaaaa1111111") {
  const listeners: Record<string, () => void> = {}
  const legato = {
    context: vi.fn(async () => ({ head })),
    records: { list: vi.fn(async () => records) },
    files: { url: vi.fn(async (id: string) => `blob:${id}`) },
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
})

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
})
