/** A GitHub pull request, as its address names it. */
export type GitHubPullRequestContext = { repository: string; pullRequestNumber: number }

export function parseGitHubPullRequestUrl(href: string): GitHubPullRequestContext | null {
  let url: URL
  // codeeval-ignore lost-errors/error-to-success: what is not an address names no pull request
  try { url = new URL(href) } catch { return null }
  if (url.protocol !== "https:" || url.hostname !== "github.com") return null
  const match = url.pathname.match(/^\/([^/]+)\/([^/]+)\/pull\/([1-9]\d*)(?:\/|$)/)
  return match ? { repository: `${match[1]}/${match[2]}`, pullRequestNumber: Number(match[3]) } : null
}

// Text to put in an agent's message box: what the person picked on the page
// with Ask Legato (a file and its lines) before the sidebar was open to take
// it.
const draftKey = (tabId: number): string => `discussionDraft:${tabId}`
const drafts = new Map<number, string>()

export async function saveDiscussionDraft(tabId: number, text: string): Promise<void> {
  drafts.set(tabId, text)
  await chrome.storage.session.set({ [draftKey(tabId)]: text })
}

export async function takeDiscussionDraft(tabId: number): Promise<string | null> {
  const stored = await chrome.storage.session.get(draftKey(tabId))
  const text = drafts.get(tabId) ?? (stored[draftKey(tabId)] as string | undefined) ?? null
  drafts.delete(tabId)
  if (text !== null) await chrome.storage.session.remove(draftKey(tabId))
  return text
}
