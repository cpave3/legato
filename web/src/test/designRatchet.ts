// The design ratchet's counting, kept apart from the test that walks
// web/src so it can be tested on small fixtures. See
// src/__tests__/designRatchet.test.ts.

export interface RatchetCounts {
  // Raw Tailwind palette colour classes: bg-zinc-900, hover:text-indigo-400/60.
  palette: number
  // Arbitrary text sizes below 12px: text-[11px].
  smallText: number
  // Class strings that set uppercase and a tracking- class together.
  trackedCaps: number
}

// Each counted file with a count above zero, by its path from web/.
export type Ratchet = Record<string, RatchetCounts>

export const signalKeys = ["palette", "smallText", "trackedCaps"] as const

const hues = "zinc|neutral|gray|slate|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose"
const utilities = "bg|text|border(?:-[xytrblse])?|ring(?:-offset)?|fill|stroke|divide|outline|from|via|to|shadow|accent|placeholder|decoration|caret"
// A variant prefix (hover:, md:, [&_svg]:) ends in a colon, which the
// lookbehind lets through; an opacity (/40, /[0.25]) may follow.
const palette = new RegExp(`(?<![\\w-])-?(?:${utilities})-(?:${hues})-\\d{2,3}(?![\\w-])`, "g")
const smallText = /(?<![\w-])text-\[(\d+(?:\.\d+)?)px\]/g
const literal = /"[^"\n]*"|'[^'\n]*'|`[^`]*`/g
const uppercase = /(?<![\w-])uppercase(?![\w-])/
const tracking = /(?<![\w-])tracking-/

export function countSignals(source: string): RatchetCounts {
  return {
    palette: source.match(palette)?.length ?? 0,
    smallText: [...source.matchAll(smallText)].filter(match => Number(match[1]) < 12).length,
    trackedCaps: (source.match(literal) ?? []).filter(text => uppercase.test(text) && tracking.test(text)).length,
  }
}

const none: RatchetCounts = { palette: 0, smallText: 0, trackedCaps: 0 }

// compareRatchet lists each count of each file that rose above its baseline,
// a file missing from the baseline counting as none. Totals are not compared:
// a file may not gain a class because another lost one.
export function compareRatchet(baseline: Ratchet, current: Ratchet): string[] {
  return Object.keys(current).sort().flatMap(path => signalKeys
    .filter(key => current[path][key] > (baseline[path] ?? none)[key])
    .map(key => `${path} ${key} ${(baseline[path] ?? none)[key]} → ${current[path][key]}`))
}

// formatRatchet writes the baseline with one sorted line per file, so tickets
// that lower different files rarely touch the same lines.
export function formatRatchet(ratchet: Ratchet): string {
  const lines = Object.keys(ratchet).sort().map(path => `  ${JSON.stringify(path)}: ${JSON.stringify(Object.fromEntries(signalKeys.map(key => [key, ratchet[path][key]])))}`)
  return `{\n${lines.join(",\n")}\n}\n`
}
