import { useQuery } from "@tanstack/react-query"
import { defaultProblem, listReviewPresets, usablePresets } from "../lib/reviewPresets"
import { queryKeys } from "../lib/query"
import { couldNot } from "../lib/couldNot"
import { useServer } from "../hooks/useServer"

// ReviewPresetPicker chooses the review preset a loop opens with: the
// usable presets, the default first and chosen as "" (the loop then opens
// with review_passes.preset). It reads Settings › Review presets' query, so
// a settings change reaches it. A default that cannot be used is not
// offered: the field asks for a preset and says why. While the presets
// cannot be listed it is a text field, with why.
export function ReviewPresetPicker({ label, value, className, onChange }: {
  label: string
  value: string
  className: string
  onChange: (value: string) => void
}) {
  const { baseUrl } = useServer()
  const query = useQuery({ queryKey: queryKeys.reviewPresets(baseUrl), queryFn: () => listReviewPresets(baseUrl), retry: false })
  const listing = query.data
  if (!listing) {
    return <>
      <input aria-label={label} type="text" value={value} onChange={event => onChange(event.target.value)} className={className} placeholder="The default preset" />
      {query.isError && <span role="alert" className="mt-1 block text-xs text-lw-error">{couldNot("list the review presets", query.error)}</span>}
    </>
  }
  const problem = defaultProblem(listing)
  const presets = usablePresets(listing)
  const others = problem ? presets : presets.filter(p => p.name.toLowerCase() !== listing.default.toLowerCase())
  const known = value === "" || others.some(p => p.name === value)
  return <>
    <select aria-label={label} value={value} onChange={event => onChange(event.target.value)} className={className}>
      {problem
        ? <option value="" disabled>Choose a preset</option>
        : <option value="">{listing.default} (default)</option>}
      {others.map(p => <option key={p.name} value={p.name}>{p.name}</option>)}
      {!known && <option value={value}>{value}</option>}
    </select>
    {problem && <span role="alert" className="mt-1 block text-xs text-lw-error">{problem}</span>}
  </>
}
