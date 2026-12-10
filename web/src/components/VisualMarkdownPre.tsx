import type { ReactNode } from "react"
import { fencedSource } from "../lib/fencedSource"
import { MermaidMarkdownPre } from "./MermaidDiagram"
import { WiremarkDiagram } from "./WiremarkDiagram"

export function VisualMarkdownPre({ children, fallbackClassName }: { children?: ReactNode; fallbackClassName?: string }) {
  const source = fencedSource(children, "wireframe")
  return source === null
    ? <MermaidMarkdownPre fallbackClassName={fallbackClassName}>{children}</MermaidMarkdownPre>
    : <WiremarkDiagram source={source}/>
}
