import { describe, expect, it } from "vitest"
import { accountLabel, agentKindMark, agentKindTone, canBeNative, knownAgentTools, nativeToolName } from "../agentKind"

describe("agent kinds and the native panel", () => {
  it("knows which agent tools Legato can drive through a native endpoint", () => {
    for (const kind of ["chimera", "claude-code", "codex", "antigravity", "pi", "quaver"]) expect(canBeNative(kind)).toBe(true)
    for (const kind of ["shell", "aider", "", undefined]) expect(canBeNative(kind)).toBe(false)
  })

  it("names the tool a native session belongs to", () => {
    expect(nativeToolName("codex")).toBe("Codex")
    expect(nativeToolName("claude-code")).toBe("Claude Code")
    expect(nativeToolName("antigravity")).toBe("Antigravity")
    expect(nativeToolName("pi")).toBe("Pi")
    expect(nativeToolName("quaver")).toBe("Quaver")
    // The panel was Chimera's first: a session that says nothing is one.
    expect(nativeToolName(undefined)).toBe("Chimera")
    // An adapter this build does not know keeps its own name.
    expect(nativeToolName("aider")).toBe("aider")
  })

  it("gives each agent tool a distinct semantic lw-* tone apart from shell", () => {
    const tools = ["claude-code", "chimera", "codex", "antigravity", "pi", "quaver"]
    const shellTone = agentKindTone("shell")
    const tones = tools.map((kind) => agentKindTone(kind))
    expect(new Set(tones).size).toBe(tools.length)
    for (const tone of [...tones, shellTone]) {
      expect(tone).toMatch(/\btext-lw-/)
      expect(tone).not.toMatch(/\b(?:border|bg|text)-(?:zinc|orange|violet|sky)-/)
    }
    for (const tone of tones) {
      expect(tone).not.toBe(shellTone)
    }
    expect(agentKindTone("antigravity")).toContain("lw-badge-antigravity")
    expect(agentKindTone("antigravity")).toContain("text-lw-text")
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

describe("agent tool marks", () => {
  it("names each agent tool's mark, the terminal for a shell and the robot for a tool it does not know", () => {
    expect(agentKindMark("claude-code")).toBe("claude")
    expect(agentKindMark("codex")).toBe("codex")
    expect(agentKindMark("antigravity")).toBe("antigravity")
    expect(agentKindMark("chimera")).toBe("chimera")
    expect(agentKindMark("pi")).toBe("pi")
    expect(agentKindMark("shell")).toBe("terminal")
    // A session with no adapter is a plain shell.
    expect(agentKindMark(undefined)).toBe("terminal")
    expect(agentKindMark("aider")).toBe("bot")
  })

  it("lists the agent tools it knows, without the shell", () => {
    expect(knownAgentTools()).toEqual(["claude-code", "codex", "antigravity", "chimera", "pi", "quaver"])
  })
})
