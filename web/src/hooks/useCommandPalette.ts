import { createContext, useContext } from "react"

export interface CommandPaletteControl {
  open: boolean
  openPalette: () => void
  closePalette: () => void
}

export const CommandPaletteContext = createContext<CommandPaletteControl | null>(null)

export function useCommandPalette(): CommandPaletteControl | null {
  return useContext(CommandPaletteContext)
}
