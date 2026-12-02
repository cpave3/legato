import type { DesignFrame } from "../../lib/design"

export const FRAME_GAP = 120
export const LABEL_SPACE = 40

export interface FramePlace { frame: DesignFrame; left: number }

/** The frames side by side, each at its own size, with a gap between. */
export function layoutFrames(frames: DesignFrame[]): { places: FramePlace[]; width: number; height: number } {
  let left = 0
  const places = frames.map(frame => {
    const place = { frame, left }
    left += frame.width + FRAME_GAP
    return place
  })
  return { places, width: Math.max(0, left - FRAME_GAP), height: Math.max(0, ...frames.map(frame => frame.height)) + LABEL_SPACE }
}
