import { useModalLayer } from "./ui/useModalLayer"
import { useEffect, useRef, useState } from "react"
import { Html5Qrcode } from "html5-qrcode"
import { Camera, X } from "lucide-react"
import { Button } from "./ui/Button"
import { InlineNotice } from "./ui/InlineNotice"

interface PairData {
  url: string
  token: string
}

interface QRScannerProps {
  onScan: (data: PairData) => void
  onClose: () => void
}

function parsePairURI(text: string): PairData | null {
  try {
    // Accept legato://pair?url=...&token=... format.
    if (!text.startsWith("legato://pair")) return null
    const url = new URL(text.replace("legato://", "https://"))
    const serverUrl = url.searchParams.get("url")
    const token = url.searchParams.get("token")
    if (serverUrl && token) {
      return { url: serverUrl, token }
    }
  } catch { // codeeval-ignore lost-errors/empty-handler: what is not an address is no pairing code; the scanner says so
    // Not a valid URI.
  }
  return null
}

export function QRScanner({ onScan, onClose }: QRScannerProps) {
  const [error, setError] = useState("")
  const scannerRef = useRef<Html5Qrcode | null>(null)
  const containerRef = useRef<HTMLDivElement>(null)

  const dialogRef = useRef<HTMLDivElement>(null)
  useModalLayer({ open: true, onClose, containerRef: dialogRef })

  useEffect(() => {
    const scanner = new Html5Qrcode("qr-reader")
    scannerRef.current = scanner

    scanner
      .start(
        { facingMode: "environment" },
        { fps: 10, qrbox: { width: 250, height: 250 } },
        (decodedText) => {
          const data = parsePairURI(decodedText)
          if (data) {
            // codeeval-ignore lost-errors/empty-handler: the camera may have stopped already; the code read is used either way
            scanner.stop().catch(() => {})
            onScan(data)
          } else {
            setError("This QR code does not pair a Legato.")
            setTimeout(() => setError(""), 2000)
          }
        },
        () => {} // ignore scan failures (no QR in frame)
      )
      .catch((err) => {
        if (String(err).includes("Permission")) {
          setError("Could not open the camera: access was denied. Enter the token by hand instead.")
        } else {
          setError(`Could not open the camera: ${err}`)
        }
      })

    return () => {
      // codeeval-ignore lost-errors/empty-handler: a camera that never started, or stopped already, has nothing to release
      scanner.stop().catch(() => {})
    }
  }, [onScan])

  return (
    <div ref={dialogRef} className="fixed inset-0 z-50 flex flex-col items-center justify-center bg-lw-ground/95 font-lw text-lw-text">
      <div role="dialog" aria-modal="true" aria-label="Scan a pairing QR code" className="max-h-[calc(100dvh-2rem)] w-full max-w-sm overflow-y-auto p-4">
        <div className="flex items-center justify-between mb-4 px-2">
          <div className="flex items-center gap-2 text-lw-text">
            <Camera size={20} aria-hidden />
            <h2 className="m-0 text-sm font-medium">Scan a pairing QR code</h2>
          </div>
          <Button variant="ghost" size="icon-sm" aria-label="Close scanner" onClick={onClose}>
            <X size={18} aria-hidden />
          </Button>
        </div>
        <div
          id="qr-reader"
          ref={containerRef}
          className="rounded-lg overflow-hidden bg-black"
        />
        {error && (
          <InlineNotice variant="error" className="mt-3">{error}</InlineNotice>
        )}
        <p className="mt-3 text-center text-xs text-lw-text-2">
          Run <code className="rounded-sm bg-lw-raised px-1 font-lw-mono text-lw-text">legato pair</code> on the server to show the QR code
        </p>
      </div>
    </div>
  )
}
