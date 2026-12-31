import { Check, ChevronDown, RefreshCw, Search } from "lucide-react"
import { createPortal } from "react-dom"
import { useEffect, useId, useMemo, useRef, useState, type KeyboardEvent } from "react"
import type { AdapterModelCapabilities, LaunchModelOption } from "../../lib/adapters"
import { cn } from "../../lib/utils"
import { useMenuLayer } from "../ui/useMenuLayer"
import { fieldLabel, focusRing } from "./styles"

export interface ModelFieldProps {
  caps: AdapterModelCapabilities
  value: string
  onChange: (value: string) => void
  resuming?: boolean
  overridesTier?: string
  onRefresh?: () => void
  refreshing?: boolean
  className?: string
  controlClassName?: string
  labelClassName?: string
}

interface PickerEntry {
  kind: "default" | "option" | "custom"
  id: string
  primary: string
  secondary?: string
  provider?: string
  isDefault?: boolean
}

function selectedDisplay(caps: AdapterModelCapabilities, value: string): { text: string; mono: boolean; muted: boolean } {
  if (!value) {
    return {
      text: caps.default_model ? `Default (${caps.default_model})` : "Default (adapter / tier)",
      mono: false,
      muted: true,
    }
  }
  const found = (caps.models ?? []).find((opt) => opt.id === value)
  if (found && found.label && found.label !== found.id) {
    return { text: `${found.label} · ${found.id}`, mono: false, muted: false }
  }
  return { text: value, mono: true, muted: false }
}

// ModelField is a capability-driven model picker backed by Legato's
// stale-while-revalidate model cache. It always renders as a searchable picker
// (never a bare text input), with an in-menu custom entry when an adapter
// allows custom model IDs, a disabled state while resuming, and a concise note
// for tools like shell that do not use a model.
export function ModelField({
  caps,
  value,
  onChange,
  resuming = false,
  overridesTier = "",
  onRefresh,
  refreshing = false,
  className = "flex flex-col gap-1.5",
  controlClassName = `h-11 w-full min-w-0 rounded-md border border-lw-line-strong bg-lw-ground px-3 text-base text-lw-text outline-none sm:h-9 sm:text-sm ${focusRing}`,
  labelClassName = fieldLabel,
}: ModelFieldProps) {
  const [open, setOpen] = useState(false)
  const [query, setQuery] = useState("")
  const [activeIndex, setActiveIndex] = useState(0)
  const triggerRef = useRef<HTMLButtonElement>(null)
  const menuRef = useRef<HTMLDivElement>(null)
  const searchRef = useRef<HTMLInputElement>(null)
  const listboxId = useId()

  const close = () => {
    setOpen(false)
    setQuery("")
  }

  useMenuLayer({
    open,
    onClose: close,
    containerRef: menuRef,
    triggerRef,
    placement: "below",
    keyboard: false,
    dismissOnOutside: true,
  })

  useEffect(() => {
    if (!open) return
    setActiveIndex(0)
    const frame = requestAnimationFrame(() => searchRef.current?.focus({ preventScroll: true }))
    return () => cancelAnimationFrame(frame)
  }, [open])

  // Close if the adapter changes or resumes while open.
  useEffect(() => {
    if (resuming || !caps.supports_selection) setOpen(false)
  }, [resuming, caps.supports_selection, caps.adapter])

  const models = useMemo(() => caps.models ?? [], [caps.models])
  const trimmedQuery = query.trim()
  const lowerQuery = trimmedQuery.toLowerCase()

  const entries = useMemo<PickerEntry[]>(() => {
    const out: PickerEntry[] = []
    const defaultSecondary = caps.default_model ? caps.default_model : "adapter / tier"
    if (!lowerQuery || "default".includes(lowerQuery) || defaultSecondary.toLowerCase().includes(lowerQuery)) {
      out.push({ kind: "default", id: "", primary: "Default", secondary: defaultSecondary })
    }
    const filtered = models.filter((opt: LaunchModelOption) => {
      if (!lowerQuery) return true
      return (
        opt.id.toLowerCase().includes(lowerQuery) ||
        (opt.label ?? "").toLowerCase().includes(lowerQuery) ||
        (opt.provider ?? "").toLowerCase().includes(lowerQuery)
      )
    })
    for (const opt of filtered) {
      const hasDistinctLabel = Boolean(opt.label && opt.label !== opt.id)
      out.push({
        kind: "option",
        id: opt.id,
        primary: hasDistinctLabel ? opt.label! : opt.id,
        secondary: hasDistinctLabel ? opt.id : undefined,
        provider: opt.provider,
        isDefault: opt.is_default,
      })
    }
    // Preserve a previously chosen custom value at the top when no filter is typed.
    if (!lowerQuery && value && !models.some((opt) => opt.id === value)) {
      out.splice(1, 0, { kind: "custom", id: value, primary: value })
    }
    const exactMatch = models.some((opt) => opt.id.toLowerCase() === lowerQuery)
    if (caps.allows_custom && trimmedQuery !== "" && !exactMatch) {
      out.push({
        kind: "custom",
        id: trimmedQuery,
        primary: `Use "${trimmedQuery}"`,
        secondary: caps.provider_qualified && !trimmedQuery.includes("/") ? "Enter as <provider>/<model>" : "Custom launch model",
      })
    }
    return out
  }, [caps.allows_custom, caps.default_model, caps.provider_qualified, lowerQuery, models, trimmedQuery, value])

  const distinctProviders = useMemo(() => {
    const set = new Set<string>()
    for (const entry of entries) {
      if (entry.kind === "option" && entry.provider) set.add(entry.provider)
    }
    return set.size
  }, [entries])

  const boundedIndex = entries.length === 0 ? -1 : Math.min(activeIndex, entries.length - 1)

  const pick = (entry: PickerEntry) => {
    onChange(entry.id)
    close()
    triggerRef.current?.focus({ preventScroll: true })
  }

  const onMenuKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key === "Escape") {
      event.preventDefault()
      event.stopPropagation()
      close()
      triggerRef.current?.focus({ preventScroll: true })
      return
    }
    if (event.key === "ArrowDown") {
      event.preventDefault()
      if (entries.length > 0) setActiveIndex((i) => (i + 1) % entries.length)
      return
    }
    if (event.key === "ArrowUp") {
      event.preventDefault()
      if (entries.length > 0) setActiveIndex((i) => (i - 1 + entries.length) % entries.length)
      return
    }
    if (event.key === "Enter" && boundedIndex >= 0 && entries[boundedIndex]) {
      event.preventDefault()
      event.stopPropagation()
      pick(entries[boundedIndex])
    }
  }

  if (!caps.supports_selection) {
    return (
      <div className={className}>
        <span className={labelClassName}>Model</span>
        <p className="text-xs text-lw-text-2">
          {caps.note || "This tool does not support launch model selection."}
        </p>
      </div>
    )
  }

  const isRefreshing = refreshing || Boolean(caps.refreshing)
  const display = resuming
    ? { text: "Saved session model", mono: false, muted: true }
    : selectedDisplay(caps, value)
  const hasUntrusted = (caps.untrusted_providers?.length ?? 0) > 0
  const triggerWidth = triggerRef.current?.getBoundingClientRect().width

  let lastProvider: string | undefined

  return (
    <div className={className}>
      <div className="flex items-center justify-between gap-2">
        <span className={labelClassName}>
          Model {!resuming && <span className="text-lw-faint">· optional</span>}
        </span>
        {!resuming && (onRefresh || caps.stale) && (
          <div className="flex items-center gap-2">
            {caps.stale && (
              <span className="text-xs text-lw-faint">
                {isRefreshing ? "Cached · refreshing…" : "Cached"}
              </span>
            )}
            {onRefresh && (
              <button
                type="button"
                aria-label="Refresh models"
                title="Refresh model list"
                disabled={isRefreshing}
                onClick={onRefresh}
                className="inline-flex items-center gap-1 rounded-sm px-1.5 py-0.5 text-xs text-lw-text-2 transition-colors hover:bg-lw-raised hover:text-lw-text disabled:opacity-50"
              >
                <RefreshCw size={12} aria-hidden="true" className={isRefreshing ? "animate-spin" : ""} />
                <span>Refresh</span>
              </button>
            )}
          </div>
        )}
      </div>

      <button
        ref={triggerRef}
        type="button"
        role="combobox"
        aria-label="Model"
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={open ? listboxId : undefined}
        disabled={resuming}
        onClick={() => setOpen((was) => !was)}
        onKeyDown={(event) => {
          if (resuming) return
          if (event.key === "ArrowDown" || event.key === "ArrowUp") {
            event.preventDefault()
            setOpen(true)
          }
        }}
        className={cn(
          controlClassName,
          "flex items-center justify-between gap-2 text-left disabled:cursor-not-allowed disabled:opacity-60",
        )}
      >
        <span className={cn("min-w-0 flex-1 truncate", display.mono && "font-lw-mono", display.muted && "text-lw-text-2")}>
          {display.text}
        </span>
        <ChevronDown aria-hidden="true" size={16} className="shrink-0 text-lw-faint" />
      </button>

      {open && createPortal(
        <div
          ref={menuRef}
          onKeyDown={onMenuKeyDown}
          style={triggerWidth ? { width: `${Math.max(triggerWidth, 280)}px` } : undefined}
          className="z-50 flex min-w-[280px] max-w-[calc(100vw-2rem)] flex-col gap-1.5 rounded-xl border border-lw-line-strong bg-lw-raised p-2 text-sm shadow-[var(--shadow-lw-overlay)]"
        >
          <div className="relative flex items-center">
            <Search size={14} aria-hidden="true" className="pointer-events-none absolute left-2.5 text-lw-faint" />
            <input
              ref={searchRef}
              type="text"
              aria-label="Filter models"
              value={query}
              onChange={(event) => {
                setQuery(event.target.value)
                setActiveIndex(0)
              }}
              placeholder={caps.allows_custom ? "Search or enter a model ID…" : "Search models…"}
              autoComplete="off"
              spellCheck={false}
              className={`h-9 w-full rounded-md border border-lw-line-strong bg-lw-ground pl-8 pr-3 text-sm text-lw-text outline-none placeholder:text-lw-faint ${focusRing}`}
            />
          </div>

          <div
            id={listboxId}
            role="listbox"
            aria-label="Models"
            className="flex max-h-64 flex-col gap-0.5 overflow-y-auto"
          >
            {entries.length === 0 ? (
              <p className="px-2.5 py-3 text-center text-xs text-lw-text-2">No matching models</p>
            ) : entries.map((entry, idx) => {
              const showProviderHeading = distinctProviders > 1 && entry.kind === "option" && entry.provider && entry.provider !== lastProvider
              if (entry.kind === "option" && entry.provider) lastProvider = entry.provider
              const selected = entry.id === value && (entry.kind !== "custom" || entry.id === value)
              const active = idx === boundedIndex
              const isCustomAction = entry.kind === "custom" && entry.primary.startsWith('Use "')
              return (
                <div key={`${entry.kind}:${entry.id}`}>
                  {showProviderHeading && (
                    <div className="px-2 pb-0.5 pt-2 text-xs font-medium text-lw-text-2">
                      {entry.provider}
                    </div>
                  )}
                  <button
                    type="button"
                    role="option"
                    aria-selected={selected}
                    onMouseEnter={() => setActiveIndex(idx)}
                    onClick={() => pick(entry)}
                    className={cn(
                      "flex w-full min-w-0 items-center gap-2 rounded-md px-2.5 py-1.5 text-left transition-colors",
                      isCustomAction && "mt-1 border-t border-lw-line pt-2",
                      active ? "bg-lw-selected text-lw-text" : "text-lw-text-2 hover:bg-lw-selected/70 hover:text-lw-text",
                    )}
                  >
                    <span className="flex min-w-0 flex-1 flex-col">
                      <span className="flex items-center gap-1.5">
                        <span className={cn("min-w-0 break-all text-sm text-lw-text", (!entry.secondary && entry.kind !== "default") && "font-lw-mono text-xs")}>
                          {entry.primary}
                        </span>
                        {entry.isDefault && (
                          <span className="shrink-0 rounded-sm bg-lw-accent-soft px-1 text-xs text-lw-accent-text">default</span>
                        )}
                      </span>
                      {entry.secondary && (
                        <span className="break-all font-lw-mono text-xs text-lw-text-2">{entry.secondary}</span>
                      )}
                    </span>
                    {selected && <Check size={14} aria-hidden="true" className="shrink-0 text-lw-link" />}
                  </button>
                </div>
              )
            })}
          </div>
        </div>,
        document.body,
      )}

      {overridesTier && value.trim() !== "" && (
        <span className="text-xs text-lw-text-2">Overrides macro tier {overridesTier}.</span>
      )}
      {caps.note && (
        <span className={`text-xs ${hasUntrusted ? "text-lw-needs" : "text-lw-text-2"}`}>{caps.note}</span>
      )}
    </div>
  )
}
