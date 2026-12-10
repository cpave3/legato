import { isValidElement, type ReactNode } from "react"

// fencedSource is the text of a Markdown fence in a given language, as
// react-markdown renders it inside a pre (a code element whose class is
// language-<language>), else null. The language is matched ignoring case.
export function fencedSource(children: ReactNode, language: string): string | null {
  if (!isValidElement<{ className?: string; children?: ReactNode }>(children)) return null
  const className = (children.props.className ?? "").toLowerCase()
  if (className !== `language-${language}` && !className.startsWith(`language-${language} `)) return null
  const source = children.props.children
  return typeof source === "string" ? source : null
}
