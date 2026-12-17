import { createRoot, type Root } from "react-dom/client"
import { StateField, type EditorState } from "@codemirror/state"
import { Decoration, EditorView, WidgetType, type DecorationSet } from "@codemirror/view"
import { ensureSyntaxTree, syntaxTree } from "@codemirror/language"
import { markdown, markdownLanguage } from "@codemirror/lang-markdown"
import { MermaidDiagram } from "../MermaidDiagram"
import { RoomTable } from "./RoomParts"

// A Block is a part of a room's page drawn in place while the selection is
// outside it, as Obsidian's live preview draws it: a pipe table, or a
// closed mermaid fence (source is the diagram, without its fences).
export type Block = { kind: "table" | "mermaid"; from: number; to: number; source: string }

type SyntaxNode = NonNullable<ReturnType<typeof syntaxTree>["topNode"]["firstChild"]>

// PARSE_FOR is how long, at most, finding blocks waits for the parser to
// reach the end of the page; the rest is found when the parse catches up.
const PARSE_FOR = 200

// findBlocks lists the page's blocks to draw: tables and closed mermaid
// fences at the top level only. A block widget covers whole lines, so one
// inside a list, a quote or a callout stays as text; and an unclosed
// fence runs to the end of the page, so it stays as text while its
// closing fence is still to be typed. An indented one stays as text too.
export function findBlocks(state: EditorState): Block[] {
  const tree = ensureSyntaxTree(state, state.doc.length, PARSE_FOR) ?? syntaxTree(state)
  const blocks: Block[] = []
  for (let node = tree.topNode.firstChild; node; node = node.nextSibling) {
    // An indented block starts inside its first line; drawing it would
    // leave the indent as a line of its own above the block.
    if (node.from !== state.doc.lineAt(node.from).from) continue
    if (node.name === "Table") {
      blocks.push({ kind: "table", from: node.from, to: node.to, source: state.doc.sliceString(node.from, node.to) })
    } else if (node.name === "FencedCode") {
      const mermaid = mermaidSource(state, node)
      if (mermaid !== null) blocks.push({ kind: "mermaid", from: node.from, to: node.to, source: mermaid })
    }
  }
  return blocks
}

// mermaidSource is a closed mermaid fence's diagram, else null.
function mermaidSource(state: EditorState, fence: SyntaxNode): string | null {
  const info = fence.getChild("CodeInfo")
  if (!info || !/^mermaid(?:\s|$)/i.test(state.doc.sliceString(info.from, info.to))) return null
  if (fence.getChildren("CodeMark").length < 2) return null
  const text = fence.getChild("CodeText")
  return text ? state.doc.sliceString(text.from, text.to) : ""
}

// touches is whether the selection is in a block, its edges included, so a
// cursor arrowed onto either end shows the block's source.
function touches(state: EditorState, block: Block) {
  return state.selection.ranges.some(range => range.from <= block.to && range.to >= block.from)
}

function drawn(state: EditorState, blocks: Block[]): DecorationSet {
  return Decoration.set(blocks.filter(block => !touches(state, block))
    .map(block => Decoration.replace({ widget: new BlockWidget(block), block: true }).range(block.from, block.to)))
}

// blockField holds the page's blocks and draws each the selection is
// outside. It only decorates: it never changes the text or dispatches, so
// collab, the room's sync and its undo see the editor as before. Block
// decorations must come from a state field; a view plugin may not give
// them.
const blockField = StateField.define<{ blocks: Block[]; deco: DecorationSet }>({
  create(state) {
    const blocks = findBlocks(state)
    return { blocks, deco: drawn(state, blocks) }
  },
  update(value, tr) {
    const reparsed = tr.docChanged || syntaxTree(tr.state) !== syntaxTree(tr.startState)
    if (!reparsed && !tr.selection) return value
    const blocks = reparsed ? findBlocks(tr.state) : value.blocks
    return { blocks, deco: drawn(tr.state, blocks) }
  },
  provide: field => EditorView.decorations.from(field, value => value.deco),
})

// roomBlocks is a room's Markdown: GitHub's flavour, which has tables
// (CommonMark, markdown()'s default, has none), with its tables and mermaid
// diagrams drawn in place.
export const roomBlocks = [markdown({ base: markdownLanguage }), blockField]

// renderedBlocks lists the blocks drawn now, in page order.
export function renderedBlocks(state: EditorState): Block[] {
  const shown: Block[] = []
  const iter = state.field(blockField).deco.iter()
  for (; iter.value; iter.next()) shown.push((iter.value.spec.widget as BlockWidget).block)
  return shown
}

// What each drawn block's DOM holds, to redraw and to clean up.
type Mounted = { root: Root; resize?: ResizeObserver }
const mounted = new WeakMap<HTMLElement, Mounted>()

// BlockWidget draws a block with the app's own renderers: a diagram
// through MermaidDiagram, which plans use too, and a table through
// RoomTable. A click on either puts the cursor in the block, which then
// shows its source.
class BlockWidget extends WidgetType {
  readonly block: Block
  constructor(block: Block) {
    super()
    this.block = block
  }

  // Equal widgets keep their DOM, so a change elsewhere on the page never
  // redraws a diagram.
  eq(other: BlockWidget) {
    return other.block.kind === this.block.kind && other.block.source === this.block.source
  }

  get estimatedHeight() {
    return this.block.kind === "mermaid" ? 240 : this.block.source.split("\n").length * 28
  }

  toDOM(view: EditorView) {
    const wrapper = document.createElement("div")
    wrapper.className = `cm-room-block cm-room-block-${this.block.kind}`
    const root = createRoot(wrapper)
    const resize = typeof ResizeObserver === "undefined" ? undefined : new ResizeObserver(() => view.requestMeasure())
    resize?.observe(wrapper)
    mounted.set(wrapper, { root, resize })
    this.draw(view, wrapper, root)
    return wrapper
  }

  // A block of the same kind whose source changed (a merge, say) is drawn
  // again in the same DOM.
  updateDOM(dom: HTMLElement, view: EditorView) {
    const parts = mounted.get(dom)
    if (!parts || !dom.classList.contains(`cm-room-block-${this.block.kind}`)) return false
    this.draw(view, dom, parts.root)
    return true
  }

  destroy(dom: HTMLElement) {
    const parts = mounted.get(dom)
    if (!parts) return
    mounted.delete(dom)
    parts.resize?.disconnect()
    // CodeMirror destroys widgets inside React's commit when the editor
    // goes; unmounting a root there warns, so it waits a microtask.
    queueMicrotask(() => parts.root.unmount())
  }

  private draw(view: EditorView, wrapper: HTMLElement, root: Root) {
    const reveal = () => revealBlock(view, wrapper, this.block.kind)
    root.render(this.block.kind === "mermaid"
      ? <MermaidDiagram source={this.block.source} onActivate={reveal} />
      : <RoomTable source={this.block.source} onActivate={reveal} />)
  }
}

// revealBlock puts the cursor in a drawn block, which shows its source: a
// diagram's first line, or a table's start. Where the block is now is read
// from the DOM at the click, since merges move it.
function revealBlock(view: EditorView, wrapper: HTMLElement, kind: Block["kind"]) {
  const from = view.posAtDOM(wrapper)
  const anchor = kind === "mermaid" ? Math.min(view.state.doc.lineAt(from).to + 1, view.state.doc.length) : from
  view.dispatch({ selection: { anchor }, scrollIntoView: true })
  view.focus()
}
