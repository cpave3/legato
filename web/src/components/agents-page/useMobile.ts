import { useEffect, useState } from "react"

// Whether the window is a phone's width. Read at once, so a phone's first
// paint is already the phone's layout.
export function useMobile(): boolean {
  const [mobile, setMobile] = useState(() => typeof window !== "undefined" && window.innerWidth <= 768)
  useEffect(() => {
    const check = () => setMobile(window.innerWidth <= 768)
    check()
    window.addEventListener("resize", check)
    return () => window.removeEventListener("resize", check)
  }, [])
  return mobile
}
