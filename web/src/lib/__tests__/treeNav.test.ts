import { describe, expect, it, vi } from "vitest"
import { isTypeAhead, treeMove, typeAheadTarget, type TreeNav } from "../treeNav"

function row(search: string, data: Record<string, string> = {}, expanded?: boolean): HTMLElement {
  const item = document.createElement("div")
  item.dataset.search = search
  Object.assign(item.dataset, data)
  if (expanded !== undefined) item.setAttribute("aria-expanded", String(expanded))
  return item
}

function nav(items: HTMLElement[], index: number): TreeNav {
  return { items, index, current: items[index] ?? null, focus: vi.fn(), toggle: vi.fn(), choose: vi.fn(), close: vi.fn() }
}

describe("treeNav", () => {
  it("finds the next row whose words start with what was typed, from the top again", () => {
    const items = [row("leg-742 group agents"), row("solo work"), row("leg-750 fix tint")]
    expect(typeAheadTarget(items, 0, "l")).toBe(items[2])
    expect(typeAheadTarget(items, 2, "l")).toBe(items[0])
    // A longer search keeps the row that still matches.
    expect(typeAheadTarget(items, 0, "le")).toBe(items[0])
    expect(typeAheadTarget(items, 0, "w")).toBe(items[1])
  })

  it("takes letters and digits only, without a modifier", () => {
    expect(isTypeAhead({ key: "a", ctrlKey: false, metaKey: false, altKey: false })).toBe(true)
    expect(isTypeAhead({ key: "7", ctrlKey: false, metaKey: false, altKey: false })).toBe(true)
    expect(isTypeAhead({ key: "a", ctrlKey: true, metaKey: false, altKey: false })).toBe(false)
    expect(isTypeAhead({ key: "ArrowUp", ctrlKey: false, metaKey: false, altKey: false })).toBe(false)
  })

  it("opens a closed row on →, moves into an open one, and goes from a slot to its header on ←", () => {
    const header = row("leg-742", { task: "LEG-742" }, false)
    const slot = row("main", { parent: "LEG-742", open: "LEG-742" })
    const closed = nav([header, slot], 0)
    treeMove("ArrowRight")!(closed)
    expect(closed.toggle).toHaveBeenCalledWith(header)

    header.setAttribute("aria-expanded", "true")
    const open = nav([header, slot], 0)
    treeMove("ArrowRight")!(open)
    expect(open.focus).toHaveBeenCalledWith(slot)

    const onSlot = nav([header, slot], 1)
    treeMove("ArrowLeft")!(onSlot)
    expect(onSlot.focus).toHaveBeenCalledWith(header)
    treeMove("Enter")!(onSlot)
    expect(onSlot.choose).toHaveBeenCalledWith("LEG-742")
    expect(treeMove("Tab")).toBeUndefined()
  })
})
