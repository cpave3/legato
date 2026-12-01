import { useSyncExternalStore } from "react"
import type { QueryClient } from "@tanstack/react-query"

// How the last press of each decision went, shared by every surface that shows
// it (the stream beside Mission Control, an item's page or Shipping): a press
// under way in one is under way in all. It is kept with the app's query
// client, which is above them.

export interface Press { busy?: boolean; error?: string; moved?: string; asOf?: string }

// How long a refusal is told, on whatever page.
const TOLD_FOR = 10 * 60_000

const NONE: Press = {}

class Presses {
  private all = new Map<string, Press>()
  private listeners = new Set<() => void>()

  subscribe = (listener: () => void) => {
    this.listeners.add(listener)
    return () => { this.listeners.delete(listener) }
  }

  snapshot = () => this.all

  get = (key: string): Press => this.all.get(key) ?? NONE

  // begin takes a decision for one press; false while another is under way.
  begin(key: string): boolean {
    if (this.get(key).busy) return false
    this.say(key, { busy: true })
    return true
  }

  say(key: string, press: Press) {
    const next = new Map(this.all)
    next.set(key, press)
    this.set(next)
    if (press.error) setTimeout(() => { if (this.all.get(key) === press) this.forget(key) }, TOLD_FOR)
  }

  // end is what is said of a press when nothing is wrong, if it says nothing.
  end(key: string) {
    if (this.get(key).busy) this.forget(key)
  }

  private forget(key: string) {
    const next = new Map(this.all)
    next.delete(key)
    this.set(next)
  }

  private set(next: Map<string, Press>) {
    this.all = next
    this.listeners.forEach((listener) => listener())
  }
}

const stores = new WeakMap<QueryClient, Presses>()

// usePressStore is the one store of the presses, read again as it changes.
export function usePressStore(client: QueryClient): Presses {
  const store = stores.get(client) ?? new Presses()
  stores.set(client, store)
  useSyncExternalStore(store.subscribe, store.snapshot)
  return store
}
