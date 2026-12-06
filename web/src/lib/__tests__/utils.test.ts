import { describe, expect, it } from "vitest"
import { cn } from "../utils"

describe("cn", () => {
  it("keeps the body-dense size beside a text colour, as a size and not a colour", () => {
    expect(cn("text-body-dense", "text-lw-text-2").split(" ")).toEqual(["text-body-dense", "text-lw-text-2"])
  })

  it("lets a later size replace body-dense, and body-dense a scale size", () => {
    expect(cn("text-body-dense", "text-sm")).toBe("text-sm")
    expect(cn("text-xs", "text-body-dense")).toBe("text-body-dense")
  })
})
