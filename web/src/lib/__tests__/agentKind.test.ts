import { describe, expect, it } from "vitest"
import { accountLabel, canBeNative, nativeToolName } from "../agentKind"

describe("agent kinds and the native panel", () => {
  it("knows which agent tools Legato can drive through a native endpoint", () => {
    for (const kind of ["chimera", "claude-code", "codex", "antigravity"]) expect(canBeNative(kind)).toBe(true)
    for (const kind of ["shell", "aider", "", undefined]) expect(canBeNative(kind)).toBe(false)
  })

  it("names the tool a native session belongs to", () => {
    expect(nativeToolName("codex")).toBe("Codex")
    expect(nativeToolName("claude-code")).toBe("Claude Code")
    expect(nativeToolName("antigravity")).toBe("Antigravity")
    // The panel was Chimera's first: a session that says nothing is one.
    expect(nativeToolName(undefined)).toBe("Chimera")
    // An adapter this build does not know keeps its own name.
    expect(nativeToolName("aider")).toBe("aider")
  })
})

describe("accountLabel", () => {
  it("names the default login, a labelled account and a bare one, and nothing without", () => {
    expect(accountLabel("default")).toBe("Default account")
    expect(accountLabel("work", "Work subscription")).toBe("Work subscription")
    expect(accountLabel("work")).toBe("work")
    expect(accountLabel(undefined)).toBe("")
  })
})
