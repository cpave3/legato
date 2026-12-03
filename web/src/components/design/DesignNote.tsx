import { MarkdownBody } from "../MarkdownBody"

// A note an agent wrote on a frame or a section (LEG-779), as Markdown. No
// raw HTML, and no images, which would load from anywhere into Legato's own
// page.
export function DesignNote({ body }: { body: string }) {
  return <MarkdownBody body={body} skipHtml disableImages />
}
