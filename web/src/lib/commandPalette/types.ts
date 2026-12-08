import type { AgentInfo } from "../agentWire"

// Pluggable command palette interfaces: v1 ships the agents provider alone;
// later sources (workflow runs, board cards, settings, actions) register
// providers with the same contract without redesigning the palette shell.

export interface PaletteAction {
  id: string
  label: string
  run: () => void
}

export interface PaletteMatch {
  field: string
  label: string
  value: string
}

export interface PaletteResult {
  id: string
  providerId: string
  score: number
  primaryAction: PaletteAction
  secondaryActions?: PaletteAction[]
  matches: PaletteMatch[]
  // Provider-specific payloads (extended as new providers plug in).
  agent?: AgentInfo
}

export interface PaletteSection {
  id: string
  label: string
  items: PaletteResult[]
}

export interface PaletteSearchContext {
  agents: AgentInfo[]
  recentIds: string[]
  baseUrl: string
}

export interface PaletteProvider {
  id: string
  label: string
  search: (query: string, ctx: PaletteSearchContext) => PaletteSection[]
}
