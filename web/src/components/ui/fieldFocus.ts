// fieldFocus is the focus style of a text field or a select: a 2px ring in
// the focus role, at 3:1 in every theme (DESIGN.md § Components, Inputs). A
// field that sets outline-none takes this in its place. It is a ring, not a
// border colour: index.css sets the default theme's field edge outside the
// utility layer, so a border utility would not show.
export const fieldFocus = "focus:ring-2 focus:ring-[color:var(--theme-focus,var(--color-lw-accent))]"

// The same, for a wrapper whose field inside has the focus.
export const fieldFocusWithin = "focus-within:ring-2 focus-within:ring-[color:var(--theme-focus,var(--color-lw-accent))]"
