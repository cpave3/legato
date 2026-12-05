// fieldFocus is the focus style of a text field, a select or a field's
// wrapper (with focus-within): its edge and a 1px ring in the focus role,
// a 2px line at 3:1 in every theme (DESIGN.md § Components, Inputs). A
// field that sets outline-none takes this in its place.
export const fieldFocus = "focus:border-[color:var(--theme-focus,var(--color-lw-accent))] focus:ring-1 focus:ring-[color:var(--theme-focus,var(--color-lw-accent))]"

// The same, for a wrapper whose field inside has the focus.
export const fieldFocusWithin = "focus-within:border-[color:var(--theme-focus,var(--color-lw-accent))] focus-within:ring-1 focus-within:ring-[color:var(--theme-focus,var(--color-lw-accent))]"
