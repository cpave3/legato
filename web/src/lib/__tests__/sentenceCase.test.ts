import { describe, expect, it } from "vitest"

import { sentenceCase } from "../sentenceCase"

describe("sentenceCase", () => {
  it("capitalises the first letter only, and leaves an empty word empty", () => {
    expect(sentenceCase("needs you")).toBe("Needs you")
    expect(sentenceCase("PR open")).toBe("PR open")
    expect(sentenceCase("")).toBe("")
  })
})
