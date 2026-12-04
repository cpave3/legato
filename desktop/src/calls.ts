import { useCallback, useState } from "react"
import { errorText } from "./api"

// Calls a window makes to Rust that fail are said in it, each as
// "Could not <what>: <why>", until the same call works again: a press that
// did nothing, or a read the window could not make, is never silent.

// What failed, by what it was doing, and why.
export type Problems = Record<string, string>
// Makes a call, saying in the window whether it worked; done gets its value
// only when it did.
export type Track = <T>(what: string, call: Promise<T>, done?: (value: T) => void) => void

export function useCalls(): [Problems, Track] {
  const [problems, setProblems] = useState<Problems>({})
  const track = useCallback(<T,>(what: string, call: Promise<T>, done?: (value: T) => void): void => {
    call.then(
      (value) => {
        setProblems((p) => {
          if (!(what in p)) return p
          const { [what]: _, ...rest } = p
          return rest
        })
        done?.(value)
      },
      (error: unknown) => {
        const why = errorText(error)
        setProblems((p) => (p[what] === why ? p : { ...p, [what]: why }))
      },
    )
  }, [])
  return [problems, track]
}

// The lines a window shows for its problems.
export function problemLines(problems: Problems): string[] {
  return Object.entries(problems).map(([what, why]) => `Could not ${what}: ${why}`)
}
