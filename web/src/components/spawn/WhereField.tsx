import { cloneNote } from "../../lib/spawnClones"
import { pathVisibility } from "../../lib/spawnSuggestions"
import { Checkbox } from "../ui/Checkbox"
import { BranchFields, CloneSelects } from "./CloneFields"
import { PathField } from "./PathField"
import { PresetList } from "./PresetList"
import { fieldLabel } from "./styles"
import type { CloneChoice } from "./useCloneChoice"
import type { DirectoryField } from "./useDirectoryField"

const places = [
  { value: "folder", label: "Folder" },
  { value: "clone", label: "Clone" },
] as const

interface WhereFieldProps {
  dir: DirectoryField
  clone: CloneChoice
  listId: string
  // The path field shows on a phone too: a custom path was asked for, or
  // there are no presets.
  customPathShown: boolean
  // Changes whenever something above the path field may have moved it.
  layoutKey: string
  // "Save path as preset": its display class (hidden on a phone until a
  // custom path is asked for), whether a path can be saved, and whether
  // it is ticked.
  save: { visibility: string; canSave: boolean; savePath: boolean; setSavePath: (value: boolean) => void }
}

// WhereField is where the agent starts: a clone's repository, clone and
// branches, or a folder's presets and typed path.
export function WhereField({ dir, clone, listId, customPathShown, layoutKey, save }: WhereFieldProps) {
  const { inClone, repository } = clone
  return (
    <div className="flex flex-col gap-1.5">
      <span className={fieldLabel}>Where</span>
      {/* Folder or clone, offered when there is a repository to clone. */}
      {clone.repositories.length > 0 && (
        <div role="radiogroup" aria-label="Where" className="flex rounded-md border border-lw-line-strong bg-lw-ground p-0.5">
          {places.map((option) => {
            const checked = option.value === clone.whereKind
            return (
              <button
                key={option.value}
                type="button"
                role="radio"
                aria-checked={checked}
                onClick={() => { clone.setWhereKind(option.value); dir.closeList() }}
                className={`h-10 min-w-0 flex-1 truncate rounded-sm px-2 text-sm transition-colors sm:h-8 sm:text-[13px] ${
                  checked ? "bg-lw-selected font-medium text-lw-text" : "text-lw-text-2 hover:text-lw-text"
                }`}
              >
                {option.label}
              </button>
            )
          })}
        </div>
      )}
      {/* Where in a clone the agent starts, and what that does. */}
      {inClone && repository && (
        <div className="mt-2 flex flex-col gap-3">
          <CloneSelects clone={clone} />
          <BranchFields clone={clone} />
          <p className="text-xs text-lw-faint">{cloneNote(clone.jobClone, repository.repo)}</p>
        </div>
      )}
      {!inClone && dir.presets.length > 0 && <PresetList dir={dir} />}

      <PathField dir={dir} listId={listId} visibility={pathVisibility(inClone, customPathShown, "block")} layoutKey={layoutKey} />
      <div className={save.visibility}>
        <Checkbox
          checked={save.savePath && save.canSave}
          disabled={!save.canSave}
          onChange={save.setSavePath}
          label="Save path as preset"
        />
      </div>
    </div>
  )
}
