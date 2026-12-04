// webLink is a value as a web address, null for anything else: it comes from
// a frame whose content is not trusted.
export function webLink(value: unknown): string | null {
  if (typeof value !== "string") return null
  try {
    const url = new URL(value)
    return url.protocol === "https:" || url.protocol === "http:" ? url.href : null
  } catch { // codeeval-ignore lost-errors/error-to-success: what is not an address is no link, which null says
    return null
  }
}
