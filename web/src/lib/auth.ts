const TOKEN_PREFIX = "legato:token:"

export function getToken(serverUrl?: string): string | null {
  const key = serverUrl ? TOKEN_PREFIX + serverUrl : TOKEN_PREFIX + "local"
  return localStorage.getItem(key)
}

export function setToken(token: string, serverUrl?: string): void {
  const key = serverUrl ? TOKEN_PREFIX + serverUrl : TOKEN_PREFIX + "local"
  localStorage.setItem(key, token)
}

export function clearToken(serverUrl?: string): void {
  const key = serverUrl ? TOKEN_PREFIX + serverUrl : TOKEN_PREFIX + "local"
  localStorage.removeItem(key)
}
