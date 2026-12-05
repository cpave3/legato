import { Dialog, DialogPanel, DialogHeader, DialogBody, DialogClose } from "../ui/Dialog"
import { cn } from "../../lib/utils"
import { useState, useEffect, useLayoutEffect, useRef, useCallback } from "react"
import { useServer } from "../../hooks/useServer"
import { searchTasks } from "../../lib/board"
import type { BoardCard } from "../../lib/board-types"

import { Search as SearchIcon } from "lucide-react"
import { LoadingState } from "../ui/LoadingState"

interface SearchModalProps {
  open: boolean
  onClose: () => void
  onSelect: (card: BoardCard) => void
}

export function SearchModal({ open, onClose, onSelect }: SearchModalProps) {
  const { baseUrl } = useServer()
  const [query, setQuery] = useState("")
  const [results, setResults] = useState<BoardCard[]>([])
  const [cursor, setCursor] = useState(0)
  const [loading, setLoading] = useState(false)
  const inputRef = useRef<HTMLInputElement>(null)
  const debounceRef = useRef<ReturnType<typeof setTimeout>>(null)
  const abortRef = useRef<AbortController | null>(null)

  const doSearch = useCallback(
    async (q: string) => {
      if (!q.trim()) {
        setResults([])
        setCursor(0)
        return
      }
      if (abortRef.current) {
        abortRef.current.abort()
      }
      const controller = new AbortController()
      abortRef.current = controller
      setLoading(true)
      try {
        const cards = await searchTasks(baseUrl, q, controller.signal)
        setResults(cards)
        setCursor(0)
      } catch {
        setResults([])
      } finally {
        setLoading(false)
        if (abortRef.current === controller) {
          abortRef.current = null
        }
      }
    },
    [baseUrl]
  )

  useEffect(() => {
    if (!open) return
    setQuery("")
    setResults([])
    setCursor(0)
  }, [open])

  useEffect(() => {
    if (!open) return
    if (debounceRef.current) clearTimeout(debounceRef.current)
    debounceRef.current = setTimeout(() => doSearch(query), 300)
    return () => {
      if (debounceRef.current) clearTimeout(debounceRef.current)
    }
  }, [open, query, doSearch])

  // Visible results must be selectable before passive effects run.
  useLayoutEffect(() => {
    if (!open) return
    const handler = (e: KeyboardEvent) => {
      if (e.key === "j") {
        e.preventDefault()
        setCursor((c) => Math.min(c + 1, results.length - 1))
      } else if (e.key === "k") {
        e.preventDefault()
        setCursor((c) => Math.max(c - 1, 0))
      } else if (e.key === "Enter") {
        e.preventDefault()
        if (results[cursor]) {
          onSelect(results[cursor])
        }
      }
    }
    window.addEventListener("keydown", handler)
    return () => window.removeEventListener("keydown", handler)
  }, [open, results, cursor, onSelect])

  if (!open) return null

  return (
    <Dialog open={open} onClose={onClose}>
      <DialogPanel aria-label="Search cards" aria-labelledby={undefined} className="max-w-lg">
        <DialogHeader className="justify-start gap-2 px-4 py-2">
          <SearchIcon size={16} aria-hidden="true" className="shrink-0 text-lw-text-2" />
          <label className="flex min-w-0 flex-1 items-center gap-2 rounded-md px-1 text-xs text-lw-text-2 focus-within:ring-1 focus-within:ring-lw-accent">Search cards
          <input
            ref={inputRef}
            data-autofocus
            aria-label="Search"
            type="text"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Title or key"
            className="min-h-9 min-w-0 flex-1 bg-transparent text-sm text-lw-text outline-none placeholder:text-lw-text-2"
          />
          </label>
          <DialogClose aria-label="Close" />
        </DialogHeader>
        <DialogBody className="max-h-80 space-y-0 p-2">
          {loading && (
            <LoadingState size="inline" label="Searching…" className="px-3 py-6" />
          )}
          {!loading && query.trim() && results.length === 0 && (
            <p className="m-0 px-3 py-6 text-center text-sm text-lw-text-2">No cards match “{query.trim()}”</p>
          )}
          {!loading && results.map((card, i) => (
            <div
              key={card.id}
              onClick={() => onSelect(card)}
              className={cn(
                "cursor-pointer rounded-md px-3 py-2 text-sm transition-colors",
                i === cursor
                  ? "bg-lw-selected text-lw-text"
                  : "text-lw-text hover:bg-lw-raised"
              )}
            >
              <div className="flex items-center gap-2">
                <span className="font-lw-mono text-xs text-lw-text-2">{card.id}</span>
                <span className="truncate">{card.title}</span>
                <span className="ml-auto text-xs text-lw-text-2">{card.workspace_name || ""}</span>
              </div>
            </div>
          ))}
        </DialogBody>
      </DialogPanel>
    </Dialog>
  )
}
