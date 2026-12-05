import { describe, expect, it } from "vitest"

import { cn } from "../utils"

// cn merges class lists as Tailwind would apply them. body-dense is a size of
// DESIGN.md's scale (the text-body-dense utility), not a colour: a colour
// beside it must not drop it (LEG-869).
describe("cn", () => {
  it("keeps text-body-dense beside a text colour", () => {
    expect(cn("text-body-dense", "text-lw-text-2")).toBe("text-body-dense text-lw-text-2")
  })

  it("lets a later size replace text-body-dense, and text-body-dense a size", () => {
    expect(cn("text-body-dense", "text-xs")).toBe("text-xs")
    expect(cn("text-sm", "text-body-dense")).toBe("text-body-dense")
  })
})
