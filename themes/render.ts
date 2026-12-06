import palettes from "./palettes.json"

export type ThemeTokens = (typeof palettes.themes)[number]["tokens"]

function luminance(hex: string): number {
  const [r, g, b] = [1, 3, 5].map(i => parseInt(hex.slice(i, i + 2), 16) / 255)
    .map(v => v <= .04045 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4)
  return r * .2126 + g * .7152 + b * .0722
}
export function themeContrast(a: string, b: string): number {
  const values = [luminance(a), luminance(b)].sort((a, b) => a - b)
  return (values[1] + .05) / (values[0] + .05)
}

// Use the palette's own foreground when a secondary text role is too faint.
// Ocular's exact candidate values pass unchanged. Dracula's original comment
// colour stays in the source for provenance, but is not used as small UI text.
export function readableTokens(tokens: ThemeTokens): ThemeTokens {
  const t = { ...tokens }
  for (const role of ["muted", "comment"] as const) {
    if (themeContrast(t[role], t.canvas) < 4.5) t[role] = t.text
  }
  if (themeContrast(t.border, t.selection) < 3) t.border = t.focus
  return t
}

// Surface finishes are shared recipes, separate from the source's reading/ANSI
// palette. Match this bytewise sRGB blend in the native asset adapter.
function mixColor(base: string, tint: string, amount: number): string {
  const bytes = [1, 3, 5].map(offset => {
    const a = parseInt(base.slice(offset, offset + 2), 16)
    const b = parseInt(tint.slice(offset, offset + 2), 16)
    return Math.round(a + (b - a) * amount).toString(16).padStart(2, "0")
  })
  return `#${bytes.join("").toUpperCase()}`
}

// The accent on messages Legato sends into an agent's conversation (DESIGN.md
// § Legato's messages, LEG-870): a theme's own cyan as the label, over a wash
// and an edge mixed from its canvas. The label moves toward the text until it
// reads on the wash, as the ink contract does. The default Legato theme keeps
// the same three values in web/src/index.css, from its terminal cyan.
export function legatoMessageColors(canvas: string, cyan: string, text: string) {
  const recipe = palettes.legato_message
  const contract = palettes.material_ink_contract
  const wash = mixColor(canvas, cyan, recipe.wash)
  let ink = cyan.toUpperCase()
  for (let step = 1; themeContrast(ink, wash) < contract.minimum_contrast && step * contract.blend_step <= 1; step++) {
    ink = mixColor(cyan, text, step * contract.blend_step)
  }
  return { ink, wash, edge: mixColor(canvas, cyan, recipe.edge) }
}

type ThemeUI = (typeof palettes.themes)[number]["ui"]

function themeMaterial(tokens: ThemeTokens, light: boolean, original: ThemeTokens, ui: ThemeUI) {
  const recipe = palettes.materials[light ? "light" : "dark"]
  const resolve = (role: string) => role.startsWith("#") ? role : tokens[role as keyof ThemeTokens]
  const colors = Object.fromEntries(Object.entries({ ...recipe.colors, ...ui.surfaces }).map(([role, mix]) => {
    return [role, mixColor(resolve(mix.base), resolve(mix.tint), mix.amount)]
  }))
  const contract = palettes.material_ink_contract
  const backgrounds = [tokens.canvas, tokens.selection, ...Object.entries(colors).filter(([role]) => role !== "divider").map(([, value]) => value)]
  const inks = { ...tokens }
  for (const role of contract.roles as (keyof ThemeTokens)[]) {
    for (let step = 0; step <= Math.round(1 / contract.blend_step); step++) {
      const ink = mixColor(original[role], tokens.text, Math.min(1, step * contract.blend_step))
      if (backgrounds.every(background => themeContrast(ink, background) >= contract.minimum_contrast)) {
        inks[role] = ink
        break
      }
    }
  }
  const shadow = recipe.shadow
  const ink = resolve(shadow.ink)
  const alpha = (color: string, opacity: number) => `${color}${Math.round(opacity * 255).toString(16).padStart(2, "0")}`
  const edge = `inset 0 1px 0 ${alpha("#FFFFFF", shadow.highlight)}`
  return {
    colors,
    inks,
    accent: inks[ui.accent as keyof ThemeTokens],
    identity: inks[ui.identity as keyof ThemeTokens],
    voiceStart: inks[ui.voice_start as keyof ThemeTokens],
    notice: inks[ui.surfaces.noticeSurface.tint as keyof ThemeTokens],
    legatoMessage: legatoMessageColors(tokens.canvas, tokens[palettes.legato_message.source as keyof ThemeTokens], tokens.text),
    controlShadow: `${edge}, 0 1px 2px ${alpha(ink, shadow.contact)}`,
    panelShadow: `${edge}, 0 1px 2px ${alpha(ink, shadow.contact)}, 0 6px 18px -10px ${alpha(ink, shadow.ambient)}`,
    // Menus, popovers, sheets and dialogs: one tier above a panel, with a
    // deeper, wider ambient layer below.
    overlayShadow: `${edge}, 0 2px 4px ${alpha(ink, shadow.contact)}, 0 16px 40px -12px ${alpha(ink, Math.min(1, shadow.ambient * 1.6))}`,
  }
}

export type ThemeMaterial = ReturnType<typeof themeMaterial>

export const renderedThemes = palettes.themes.map(theme => {
  const tokens = readableTokens(theme.tokens)
  return { ...theme, tokens, material: themeMaterial(tokens, theme.polarity === "light", theme.tokens, theme.ui) }
})
