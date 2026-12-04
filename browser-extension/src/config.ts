export type ExtensionConfig = {
  baseUrl: string
  token: string
  // Imports go to the Legato desktop app (a legato-desktop://import link),
  // which asks which of its servers to import into.
  openImportsInDesktop: boolean
}

// Which workflows a page offers is Legato's to say (GET /api/page), so the
// extension names none; an older extension's stored workflow and input
// names are ignored.
export const DEFAULT_CONFIG: ExtensionConfig = {
  baseUrl: "http://localhost:3080",
  token: "",
  openImportsInDesktop: false,
}

export function normalizeConfig(config: ExtensionConfig): ExtensionConfig {
  let url: URL
  try {
    url = new URL(config.baseUrl.trim())
  } catch {
    throw new Error("Legato URL must be a valid HTTP or HTTPS origin")
  }
  if ((url.protocol !== "http:" && url.protocol !== "https:") || url.username || url.password) {
    throw new Error("Legato URL must be a valid HTTP or HTTPS origin")
  }
  if (url.pathname !== "/" || url.search || url.hash) {
    throw new Error("Legato URL must contain only an origin")
  }
  return { baseUrl: url.origin, token: config.token.trim(), openImportsInDesktop: config.openImportsInDesktop === true }
}

export function hostPermissionFor(baseUrl: string): string {
  return `${new URL(baseUrl).origin}/*`
}
