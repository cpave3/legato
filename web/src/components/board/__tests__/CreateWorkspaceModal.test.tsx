import { describe, expect, it, vi } from "vitest"
import { render, screen, fireEvent, waitFor, within } from "@testing-library/react"
import { CreateWorkspaceModal } from "../CreateWorkspaceModal"

function renderModal(overrides: Partial<Parameters<typeof CreateWorkspaceModal>[0]> = {}) {
  const props = {
    open: true,
    onClose: vi.fn(),
    onCreate: vi.fn().mockResolvedValue({ outcome: "created", workspace: { id: 7, name: "Harbour", color: "#6366f1" } }),
    onCreated: vi.fn(),
    ...overrides,
  }
  render(<CreateWorkspaceModal {...props} />)
  return props
}

describe("CreateWorkspaceModal", () => {
  it("submits a trimmed name and the picked colour, then reports the created workspace", async () => {
    const props = renderModal()
    fireEvent.change(screen.getByLabelText(/Name/), { target: { value: "  Harbour  " } })
    fireEvent.change(screen.getByLabelText("Colour (optional)"), { target: { value: "#2DD4BF" } })
    fireEvent.click(screen.getByRole("button", { name: "Create workspace" }))
    // A colour input normalises hex to lower case; that is still the same colour.
    await waitFor(() => expect(props.onCreate).toHaveBeenCalledWith({ name: "Harbour", color: "#2dd4bf" }))
    await waitFor(() => expect(props.onCreated).toHaveBeenCalledWith({ id: 7, name: "Harbour", color: "#6366f1" }))
  })

  it("rejects a blank name without calling onCreate", () => {
    const props = renderModal()
    fireEvent.change(screen.getByLabelText(/Name/), { target: { value: "   " } })
    fireEvent.click(screen.getByRole("button", { name: "Create workspace" }))
    expect(props.onCreate).not.toHaveBeenCalled()
    expect(screen.getByRole("alert").textContent).toContain("Enter a name")
  })

  it("offers the existing workspace on a duplicate instead of failing", async () => {
    const props = renderModal({
      onCreate: vi.fn().mockResolvedValue({ outcome: "already_exists", workspace: { id: 3, name: "Work", color: "#111111" } }),
    })
    fireEvent.change(screen.getByLabelText(/Name/), { target: { value: "work" } })
    fireEvent.click(screen.getByRole("button", { name: "Create workspace" }))
    await screen.findByRole("alert")
    expect(screen.getByRole("alert").textContent).toContain("already exists")
    expect(props.onCreated).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole("button", { name: "Use existing Work" }))
    expect(props.onCreated).toHaveBeenCalledWith({ id: 3, name: "Work", color: "#111111" })
  })

  it("keeps the dialog open with a recoverable error when creation fails", async () => {
    const props = renderModal({ onCreate: vi.fn().mockRejectedValue(new Error("server unavailable")) })
    fireEvent.change(screen.getByLabelText(/Name/), { target: { value: "Harbour" } })
    fireEvent.click(screen.getByRole("button", { name: "Create workspace" }))
    await screen.findByRole("alert")
    expect(screen.getByRole("alert").textContent).toContain("server unavailable")
    expect(props.onCreated).not.toHaveBeenCalled()
    expect(props.onClose).not.toHaveBeenCalled()
  })

  it("closes with Cancel and with Escape", () => {
    const props = renderModal()
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }))
    expect(props.onClose).toHaveBeenCalledTimes(1)
  })

  it("closes with Escape", () => {
    const props = renderModal()
    const dialog = screen.getByRole("dialog", { name: "New workspace" })
    fireEvent.keyDown(document.activeElement!, { key: "Escape" })
    expect(props.onClose).toHaveBeenCalledTimes(1)
    expect(within(dialog).getByLabelText(/Name/)).toBeTruthy()
  })
})
