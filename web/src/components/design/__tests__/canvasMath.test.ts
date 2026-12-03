import { describe, expect, it } from "vitest"
import { MAX_SCALE, MIN_SCALE, centreView, clampScale, fitView, panView, zoomAbout } from "../canvasMath"

describe("the design canvas's maths", () => {
  it("keeps the scale between its bounds", () => {
    expect(clampScale(0.001)).toBe(MIN_SCALE)
    expect(clampScale(100)).toBe(MAX_SCALE)
    expect(clampScale(0.5)).toBe(0.5)
  })

  it("zooms about a point, which stays where it was on screen", () => {
    // The world point under (200, 100) is (100, 50) at scale 1 from (100, 50).
    const next = zoomAbout({ x: 100, y: 50, scale: 1 }, 2, { x: 200, y: 100 })
    expect(next).toEqual({ x: 0, y: 0, scale: 2 })
    // (100, 50) in the world is still drawn at (200, 100).
    expect(next.x + 100 * next.scale).toBe(200)
    expect(next.y + 50 * next.scale).toBe(100)
  })

  it("fits the world inside the viewport with padding, never past 100%", () => {
    expect(fitView({ width: 1096, height: 600 }, { width: 2000, height: 1000 }, 48)).toEqual({ scale: 0.5, x: 48, y: 50 })
    expect(fitView({ width: 2000, height: 2000 }, { width: 400, height: 300 }, 48)).toEqual({ scale: 1, x: 800, y: 850 })
    expect(fitView({ width: 0, height: 0 }, { width: 400, height: 300 }, 48)).toBeNull()
  })

  it("centres a world point in the viewport at the current scale", () => {
    expect(centreView({ x: 0, y: 0, scale: 0.5 }, { width: 800, height: 600 }, { x: 400, y: 200 })).toEqual({ x: 200, y: 200, scale: 0.5 })
  })

  it("pans by a distance on screen", () => {
    expect(panView({ x: 10, y: 20, scale: 2 }, -5, 7)).toEqual({ x: 5, y: 27, scale: 2 })
  })
})
