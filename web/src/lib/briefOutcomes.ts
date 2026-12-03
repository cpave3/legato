import type { ReviewBriefOutcomeCount } from "./review"

// briefOutcomeRows adds up review brief items by kind and outcome, for the
// Reports table (BriefOutcomeCounts); kinds with none are left out.

const kinds: [string, string][] = [
  ["decision", "Decision made for you"], ["irreversible", "Irreversible or wide"], ["unverified", "Unverified"],
  ["deviation", "Deviation"], ["disputed", "Disputed or waived finding"], ["follow_up", "Follow-up"],
]

// briefKindLabel is a brief item's kind in words.
export function briefKindLabel(kind: string): string {
  return kinds.find(([each]) => each === kind)?.[1] ?? kind
}

export type BriefOutcomeRow = { kind: string; label: string; acknowledged: number; asked: number; flagged: number; open: number }

export function briefOutcomeRows(counts: ReviewBriefOutcomeCount[]): BriefOutcomeRow[] {
  const rows = new Map<string, BriefOutcomeRow>()
  for (const [kind, label] of kinds) rows.set(kind, { kind, label, acknowledged: 0, asked: 0, flagged: 0, open: 0 })
  for (const c of counts) {
    const row = rows.get(c.kind) ?? { kind: c.kind, label: c.kind, acknowledged: 0, asked: 0, flagged: 0, open: 0 }
    if (c.outcome === "acknowledged" || c.outcome === "asked" || c.outcome === "flagged") row[c.outcome] += c.count
    else row.open += c.count
    rows.set(c.kind, row)
  }
  return [...rows.values()].filter((row) => row.acknowledged + row.asked + row.flagged + row.open > 0)
}

