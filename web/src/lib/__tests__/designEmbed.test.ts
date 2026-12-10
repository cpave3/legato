import { describe, expect, it } from "vitest"
import { designCanvasPath, designFenceName, parseDesignEmbed } from "../designEmbed"

describe("parseDesignEmbed", () => {
  it("reads the name and frames in either list form, skipping comments", () => {
    expect(parseDesignEmbed("# the sidebar\nname: sidebar\nframes: [collapsed, expanded]\n")).toEqual({ name: "sidebar", frames: ["collapsed", "expanded"] })
    expect(parseDesignEmbed("name: phone\nframes: home, 'menu'\n")).toEqual({ name: "phone", frames: ["home", "menu"] })
    expect(parseDesignEmbed("name: all\n")).toEqual({ name: "all", frames: [] })
  })

  it("reads nothing from a block the server would refuse", () => {
    expect(parseDesignEmbed("frames: [a]\n")).toBeNull()
    expect(parseDesignEmbed("name: x\nrevision: 2\n")).toBeNull()
    expect(parseDesignEmbed("sidebar\n")).toBeNull()
  })
})

describe("designFenceName", () => {
  it("names a design fence's design, and nothing else", () => {
    expect(designFenceName("```design\nname: sidebar\n```")).toBe("sidebar")
    expect(designFenceName("~~~Design\nname: nav\nframes: [a]\n~~~")).toBe("nav")
    expect(designFenceName("```go\nname: sidebar\n```")).toBeNull()
  })
})

it("designCanvasPath escapes the ID and pins a revision", () => {
  expect(designCanvasPath("dz-1", 2)).toBe("/designs/dz-1?revision=2")
  expect(designCanvasPath("a b")).toBe("/designs/a%20b")
})
