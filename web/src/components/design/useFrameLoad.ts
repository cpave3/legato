import { useEffect, useState } from "react"

// How long a frame may take to load before the canvas says it has not.
export const FRAME_LOAD_TIMEOUT_MS = 15_000

// The load of the address a frame shows now. The same frame shows another
// revision's address without being made again, and each change of address
// is a new request: it starts again from loading. A frame whose request is
// refused (its certificate not trusted, its server not answering) never
// fires load, so it is late after FRAME_LOAD_TIMEOUT_MS.
export function useFrameLoad(src: string) {
  const [load, setLoad] = useState({ src, loaded: false, late: false })
  if (load.src !== src) setLoad({ src, loaded: false, late: false })
  const current = load.src === src
  const loaded = current && load.loaded
  useEffect(() => {
    if (loaded) return
    const timer = setTimeout(() => setLoad(now => (now.src === src ? { ...now, late: true } : now)), FRAME_LOAD_TIMEOUT_MS)
    return () => clearTimeout(timer)
  }, [loaded, src])
  const onLoad = () => setLoad(now => (now.src === src ? { ...now, loaded: true } : now))
  return { loaded, late: current && load.late, onLoad }
}
