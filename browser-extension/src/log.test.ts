import { afterEach, describe, expect, it, vi } from "vitest"
import { warnFailure } from "./log"

describe("warnFailure", () => {
  afterEach(() => vi.restoreAllMocks())

  it("writes what failed and why to the console", () => {
    const warn = vi.spyOn(console, "warn").mockImplementation(() => undefined)
    warnFailure("Legato Scope pins")(new Error("Legato is not running"))
    warnFailure("Legato badge")("refused")
    expect(warn.mock.calls).toEqual([
      ["Legato Scope pins:", "Legato is not running"],
      ["Legato badge:", "refused"],
    ])
  })
})
