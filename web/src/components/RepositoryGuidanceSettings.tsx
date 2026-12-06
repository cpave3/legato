import { useCallback, useEffect, useState } from "react"
import { Pencil, Plus, ScrollText, Trash2 } from "lucide-react"
import { SettingsCard } from "./settings/SettingsUI"
import { Button } from "./ui/Button"
import { Chip } from "./ui/Chip"
import { InlineNotice } from "./ui/InlineNotice"
import { fieldFocus } from "./ui/fieldFocus"
import { couldNot } from "../lib/couldNot"
import { listRepositoryGuidance, removeRepositoryGuidance, saveRepositoryGuidance, type RepositoryGuidance } from "../lib/repositoryGuidance"

// A guidance being written: a new repository's (editing false) or a saved
// one's text (editing true, the repository fixed).
interface Draft {
  repo: string
  text: string
  editing: boolean
}

// RepositoryGuidanceSettings is where the person keeps the guidance agents
// get for the repository they work in. It is matched by the repository's
// origin remote, so it reaches an agent in any checkout or worktree of it.
// That of config.yaml is listed but changed there.
export function RepositoryGuidanceSettings({ baseUrl }: { baseUrl: string }) {
  const [guidance, setGuidance] = useState<RepositoryGuidance[] | null>(null)
  const [draft, setDraft] = useState<Draft | null>(null)
  const [confirming, setConfirming] = useState<string | null>(null)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const load = useCallback(async () => {
    try {
      setGuidance(await listRepositoryGuidance(baseUrl))
    } catch (reason) {
      setGuidance([])
      setError(couldNot("load repository guidance", reason))
    }
  }, [baseUrl])

  useEffect(() => { void load() }, [load])

  const save = async () => {
    if (!draft) return
    setSaving(true)
    setError(null)
    try {
      await saveRepositoryGuidance(baseUrl, draft.repo.trim(), draft.text.trim())
      setDraft(null)
      await load()
    } catch (reason) {
      setError(couldNot("save the guidance", reason))
    } finally {
      setSaving(false)
    }
  }

  const remove = async (repo: string) => {
    setError(null)
    try {
      await removeRepositoryGuidance(baseUrl, repo)
      setConfirming(null)
      await load()
    } catch (reason) {
      setError(couldNot(`remove the guidance for ${repo}`, reason))
    }
  }

  const canSave = draft !== null && draft.repo.trim() !== "" && draft.text.trim() !== "" && !saving
  const input = `min-h-9 rounded-md border border-lw-line-strong bg-lw-ground px-3 py-2 text-sm text-lw-text focus:outline-none ${fieldFocus}`

  return (
    <SettingsCard id="repository-guidance" icon={ScrollText} title="Repository guidance"
      description="Instructions for every agent that works in a repository, added to its launch prompt. Legato knows the repository by its origin remote, so the guidance reaches agents in any checkout or worktree of it.">
      <div className="flex flex-col gap-3">
        {error && <InlineNotice variant="error">{error}</InlineNotice>}

        {guidance && guidance.length > 0 && (
          <ul className="divide-y divide-lw-line rounded-lg border border-lw-line">
            {guidance.map((entry) => (
              <li key={entry.repo} aria-label={entry.repo} className="flex flex-col gap-1 px-3 py-2">
                <div className="flex items-center gap-2">
                  <span className="truncate font-lw-mono text-sm text-lw-text">{entry.repo}</span>
                  {entry.configured && <span title="Defined in the configuration file"><Chip>config.yaml</Chip></span>}
                  {!entry.configured && (
                    <span className="ml-auto flex items-center gap-1">
                      {confirming === entry.repo ? (
                        <>
                          <Button variant="danger-outline" size="sm" onClick={() => void remove(entry.repo)}>Remove</Button>
                          <Button variant="ghost" size="sm" onClick={() => setConfirming(null)}>Keep</Button>
                        </>
                      ) : (
                        <>
                          <Button variant="ghost" size="icon-sm" aria-label={`Edit guidance for ${entry.repo}`} onClick={() => { setDraft({ repo: entry.repo, text: entry.text, editing: true }); setError(null) }}>
                            <Pencil size={14} aria-hidden />
                          </Button>
                          <Button variant="ghost" size="icon-sm" aria-label={`Remove guidance for ${entry.repo}`} onClick={() => setConfirming(entry.repo)}>
                            <Trash2 size={14} aria-hidden />
                          </Button>
                        </>
                      )}
                    </span>
                  )}
                </div>
                <p className="whitespace-pre-wrap break-words text-xs text-lw-text-2">{entry.text}</p>
              </li>
            ))}
          </ul>
        )}

        {draft ? (
          <form
            className="flex flex-col gap-3 rounded-lg border border-lw-line p-3"
            onSubmit={(event) => { event.preventDefault(); if (canSave) void save() }}
          >
            {draft.editing ? (
              <p className="font-lw-mono text-xs text-lw-text">{draft.repo}</p>
            ) : (
              <label className="flex flex-col gap-1 text-xs text-lw-text">
                Repository
                <input aria-label="Repository" value={draft.repo} onChange={(event) => setDraft({ ...draft, repo: event.target.value })}
                  placeholder="owner/name, host/owner/name or a remote address" spellCheck={false} autoCapitalize="off" autoCorrect="off" className={`${input} font-lw-mono`} />
              </label>
            )}
            <label className="flex flex-col gap-1 text-xs text-lw-text">
              Guidance
              <textarea aria-label="Guidance" value={draft.text} onChange={(event) => setDraft({ ...draft, text: event.target.value })}
                rows={5} placeholder="When a piece of work is done, run the prove-it skill and show its result." className={input} />
            </label>
            <div className="flex justify-end gap-2">
              <Button variant="ghost" size="sm" onClick={() => { setDraft(null); setError(null) }}>Cancel</Button>
              <Button type="submit" size="sm" disabled={!canSave}>
                {saving ? "Saving…" : "Save"}
              </Button>
            </div>
          </form>
        ) : (
          <Button size="sm" className="w-fit" onClick={() => { setDraft({ repo: "", text: "", editing: false }); setError(null) }}>
            <Plus size={14} aria-hidden /> Add guidance
          </Button>
        )}
      </div>
    </SettingsCard>
  )
}
