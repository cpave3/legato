import { describe, it, expect, vi, afterEach } from "vitest"
import { render, screen, fireEvent, cleanup, within, waitFor } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import type { AttentionItem } from "../../lib/attention"
import { NeedsYouRow } from "../needsYou/NeedsYouRow"

vi.mock("../../hooks/useServer", () => ({ useServer: () => ({ baseUrl: "http://legato" }) }))

// A handoff the worker lost: taking it back asks first (LEG-863).
const lost = {
  id: "att-lost", producer: "handoff", source_key: "lost:1", source_revision: "lost:1", task_id: "task-1",
  title: "Gone is lost on vm-1", reason: "vm-1 no longer has this task", category: "handoff", urgency: "normal",
  signal_kind: "handoff_lost", status: "open", navigation: { kind: "task", target: "task-1" },
  actions: [{ id: "take_back", label: "Take back", kind: "execute", requires_confirmation: true, confirmation: "Take back Gone without its results?" }],
  created_at: "2026-11-24T00:00:00Z", updated_at: "2026-11-24T00:00:00Z",
} as AttentionItem

afterEach(() => { cleanup(); vi.restoreAllMocks() })

describe("an entry whose action asks first", () => {
  it.each(["Skip", "Stop", "End", "Take back"])("asks before %s with danger ink, does nothing on Cancel, and acts on the verb", async (label) => {
    const native = vi.spyOn(window, "confirm")
    const onAction = vi.fn()
    const item = { ...lost, actions: [{ ...lost.actions![0], label }] }
    render(<MemoryRouter><NeedsYouRow item={item} onAction={onAction} /></MemoryRouter>)
    fireEvent.click(screen.getByRole("button", { name: label }))
    const asked = screen.getByRole("dialog", { name: "Take back Gone without its results?" })
    expect(within(asked).getByRole("button", { name: label }).className.split(" ")).toContain("text-lw-danger")
    fireEvent.click(within(asked).getByRole("button", { name: "Cancel" }))
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull())
    expect(onAction).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole("button", { name: label }))
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: label }))
    await waitFor(() => expect(onAction).toHaveBeenCalledExactlyOnceWith(item, "take_back"))
    expect(native).not.toHaveBeenCalled()
  })

  it("leads with its kind, key and age, joined by no dots", () => {
    render(<MemoryRouter><NeedsYouRow item={lost} onAction={vi.fn()} here /></MemoryRouter>)
    const entry = screen.getByRole("article", { name: "Gone is lost on vm-1" })
    expect(within(entry).getByText("This agent")).toBeTruthy()
    expect(within(entry).getByText("task-1")).toBeTruthy()
    expect(within(entry).getByText("Legato")).toBeTruthy()
    expect(entry.textContent).not.toContain("·")
  })
})
