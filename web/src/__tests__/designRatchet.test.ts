import { existsSync, readFileSync, readdirSync, statSync, writeFileSync } from "node:fs"
import { join, relative, sep } from "node:path"
import { describe, expect, it } from "vitest"

import { compareRatchet, countSignals, formatRatchet, signalKeys, type Ratchet } from "../test/designRatchet"

// The design ratchet (LEG-854): three signals DESIGN.md retires, counted in
// each file of web/src. A file's counts may only fall: web/design-ratchet.json
// holds each file's counts, and a file not in it may have none. A fall passes,
// so tickets in parallel need not touch the baseline; lower it with the
// command below when you like. See DESIGN.md § Do's and Don'ts.

describe("countSignals", () => {
  it("counts raw palette colour classes, whatever their variant or opacity", () => {
    const source = `
      const a = "bg-zinc-900 text-lw-text hover:bg-indigo-500/40 md:focus-visible:ring-red-400"
      const b = cn("border-t-emerald-800/[0.25]", "from-sky-500 to-violet-600", "ring-offset-zinc-950")
      const c = "bg-lw-surface text-white divide-y shadow-lg zinc grey-500 text-red"
    `
    expect(countSignals(source).palette).toBe(7)
  })

  it("counts arbitrary text sizes below 12px only", () => {
    const source = `"text-[10px] sm:text-[11.5px] text-[12px] text-[13px] leading-[10px]"`
    expect(countSignals(source).smallText).toBe(2)
  })

  it("counts class strings that track uppercase text", () => {
    const source = `
      const label = "text-xs uppercase tracking-wide text-lw-text-2"
      const plain = "uppercase text-xs"
      const tracked = 'tracking-tight font-semibold'
      const both = \`font-medium tracking-[0.08em] uppercase\`
    `
    expect(countSignals(source).trackedCaps).toBe(2)
  })
})

describe("compareRatchet", () => {
  const baseline: Ratchet = { "src/pages/A.tsx": { palette: 3, smallText: 1, trackedCaps: 0 }, "src/pages/C.tsx": { palette: 2, smallText: 0, trackedCaps: 0 } }

  it("passes at the baseline", () => {
    expect(compareRatchet(baseline, baseline)).toEqual([])
  })

  it("fails a file that rose, even when another fell by as much", () => {
    const current: Ratchet = { "src/pages/A.tsx": { palette: 4, smallText: 1, trackedCaps: 0 }, "src/pages/C.tsx": { palette: 1, smallText: 0, trackedCaps: 0 } }
    expect(compareRatchet(baseline, current)).toEqual(["src/pages/A.tsx palette 3 → 4"])
  })

  it("fails a new file with any count above zero", () => {
    const current: Ratchet = { ...baseline, "src/pages/B.tsx": { palette: 0, smallText: 0, trackedCaps: 1 } }
    expect(compareRatchet(baseline, current)).toEqual(["src/pages/B.tsx trackedCaps 0 → 1"])
  })

  it("passes a fall, so tickets in parallel need not rewrite the baseline", () => {
    const current: Ratchet = { "src/pages/A.tsx": { palette: 1, smallText: 0, trackedCaps: 0 } }
    expect(compareRatchet(baseline, current)).toEqual([])
  })
})

describe("formatRatchet", () => {
  it("writes one line per file, sorted, so parallel changes rarely touch the same lines", () => {
    const text = formatRatchet({ "src/b.tsx": { palette: 1, smallText: 0, trackedCaps: 0 }, "src/a.tsx": { palette: 0, smallText: 2, trackedCaps: 0 } })
    expect(text).toBe('{\n  "src/a.tsx": {"palette":0,"smallText":2,"trackedCaps":0},\n  "src/b.tsx": {"palette":1,"smallText":0,"trackedCaps":0}\n}\n')
    expect(JSON.parse(text)).toEqual({ "src/a.tsx": { palette: 0, smallText: 2, trackedCaps: 0 }, "src/b.tsx": { palette: 1, smallText: 0, trackedCaps: 0 } })
  })
})

const web = join(__dirname, "..", "..")
const baselinePath = join(web, "design-ratchet.json")

// The sources counted: TypeScript under web/src, without tests, the test
// helpers in src/test and generated files.
function sources(dir: string): string[] {
  return readdirSync(dir).flatMap(name => {
    const path = join(dir, name)
    if (statSync(path).isDirectory()) return ["__tests__", "generated"].includes(name) || relative(web, path) === join("src", "test") ? [] : sources(path)
    return /\.tsx?$/.test(name) && !/\.(test|spec)\.tsx?$/.test(name) && !name.endsWith(".d.ts") ? [path] : []
  })
}

function measure(): Ratchet {
  const ratchet: Ratchet = {}
  for (const path of sources(join(web, "src"))) {
    const counts = countSignals(readFileSync(path, "utf8"))
    if (signalKeys.some(key => counts[key] > 0)) ratchet[relative(web, path).split(sep).join("/")] = counts
  }
  return ratchet
}

const update = "UPDATE_RATCHET=1 pnpm -C web exec vitest run src/__tests__/designRatchet.test.ts"

it("keeps raw palette classes, text below 12px and tracked caps from growing in web/src", () => {
  const current = measure()
  if (process.env.UPDATE_RATCHET === "1") {
    writeFileSync(baselinePath, formatRatchet(current))
    return
  }
  expect(existsSync(baselinePath), `web/design-ratchet.json is missing; write it with:\n  ${update}`).toBe(true)
  const baseline = JSON.parse(readFileSync(baselinePath, "utf8")) as Ratchet
  const rose = compareRatchet(baseline, current)
  expect(rose, `The design ratchet rose in these files. Use the lw roles and the type scale (DESIGN.md) instead; when a count only moved (a file renamed or split), rewrite the baseline with:\n  ${update}\n${rose.join("\n")}`).toEqual([])
})
