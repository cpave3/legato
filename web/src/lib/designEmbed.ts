import type { DesignFrame } from "./design"
import type { PlanDesign } from "./plan"

// A plan's `design` block (LEG-1051): the name of a design of the plan's
// task and, when it names any, the IDs of the frames to show. It reads the
// block as internal/engine/planvalidate.ParseDesignEmbed does; the server
// refuses a plan whose block it cannot read, so here a block that does not
// parse is only drawn as its source.
//
//   ```design
//   name: sidebar
//   frames: [collapsed, expanded]
//   ```
export interface DesignEmbedBlock {
  name: string
  // Empty: every frame of the design.
  frames: string[]
}

export function parseDesignEmbed(source: string): DesignEmbedBlock | null {
  let name = ""
  let frames: string[] = []
  for (const raw of source.split("\n")) {
    const line = raw.trim()
    if (!line || line.startsWith("#")) continue
    const colon = line.indexOf(":")
    if (colon < 0) return null
    const key = line.slice(0, colon).trim()
    const value = line.slice(colon + 1).trim()
    if (key === "name") name = value
    else if (key === "frames") frames = frameList(value)
    else return null
  }
  return name ? { name, frames } : null
}

function frameList(value: string): string[] {
  const inner = value.startsWith("[") && value.endsWith("]") ? value.slice(1, -1) : value
  return inner.split(",").map(part => part.trim().replace(/^["']|["']$/g, "")).filter(Boolean)
}

// The block's design name read from its Markdown fence, for the label of
// its comment button.
export function designFenceName(fence: string): string | null {
  const match = /^(?:```+|~~~+)\s*design\s*\n([\s\S]*?)\n?(?:```+|~~~+)\s*$/i.exec(fence.trim())
  return match ? parseDesignEmbed(match[1])?.name ?? null : null
}

// Where a design's canvas is, at a revision.
export function designCanvasPath(designId: string, revision?: number) {
  const path = `/designs/${encodeURIComponent(designId)}`
  return revision ? `${path}?revision=${revision}` : path
}

// The tallest an embedded frame is drawn inline: enough to read a screen,
// short enough to leave the plan's text around it in view. Its whole is
// one click away.
export const EMBED_MAX_HEIGHT = 360

// fitScale is the scale that fits a frame into a box, never above 1.
export function fitScale(frame: { width: number; height: number }, width: number, height: number) {
  return Math.min(1, width / frame.width, height / frame.height)
}

// The frames a block shows: those it names, in its order; else every one.
export function embeddedFrames(design: PlanDesign, named: string[]): DesignFrame[] {
  const frames = design.frames ?? []
  if (named.length === 0) return frames
  return named.map(id => frames.find(frame => frame.id === id)).filter((frame): frame is DesignFrame => !!frame)
}
