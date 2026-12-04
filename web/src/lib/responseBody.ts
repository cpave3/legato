// Reading a response body that may not be there or may not be JSON.

/**
 * A response's body read as JSON, or null when it is not JSON: an empty
 * body, a proxy's error page, a connection cut while it was read. For a
 * body that may say why a request failed (`{error}`), where the caller
 * still has the status to report, or one it checks the shape of itself.
 */
export function jsonOrNull(response: Response): ReturnType<Response["json"]> {
  // codeeval-ignore lost-errors/error-to-success: a body that is not JSON has no reason in it; every caller reports the status or refuses the null itself
  return response.json().catch(() => null)
}

/**
 * A response's body as text, or "" when it cannot be read. For the reason
 * a refused request gives, where the caller falls back to the status.
 */
export function textOrEmpty(response: Response): Promise<string> {
  // codeeval-ignore lost-errors/error-to-success: a body that cannot be read has no reason in it; every caller falls back to the status
  return response.text().catch(() => "")
}

/**
 * The Error a refused response stands for: the body's `error` when it is a
 * string (an empty one included), else the status text, else
 * "request failed (<status>)". Reads the body.
 */
export async function serverError(response: Response): Promise<Error> {
  let message = response.statusText
  const body = await jsonOrNull(response)
  if (body && typeof body.error === "string") message = body.error
  return new Error(message || `request failed (${response.status})`)
}

/**
 * Returns a successful response untouched, its body unread; throws
 * serverError's Error for any other.
 */
export async function ok(response: Response): Promise<Response> {
  if (response.ok) return response
  throw await serverError(response)
}

/**
 * A successful response's body as JSON; throws serverError's Error for
 * any other.
 */
export async function okJSON<T>(response: Response): Promise<T> {
  return (await ok(response)).json() as Promise<T>
}
