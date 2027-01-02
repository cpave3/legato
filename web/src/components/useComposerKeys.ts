import { useCallback } from "react"
import type { MentionAgent } from "../lib/agentMention"
import type { SlashItem, SlashMatch } from "../lib/slashMenu"

// What the keys of the message box move in the slash menu while it is open.
export interface SlashKeys {
  open: boolean
  matches: SlashMatch[]
  index: number
  setIndex: (index: number) => void
  select: (item: SlashItem) => void
  escape: () => void
}

// A key typed while an input method composes a character belongs to it.
function isComposing(e: React.KeyboardEvent): boolean {
  return e.nativeEvent.isComposing || e.nativeEvent.keyCode === 229
}

function isPlainEnter(e: React.KeyboardEvent): boolean {
  return e.key === "Enter" && !e.shiftKey
}

// The arrows move the highlight, wrapping at the ends.
function moveHighlight(e: React.KeyboardEvent, menu: SlashKeys): boolean {
  const count = menu.matches.length
  const vertical = e.key === "ArrowDown" || e.key === "ArrowUp"
  if (!vertical || count === 0) return false
  e.preventDefault()
  menu.setIndex((menu.index + (e.key === "ArrowDown" ? 1 : count - 1)) % count)
  return true
}

// Tab or Enter completes the highlighted item.
function pickHighlighted(e: React.KeyboardEvent, menu: SlashKeys): boolean {
  const picks = e.key === "Tab" || e.key === "Enter"
  if (!picks || e.shiftKey || menu.matches.length === 0) return false
  e.preventDefault()
  menu.select(menu.matches[menu.index].item)
  return true
}

// While the menu is open the box's keys are its own: Escape closes it, and
// Enter never sends.
function handleSlashKey(e: React.KeyboardEvent, menu: SlashKeys) {
  e.stopPropagation()
  if (moveHighlight(e, menu) || pickHighlighted(e, menu)) return
  if (e.key === "Escape") {
    e.preventDefault()
    menu.escape()
    return
  }
  if (isPlainEnter(e)) e.preventDefault()
}

// What the keys of the message box move in the @ picker while it is open.
export interface MentionKeys {
  open: boolean
  matches: MentionAgent[]
  index: number
  setIndex: (index: number) => void
  select: (row: MentionAgent) => void
  escape: () => void
}

// While the @ picker is open the box's keys are its own: Escape closes
// it, and with a match, Enter never sends. Arrow keys move the highlight,
// wrapping at the ends, and Tab or Enter chooses the highlighted agent.
// With no match there is nothing to choose, so keys fall through to the
// ordinary handling: plain Enter sends. Returns whether the key was used.
function handleMentionKey(e: React.KeyboardEvent, menu: MentionKeys): boolean {
  const count = menu.matches.length
  const vertical = e.key === "ArrowDown" || e.key === "ArrowUp"
  if (vertical && count > 0) {
    e.preventDefault()
    e.stopPropagation()
    menu.setIndex((menu.index + (e.key === "ArrowDown" ? 1 : count - 1)) % count)
    return true
  }
  if ((e.key === "Tab" || e.key === "Enter") && !e.shiftKey && count > 0) {
    e.preventDefault()
    e.stopPropagation()
    menu.select(menu.matches[menu.index])
    return true
  }
  if (e.key === "Escape") {
    e.preventDefault()
    e.stopPropagation()
    menu.escape()
    return true
  }
  return false
}

// useComposerKeys is the message box's keys: the slash menu's while it is
// open, then the @ picker's while it is open, else Enter sends and Escape
// interrupts a working agent.
export function useComposerKeys(menu: SlashKeys, mention: MentionKeys, busy: boolean, onSend: () => void, onInterrupt: () => void) {
  const { open, matches, index, setIndex, select, escape } = menu
  const mentionOpen = mention.open
  const mentionMatches = mention.matches
  const mentionIndex = mention.index
  const mentionSetIndex = mention.setIndex
  const mentionSelect = mention.select
  const mentionEscape = mention.escape
  return useCallback((e: React.KeyboardEvent) => {
    if (isComposing(e)) return
    if (open) {
      handleSlashKey(e, { open, matches, index, setIndex, select, escape })
      return
    }
    if (mentionOpen) {
      if (handleMentionKey(e, { open: mentionOpen, matches: mentionMatches, index: mentionIndex, setIndex: mentionSetIndex, select: mentionSelect, escape: mentionEscape })) return
    }
    if (isPlainEnter(e)) {
      e.preventDefault()
      onSend()
      return
    }
    if (e.key === "Escape" && busy) {
      e.preventDefault()
      onInterrupt()
    }
  }, [open, matches, index, setIndex, select, escape, mentionOpen, mentionMatches, mentionIndex, mentionSetIndex, mentionSelect, mentionEscape, busy, onSend, onInterrupt])
}
