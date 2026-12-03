import { describe, expect, it } from "vitest"
import type { DesignFrame, DesignSection } from "../../../lib/design"
import { FRAME_GAP, LABEL_SPACE, NOTE_GAP, NOTE_WIDTH, ROW_GAP, SECTION_HEADER, SECTION_MIN_WIDTH, layoutDesign } from "../layout"

const frame = (id: string, width: number, height: number, note?: string): DesignFrame =>
  ({ id, name: id, entry: `${id}.html`, width, height, url: `/r/dr-1/${id}.html`, ...(note ? { note } : {}) })

const placeOf = (layout: ReturnType<typeof layoutDesign>, id: string) => {
  const place = layout.places.find(item => item.frame.id === id)
  if (!place) throw new Error(`no place for ${id}`)
  return place
}

describe("the layout of a design without sections or notes", () => {
  it("puts the frames side by side in one row, as before sections", () => {
    const layout = layoutDesign([frame("desktop", 1280, 800), frame("phone", 390, 844)], [])
    expect(layout.places.map(({ frame, left, top }) => [frame.id, left, top])).toEqual([["desktop", 0, 40], ["phone", 1400, 40]])
    expect(layout.sections).toEqual([])
    expect(layout).toMatchObject({ width: 1790, height: 884 })
  })
})

describe("the layout of a design with sections", () => {
  // Three sections of 2, 3 and 4 frames, and one frame in none.
  const frames = [
    frame("a1", 100, 200), frame("a2", 100, 300),
    frame("b1", 200, 100), frame("b2", 200, 100), frame("b3", 200, 100),
    frame("c1", 50, 50), frame("c2", 50, 50), frame("c3", 50, 50), frame("c4", 50, 400),
    frame("loose", 300, 300),
  ]
  const sections: DesignSection[] = [
    { id: "a", title: "A", frames: ["a2", "a1"] },
    { id: "b", title: "B", note: "About B", frames: ["b1", "b2", "b3"] },
    { id: "c", title: "C", frames: ["c1", "c2", "c3", "c4"] },
  ]

  it("draws each section as a row, top to bottom, with frames in none in a last row", () => {
    const layout = layoutDesign(frames, sections)
    const rows = new Map<number, string[]>()
    for (const place of layout.places) rows.set(place.top, [...(rows.get(place.top) ?? []), place.frame.id])
    expect([...rows.values()]).toEqual([["a2", "a1"], ["b1", "b2", "b3"], ["c1", "c2", "c3", "c4"], ["loose"]])
    expect([...rows.keys()]).toEqual([...rows.keys()].sort((x, y) => x - y))
  })

  it("leaves room for each section's header above its row, and a gap under the tallest frame", () => {
    const layout = layoutDesign(frames, sections)
    expect(layout.sections.map(({ section, top }) => [section.id, top])).toEqual([["a", 0], ["b", 300 + SECTION_HEADER + LABEL_SPACE + ROW_GAP], ["c", 2 * (SECTION_HEADER + LABEL_SPACE + ROW_GAP) + 400]])
    expect(placeOf(layout, "a2")).toMatchObject({ left: 0, top: SECTION_HEADER + LABEL_SPACE })
    expect(placeOf(layout, "a1")).toMatchObject({ left: 100 + FRAME_GAP })
    const cBottom = 2 * (SECTION_HEADER + LABEL_SPACE + ROW_GAP) + 400 + SECTION_HEADER + LABEL_SPACE + 400
    expect(placeOf(layout, "loose").top).toBe(cBottom + ROW_GAP + LABEL_SPACE)
    expect(layout.height).toBe(cBottom + ROW_GAP + LABEL_SPACE + 300)
    expect(layout.width).toBe(3 * 200 + 2 * FRAME_GAP)
  })

  it("counts a section header wider than its row in the world's width", () => {
    const layout = layoutDesign([frame("chip", 100, 40)], [{ id: "s", title: "S", note: "A paragraph about the chip.", frames: ["chip"] }])
    expect(layout.sections[0].width).toBe(SECTION_MIN_WIDTH)
    expect(layout.width).toBe(SECTION_MIN_WIDTH)
  })

  it("takes a section header's measured height", () => {
    const layout = layoutDesign(frames, sections, key => (key === "section:a" ? 150 : undefined))
    expect(placeOf(layout, "a2").top).toBe(150 + LABEL_SPACE)
    expect(layout.sections[1].top).toBe(150 + LABEL_SPACE + 300 + ROW_GAP)
  })
})

describe("the layout of frames with notes", () => {
  it("puts a frame's note on its right, at its top edge, and moves the next frame over", () => {
    const layout = layoutDesign([frame("a", 400, 300, "Why"), frame("b", 400, 300)], [])
    expect(placeOf(layout, "a").note).toEqual({ left: 400 + NOTE_GAP, top: LABEL_SPACE })
    expect(placeOf(layout, "b").left).toBe(400 + NOTE_GAP + NOTE_WIDTH + FRAME_GAP)
    expect(placeOf(layout, "b").note).toBeUndefined()
    expect(layout.width).toBe(400 + NOTE_GAP + NOTE_WIDTH + FRAME_GAP + 400)
  })

  it("makes a row as tall as a note that runs below its frame", () => {
    const layout = layoutDesign([frame("a", 400, 300, "Long"), frame("b", 400, 300)], [{ id: "s", title: "S", frames: ["a"] }], key => (key === "note:a" ? 500 : undefined))
    expect(placeOf(layout, "b").top).toBe(SECTION_HEADER + LABEL_SPACE + 500 + ROW_GAP + LABEL_SPACE)
  })
})
