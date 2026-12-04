import { useState } from "react"
import { useSearchParams } from "react-router-dom"
import { useServer } from "../../hooks/useServer"
import { setToken } from "../../lib/auth"

// usePairByQR pairs this browser with the server a QR code names. The
// scanner opens at once for /settings?pair=qr.
export function usePairByQR() {
  const [searchParams, setSearchParams] = useSearchParams()
  const { addServer } = useServer()
  const [open, setOpen] = useState(() => searchParams.get("pair") === "qr")
  const [scanned, setScanned] = useState("")

  const close = () => {
    setOpen(false)
    setSearchParams({}, { replace: true })
  }

  const onScan = (data: { url: string; token: string }) => {
    let url: URL
    try {
      url = new URL(data.url)
    } catch {
      setScanned("")
      window.alert("Invalid server URL in QR code: " + data.url)
      return
    }
    const isOrigin = url.host === window.location.host
    setToken(data.token, data.url)
    if (isOrigin) setToken(data.token)
    // A remote server joins this browser's servers.
    else addServer(url.hostname, data.url)
    close()
    setScanned(`Paired with ${data.url}`)
    setTimeout(() => setScanned(""), 3000)
  }

  return { open, openScanner: () => setOpen(true), close, onScan, scanned }
}
