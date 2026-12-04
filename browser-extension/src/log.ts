// A failure the extension can do nothing more about (a hint not refreshed, a
// tab left as it was) is written to the console of the worker or page it
// happened in, so it is not lost.
export function warnFailure(label: string): (error: unknown) => void {
  return (error) => console.warn(`${label}:`, error instanceof Error ? error.message : String(error))
}
