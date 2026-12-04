import { useDocumentImages } from "../../hooks/useDocumentImages"
import type { DocumentImage } from "../../lib/documentImages"
import { MarkdownBody } from "../MarkdownBody"
import { NO_IMAGES } from "./tourParts"

// DocumentMarkdown draws Markdown of the tour with the image files it names.
export function DocumentMarkdown({ body, images = NO_IMAGES, renderPlanVisuals = false }: { body: string; images?: DocumentImage[]; renderPlanVisuals?: boolean }) {
  return <MarkdownBody body={body} images={useDocumentImages(images)} renderPlanVisuals={renderPlanVisuals} />
}
