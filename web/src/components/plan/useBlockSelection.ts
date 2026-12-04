import { useCallback, useMemo, useRef, useState, type MouseEvent } from "react"
import { spanBlocks, type SelectedBlock } from "./planBlocks"

// BlockEvents are what a block's comment button does: a click selects the
// block, a drag from one button across others selects the range.
export type BlockEvents = {
  onSelect: (block: SelectedBlock) => void
  onDragStart: (block: SelectedBlock, event: MouseEvent) => void
  onDragEnter: (block: SelectedBlock) => void
  onDragEnd: () => void
}

// useBlockSelection is the block or range the next comment is on. Only the
// latest revision takes comments, so elsewhere nothing can be selected. The
// events keep their identity, so the document is not drawn again (and its
// diagrams not rendered again) as the operator types.
export function useBlockSelection(markdown: string, editable: boolean) {
  const [selectedBlock, setSelectedBlock] = useState<SelectedBlock | null>(null)
  const commentInput = useRef<HTMLTextAreaElement>(null)
  const dragAnchor = useRef<SelectedBlock | null>(null)
  // After a drag across blocks, the next click must not narrow the range to
  // one block.
  const suppressClick = useRef(false)
  const focusComment = () => requestAnimationFrame(() => commentInput.current?.focus())

  const onSelect = useCallback((block: SelectedBlock) => {
    if (!editable) return
    if (suppressClick.current) {
      suppressClick.current = false
      return
    }
    setSelectedBlock(block)
    focusComment()
  }, [editable])

  const onDragStart = useCallback((block: SelectedBlock, event: MouseEvent) => {
    if (!editable || event.button !== 0) return
    event.preventDefault()
    dragAnchor.current = block
    setSelectedBlock(spanBlocks(markdown, block, block))
  }, [editable, markdown])

  const onDragEnter = useCallback((block: SelectedBlock) => {
    if (!dragAnchor.current) return
    if (block.start !== dragAnchor.current.start) suppressClick.current = true
    setSelectedBlock(spanBlocks(markdown, dragAnchor.current, block))
  }, [markdown])

  const onDragEnd = useCallback(() => {
    if (!dragAnchor.current) return
    dragAnchor.current = null
    focusComment()
  }, [])

  const events = useMemo<BlockEvents>(() => ({ onSelect, onDragStart, onDragEnter, onDragEnd }), [onSelect, onDragStart, onDragEnter, onDragEnd])
  const clear = useCallback(() => setSelectedBlock(null), [])
  return { selectedBlock, clear, commentInput, events }
}
