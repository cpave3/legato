import { useEffect, useState } from "react"
import { fetchTaskDesigns, type DesignList } from "../../lib/design"

const NONE: DesignList = { designs: [], content_origin: "" }

/** A task's designs, read once when the task is shown. */
export function useTaskDesignList(baseUrl: string, taskId: string): DesignList {
  const [list, setList] = useState<DesignList>(NONE)
  useEffect(() => {
    let live = true
    fetchTaskDesigns(baseUrl, taskId)
      .then(value => { if (live) setList({ designs: value.designs ?? [], content_origin: value.content_origin ?? "" }) })
      .catch(() => { if (live) setList(NONE) })
    return () => { live = false }
  }, [baseUrl, taskId])
  return list
}
