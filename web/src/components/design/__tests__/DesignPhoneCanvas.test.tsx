import { cleanup, fireEvent, render, screen, within } from "@testing-library/react"
import { afterEach, describe, expect, it } from "vitest"
import { DesignPhoneCanvas } from "../DesignPhoneCanvas"
import type { FrameControls } from "../DesignFrameView"
import type { DesignFrame, DesignSection } from "../../../lib/design"

afterEach(cleanup)

const controls: FrameControls = {
  origin: "https://localhost:3081",
  pinsFor: () => [],
  pinMode: false,
  draft: null,
  selectedPin: null,
  onPlace: () => {},
  onSelectPin: () => {},
  renderDraft: () => null,
}

const frame = (id: string, name: string, note?: string): DesignFrame =>
  ({ id, name, entry: `${id}.html`, width: 390, height: 844, url: `/r/dr-1/${id}.html`, ...(note ? { note } : {}) })

const frames = [frame("done", "Done"), frame("cart", "Cart", "The **total** sticks."), frame("pay", "Pay")]
const sections: DesignSection[] = [{ id: "checkout", title: "Checkout", frames: ["cart", "pay"] }]

describe("the phone's design canvas", () => {
  it("groups the frame picker by section, with the frames in none last", () => {
    render(<DesignPhoneCanvas frames={frames} sections={sections} controls={controls} focus={null} toolbar={null} />)
    const lists = screen.getAllByRole("tablist")
    expect(lists.map(list => list.getAttribute("aria-label"))).toEqual(["Checkout", "Other frames"])
    expect(within(lists[0]).getAllByRole("tab").map(tab => tab.textContent)).toEqual(["Cart", "Pay"])
    expect(within(lists[1]).getAllByRole("tab").map(tab => tab.textContent)).toEqual(["Done"])
    expect(screen.getByText("Checkout")).toBeTruthy()
  })

  it("opens on the first frame of the first row, and shows a frame's note under it", () => {
    render(<DesignPhoneCanvas frames={frames} sections={sections} controls={controls} focus={null} toolbar={null} />)
    expect(screen.getByRole("tab", { name: "Cart" }).getAttribute("aria-selected")).toBe("true")
    const note = screen.getByRole("note", { name: "Note on Cart" })
    expect(within(note).getByText("total").tagName).toBe("STRONG")
    fireEvent.click(screen.getByRole("tab", { name: "Pay" }))
    expect(screen.queryByRole("note")).toBeNull()
  })

  it("keeps one picker named Frames for a design without sections", () => {
    render(<DesignPhoneCanvas frames={frames} controls={controls} focus={null} toolbar={null} />)
    expect(screen.getAllByRole("tablist").map(list => list.getAttribute("aria-label"))).toEqual(["Frames"])
    expect(screen.getByRole("tab", { name: "Done" }).getAttribute("aria-selected")).toBe("true")
  })
})
