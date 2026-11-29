import { lazy, Suspense } from "react"
import { LoadingState } from "../components/ui/LoadingState"

// The Shipping page's own chunk: the main bundle sits at the service
// worker's 2 MiB precache limit, and Shipping is opened on its own
// (LEG-714).
const ShippingPage = lazy(() => import("./ShippingPage").then(module => ({ default: module.ShippingPage })))

export function LazyShippingPage() {
  return <Suspense fallback={<LoadingState label="Loading review loops…" size="inline" className="m-6" />}><ShippingPage /></Suspense>
}
