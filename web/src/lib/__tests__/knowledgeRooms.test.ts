import { describe, expect, it } from "vitest"
import { latencyWords, markLabel, roomPagePath, roomSocketUrl, saveWords, voiceWords } from "../knowledgeRooms"

describe("room addresses", () => {
  it("keeps a page's folders as the route's path, escapes each name and drops .md", () => {
    expect(roomPagePath("projects/Legato/PRD: rooms.md")).toBe("/knowledge/room/projects/Legato/PRD%3A%20rooms")
  })

  it("opens a room's socket on the server's host with the token and the version", () => {
    expect(roomSocketUrl("https://legato.local:3000", "kr-1", 7, "tok")).toBe("wss://legato.local:3000/api/knowledge/rooms/kr-1/socket?version=7&token=tok")
  })
})

describe("saveWords", () => {
  const now = Date.parse("2026-12-10T09:05:00Z")
  const saved = { saved: true, saved_version: 3, saved_at: "2026-12-10T09:04:58Z" }
  it("says when the page was saved, and that it saves while edits are pending", () => {
    expect(saveWords(saved, "live", now)).toEqual({ text: "Saved just now", tone: "done" })
    expect(saveWords({ ...saved, saved_at: "2026-12-10T09:02:00Z" }, "live", now).text).toBe("Saved 3m ago")
    expect(saveWords({ ...saved, saved: false }, "live", now)).toEqual({ text: "Saving…", tone: "notice" })
  })
  it("puts a failed save and a lost connection first", () => {
    expect(saveWords({ ...saved, save_error: "knowledge_unavailable" }, "live", now)).toEqual({ text: "Not saved", tone: "error" })
    expect(saveWords({ ...saved, save_error: "x" }, "reconnecting", now).text).toBe("Reconnecting…")
    expect(saveWords(saved, "closed", now).text).toBe("Room closed")
  })
})

describe("the voice line", () => {
  it("says what the microphone heard, and why a turn was not sent", () => {
    expect(voiceWords(null, true)).toBe("Starting the microphone…")
    expect(voiceWords(null, false)).toBe("")
    expect(voiceWords({ kind: "partial", text: "tighten the" }, true)).toBe("“tighten the…”")
    expect(voiceWords({ kind: "heard", text: "tighten the goals" }, true)).toBe("Sent: “tighten the goals”")
    expect(voiceWords({ kind: "failed", text: "no_agent: pair one first" }, true)).toBe("Not sent: no_agent: pair one first")
    expect(voiceWords({ kind: "mic_failed", text: "the microphone stopped" }, false)).toBe("The microphone is off: the microphone stopped")
    expect(latencyWords(2430)).toBe("First edit 2.4 s after you stopped speaking")
  })
})

describe("markLabel", () => {
  it("names who changed the text: the paired agent, another agent, Obsidian or another editor", () => {
    expect(markLabel("agent", "T-1", "Refine the PRD")).toBe("Changed by Refine the PRD")
    expect(markLabel("outside", "T-2", "")).toBe("Changed outside the room by agent T-2")
    expect(markLabel("outside", "", "")).toBe("Changed outside Legato, in Obsidian")
    expect(markLabel("operator", "", "")).toBe("Changed in another editor")
  })
})
