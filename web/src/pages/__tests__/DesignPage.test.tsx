import "@testing-library/jest-dom/vitest"
import { fireEvent, screen, waitFor, within } from "@testing-library/react"
import { MemoryRouter, Route, Routes } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"
import { DesignPage } from "../DesignPage"
import type { DesignComment, DesignView } from "../../lib/design"
import { renderWithQueryClient } from "../../test/renderWithQueryClient"

const { fetchDesign, addDesignComment, updateDesignComment, designAction } = vi.hoisted(() => ({
  fetchDesign: vi.fn(),
  addDesignComment: vi.fn(),
  updateDesignComment: vi.fn(),
  designAction: vi.fn(),
}))
const { goTo } = vi.hoisted(() => ({ goTo: vi.fn() }))

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "" }) }))
vi.mock("../../hooks/useRunningAgent", () => ({ useSubjectAgent: goTo }))
vi.mock("../../lib/design", async importOriginal => {
  const actual = await importOriginal<typeof import("../../lib/design")>()
  return { ...actual, fetchDesign, addDesignComment, updateDesignComment, designAction }
})

const ORIGIN = "http://localhost:39872"

function comment(fields: Partial<DesignComment> & { id: string; body: string }): DesignComment {
  return { revision_id: "dr-2", revision: 2, created_at: "2026-12-01T10:00:00Z", ...fields }
}

function view(overrides: Partial<DesignView> = {}): DesignView {
  return {
    design: { id: "dz-1", task_id: "T-1", name: "sidebar", title: "Sidebar navigation", summary: "", status: "proposed", latest_revision: 2, created_at: "", updated_at: "" },
    revision: { id: "dr-2", design_id: "dz-1", revision: 2, bytes: 100, created_at: "" },
    frames: [
      { id: "desktop", name: "Desktop", entry: "desktop.html", width: 1280, height: 800, url: "/r/dr-2/desktop.html" },
      { id: "phone", name: "Phone", entry: "phone.html", width: 390, height: 844, url: "/r/dr-2/phone.html" },
    ],
    files: [],
    revisions: [
      { id: "dr-1", revision: 1, bytes: 90, created_at: "" },
      { id: "dr-2", revision: 2, bytes: 100, created_at: "" },
    ],
    comments: [
      comment({ id: "c1", frame_id: "desktop", x: 0.25, y: 0.5, viewport_w: 1280, viewport_h: 800, hint_selector: "nav#side", hint_text: "<img src=x onerror=alert(1)>", body: "Make the nav wider", created_at: "2026-12-01T10:01:00Z" }),
      comment({ id: "c2", revision_id: "dr-1", revision: 1, frame_id: "phone", x: 0.5, y: 0.1, body: "Old note", created_at: "2026-12-01T09:00:00Z" }),
      comment({ id: "c3", revision_id: "dr-1", revision: 1, frame_id: "tablet", x: 0.5, y: 0.5, body: "Tablet note", created_at: "2026-12-01T09:01:00Z" }),
      comment({ id: "c4", body: "Overall fine", created_at: "2026-12-01T10:02:00Z" }),
      comment({ id: "c5", frame_id: "desktop", x: 0.9, y: 0.9, body: "Fixed already", resolved_at: "2026-12-01T11:00:00Z", created_at: "2026-12-01T10:03:00Z" }),
    ],
    content_origin: ORIGIN,
    ...overrides,
  }
}

let narrow = false

beforeEach(() => {
  narrow = false
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: narrow && query.includes("max-width"),
    media: query,
    addEventListener: () => {},
    removeEventListener: () => {},
  }))
  goTo.mockReset().mockReturnValue({ live: null, ended: null, related: [], loading: false })
  fetchDesign.mockReset().mockResolvedValue(view())
  addDesignComment.mockReset().mockImplementation(async (_base: string, _id: string, input: { body: string }) => comment({ id: "new", body: input.body }))
  updateDesignComment.mockReset().mockImplementation(async (_base: string, _id: string, commentId: string, change: { body?: string }) => comment({ id: commentId, body: change.body ?? "" }))
  designAction.mockReset().mockResolvedValue({ status: "ok" })
})

afterEach(() => {
  vi.unstubAllGlobals()
})

function renderPage(path = "/designs/dz-1") {
  return renderWithQueryClient(
    <MemoryRouter initialEntries={[path]}>
      <Routes><Route path="/designs/:designId" element={<DesignPage />} /></Routes>
    </MemoryRouter>,
  )
}

const frameOf = (name: string) => screen.getByTitle(`Design frame: ${name}`) as HTMLIFrameElement

async function placePin(frameName: string, at: { clientX: number; clientY: number }, box: { left: number; top: number; width: number; height: number }) {
  fireEvent.click(screen.getByRole("button", { name: "Pin" }))
  const overlay = screen.getByLabelText(`Place a pin on ${frameName}`)
  overlay.getBoundingClientRect = () => ({ ...box, right: box.left + box.width, bottom: box.top + box.height, x: box.left, y: box.top, toJSON: () => ({}) })
  const post = vi.spyOn(frameOf(frameName).contentWindow!, "postMessage")
  fireEvent.click(overlay, at)
  return post
}

describe("DesignPage", () => {
  it("shows each frame as a sandboxed iframe of the content origin, never of Legato's", async () => {
    const { container } = renderPage()
    await screen.findByTitle("Design frame: Desktop")
    for (const [name, url] of [["Desktop", "/r/dr-2/desktop.html"], ["Phone", "/r/dr-2/phone.html"]]) {
      const frame = frameOf(name)
      expect(frame.getAttribute("sandbox")).toBe("allow-scripts")
      expect(frame.getAttribute("src")).toBe(ORIGIN + url)
      expect(frame.getAttribute("referrerpolicy")).toBe("no-referrer")
      expect(frame.getAttribute("allow")).toBe("")
      expect(frame.hasAttribute("srcdoc")).toBe(false)
    }
    expect(container.innerHTML).not.toContain("allow-same-origin")
    expect(screen.getByRole("heading", { name: "Sidebar navigation" })).toBeInTheDocument()
  })

  it("says why the frames cannot show when the content origin is not running", async () => {
    fetchDesign.mockResolvedValue(view({ content_origin: "" }))
    const { container } = renderPage()
    expect(await screen.findByText(/frames cannot be shown/i)).toBeInTheDocument()
    expect(container.querySelector("iframe")).toBeNull()
  })

  it("places a pin where the frame was clicked, with the frame's hint, and saves it", async () => {
    renderPage()
    await screen.findByTitle("Design frame: Phone")
    // The phone frame drawn at half its size, from (100, 200).
    const post = await placePin("Phone", { clientX: 197.5, clientY: 242.2 }, { left: 100, top: 200, width: 195, height: 422 })
    expect(post).toHaveBeenCalledWith(expect.objectContaining({ type: "legato-design-hint", x: 0.5, y: 0.1 }), "*")
    const { id } = post.mock.calls[0][0] as { id: string }
    window.dispatchEvent(new MessageEvent("message", { data: { type: "legato-design-hint-reply", id, selector: "button.menu", text: "Menu" }, source: frameOf("Phone").contentWindow }))

    fireEvent.change(await screen.findByLabelText("Pin comment"), { target: { value: "Bigger tap target" } })
    fireEvent.click(screen.getByRole("button", { name: "Save pin" }))

    await waitFor(() => expect(addDesignComment).toHaveBeenCalledWith("", "dz-1", {
      revision: 2, frame_id: "phone", x: 0.5, y: 0.1, viewport_w: 390, viewport_h: 844,
      hint_selector: "button.menu", hint_text: "Menu", body: "Bigger tap target",
    }))
  })

  it("ignores a hint that does not come from the frame it asked", async () => {
    renderPage()
    await screen.findByTitle("Design frame: Phone")
    const post = await placePin("Phone", { clientX: 100, clientY: 200 }, { left: 100, top: 200, width: 195, height: 422 })
    const { id } = post.mock.calls[0][0] as { id: string }
    // Another frame, answering for the phone.
    window.dispatchEvent(new MessageEvent("message", { data: { type: "legato-design-hint-reply", id, selector: "a.evil", text: "forged" }, source: frameOf("Desktop").contentWindow }))

    fireEvent.change(await screen.findByLabelText("Pin comment"), { target: { value: "Here" } })
    fireEvent.click(screen.getByRole("button", { name: "Save pin" }))

    await waitFor(() => expect(addDesignComment).toHaveBeenCalled())
    const input = addDesignComment.mock.calls[0][2]
    expect(input).toMatchObject({ frame_id: "phone", x: 0, y: 0, body: "Here" })
    expect(input.hint_selector).toBeUndefined()
    expect(input.hint_text).toBeUndefined()
  })

  it("shows a frame's hint as text, never as HTML", async () => {
    const { container } = renderPage()
    const list = await screen.findByRole("region", { name: "Design comments" })
    expect(within(list).getByText(/<img src=x onerror=alert\(1\)>/)).toBeInTheDocument()
    expect(container.querySelector("img[src='x']")).toBeNull()
  })

  it("keeps earlier revisions' pins, marked, and lists those whose frame is gone", async () => {
    renderPage()
    await screen.findByTitle("Design frame: Phone")
    const canvas = screen.getByRole("region", { name: "Design canvas" })
    expect(within(canvas).getByRole("button", { name: /Old note.*from revision 1/ })).toHaveAttribute("data-earlier", "true")
    expect(within(canvas).getByRole("button", { name: /Make the nav wider/ })).not.toHaveAttribute("data-earlier", "true")
    expect(within(canvas).queryByRole("button", { name: /Tablet note/ })).toBeNull()
    expect(within(canvas).queryByRole("button", { name: /Fixed already/ })).toBeNull()

    const list = screen.getByRole("region", { name: "Design comments" })
    const old = within(list).getByText("Old note").closest("article")!
    expect(old).toHaveTextContent("From revision 1")
    expect(within(list).getByText("Tablet note").closest("article")!).toHaveTextContent(/frame not in this revision/i)

    fireEvent.click(screen.getByRole("checkbox", { name: "Show resolved" }))
    expect(within(canvas).getByRole("button", { name: /Fixed already/ })).toBeInTheDocument()
  })

  it("resolves a comment from the list", async () => {
    renderPage()
    const list = await screen.findByRole("region", { name: "Design comments" })
    fireEvent.click(within(within(list).getByText("Make the nav wider").closest("article")!).getByRole("button", { name: "Resolve comment" }))
    await waitFor(() => expect(updateDesignComment).toHaveBeenCalledWith("", "dz-1", "c1", { resolved: true }))
  })

  it("saves a general comment on the shown revision", async () => {
    renderPage()
    fireEvent.change(await screen.findByLabelText("General comment"), { target: { value: "Looks good overall" } })
    fireEvent.click(screen.getByRole("button", { name: "Add comment" }))
    await waitFor(() => expect(addDesignComment).toHaveBeenCalledWith("", "dz-1", { revision: 2, body: "Looks good overall" }))
  })

  it("decides through the design's endpoints and shows a warning the agent was not told", async () => {
    designAction.mockResolvedValue({ status: "ok", warning: "the design's agent could not be told" })
    renderPage()
    await screen.findByTitle("Design frame: Desktop")
    expect(screen.queryByRole("button", { name: "Reopen" })).toBeNull()
    fireEvent.click(screen.getByRole("button", { name: "Approve" }))
    await waitFor(() => expect(designAction).toHaveBeenCalledWith("", "dz-1", "approve"))
    expect(await screen.findByText("the design's agent could not be told")).toBeInTheDocument()
    fireEvent.click(screen.getByRole("button", { name: "Request changes" }))
    await waitFor(() => expect(designAction).toHaveBeenCalledWith("", "dz-1", "request-changes"))
  })

  it("offers Reopen only for a rejected design", async () => {
    const rejected = view()
    rejected.design.status = "rejected"
    fetchDesign.mockResolvedValue(rejected)
    renderPage()
    fireEvent.click(await screen.findByRole("button", { name: "Reopen" }))
    await waitFor(() => expect(designAction).toHaveBeenCalledWith("", "dz-1", "reopen"))
    expect(screen.queryByRole("button", { name: "Approve" })).toBeNull()
  })

  it("shows an earlier revision when picked", async () => {
    renderPage()
    fireEvent.change(await screen.findByLabelText("Revision"), { target: { value: "1" } })
    await waitFor(() => expect(fetchDesign).toHaveBeenCalledWith("", "dz-1", 1))
  })

  it("shows one frame at a time on a phone, with a picker", async () => {
    narrow = true
    renderPage()
    await screen.findByTitle("Design frame: Desktop")
    expect(document.querySelectorAll("iframe")).toHaveLength(1)
    fireEvent.click(screen.getByRole("tab", { name: "Phone" }))
    expect(frameOf("Phone").getAttribute("src")).toBe(ORIGIN + "/r/dr-2/phone.html")
    expect(document.querySelectorAll("iframe")).toHaveLength(1)
  })

  it("has one h1, the rail word, with the design's title under it, a link back to the list and its status in sentence case", async () => {
    renderPage()
    await screen.findByTitle("Design frame: Desktop")
    expect(screen.getAllByRole("heading", { level: 1 }).map(h => h.textContent)).toEqual(["Designs"])
    expect(screen.getByRole("heading", { level: 2, name: "Sidebar navigation" })).toBeInTheDocument()
    expect(screen.getByRole("link", { name: "All designs" }).getAttribute("href")).toBe("/designs")
    expect(screen.getByText("Proposed")).toBeInTheDocument()
  })

  it("leads the header's actions with Go to agent, to the design's task's live agent", async () => {
    goTo.mockReturnValue({ live: { id: 1, task_id: "T-1", task_title: "Sidebar", status: "running" }, ended: null, related: [], loading: false })
    renderPage()
    const link = await screen.findByRole("link", { name: "Go to agent" })
    expect(goTo).toHaveBeenCalledWith({ taskId: "T-1" })
    expect(link.getAttribute("href")).toBe("/agents?task=T-1")
    expect(link.parentElement!.firstElementChild).toBe(link)
    expect(link.compareDocumentPosition(screen.getByRole("button", { name: "Reject" })) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy()
  })

  it("orders the verdicts Reject, Request changes, Approve", async () => {
    renderPage()
    await screen.findByTitle("Design frame: Desktop")
    const verdicts = screen.getAllByRole("button").map(b => b.textContent).filter(t => ["Reject", "Request changes", "Approve"].includes(t ?? ""))
    expect(verdicts).toEqual(["Reject", "Request changes", "Approve"])
  })

  it("labels the general comment field with visible text", async () => {
    renderPage()
    expect(await screen.findByText("General comment", { selector: "label" })).toBeInTheDocument()
  })
})
