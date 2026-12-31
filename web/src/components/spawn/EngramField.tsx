import { ChevronDown } from "lucide-react"
import { Checkbox } from "../ui/Checkbox"
import { engramOptionLabel } from "../../lib/spawnEngram"
import { NameOptions } from "./NameOptions"
import { fieldLabel, focusRing } from "./styles"
import type { EngramChoiceState } from "./useEngramChoice"

// EngramField picks the engram the agent starts as.
export function EngramField({ engram }: { engram: EngramChoiceState }) {
  const place = engram.picker?.place
  const { place: placeEngrams, other } = engram.groups
  const { noun } = engram.words
  return (
    <div className="flex flex-col gap-1.5">
      <label className="flex flex-col gap-1.5">
        <span className={fieldLabel}>Engram</span>
        <span className="relative flex">
          <select
            aria-label="Engram"
            value={engram.engram}
            onChange={(event) => engram.pick(event.target.value)}
            className={`h-11 w-full min-w-0 appearance-none truncate rounded-md border border-lw-line-strong bg-lw-ground pl-3 pr-9 text-base text-lw-text outline-none sm:h-9 sm:text-sm ${focusRing}`}
          >
            <option value="">No engram</option>
            {/* This place's engrams with their marks, then the rest; with none
                of this place, the rest ungrouped. */}
            {placeEngrams.length === 0 ? <NameOptions items={other} /> : (
              <>
                <optgroup label={engram.words.word}>
                  {placeEngrams.map((choice) => <option key={choice.name} value={choice.name}>{engramOptionLabel(choice)}</option>)}
                </optgroup>
                {other.length > 0 && <optgroup label="Other engrams"><NameOptions items={other} /></optgroup>}
              </>
            )}
          </select>
          <ChevronDown aria-hidden="true" size={16} className="pointer-events-none absolute right-3 top-1/2 -translate-y-1/2 text-lw-faint" />
        </span>
      </label>
      {engram.choice?.summary && <p className="text-xs text-lw-faint">{engram.choice.summary}</p>}
      {/* Binds the pick to the place and makes it the default, or with no
          engram clears the place's default. */}
      {engram.canRemember && place && (
        <Checkbox
          checked={engram.remember}
          onChange={engram.setRemember}
          label={engram.engram ? `Remember for this ${noun}` : `Clear this ${noun}'s default`}
          sub={engram.engram ? `Bind ${engram.engram} to ${place.label} and make it the default.` : undefined}
        />
      )}
    </div>
  )
}
