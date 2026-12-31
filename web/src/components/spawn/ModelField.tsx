import { fieldLabel, focusRing } from "./styles"
import type { AdapterModelCapabilities, LaunchModelOption } from "../../lib/adapters"

const CUSTOM_SENTINEL = "__custom__"

function modelOptionLabel(option: LaunchModelOption): string {
  const base = option.label && option.label !== option.id
    ? `${option.label} (${option.id})`
    : option.id
  return option.is_default ? `${base} · default` : base
}

function modelPlaceholder(caps: AdapterModelCapabilities): string {
  if (caps.provider_qualified) return caps.default_model || "provider/model"
  if (caps.adapter === "claude-code") return "e.g. sonnet or claude-sonnet-4-6"
  if (caps.adapter === "codex") return "e.g. gpt-5.4 or provider/model"
  return "Model ID"
}

export interface ModelFieldProps {
  caps: AdapterModelCapabilities
  value: string
  customMode: boolean
  onChange: (value: string) => void
  onCustomModeChange: (custom: boolean) => void
  resuming?: boolean
  overridesTier?: string
  className?: string
  controlClassName?: string
  labelClassName?: string
}

// ModelField renders launch-time model selection driven by adapter capabilities:
// an enumerated select, a select + "Custom model…" input, a direct input when
// no options are listed, a disabled placeholder while resuming, or a concise
// note for tools like shell that do not use a model.
export function ModelField({
  caps,
  value,
  customMode,
  onChange,
  onCustomModeChange,
  resuming = false,
  overridesTier = "",
  className = "flex flex-col gap-1.5",
  controlClassName = `h-11 w-full min-w-0 rounded-md border border-lw-line-strong bg-lw-ground px-3 text-base text-lw-text outline-none sm:h-9 sm:text-sm ${focusRing}`,
  labelClassName = fieldLabel,
}: ModelFieldProps) {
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

  if (resuming) {
    return (
      <label className={className}>
        <span className={labelClassName}>Model</span>
        <select aria-label="Model" value="" disabled className={controlClassName}>
          <option value="">Saved session model</option>
        </select>
      </label>
    )
  }

  const models = caps.models ?? []
  const hasKnownOption = models.some((m) => m.id === value)
  const inCustom = customMode || (value !== "" && !hasKnownOption && caps.allows_custom)
  const defaultOptionText = caps.default_model
    ? `Default (${caps.default_model})`
    : "Default (adapter / tier)"
  const placeholder = modelPlaceholder(caps)
  const hasUntrusted = (caps.untrusted_providers?.length ?? 0) > 0

  return (
    <div className={className}>
      {models.length > 0 ? (
        <>
          <label className="flex flex-col gap-1.5">
            <span className={labelClassName}>
              Model <span className="text-lw-faint">· optional</span>
            </span>
            <select
              aria-label="Model"
              value={inCustom ? CUSTOM_SENTINEL : value}
              onChange={(event) => {
                const next = event.target.value
                if (next === CUSTOM_SENTINEL) {
                  onCustomModeChange(true)
                  if (hasKnownOption) onChange("")
                } else {
                  onCustomModeChange(false)
                  onChange(next)
                }
              }}
              className={controlClassName}
            >
              <option value="">{defaultOptionText}</option>
              {models.map((opt) => (
                <option key={opt.id} value={opt.id}>{modelOptionLabel(opt)}</option>
              ))}
              {caps.allows_custom && (
                <option value={CUSTOM_SENTINEL}>Custom model…</option>
              )}
            </select>
          </label>
          {inCustom && caps.allows_custom && (
            <input
              type="text"
              aria-label="Custom model"
              value={value}
              onChange={(event) => onChange(event.target.value)}
              placeholder={placeholder}
              autoComplete="off"
              spellCheck={false}
              className={`${controlClassName} font-lw-mono placeholder:text-lw-faint`}
            />
          )}
        </>
      ) : (
        <label className="flex flex-col gap-1.5">
          <span className={labelClassName}>
            Model <span className="text-lw-faint">· optional</span>
          </span>
          <input
            type="text"
            aria-label="Model"
            value={value}
            onChange={(event) => onChange(event.target.value)}
            placeholder={placeholder}
            autoComplete="off"
            spellCheck={false}
            className={`${controlClassName} font-lw-mono placeholder:text-lw-faint`}
          />
        </label>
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
