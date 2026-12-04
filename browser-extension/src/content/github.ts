import { reconcileAskButtons } from "./ask-legato"
import { ensureFilesPage, jumpToFile, resumePendingJump, type JumpTarget } from "./pr-jump"

// The GitHub content script. It draws no bubble (LEG-795): the sidebar
// offers the workflows for the pull request. It adds Ask Legato to the diff's
// comment forms, and shows in the pull request a file the sidebar cites.

type SendMessage = (message: unknown) => Promise<{ ok: boolean; error?: string }>

function errorText(error: unknown): string {
  return error instanceof Error ? error.message : String(error)
}

function sendMessage(message: unknown): ReturnType<SendMessage> {
  return chrome.runtime.sendMessage(message) as ReturnType<SendMessage>
}

if (typeof chrome !== "undefined" && chrome.runtime?.id) {
  let scheduled = false
  const reconcile = (): void => {
    if (scheduled) return
    scheduled = true
    queueMicrotask(() => {
      scheduled = false
      reconcileAskButtons(document, location.href, () => location.hash, sendMessage)
    })
  }
  document.addEventListener("turbo:load", reconcile)
  document.addEventListener("pjax:end", reconcile)
  new MutationObserver(reconcile).observe(document.documentElement, { childList: true, subtree: true })
  reconcile()

  // The side panel asks to show a file an agent cited.
  chrome.runtime.onMessage.addListener((message: unknown, _sender, respond) => {
    const target = jumpTarget(message)
    if (!target) return
    void (async () => {
      if (!(await ensureFilesPage(window, target))) return { ok: true, status: "navigating", message: "Opening Files changed…" }
      return jumpToFile(window, target)
    })().then(respond, (error: unknown) => respond({ ok: false, message: errorText(error) }))
    return true
  })
  void resumePendingJump(window).then((result) => {
    // codeeval-ignore lost-errors/error-to-success: the jump has happened; with no sidebar open no one listens for its result
    if (result) void chrome.runtime.sendMessage({ type: "legato:jumpResult", result }).catch(() => undefined)
  })
}

function jumpTarget(message: unknown): JumpTarget | null {
  const candidate = message as { type?: unknown; path?: unknown; line?: unknown }
  if (candidate?.type !== "legato:jump" || typeof candidate.path !== "string" || !candidate.path) return null
  return Number.isSafeInteger(candidate.line) && (candidate.line as number) > 0
    ? { path: candidate.path, line: candidate.line as number }
    : { path: candidate.path }
}
