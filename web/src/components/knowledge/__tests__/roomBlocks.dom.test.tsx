import { act, fireEvent, screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"
import { EditorState } from "@codemirror/state"
import { EditorView } from "@codemirror/view"
import { roomBlocks } from "../roomBlocks"

const { renderDiagram } = vi.hoisted(() => ({ renderDiagram: vi.fn() }))
vi.mock("mermaid", () => ({ default: { initialize: vi.fn(), render: renderDiagram } }))

const MERMAID = "```mermaid\ngraph TD\n  A --> B\n```"
const TABLE = "| Option | Notes |\n|---|---|\n| **x** | `y` and a \\| b, [docs](https://example.com) |"

// jsdom lays nothing out, and has no client rects on a range; CodeMirror
// measures with them when it scrolls the cursor into view.
const noRects = () => Object.assign([], { item: () => null }) as unknown as DOMRectList
Range.prototype.getClientRects ??= noRects
Range.prototype.getBoundingClientRect ??= () => new DOMRect()

let view: EditorView | null = null
afterEach(() => {
  view?.destroy()
  view = null
  document.body.replaceChildren()
  renderDiagram.mockReset()
})

async function mount(doc: string, anchor = 0) {
  const parent = document.createElement("div")
  document.body.append(parent)
  await act(async () => {
    view = new EditorView({ parent, state: EditorState.create({ doc, selection: { anchor }, extensions: roomBlocks }) })
  })
  return view!
}

describe("a room's mermaid block", () => {
  it("draws the diagram while the cursor is outside, and its source once clicked", async () => {
    renderDiagram.mockResolvedValue({ svg: "<svg><text>Drawn flow</text></svg>" })
    const doc = `intro\n\n${MERMAID}\n\nafter`
    const v = await mount(doc)

    const block = v.dom.querySelector(".cm-room-block-mermaid") as HTMLElement
    expect(block).toBeTruthy()
    await waitFor(() => expect(within(block).getByRole("img", { name: "Mermaid diagram" }).textContent).toBe("Drawn flow"))
    expect(v.contentDOM.textContent).not.toContain("graph TD")

    await act(async () => fireEvent.click(within(block).getByRole("button", { name: "Edit Mermaid diagram" })))

    expect(v.state.selection.main.head).toBe(doc.indexOf("graph TD"))
    expect(v.contentDOM.textContent).toContain("graph TD")
    expect(v.dom.querySelector(".cm-room-block-mermaid")).toBeNull()

    await act(async () => { v.dispatch({ selection: { anchor: doc.length } }) })
    expect(v.dom.querySelector(".cm-room-block-mermaid")).toBeTruthy()
    expect(v.contentDOM.textContent).not.toContain("graph TD")
  })

  it("says why a diagram cannot be drawn, and Edit source shows it", async () => {
    renderDiagram.mockRejectedValue(new Error("Parse error on line 2:\n-----^"))
    const v = await mount(`intro\n\n${MERMAID}`)

    const alert = await screen.findByRole("alert")
    expect(alert.textContent).toContain("Diagram could not be rendered: Parse error on line 2.")

    await act(async () => fireEvent.click(within(alert).getByRole("button", { name: "Edit source" })))
    expect(v.contentDOM.textContent).toContain("graph TD")
  })

  it("redraws a drawn diagram when a change merges into it", async () => {
    renderDiagram.mockImplementation((_id: string, source: string) => Promise.resolve({ svg: `<svg><text>${source.split("\n").length} lines</text></svg>` }))
    const doc = `intro\n\n${MERMAID}`
    const v = await mount(doc)
    await screen.findByText("2 lines")

    const at = doc.indexOf("A --> B") + "A --> B".length
    await act(async () => { v.dispatch({ changes: { from: at, insert: "\n  B --> C" } }) })

    expect(await screen.findByText("3 lines")).toBeTruthy()
    expect(v.dom.querySelectorAll(".cm-room-block-mermaid")).toHaveLength(1)
  })
})

describe("a room's drawn block under merges", () => {
  it("keeps a drawn diagram when text above it changes, and a click finds where it moved to", async () => {
    renderDiagram.mockResolvedValue({ svg: "<svg><text>Drawn flow</text></svg>" })
    const doc = `intro\n\n${MERMAID}\n\nafter`
    const v = await mount(doc)
    await screen.findByText("Drawn flow")
    const block = v.dom.querySelector(".cm-room-block-mermaid")
    const renders = renderDiagram.mock.calls.length

    await act(async () => { v.dispatch({ changes: { from: 0, insert: "A new first line\n" } }) })

    expect(v.dom.querySelector(".cm-room-block-mermaid")).toBe(block)
    expect(renderDiagram.mock.calls.length).toBe(renders)
    await act(async () => fireEvent.click(screen.getByRole("button", { name: "Edit Mermaid diagram" })))
    expect(v.state.selection.main.head).toBe(v.state.doc.toString().indexOf("graph TD"))
  })
})

describe("a room's table block", () => {
  it("never fetches an image named in a cell", async () => {
    const v = await mount("intro\n\n| a |\n|---|\n| ![leak](https://attacker.example/y.png) |\n\nafter")
    expect(v.dom.querySelector(".cm-room-block-table img")).toBeNull()
    expect(v.dom.querySelector(".cm-room-block-table td")?.textContent).toBe("leak")
  })

  it("draws the table with its cells' Markdown, scrolling when wide", async () => {
    const v = await mount(`intro\n\n${TABLE}\n\nafter`)

    const block = v.dom.querySelector(".cm-room-block-table") as HTMLElement
    const table = block.querySelector("table")!
    expect(table.querySelector("th")?.textContent).toBe("Option")
    expect(table.querySelector("td strong")?.textContent).toBe("x")
    expect(table.querySelector("td code")?.textContent).toBe("y")
    expect(table.textContent).toContain("a | b")
    expect(table.parentElement?.className).toContain("overflow-x-auto")
    expect(v.contentDOM.textContent).not.toContain("|---|")
  })

  it("shows its source when a cell is clicked, but not when a link in it is", async () => {
    const doc = `intro\n\n${TABLE}\n\nafter`
    const v = await mount(doc)
    const block = v.dom.querySelector(".cm-room-block-table") as HTMLElement

    await act(async () => fireEvent.click(within(block).getByRole("link", { name: "docs" })))
    expect(v.dom.querySelector(".cm-room-block-table")).toBeTruthy()

    await act(async () => fireEvent.click(within(block).getByText("Option")))
    expect(v.state.selection.main.head).toBe(doc.indexOf("| Option"))
    expect(v.dom.querySelector(".cm-room-block-table")).toBeNull()
    expect(v.contentDOM.textContent).toContain("|---|---|")
  })

  it("shows its source when the cursor moves into it", async () => {
    const doc = `intro\n\n${TABLE}\n\nafter`
    const v = await mount(doc)
    await act(async () => { v.dispatch({ selection: { anchor: doc.indexOf("**x**") } }) })
    expect(v.dom.querySelector(".cm-room-block-table")).toBeNull()
    expect(v.contentDOM.textContent).toContain("**x**")
  })

  it("redraws a drawn table when a change merges into it", async () => {
    const doc = `intro\n\n${TABLE}`
    const v = await mount(doc)
    const at = doc.indexOf("Option")
    await act(async () => { v.dispatch({ changes: { from: at, to: at + "Option".length, insert: "Choice" } }) })
    await waitFor(() => expect(v.dom.querySelector(".cm-room-block-table th")?.textContent).toBe("Choice"))
  })
})
