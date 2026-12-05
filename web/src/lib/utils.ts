import { clsx, type ClassValue } from "clsx"
import { extendTailwindMerge } from "tailwind-merge"

// body-dense is a text size of DESIGN.md's scale (--text-body-dense in
// index.css); tailwind-merge would take text-body-dense for a colour and drop
// it beside one.
const twMerge = extendTailwindMerge({ extend: { theme: { text: ["body-dense"] } } })

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs))
}
