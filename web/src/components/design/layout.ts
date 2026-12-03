import type { DesignFrame, DesignSection } from "../../lib/design"

export const FRAME_GAP = 120
export const LABEL_SPACE = 40
// The space between one row's tallest frame (or note) and the next row.
// It is wide, as a section title above a row stays one size on screen.
export const ROW_GAP = 240
// A frame's note: a card this wide, this far right of the frame.
export const NOTE_GAP = 32
export const NOTE_WIDTH = 320
// A section header's height until the canvas has measured it.
export const SECTION_HEADER = 72
// A section's header is at least this wide, so its note has room to read;
// the world's width counts it.
export const SECTION_MIN_WIDTH = 480

export interface FramePlace {
  frame: DesignFrame
  left: number
  // The frame's top edge; its label sits in the LABEL_SPACE above.
  top: number
  // Where the frame's note goes, when it has one.
  note?: { left: number; top: number }
}

export interface SectionPlace { section: DesignSection; top: number; width: number }

export interface DesignLayout { places: FramePlace[]; sections: SectionPlace[]; width: number; height: number }

// The height the canvas measured of a section's header ("section:<id>") or
// a frame's note ("note:<frame id>"), in world pixels; undefined before.
export type Measured = (key: string) => number | undefined

export interface DesignRow { section: DesignSection | null; frames: DesignFrame[] }

/** The rows: each section's frames in its order, then the frames in none. */
export function designRows(frames: DesignFrame[], sections: DesignSection[]): DesignRow[] {
  const byId = new Map(frames.map(frame => [frame.id, frame]))
  const placed = new Set<string>()
  const rows: DesignRow[] = []
  for (const section of sections) {
    const members = section.frames.flatMap(id => {
      const frame = byId.get(id)
      if (!frame || placed.has(id)) return []
      placed.add(id)
      return [frame]
    })
    if (members.length) rows.push({ section, frames: members })
  }
  const rest = frames.filter(frame => !placed.has(frame.id))
  if (rest.length) rows.push({ section: null, frames: rest })
  return rows
}

/**
 * The design's world, in CSS pixels at 100%: each section a row of frames
 * under its header, top to bottom, then the frames in no section. A frame
 * with a note has the note beside it, on its right. A design with neither
 * is one row of frames side by side.
 */
export function layoutDesign(frames: DesignFrame[], sections: DesignSection[] = [], measured: Measured = () => undefined): DesignLayout {
  const places: FramePlace[] = []
  const headers: SectionPlace[] = []
  let top = 0
  let width = 0
  let bottom = 0
  for (const row of designRows(frames, sections)) {
    const header = row.section ? (measured(`section:${row.section.id}`) ?? SECTION_HEADER) : 0
    const frameTop = top + header + LABEL_SPACE
    let left = 0
    let tallest = 0
    for (const frame of row.frames) {
      const place: FramePlace = { frame, left, top: frameTop }
      left += frame.width
      tallest = Math.max(tallest, frame.height)
      if (frame.note) {
        place.note = { left: left + NOTE_GAP, top: frameTop }
        left += NOTE_GAP + NOTE_WIDTH
        tallest = Math.max(tallest, measured(`note:${frame.id}`) ?? 0)
      }
      places.push(place)
      left += FRAME_GAP
    }
    let rowWidth = left - FRAME_GAP
    if (row.section) {
      rowWidth = Math.max(rowWidth, SECTION_MIN_WIDTH)
      headers.push({ section: row.section, top, width: rowWidth })
    }
    width = Math.max(width, rowWidth)
    bottom = frameTop + tallest
    top = bottom + ROW_GAP
  }
  return { places, sections: headers, width, height: bottom }
}
