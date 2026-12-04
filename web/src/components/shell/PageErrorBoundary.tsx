import { Component, type ErrorInfo, type ReactNode } from "react"
import { Button } from "../ui/Button"

// PageErrorBoundary keeps a page that fails to draw from taking the whole
// window down (React 19 unmounts the root on an uncaught render error):
// it shows the error in the main area, so the navigation stays, with Try
// again and Reload (LEG-797). A new resetKey (the path) clears it, so
// going to another page leaves the error behind.

type Props = { resetKey: string; children: ReactNode }
type State = { error: Error | null; resetKey: string }

export class PageErrorBoundary extends Component<Props, State> {
  state: State = { error: null, resetKey: this.props.resetKey }

  static getDerivedStateFromError(error: unknown): Partial<State> {
    return { error: error instanceof Error ? error : new Error(String(error)) }
  }

  static getDerivedStateFromProps(props: Props, state: State): Partial<State> | null {
    return props.resetKey !== state.resetKey ? { error: null, resetKey: props.resetKey } : null
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    console.error("A page failed to draw:", error, info.componentStack)
  }

  render() {
    const { error } = this.state
    if (!error) return this.props.children
    return (
      <div className="flex min-h-0 flex-1 items-start justify-center overflow-y-auto p-4 md:p-8">
        <div role="alert" className="flex w-full max-w-xl flex-col gap-3 rounded-xl border border-lw-danger-line bg-lw-error-soft p-4 text-sm text-lw-danger">
          <p className="font-medium">This page hit an error and couldn't be shown.</p>
          <p className="break-words font-mono text-xs opacity-80">{error.message}</p>
          <div className="flex gap-2">
            <Button size="sm" variant="outline" onClick={() => this.setState({ error: null })}>Try again</Button>
            <Button size="sm" variant="ghost" onClick={() => window.location.reload()}>Reload</Button>
          </div>
        </div>
      </div>
    )
  }
}
