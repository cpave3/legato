import { highlightSegments } from "../../lib/commandPalette/highlight"

interface HighlightedTextProps {
  text: string
  tokens: string[]
}

// HighlightedText marks matched substrings without horizontal padding so words
// never split visually inside badges or monospace identifiers.
export function HighlightedText({ text, tokens }: HighlightedTextProps) {
  const segments = highlightSegments(text, tokens)
  return (
    <>
      {segments.map((segment, index) =>
        segment.match ? (
          <mark
            key={index}
            className="rounded-[2px] bg-lw-accent-soft font-semibold text-lw-accent-text [box-shadow:inset_0_-1px_0_color-mix(in_srgb,var(--color-lw-accent-text)_55%,transparent)]"
          >
            {segment.text}
          </mark>
        ) : (
          <span key={index}>{segment.text}</span>
        ),
      )}
    </>
  )
}
