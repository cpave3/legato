export interface HighlightSegment {
  text: string
  match: boolean
}

export function tokenizeQuery(query: string): string[] {
  return query.trim().toLowerCase().split(/\s+/).filter(Boolean)
}

// highlightSegments splits text into contiguous matched/unmatched spans for
// every case-insensitive token hit, merging overlapping hits so words never
// break visually when rendered as <mark> elements.
export function highlightSegments(text: string, tokens: string[]): HighlightSegment[] {
  if (!text) return []
  if (!tokens.length) return [{ text, match: false }]

  const lower = text.toLowerCase()
  const mask = new Array<boolean>(text.length).fill(false)
  for (const token of tokens) {
    if (!token) continue
    let index = 0
    while ((index = lower.indexOf(token, index)) !== -1) {
      for (let i = index; i < index + token.length; i++) mask[i] = true
      index += token.length
    }
  }

  const segments: HighlightSegment[] = []
  let start = 0
  let current = mask[0]
  for (let i = 1; i < text.length; i++) {
    if (mask[i] !== current) {
      segments.push({ text: text.slice(start, i), match: current })
      start = i
      current = mask[i]
    }
  }
  segments.push({ text: text.slice(start), match: current })
  return segments
}
