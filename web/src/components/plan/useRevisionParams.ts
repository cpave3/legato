import { useSearchParams } from "react-router-dom"

export type RevisionParam = "revision" | "compare"

// useRevisionParams reads and sets ?revision= (an earlier revision, read
// only) and ?compare= (the revision the one read is diffed with).
export function useRevisionParams() {
  const [search, setSearch] = useSearchParams()
  const setParam = (name: RevisionParam, value?: number) => {
    const next = new URLSearchParams(search)
    if (value) next.set(name, String(value))
    else next.delete(name)
    setSearch(next, { replace: true })
  }
  return { askedRevision: Number(search.get("revision")) || undefined, compareWith: Number(search.get("compare")) || undefined, setParam }
}
