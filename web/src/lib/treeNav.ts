// Moving through a role="tree" of role="treeitem" rows, as a tree does. A row
// carries what it does in its data attributes: data-item (its ID in the
// roving focus), data-open (the agent Enter opens), data-task or data-group
// (what it opens and closes), data-parent (the task header a slot row is
// under) and data-search (the words typing finds it by).

export interface TreeNav {
  items: HTMLElement[]
  current: HTMLElement | null
  index: number
  focus: (item: HTMLElement | undefined) => void
  // Opens or closes the row's task or group.
  toggle: (item: HTMLElement) => void
  choose: (taskId: string) => void
  close: () => void
}

const isExpanded = (item: HTMLElement) => item.getAttribute("aria-expanded") === "true"

// → opens a closed row, and moves into an open one.
function expandOrEnter({ current, items, index, focus, toggle }: TreeNav) {
  if (!current?.hasAttribute("aria-expanded")) return
  if (isExpanded(current)) focus(items[index + 1])
  else toggle(current)
}

// ← goes from a slot to its task's header, and closes an open row.
function collapseOrLeave({ current, items, focus, toggle }: TreeNav) {
  const parent = current?.dataset.parent
  if (parent) focus(items.find((item) => item.dataset.task === parent))
  else if (current && isExpanded(current)) toggle(current)
}

// Enter opens the row's agent, or opens and closes a group.
function activate({ current, choose, toggle }: TreeNav) {
  if (!current) return
  if (current.dataset.open) choose(current.dataset.open)
  else toggle(current)
}

const moves: Record<string, (nav: TreeNav) => void> = {
  ArrowDown: ({ items, index, focus }) => focus(items[Math.min(index + 1, items.length - 1)]),
  ArrowUp: ({ items, index, focus }) => focus(items[Math.max(index - 1, 0)]),
  Home: ({ items, focus }) => focus(items[0]),
  End: ({ items, focus }) => focus(items[items.length - 1]),
  ArrowRight: expandOrEnter,
  ArrowLeft: collapseOrLeave,
  Enter: activate,
  " ": activate,
  Escape: ({ close }) => close(),
}

// treeMove is what a key does in the tree; undefined for a key it ignores.
export function treeMove(key: string): ((nav: TreeNav) => void) | undefined {
  return moves[key]
}

// isTypeAhead says a key is a letter or digit typed to find a row.
export function isTypeAhead(event: Pick<KeyboardEvent, "key" | "ctrlKey" | "metaKey" | "altKey">): boolean {
  return event.key.length === 1 && !event.ctrlKey && !event.metaKey && !event.altKey && /[\p{L}\p{N}]/u.test(event.key)
}

// typeAheadTarget is the row typing text finds: the next whose words start
// with it, after the row in focus and then from the top. A row that matches
// a longer search keeps the focus.
export function typeAheadTarget(items: HTMLElement[], index: number, text: string): HTMLElement | undefined {
  const from = text.length > 1 ? Math.max(index, 0) : index + 1
  const order = [...items.slice(from), ...items.slice(0, from)]
  return order.find((item) => (item.dataset.search ?? "").split(" ").some((word) => word.startsWith(text)))
}
