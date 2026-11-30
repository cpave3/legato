import { describe, expect, it } from "vitest"
import { hooksOffLabel, hooksOffText, hooksOffValue } from "../hooksOff"

describe("the managed hooks a workflow turns off", () => {
  it("is text to edit: names with commas, all, or a reference", () => {
    expect(hooksOffText(undefined)).toBe("")
    expect(hooksOffText(["codeeval", "lint"])).toBe("codeeval, lint")
    expect(hooksOffText("all")).toBe("all")
    expect(hooksOffText("${{ workflow.inputs.off }}")).toBe("${{ workflow.inputs.off }}")
  })

  it("is written as all, a list, a reference, or nothing", () => {
    expect(hooksOffValue(" ")).toBeUndefined()
    expect(hooksOffValue("all")).toBe("all")
    expect(hooksOffValue("codeeval, lint ,codeeval,")).toEqual(["codeeval", "lint"])
    expect(hooksOffValue("${{ workflow.inputs.off }}")).toBe("${{ workflow.inputs.off }}")
  })

  it("is said in words, and nothing when none is off", () => {
    expect(hooksOffLabel(undefined)).toBe("")
    expect(hooksOffLabel([])).toBe("")
    expect(hooksOffLabel("all")).toBe("managed hooks off")
    expect(hooksOffLabel(["all"])).toBe("managed hooks off")
    expect(hooksOffLabel(["codeeval", "lint"])).toBe("hooks off: codeeval, lint")
    expect(hooksOffLabel("${{ workflow.inputs.off }}")).toBe("hooks off: {off}")
  })
})
