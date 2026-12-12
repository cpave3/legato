import { useEffect, useState } from "react"
import { listReviewPresets, usablePresets, type ReviewPresetListing } from "../lib/reviewPresets"
import { couldNot } from "../lib/couldNot"
import { useServer } from "../hooks/useServer"

// ReviewPresetPicker chooses the review preset a loop opens with: the
// usable presets, the default first and chosen as "" (the loop then opens
// with review_passes.preset). While they cannot be listed it is a text
// field, with why.
export function ReviewPresetPicker({ label, value, className, onChange }: {
  label: string
  value: string
  className: string
  onChange: (value: string) => void
}) {
  const { listing, error } = usePresetListing()
  if (!listing) {
    return <>
      <input aria-label={label} type="text" value={value} onChange={event => onChange(event.target.value)} className={className} placeholder="The default preset" />
      {error && <span role="alert" className="mt-1 block text-xs text-lw-error">{error}</span>}
    </>
  }
  const presets = usablePresets(listing)
  const others = presets.filter(p => p.name.toLowerCase() !== listing.default.toLowerCase())
  const known = value === "" || others.some(p => p.name === value)
  return <select aria-label={label} value={value} onChange={event => onChange(event.target.value)} className={className}>
    <option value="">{listing.default} (default)</option>
    {others.map(p => <option key={p.name} value={p.name}>{p.name}</option>)}
    {!known && <option value={value}>{value}</option>}
  </select>
}

// usePresetListing reads the review presets once.
function usePresetListing() {
  const { baseUrl } = useServer()
  const [listing, setListing] = useState<ReviewPresetListing | null>(null)
  const [error, setError] = useState("")
  useEffect(() => {
    let live = true
    listReviewPresets(baseUrl).then(
      l => { if (live) setListing(l) },
      reason => { if (live) setError(couldNot("list the review presets", reason)) },
    )
    return () => { live = false }
  }, [baseUrl])
  return { listing, error }
}
