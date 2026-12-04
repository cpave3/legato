import type { PageKindFavorites } from "./legato"

export type FavoritesResult = { kinds: PageKindFavorites[]; error?: string }

/** A kind's list with one workflow moved up (-1), down (1) or taken out
 * (0). */
export function movedFavorite(names: string[], index: number, move: -1 | 0 | 1): string[] {
  const next = [...names]
  if (move === 0) {
    next.splice(index, 1)
    return next
  }
  const to = index + move
  if (to < 0 || to >= next.length) return next
  ;[next[index], next[to]] = [next[to], next[index]]
  return next
}

// The options page's favourite workflows: every kind of page Legato reads,
// by site, each with its favourites in the sidebar's order, to reorder or
// take out. The sidebar adds them, with the star on a workflow.
export function renderFavorites(container: HTMLElement, result: FavoritesResult, onChange: (kind: string, workflows: string[]) => void): void {
  const doc = container.ownerDocument
  const children: HTMLElement[] = []
  const sites = new Map<string, PageKindFavorites[]>()
  for (const kind of result.kinds) sites.set(kind.site, [...(sites.get(kind.site) ?? []), kind])
  for (const [site, kinds] of sites) {
    const group = doc.createElement("div")
    group.className = "favorites-site"
    const heading = doc.createElement("h3")
    heading.textContent = site
    group.append(heading)
    for (const kind of kinds) {
      const block = doc.createElement("div")
      block.className = "favorites-kind"
      const label = doc.createElement("div")
      label.className = "favorites-kind-label"
      const name = doc.createElement("span")
      name.textContent = kind.plural.charAt(0).toUpperCase() + kind.plural.slice(1)
      const id = doc.createElement("code")
      id.textContent = kind.id
      label.append(name, id)
      block.append(label)
      const names = kind.favorites.map((favorite) => favorite.name)
      if (names.length === 0) {
        const none = doc.createElement("p")
        none.className = "hint"
        none.textContent = "None. Star a workflow in the sidebar on one of these pages."
        block.append(none)
      } else {
        const list = doc.createElement("ol")
        list.className = "favorites"
        kind.favorites.forEach((favorite, index) => {
          const row = doc.createElement("li")
          const title = doc.createElement("span")
          title.className = "favorite-title"
          title.textContent = favorite.title
          if (favorite.missing) {
            const missing = doc.createElement("span")
            missing.className = "ticket-site-state"
            missing.dataset.allowed = "false"
            missing.textContent = "Not found in Legato"
            title.append(" ", missing)
          }
          row.append(title)
          const button = (text: string, label: string, move: -1 | 0 | 1, disabled: boolean): HTMLButtonElement => {
            const element = doc.createElement("button")
            element.type = "button"
            element.textContent = text
            element.setAttribute("aria-label", `${label} ${favorite.title}`)
            element.disabled = disabled
            element.addEventListener("click", () => onChange(kind.id, movedFavorite(names, index, move)))
            return element
          }
          row.append(
            button("↑", "Move up", -1, index === 0),
            button("↓", "Move down", 1, index === names.length - 1),
            button("Remove", "Remove", 0, false),
          )
          list.append(row)
        })
        block.append(list)
      }
      group.append(block)
    }
    children.push(group)
  }
  if (result.error) {
    const error = doc.createElement("p")
    error.className = "ticket-sites-error"
    error.textContent = result.error
    children.push(error)
  }
  container.replaceChildren(...children)
}
