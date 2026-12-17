import { render, screen, waitFor } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"
import { RoomPreview } from "../RoomParts"

const { renderDiagram } = vi.hoisted(() => ({ renderDiagram: vi.fn() }))
vi.mock("mermaid", () => ({ default: { initialize: vi.fn(), render: renderDiagram } }))

describe("RoomPreview", () => {
  it("draws a page's Mermaid diagrams and tables", async () => {
    renderDiagram.mockResolvedValue({ svg: "<svg><text>Drawn flow</text></svg>" })
    const { container } = render(<RoomPreview text={"# Spike\n\n```mermaid\nflowchart TB\n  A --> B\n```\n\n| Option | Cost |\n|---|---|\n| A | **low** |\n"} />)

    const diagram = await screen.findByRole("img", { name: "Mermaid diagram" })
    await waitFor(() => expect(diagram.textContent).toBe("Drawn flow"))
    expect(renderDiagram).toHaveBeenCalledWith(expect.any(String), "flowchart TB\n  A --> B\n")
    expect(container.querySelector("pre")).toBeNull()
    expect(container.querySelector("table th")?.textContent).toBe("Option")
    expect(container.querySelector("table td strong")?.textContent).toBe("low")
  })
  it("never fetches an image a page names, and keeps the copy button on other code", () => {
    const { container } = render(<RoomPreview text={"![leak](https://attacker.example/x.png)\n\n| a |\n|---|\n| ![cell](https://attacker.example/y.png) |\n\n```go\nfunc main() {}\n```\n"} />)
    expect(container.querySelector("img")).toBeNull()
    expect(container.textContent).toContain("leak")
    expect(screen.getByRole("button", { name: /copy/i })).toBeTruthy()
  })
})
